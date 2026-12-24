package service

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/tidwall/gjson"
)

const (
	groupAnswerMethod   = "oauth_low_arithmetic"
	groupAnswerMaxBytes = 256 << 10
)

// Two disjoint box-count ranges guarantee a fresh question after a miss.
// Every generated problem has positive inventory, a nonempty proper subset
// of recipients and an exact integer solution; leftovers are never shared.
func newGroupQuestion(round int) monitorChallenge {
	boxes := randIntInRange(11, 25) + 15*round
	perBox, loose := randIntInRange(13, 29), randIntInRange(1, 11)
	removed, people := randIntInRange(4, 40), randIntInRange(6, 13)
	return groupQuestion(boxes, perBox, loose, removed, people, randIntInRange(2, people-1))
}

func groupQuestion(boxes, perBox, loose, removed, people, subset int) monitorChallenge {
	each := (boxes*perBox + loose - removed) / people
	return monitorChallenge{
		Prompt:   fmt.Sprintf("有%d箱糖，每箱%d颗，另有%d颗散糖。先取走%d颗，再把剩余的糖尽可能多地平均分给%d个人。每人分得相同的整数颗糖，不足再分一轮的余数留存。请问其中%d个人一共分得多少颗糖？", boxes, perBox, loose, removed, people, subset),
		Expected: strconv.Itoa(each * subset),
	}
}

func (s *OpenAIGatewayService) verifyGroupDegrade(ctx context.Context, account *Account) groupDegradeOutcome {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	unknown := groupDegradeOutcome{verdict: groupDegradeInconclusive, method: groupAnswerMethod, reason: "answer_uncertain", message: "答题复核未获得明确结果，未暂停账号"}
	account, token, reason := s.prepareGroupProbe(ctx, account)
	if reason != "" {
		unknown.reason = reason
		return unknown
	}
	for round := 0; round < 2; round++ {
		q := newGroupQuestion(round)
		answer, ok := s.groupDegradeAnswer(ctx, account, token, q.Prompt)
		if !ok || ctx.Err() != nil {
			return unknown
		}
		if answer == q.Expected {
			return groupDegradeOutcome{verdict: groupDegradeNormal, reason: "answer_correct", message: "答题复核通过", method: groupAnswerMethod}
		}
	}
	return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: "answer_wrong_twice", message: "答题复核连续两道题回答错误", method: groupAnswerMethod}
}

// Direct diagnostic path only. Neither a model judge nor a customer billing,
// failover or scheduling chain is involved. The provider may meter each turn.
func (s *OpenAIGatewayService) groupDegradeAnswer(ctx context.Context, account *Account, token, prompt string) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return "", false
	}
	body, err := json.Marshal(map[string]any{
		"model": groupDegradeProbeModel, "stream": true, "store": false,
		"reasoning":    map[string]string{"effort": "low"},
		"instructions": "请计算题目的答案，只返回一个十进制整数，不要写单位、标点、解释或计算过程。",
		"input":        []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": prompt}}}},
	})
	if err != nil {
		return "", false
	}
	req, err := s.buildGroupProbeRequest(ctx, account, token, string(body), nil)
	if err != nil {
		return "", false
	}
	defer func() { _ = req.Body.Close() }()
	resp, err := s.doOpenAIUpstream(req, resolveAccountProxyURL(account), account)
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil || resp == nil || resp.Body == nil || resp.StatusCode != http.StatusOK {
		return "", false
	}
	answer, ok := readGroupAnswer(resp.Body)
	return answer, ok && ctx.Err() == nil
}

