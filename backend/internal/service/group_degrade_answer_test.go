package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGroupDegradeAnswerArithmetic(t *testing.T) {
	// (12*18+5-21)=200; 7 people split 196, leaving 4; 3 receive 84.
	require.Equal(t, "84", groupQuestion(12, 18, 5, 21, 7, 3).Expected)
	// 200 is exactly divisible by 8.
	require.Equal(t, "125", groupQuestion(12, 18, 5, 21, 8, 5).Expected)
	questions := newGroupQuestions("")
	require.Len(t, questions, 2)
	require.NotEqual(t, questions[0].Prompt, questions[1].Prompt)
	require.Contains(t, questions, groupBagQuestion())
}

func TestGroupDegradeBagQuestion(t *testing.T) {
	q := groupBagQuestion()
	require.Equal(t, []string{"7", "9", "8", "7", "6", "4"}, regexp.MustCompile(`[0-9]+`).FindAllString(q.Prompt, -1))
	require.Contains(t, q.Prompt, "任选一种形状")
	require.Contains(t, q.Prompt, "不放回")
	// A losing draw has only watermelon on one side, or lacks one
	// required flavor entirely. Enumerate the guaranteed splits up to 21.
	var splits [][2]int
	for circles := 0; circles <= 21; circles++ {
		for stars := 0; stars <= min(17, 21-circles); stars++ {
			if circles <= 8 || stars <= 4 || (circles <= 15 && stars <= 11) || (circles <= 17 && stars <= 10) {
				continue
			}
			splits = append(splits, [2]int{circles, stars})
		}
	}
	require.Equal(t, [][2]int{{9, 12}}, splits)
	require.Equal(t, "21", q.Expected)
}

func groupAnswerStream(answer string) string {
	return fmt.Sprintf(`event: response.completed
data: {"type":"response.completed","response":{"id":"resp_synthetic","status":"completed","model":"gpt-6.3-astra","output":[{"type":"reasoning"},{"type":"message","status":"completed","role":"assistant","content":[{"type":"output_text","text":%q}]}],"usage":{"input_tokens":30,"output_tokens":5,"total_tokens":35,"output_tokens_details":{"reasoning_tokens":2}}}}

`, answer)
}

func TestGroupDegradeAnswerStream(t *testing.T) {
	good := groupAnswerStream("123")
	delta := `data: {"type":"response.output_text.delta","delta":"123"}` + "\n\n"
	for _, tc := range []struct {
		name, body string
		valid      bool
	}{
		{"valid", delta + good, true},
		{"no delta", strings.ReplaceAll(good, "\n", "\r\n"), true},
		{"multiple answers", groupAnswerStream("123 or 1"), false},
		{"trailing units", groupAnswerStream("123 candies"), false},
		{"partial", delta + "data: [DONE]\n\n", false},
		{"unterminated", strings.TrimSpace(good), false},
		{"failure", `data: {"type":"response.failed"}` + "\n\n" + good, false},
		{"incomplete", strings.Replace(good, `"status":"completed"`, `"status":"incomplete"`, 1), false},
		{"wrong identity", `data: {"type":"response.created","response":{"id":"resp_other"}}` + "\n\n" + good, false},
		{"conflicting text", delta + groupAnswerStream("456"), false},
		{"conflicting done", `data: {"type":"response.output_text.done","text":"456"}` + "\n\n" + good, false},
		{"missing id", strings.Replace(good, `"id":"resp_synthetic",`, "", 1), false},
		{"no usage", strings.Replace(good, `"usage"`, `"no_usage"`, 1), false},
		{"all hidden", strings.Replace(good, `"reasoning_tokens":2`, `"reasoning_tokens":5`, 1), false},
		{"fractional tokens", strings.Replace(good, `"input_tokens":30`, `"input_tokens":30.5`, 1), false},
		{"bad usage", strings.Replace(good, `"total_tokens":35`, `"total_tokens":0`, 1), false},
		{"ambiguous", strings.Replace(good, `"text":"123"`, `"text":"123","text":"999"`, 1), false},
		{"oversize", ":" + strings.Repeat(" ", groupAnswerMaxBytes) + "\n\n" + good, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := readGroupAnswer(strings.NewReader(tc.body), true)
			require.Equal(t, tc.valid, ok)
			if ok {
				require.Equal(t, "123", got)
			}
		})
	}
}

type groupAnswerMock struct {
	HTTPUpstream
	profiles   []GroupDegradeProfile
	t          *testing.T
	turns      []string
	calls      int
	question   string
	textPrompt string
}

func groupAnswerAccount() *Account {
	account := &Account{ID: 10, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Credentials: map[string]any{"access_token": "fixture"}, Proxy: &Proxy{ID: 1, Protocol: "http", Host: "proxy.example", Port: 7890}}
	account.ProxyID = &account.Proxy.ID
	return account
}

