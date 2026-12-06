package service

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"hash"
	"sort"
	"strconv"
	"strings"

	"github.com/tidwall/gjson"
)

const (
	openAIEncryptedDiagnosticMaxEntries = 64
	openAIEncryptedDiagnosticMaxDepth   = 12
	openAIEncryptedDiagnosticMaxNodes   = 4096
)

// 2026-12-04: identical ciphertext does not imply identical tool history. These
// failure-only diagnostics compare ciphertext, placement and call ownership
// without retaining prompt text, ciphertext, arbitrary field names or IDs. They
// do not decrypt, remove or rewrite any request content.
type openAIEncryptedRequestSummary struct {
	ValidJSON           bool                          `json:"valid_json"`
	InputPresent        bool                          `json:"input_present"`
	CiphertextCount     int                           `json:"ciphertext_count"`
	NodesVisited        int                           `json:"nodes_visited"`
	CountComplete       bool                          `json:"count_complete"`
	Truncated           bool                          `json:"truncated"`
	CiphertextSetSHA256 string                        `json:"ciphertext_set_sha256,omitempty"`
	StructureSHA256     string                        `json:"structure_sha256,omitempty"`
	Entries             []openAIEncryptedRequestEntry `json:"entries,omitempty"`
}

type openAIEncryptedRequestEntry struct {
	Path             string `json:"path"`
	ItemType         string `json:"item_type"`
	CiphertextSHA256 string `json:"ciphertext_sha256"`
	OwnerSHA256      string `json:"owner_sha256"`
	Bytes            int    `json:"bytes"`
}

type openAIEncryptedDiagnosticWalker struct {
	summary   openAIEncryptedRequestSummary
	structure hash.Hash
	digests   []string
	nodeLimit bool
}

// summarizeOpenAIEncryptedRequest scans the existing request bytes with gjson;
// no decoded copy of the full input tree is retained. Returned strings are
// fixed schema labels, numeric paths or cryptographic digests only.
func summarizeOpenAIEncryptedRequest(payload []byte) openAIEncryptedRequestSummary {
	w := openAIEncryptedDiagnosticWalker{structure: sha256.New()}
	if !json.Valid(payload) {
		return w.summary
	}
	w.summary.ValidJSON = true
	w.summary.CountComplete = true
	root := gjson.Parse(openAIWSPayloadStringView(payload))
	if !root.IsObject() {
		return w.summary
	}
	input := root.Get("input")
	if !input.Exists() {
		return w.summary
	}
	inputFields := 0
	root.ForEach(func(key, _ gjson.Result) bool {
		if key.Str == "input" {
			inputFields++
		}
		return inputFields < 2
	})
	if inputFields > 1 {
		w.summary.Truncated = true
		w.summary.CountComplete = false
	}
	w.summary.InputPresent = true
	w.walk(input, "input", 0, "unknown", "", false)
	// A bounded sample must never masquerade as a complete fingerprint. The
	// count is exact only when traversal completed, even if entries were capped.
	if !w.summary.Truncated {
		sort.Strings(w.digests)
		w.summary.CiphertextSetSHA256 = openAIEncryptedContentDigest(strings.Join(w.digests, ":"))
		w.summary.StructureSHA256 = hex.EncodeToString(w.structure.Sum(nil))
	}
	return w.summary
}

