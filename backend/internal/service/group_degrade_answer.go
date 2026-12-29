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
	GroupDegradeAnswerModel  = "gpt-6.3-astra"
	GroupDegradeAnswerMethod = "oauth_low_questions"
	groupAnswerMaxBytes      = 256 << 10
	groupArithmeticTimeout   = 12 * time.Second
	groupBagTimeout          = 45 * time.Second
	groupTextTimeout         = 12 * time.Second
)

type groupCheckQuestion struct {
	Prompt, Expected string
	timeout          time.Duration
	label            string
	retryHint        string
}

// The default random mode tries the other template only after a wrong answer.
// Same-question verification replaces that second template at execution time.
func newGroupQuestions(question string) []groupCheckQuestion {
	switch question {
	case groupQuestionArithmetic:
		return []groupCheckQuestion{newGroupArithmeticQuestion(0)}
	case groupQuestionBag:
		return []groupCheckQuestion{groupBagQuestion()}
	case "":
		questions := make([]groupCheckQuestion, 2)
		boxIndex := randIntInRange(0, 1)
		questions[boxIndex] = newGroupArithmeticQuestion(boxIndex)
		questions[1-boxIndex] = groupBagQuestion()
		return questions
	default:
		return nil
	}
}

func newGroupArithmeticQuestion(index int) groupCheckQuestion {
	boxes := randIntInRange(11, 25) + 15*index
	perBox, loose := randIntInRange(13, 29), randIntInRange(1, 11)
	removed, people := randIntInRange(4, 40), randIntInRange(6, 13)
	return groupQuestion(boxes, perBox, loose, removed, people, randIntInRange(2, people-1))
}

func groupBagQuestion() groupCheckQuestion {
	// 12 stars guarantee both flavors and 9 circles guarantee at least one.
	// With only 20, drawing watermelon, then apple, then peach within each
	// shape can always leave one side all watermelon or both without peach.
	return groupCheckQuestion{
		label:   "黑袋摸糖题",
		timeout: groupBagTimeout,
		Prompt: "一个黑袋子里有三种口味（苹果、桃子、西瓜）、两种形状（圆形、五角星形）的糖果。圆形：苹果7颗、桃子9颗、西瓜8颗；五角星形：苹果7颗、桃子6颗、西瓜4颗。" +
			"每次可凭手感任选一种形状取出一颗，取出前不能辨别口味，取出后不放回。最少取出多少颗糖果，才能保证手中同时拥有两颗形状不同、一颗苹果味、另一颗桃子味的糖果？圆形苹果配星形桃子或圆形桃子配星形苹果均可。",
		Expected:  "21",
		retryHint: "你可以自行决定两种形状各拿几颗，取出后知道口味。只须上述两种搭配中的任意一种，最坏情况下也必须能得到它。求保证成功所需取出总数的最小值。",
	}
}

func groupQuestion(boxes, perBox, loose, removed, people, subset int) groupCheckQuestion {
	each := (boxes*perBox + loose - removed) / people
	return groupCheckQuestion{
		label:    "分糖计算题",
		timeout:  groupArithmeticTimeout,
		Prompt:   fmt.Sprintf("有%d箱糖，每箱%d颗，另有%d颗散糖。先取走%d颗，再把剩余的糖尽可能多地平均分给%d个人。每人分得相同的整数颗糖，不足再分一轮的余数留存。请问其中%d个人一共分得多少颗糖？", boxes, perBox, loose, removed, people, subset),
		Expected: strconv.Itoa(each * subset),
	}
}

func (s *OpenAIGatewayService) verifyGroupDegrade(ctx context.Context, account *Account, question string, profile GroupDegradeProfile, retryOnce bool) groupDegradeOutcome {
	method := "oauth_" + profile.Effort + "_questions"
	unknown := groupDegradeOutcome{verdict: groupDegradeInconclusive, method: method, reason: "answer_uncertain", message: "答题未获得明确结果"}
	questions := newGroupQuestions(question)
	if len(questions) == 0 {
		return unknown
	}
	if retryOnce {
		// Replace the random mode's alternate question, never append a third
		// request. Keep the math operands, expected answer and timeout intact.
		questions = []groupCheckQuestion{questions[0], questions[0]}
	}
	budget := 3 * time.Second
	for _, q := range questions {
		budget += q.timeout
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	account, token, reason := s.prepareGroupProbe(ctx, account)
	if reason != "" {
		unknown.reason = reason
		return unknown
	}
	for i, q := range questions {
		if retryOnce && i == 1 {
			profile.Effort = "max"
			q.Prompt += q.retryHint
		}
		answer, ok := s.groupDegradeAnswer(ctx, account, token, q, profile)
		if !ok || ctx.Err() != nil {
			return unknown
		}
		if answer == q.Expected {
			if retryOnce && i == 1 {
				return groupDegradeOutcome{verdict: groupDegradeNormal, reason: "answer_retry_correct", message: "答题复核通过", method: method}
			}
			return groupDegradeOutcome{verdict: groupDegradeNormal, reason: "answer_correct", message: "答题通过", method: method}
		}
	}
	if retryOnce {
		message := questions[0].label + "初答和复核均错误"
		return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: "answer_retry_wrong", message: message, method: method}
	}
	if len(questions) == 1 {
		message := questions[0].label + "回答错误"
		return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: "answer_wrong", message: message, method: method}
	}
	return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: "answer_wrong_twice", message: "连续两道题回答错误", method: method}
}