func (m *groupAnswerMock) Do(req *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	t := m.t
	require.Less(t, m.calls, len(m.turns))
	action := m.turns[m.calls]
	m.calls++
	require.Equal(t, "http://proxy.example:7890", proxy)
	require.EqualValues(t, 10, id)
	require.Equal(t, "Bearer fixture", req.Header.Get("Authorization"))
	require.Equal(t, "text/event-stream", req.Header.Get("Accept"))
	require.Nil(t, openAIHTTPWSAttemptFromContext(req.Context()))
	deadline, ok := req.Context().Deadline()
	require.True(t, ok)
	body, err := io.ReadAll(req.Body)
	require.NoError(t, err)
	doc := gjson.ParseBytes(body)
	want := GroupDegradeProfile{Model: "gpt-6.3-astra", Effort: "low"}
	if m.textPrompt == "你的知识库日期快速回答 不要查询资料" {
		want.Effort = "xhigh"
	}
	if len(m.profiles) > 0 {
		want = m.profiles[m.calls-1]
	}
	require.Equal(t, want.Model, doc.Get("model").Str)
	require.Equal(t, want.Effort, doc.Get("reasoning.effort").Str)
	require.Equal(t, gjson.False, doc.Get("store").Type)
	require.Equal(t, gjson.True, doc.Get("stream").Type)
	require.False(t, doc.Get("tools").Exists())
	require.Len(t, doc.Get("input").Array(), 1)
	require.Len(t, doc.Get("input.0.content").Array(), 1)
	text := doc.Get("input.0.content.0.text").Str
	if m.textPrompt != "" {
		require.Equal(t, m.textPrompt, text)
		require.LessOrEqual(t, time.Until(deadline), 12*time.Second)
		for _, secret := range []string{"2024", "2025", "狗", "整数"} {
			require.NotContains(t, string(body), secret)
		}
		switch action {
		case "unsupported":
			return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader(groupProbeUnsupported))}, nil
		case "429":
			return &http.Response{StatusCode: 429, Body: io.NopCloser(strings.NewReader(groupAnswerStream("2024")))}, nil
		case "timeout":
			return nil, context.DeadlineExceeded
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(action))}, nil
	}
	require.Contains(t, doc.Get("instructions").Str, "整数")
	numbers := regexp.MustCompile(`[0-9]+`).FindAllString(text, -1)
	require.Len(t, numbers, 6)
	var v [6]int
	for i, n := range numbers {
		v[i], err = strconv.Atoi(n)
		require.NoError(t, err)
	}
	total := 0
	if strings.Contains(text, "黑袋子") {
		require.NotEqual(t, "arithmetic", m.question)
		require.LessOrEqual(t, time.Until(deadline), 45*time.Second)
		require.Greater(t, time.Until(deadline), 40*time.Second)
		require.Equal(t, [6]int{7, 9, 8, 7, 6, 4}, v)
		total = 21
	} else {
		require.NotEqual(t, "bag", m.question)
		// Verify the expected result independently by distributing each full round.
		require.LessOrEqual(t, time.Until(deadline), 12*time.Second)
		inventory := v[0]*v[1] + v[2] - v[3]
		require.Positive(t, v[4])
		for inventory >= v[4] {
			inventory -= v[4]
			total += v[5]
		}
	}
	status := 200
	answer := strconv.Itoa(total)
	switch action {
	case "wrong":
		answer = strconv.Itoa(total + 1)
	case "invalid":
		answer = "not an integer"
	case "429":
		status = 429
	case "error":
		return nil, errors.New("private test error")
	}
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(groupAnswerStream(answer)))}, nil
}

func TestGroupDegradeAnswerVerification(t *testing.T) {
	for _, tc := range []struct{ actions, verdict string }{
		{"correct", "normal"},
		{"wrong correct", "normal"},
		{"wrong wrong", "degraded"},
		{"wrong invalid", "inconclusive"},
		{"invalid", "inconclusive"},
		{"429", "inconclusive"},
		{"wrong error", "inconclusive"},
	} {
		t.Run(tc.actions, func(t *testing.T) {
			mock := &groupAnswerMock{t: t, turns: strings.Fields(tc.actions)}
			s := &OpenAIGatewayService{httpUpstream: mock}
			out := s.verifyGroupDegrade(t.Context(), groupAnswerAccount(), "", GroupDegradePolicy{}.CheckProfile(groupCheckAnswer))
			require.Equal(t, len(mock.turns), mock.calls)
			require.Equal(t, tc.verdict, out.verdict)
			require.Equal(t, GroupDegradeAnswerMethod, out.method)
			require.NotContains(t, out.message, "private")
			require.False(t, out.usedWS)
		})
	}
}