func (w *openAIEncryptedDiagnosticWalker) walk(value gjson.Result, path string, depth int, itemType, owner string, encryptedValue bool) {
	if w.nodeLimit {
		return
	}
	if depth > openAIEncryptedDiagnosticMaxDepth || w.summary.NodesVisited >= openAIEncryptedDiagnosticMaxNodes {
		w.summary.Truncated = true
		w.summary.CountComplete = false
		w.nodeLimit = w.summary.NodesVisited >= openAIEncryptedDiagnosticMaxNodes
		return
	}
	w.summary.NodesVisited++
	shape := "scalar"
	if value.IsObject() {
		shape = "object"
	} else if value.IsArray() {
		shape = "array"
	} else if value.Type == gjson.String {
		shape = "string"
	} else if value.Type == gjson.Null {
		shape = "null"
	}
	if value.IsObject() {
		if t := value.Get("type"); t.Type == gjson.String && t.Str != "encrypted_content" {
			itemType = openAIEncryptedDiagnosticItemType(t.Str)
		}
		// Extend rather than replace the owner digest, retaining outer call
		// identity when an encrypted part has its own ID or namespace.
		identity := []string{owner}
		hasIdentity := false
		for _, key := range []string{"id", "call_id", "namespace"} {
			v := value.Get(key)
			if !v.Exists() {
				identity = append(identity, "absent")
				continue
			}
			hasIdentity = true
			identityValue := v.Raw
			if v.Type == gjson.String {
				identityValue = v.Str
			}
			identity = append(identity, openAIEncryptedContentDigest(identityValue))
		}
		if hasIdentity || owner == "" {
			owner = openAIEncryptedContentDigest(strings.Join(identity, ":"))
		}
	}
	fmt.Fprintf(w.structure, "%s\x00%s\x00%s\x00%s\n", path, shape, itemType, owner)
	if encryptedValue && value.Type == gjson.String && value.Str != "" {
		w.add(value.Str, path, itemType, owner)
		return
	}
	if value.IsArray() {
		i := 0
		value.ForEach(func(_, child gjson.Result) bool {
			w.walk(child, path+"["+strconv.Itoa(i)+"]", depth+1, itemType, owner, encryptedValue)
			i++
			return !w.nodeLimit
		})
		return
	}
	if !value.IsObject() {
		return
	}
	isEncryptedPart := value.Get("type").Str == "encrypted_content"
	// Canonical member order prevents JSON remarshal order from looking like
	// altered call history. Temporary members borrow payload memory only here.
	type member struct {
		name  string
		value gjson.Result
	}
	members := make([]member, 0, 8)
	value.ForEach(func(key, child gjson.Result) bool {
		if len(members) >= openAIEncryptedDiagnosticMaxNodes {
			w.summary.Truncated = true
			w.summary.CountComplete = false
			return false
		}
		members = append(members, member{name: key.Str, value: child})
		return true
	})
	sort.Slice(members, func(i, j int) bool { return members[i].name < members[j].name })
	for ordinal, member := range members {
		if ordinal > 0 && member.name == members[ordinal-1].name {
			w.summary.Truncated = true
			w.summary.CountComplete = false
		}
		name := openAIEncryptedDiagnosticField(member.name, ordinal)
		cipher := member.name == "encrypted_content" || member.name == "encrypted_function_args" ||
			(isEncryptedPart && member.name == "data")
		fmt.Fprintf(w.structure, "field\x00%s\n", openAIEncryptedContentDigest(member.name))
		w.walk(member.value, path+"."+name, depth+1, itemType, owner, cipher)
		if w.nodeLimit {
			break
		}
	}
}

func (w *openAIEncryptedDiagnosticWalker) add(ciphertext, path, itemType, owner string) {
	digest := openAIEncryptedContentDigest(ciphertext)
	w.summary.CiphertextCount++
	w.digests = append(w.digests, digest)
	fmt.Fprintf(w.structure, "cipher\x00%s\x00%s\n", path, digest)
	if len(w.summary.Entries) >= openAIEncryptedDiagnosticMaxEntries {
		w.summary.Truncated = true
		return
	}
	w.summary.Entries = append(w.summary.Entries, openAIEncryptedRequestEntry{
		Path: path, ItemType: itemType, CiphertextSHA256: digest, OwnerSHA256: owner, Bytes: len(ciphertext),
	})
}

func openAIEncryptedDiagnosticItemType(value string) string {
	switch value {
	// Return literals, never gjson's borrowed string, so a short logged type
	// cannot keep the complete multi-megabyte request alive in an async logger.
	case "message":
		return "message"
	case "agent_message":
		return "agent_message"
	case "function_call":
		return "function_call"
	case "function_call_output":
		return "function_call_output"
	case "reasoning":
		return "reasoning"
	case "compaction":
		return "compaction"
	case "compaction_summary":
		return "compaction_summary"
	case "custom_tool_call":
		return "custom_tool_call"
	case "custom_tool_call_output":
		return "custom_tool_call_output"
	default:
		return "unknown"
	}
}

func openAIEncryptedDiagnosticField(value string, ordinal int) string {
	switch value {
	case "input", "content", "output", "encrypted_content", "encrypted_function_args", "data", "type", "id", "call_id", "namespace", "text", "arguments", "name", "role", "summary":
		return value
	default:
		// Never let arbitrary client-controlled JSON member names enter logs.
		return "fields[" + strconv.Itoa(ordinal) + "]"
	}
}