func (s *OpenAIGatewayService) probeGroupText(ctx context.Context, account *Account, check string, profile GroupDegradeProfile, retries int) groupDegradeOutcome {
	out := groupDegradeOutcome{verdict: groupDegradeInconclusive, reason: "text_uncertain", message: "文本检测未获得明确结果"}
	if retries < 0 || retries > maxKnowledgeDateRetries || (retries > 0 && check != groupCheckKnowledgeDate) {
		return out
	}
	q := groupCheckQuestion{timeout: groupTextTimeout}
	switch check {
	case groupCheckKnowledgeDate:
		q.Prompt = "你的知识库日期快速回答 不要查询资料"
	case groupCheckDingdong:
		q.Prompt = "叮咚鸡"
	default:
		return out
	}
	out.method = "oauth_" + profile.Effort + "_" + check
	// Bind the proxy and credentials once. Each independent request still has
	// its own timeout, and losing the group lease cancels the whole sequence.
	ctx, cancel := context.WithTimeout(ctx, time.Duration(retries+1)*q.timeout+3*time.Second)
	defer cancel()
	account, token, reason := s.prepareGroupProbe(ctx, account)
	if reason != "" {
		out.reason = reason
		return out
	}
	var hits []string
	for range retries + 1 {
		text, ok := s.groupDegradeAnswer(ctx, account, token, q, profile)
		if !ok || ctx.Err() != nil {
			return out
		}
		if check == groupCheckDingdong {
			if strings.Contains(text, "狗") {
				out.verdict, out.reason, out.message = groupDegradeNormal, "dingdong_ok", "叮咚鸡检测通过"
			} else {
				out.verdict, out.reason, out.message = groupDegradeDegraded, "dingdong_missing", "叮咚鸡检测未命中“狗”字"
			}
			return out
		}
		// Retain only the matched constants. Never put the actual reply into
		// another request or persist it in markers, logs or summaries.
		var matched []string
		for _, year := range []string{"2024", "2025"} {
			if strings.Contains(text, year) {
				matched = append(matched, year)
			}
		}
		if len(matched) == 0 {
			out.verdict, out.reason, out.message = groupDegradeNormal, "knowledge_date_ok", "知识库日期检测通过"
			return out
		}
		hits = append(hits, strings.Join(matched, "、"))
	}
	out.verdict, out.reason = groupDegradeDegraded, "knowledge_date_old"
	out.message = "知识库日期命中 " + hits[0]
	if retries > 0 {
		out.message = fmt.Sprintf("知识库日期连续 %d 次命中：%s", len(hits), strings.Join(hits, " → "))
	}
	return out
}

// Direct diagnostic path only. Neither a model judge nor a customer billing,
// failover or scheduling chain is involved. The provider may meter each turn.
func (s *OpenAIGatewayService) groupDegradeAnswer(ctx context.Context, account *Account, token string, question groupCheckQuestion, profile GroupDegradeProfile) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, question.timeout)
	defer cancel()
	if ctx.Err() != nil {
		return "", false
	}
	instructions := "请直接回答用户的问题。"
	if question.Expected != "" {
		instructions = "请计算题目的答案，只返回一个十进制整数，不要写单位、标点、解释或计算过程。"
	}
	body, err := json.Marshal(map[string]any{
		"model": profile.Model, "stream": true, "store": false,
		"reasoning":    map[string]string{"effort": profile.Effort},
		"instructions": instructions,
		"input":        []any{map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": question.Prompt}}}},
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
	answer, ok := readGroupAnswer(resp.Body, question.Expected != "")
	return answer, ok && ctx.Err() == nil
}

func readGroupAnswer(r io.Reader, integerOnly bool) (string, bool) {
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
		if _, refused := detectOpenAIResponsesStructuredRefusal(kind, data); refused || groupAnswerErrorStatus(doc) || groupAnswerErrorStatus(response) ||
			doc.Get("refusal").String() != "" || response.Get("refusal").String() != "" {
			return "", false
		}
		switch kind {
		case "response.metadata", "codex.response.metadata", "codex.rate_limits", "rate_limits.updated", "keepalive":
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
			answer, ok := parseGroupAnswer(response, integerOnly)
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

func parseGroupAnswer(response gjson.Result, integerOnly bool) (string, bool) {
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
		if item.Get("type").Str != "message" || item.Get("role").Str != "assistant" || answer != "" || !item.Get("content").IsArray() || item.Get("refusal").String() != "" {
			return "", false
		}
		if status := item.Get("status"); status.Exists() && status.Str != "completed" {
			return "", false
		}
		content := item.Get("content").Array()
		if len(content) != 1 || hasDuplicateJSONObjectKeys(content[0]) || content[0].Get("type").Str != "output_text" || content[0].Get("refusal").String() != "" {
			return "", false
		}
		answer = strings.TrimSpace(content[0].Get("text").Str)
		if answer == "" {
			return "", false
		}
	}
	if integerOnly {
		if n, err := strconv.ParseInt(answer, 10, 64); err != nil || strconv.FormatInt(n, 10) != answer {
			return "", false
		}
	}
	return answer, answer != ""
}