func TestGroupDegradeSingleQuestion(t *testing.T) {
	for _, question := range []string{"arithmetic", "bag"} {
		for _, tc := range []struct{ action, verdict string }{
			{"correct", "normal"}, {"wrong", "degraded"}, {"invalid", "inconclusive"}, {"429", "inconclusive"},
		} {
			t.Run(question+"_"+tc.action, func(t *testing.T) {
				mock := &groupAnswerMock{t: t, question: question, turns: []string{tc.action}}
				s := &OpenAIGatewayService{httpUpstream: mock}
				out := s.verifyGroupDegrade(t.Context(), groupAnswerAccount(), question, GroupDegradePolicy{}.CheckProfile(groupCheckAnswer))
				require.Equal(t, 1, mock.calls)
				require.Equal(t, tc.verdict, out.verdict)
				if out.verdict == "degraded" {
					require.Equal(t, "answer_wrong", out.reason)
				}
			})
		}
	}
	mock := &groupAnswerMock{t: t}
	s := &OpenAIGatewayService{httpUpstream: mock}
	require.Equal(t, "inconclusive", s.verifyGroupDegrade(t.Context(), groupAnswerAccount(), "invalid", GroupDegradePolicy{}.CheckProfile(groupCheckAnswer)).verdict)
	require.Equal(t, "inconclusive", s.probeGroupText(t.Context(), groupAnswerAccount(), "invalid", GroupDegradePolicy{}.CheckProfile(groupCheckAnswer)).verdict)
	require.Zero(t, mock.calls)
}

func TestGroupDegradeProfileRequests(t *testing.T) {
	answer := GroupDegradeProfile{Model: "gpt-6.1-sol", Effort: "high"}
	date := GroupDegradeProfile{Model: "provider/custom-model:v1", Effort: "medium"}
	ding := GroupDegradeProfile{Model: "gpt-6-luna", Effort: "none"}
	p := GroupDegradePolicy{Mode: "profiled", Checks: []string{"answer", "knowledge_date", "dingdong"},
		CheckProfiles: map[string]GroupDegradeProfile{"answer": answer, "knowledge_date": date, "dingdong": ding}}
	mock := &groupAnswerMock{t: t, profiles: []GroupDegradeProfile{answer, answer, date, ding},
		turns: []string{"wrong", "correct", groupAnswerStream("2025"), groupAnswerStream("狗")}}
	g := &OpenAIGatewayService{httpUpstream: mock}
	s := &GroupDegradeService{verify: g.verifyGroupDegrade, textProbe: func(ctx context.Context, a *Account, key string, profile GroupDegradeProfile) groupDegradeOutcome {
		mock.textPrompt = map[string]string{"knowledge_date": "你的知识库日期快速回答 不要查询资料", "dingdong": "叮咚鸡"}[key]
		return g.probeGroupText(ctx, a, key, profile)
	}}
	out, _ := s.checkAccount(t.Context(), groupAnswerAccount(), p, p.selectedChecks())
	require.Equal(t, 4, mock.calls)
	require.Equal(t, "knowledge_date_old", out.reason)
	require.Equal(t, groupDegradeDegraded, out.verdict)
	require.NotContains(t, out.message, "叮咚鸡")
	mock = &groupAnswerMock{t: t, textPrompt: "叮咚鸡", profiles: []GroupDegradeProfile{ding}, turns: []string{"unsupported"}}
	g.httpUpstream = mock
	out = g.probeGroupText(t.Context(), groupAnswerAccount(), "dingdong", ding)
	require.Equal(t, groupDegradeInconclusive, out.verdict)
	require.Equal(t, "oauth_none_dingdong", out.method)
	require.Equal(t, 1, mock.calls)
}