func readGroupAnswer(r io.Reader) (string, bool) {
	scanner := bufio.NewScanner(io.LimitReader(r, groupAnswerMaxBytes))
	scanner.Buffer(make([]byte, 4096), groupAnswerMaxBytes)
	var id, finishedText string
	var deltas strings.Builder
	for {
		data := readGroupProbeEvent(scanner)
		if data == nil {
			return "", false
		}
		doc := gjson.ParseBytes(data)
		response := doc.Get("response")
		if hasDuplicateJSONObjectKeys(doc) || hasDuplicateJSONObjectKeys(response) || doc.Get("error").Type != gjson.Null || response.Get("error").Type != gjson.Null {
			return "", false
		}
		// Only response.* metadata identifies the generation. Codex and
		// transport events may include unrelated IDs.
		kind := doc.Get("type").Str
		switch kind {
		case "response.metadata", "codex.response.metadata", "codex.rate_limits", "rate_limits.updated", "keepalive":
			if groupAnswerErrorStatus(doc) || groupAnswerErrorStatus(response) {
				return "", false
			}
			if kind != "response.metadata" {
				continue
			}
		}
		for _, candidate := range []string{doc.Get("response_id").Str, response.Get("id").Str} {
			if candidate != "" {
				if id != "" && id != candidate {
					return "", false
				}
				id = candidate
			}
		}
		switch kind {
		case "response.output_text.delta":
			if doc.Get("delta").Type != gjson.String || finishedText != "" {
				return "", false
			}
			_, _ = deltas.WriteString(doc.Get("delta").Str)
		case "response.output_text.done":
			if finishedText != "" || doc.Get("text").Str == "" {
				return "", false
			}
			finishedText = doc.Get("text").Str
		case "response.completed":
			answer, ok := parseGroupAnswer(response)
			if !ok || (deltas.Len() > 0 && strings.TrimSpace(deltas.String()) != answer) ||
				(finishedText != "" && strings.TrimSpace(finishedText) != answer) {
				return "", false
			}
			return answer, true
		case "response.created", "response.in_progress", "response.queued", "response.metadata",
			"response.output_item.added", "response.output_item.done", "response.content_part.added", "response.content_part.done",
			"response.reasoning_summary_part.added", "response.reasoning_summary_part.done",
			"response.reasoning_summary_text.delta", "response.reasoning_summary_text.done", "response.reasoning_text.delta", "response.reasoning_text.done":
			// No partial event, including output_text.done, is a verdict.
		default:
			return "", false
		}
	}
}

func groupAnswerErrorStatus(obj gjson.Result) bool {
	status := obj.Get("status")
	switch status.Str {
	case "failed", "incomplete", "cancelled", "canceled":
		return true
	}
	return status.Int() >= 400 || obj.Get("status_code").Int() >= 400
}

func parseGroupAnswer(response gjson.Result) (string, bool) {
	usage := response.Get("usage")
	if response.Get("status").Str != "completed" || !response.Get("output").IsArray() || response.Get("id").Str == "" ||
		response.Get("incomplete_details").Type != gjson.Null || !usage.IsObject() || hasDuplicateJSONObjectKeys(usage) {
		return "", false
	}
	input, inputErr := strconv.ParseUint(usage.Get("input_tokens").Raw, 10, 32)
	output, outputErr := strconv.ParseUint(usage.Get("output_tokens").Raw, 10, 32)
	if inputErr != nil || outputErr != nil || input == 0 || output == 0 || hasDuplicateJSONObjectKeys(usage.Get("output_tokens_details")) {
		return "", false
	}
	if reasoning := usage.Get("output_tokens_details.reasoning_tokens"); reasoning.Exists() {
		hidden, err := strconv.ParseUint(reasoning.Raw, 10, 32)
		if err != nil || hidden >= output {
			return "", false
		}
	}
	if total := usage.Get("total_tokens"); total.Exists() && total.Raw != strconv.FormatUint(input+output, 10) {
		return "", false
	}
	var answer string
	for _, item := range response.Get("output").Array() {
		if hasDuplicateJSONObjectKeys(item) {
			return "", false
		}
		if item.Get("type").Str == "reasoning" {
			continue
		}
		if item.Get("type").Str != "message" || item.Get("role").Str != "assistant" || answer != "" || !item.Get("content").IsArray() {
			return "", false
		}
		if status := item.Get("status"); status.Exists() && status.Str != "completed" {
			return "", false
		}
		content := item.Get("content").Array()
		if len(content) != 1 || hasDuplicateJSONObjectKeys(content[0]) || content[0].Get("type").Str != "output_text" {
			return "", false
		}
		answer = strings.TrimSpace(content[0].Get("text").Str)
		if n, err := strconv.ParseInt(answer, 10, 64); err != nil || strconv.FormatInt(n, 10) != answer {
			return "", false
		}
	}
	return answer, answer != ""
}