func TestGroupDegradeText(t *testing.T) {
	const date = "你的知识库日期快速回答 不要查询资料"
	const ding = "叮咚鸡"
	good := groupAnswerStream("private")
	for _, tc := range []struct{ name, prompt, body, verdict string }{
		{"old_2024", date, groupAnswerStream("private 知识截至2024年"), "degraded"},
		{"old_2025", date, groupAnswerStream("2025-10-01"), "degraded"},
		{"both_years", date, groupAnswerStream("不是 2024，也不是 2025。"), "degraded"},
		{"no_year", date, groupAnswerStream("无法确认知识截止日期。"), "normal"},
		{"incomplete_year", date, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"2025\"}\n\n", "inconclusive"},
		{"new", date, groupAnswerStream("2026年"), "normal"},
		{"single_character", ding, groupAnswerStream("狗"), "normal"},
		{"substring", ding, groupAnswerStream("一只小狗。"), "normal"},
		{"missing", ding, good, "degraded"},
		{"empty", ding, groupAnswerStream("   "), "inconclusive"},
		{"non_text", ding, strings.Replace(good, "output_text", "output_audio", 1), "inconclusive"},
		{"refusal", ding, strings.Replace(good, "output_text", "refusal", 1), "inconclusive"},
		{"date_with_qualification", date, groupAnswerStream("截至2025年，无法提供更新资料。"), "degraded"},
		{"short_reply", ding, groupAnswerStream("无法回答。"), "degraded"},
		{"error", ding, "data: {\"type\":\"response.failed\"}\n\n" + good, "inconclusive"},
		{"partial", ding, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"狗\"}\n\n", "inconclusive"},
		{"mismatch", ding, "data: {\"type\":\"response.output_text.delta\",\"delta\":\"狗\"}\n\n" + good, "inconclusive"},
		{"usage", date, strings.Replace(good, "usage", "ignored", 1), "inconclusive"},
		{"429", date, "429", "inconclusive"},
		{"timeout", ding, "timeout", "inconclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			mock := &groupAnswerMock{t: t, turns: []string{tc.body}, textPrompt: tc.prompt}
			s := &OpenAIGatewayService{httpUpstream: mock}
			check := "dingdong"
			if tc.prompt == date {
				check = "knowledge_date"
			}
			out := s.probeGroupText(t.Context(), groupAnswerAccount(), check, GroupDegradePolicy{}.CheckProfile(check))
			require.Equal(t, 1, mock.calls)
			require.Equal(t, tc.verdict, out.verdict)
			if tc.prompt == date {
				require.Equal(t, "oauth_xhigh_knowledge_date", out.method)
				if tc.verdict == "degraded" {
					years := map[string]string{
						"old_2024": "2024", "old_2025": "2025", "both_years": "2024、2025", "date_with_qualification": "2025",
					}
					require.Equal(t, "knowledge_date_old", out.reason)
					require.Equal(t, "知识库日期命中 "+years[tc.name], out.message)
				}
			} else {
				require.Equal(t, "oauth_low_dingdong", out.method)
			}
			require.NotEmpty(t, out.reason)
			require.NotContains(t, fmt.Sprint(out), "private")
		})
	}
}

func TestGroupDegradeAnswerMetadata(t *testing.T) {
	// Synthetic replay of the production order: the server sent
	// response.metadata between the integer delta and output_text.done.
	frame := func(body string) string { return "data: " + body + "\n\n" }
	start := frame(`{"type":"response.created","response":{"id":"resp_synthetic"}}`) +
		frame(`{"type":"response.in_progress","response":{"id":"resp_synthetic"}}`) +
		frame(`{"type":"response.output_item.added"}`) + frame(`{"type":"response.output_item.done"}`) +
		frame(`{"type":"response.output_item.added"}`) + frame(`{"type":"response.content_part.added"}`) +
		frame(`{"type":"response.output_text.delta","delta":"215"}`)
	end := frame(`{"type":"response.output_text.done","text":"215"}`) +
		frame(`{"type":"response.content_part.done"}`) + frame(`{"type":"response.output_item.done"}`)
	for _, kind := range []string{"response.metadata", "codex.response.metadata", "codex.rate_limits", "keepalive", "rate_limits.updated"} {
		t.Run(kind, func(t *testing.T) {
			meta := frame(fmt.Sprintf(`{"type":%q,"response_id":"meta","response":{"id":"aux"}}`, kind))
			if kind == "response.metadata" {
				meta = frame(`{"type":"response.metadata","response_id":"resp_synthetic"}`)
			}
			stream := start + meta + end
			got, ok := readGroupAnswer(strings.NewReader(stream+groupAnswerStream("215")), true)
			require.True(t, ok)
			require.Equal(t, "215", got)
			for _, invalid := range []string{stream, stream + groupAnswerStream("216"),
				stream + frame(`{"type":"response.failed"}`) + groupAnswerStream("215"),
				start + frame(fmt.Sprintf(`{"type":%q,"error":{"code":"rate_limit_exceeded"}}`, kind)) + end + groupAnswerStream("215"),
				start + frame(`{"type":"response.metadata","response_id":"other"}`) + end + groupAnswerStream("215"),
				start + frame(`{"type":"response.metadata","status":429}`) + end + groupAnswerStream("215"),
				start + frame(`{"type":"response.metadata","response":{"status":"failed"}}`) + end + groupAnswerStream("215"),
				start + frame(`{"type":"keepalive","type":"error"}`) + end + groupAnswerStream("215"),
				start + "event: error\n" + frame(`{"type":"keepalive"}`) + end + groupAnswerStream("215"),
				start + frame(`{"type":"response.unknown"}`) + end + groupAnswerStream("215")} {
				_, ok = readGroupAnswer(strings.NewReader(invalid), true)
				require.False(t, ok)
			}
		})
	}
}
