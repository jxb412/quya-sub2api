package apicompat

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestResponsesToAnthropic_Refusal(t *testing.T) {
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutput{{Type: "message", Role: "assistant", Content: []ResponsesContentPart{
			{Type: "output_text", Text: "Preface. "},
			{Type: "refusal", Refusal: refusalText},
		}}},
	}

	msg := ResponsesToAnthropic(resp, "test-model")
	require.Equal(t, []AnthropicContentBlock{
		{Type: "text", Text: "Preface. "},
		{Type: "text", Text: refusalText},
	}, msg.Content)
	require.Equal(t, "refusal", AnthropicStopReasonString(msg.StopReason))
}

func TestResponsesToAnthropic_ContentFilter(t *testing.T) {
	resp := &ResponsesResponse{
		Status:            "incomplete",
		IncompleteDetails: &ResponsesIncompleteDetails{Reason: "content_filter"},
		Output:            responsesMessageOutput("partial"),
	}

	msg := ResponsesToAnthropic(resp, "test-model")
	require.Len(t, msg.Content, 1)
	require.Equal(t, "partial", msg.Content[0].Text)
	require.Equal(t, "refusal", AnthropicStopReasonString(msg.StopReason))

	events := feedResponsesEvents(responsesCreated(), &ResponsesStreamEvent{Type: "response.incomplete", Response: resp})
	requireMessagesRefusal(t, events, "partial")
}

func TestResponsesToAnthropic_RefusalWithoutExplanation(t *testing.T) {
	resp := &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutput{{Type: "message", Role: "assistant", Content: []ResponsesContentPart{{Type: "refusal"}}}},
	}

	msg := ResponsesToAnthropic(resp, "test-model")
	require.Equal(t, "refusal", AnthropicStopReasonString(msg.StopReason))
	events := feedResponsesEvents(responsesCreated(), &ResponsesStreamEvent{Type: "response.completed", Response: resp})
	requireMessagesRefusal(t, events, "")
}

func TestResponsesEventToAnthropicEvents_Refusal(t *testing.T) {
	terminal := &ResponsesStreamEvent{Type: "response.completed", Response: &ResponsesResponse{
		Status: "completed",
		Output: []ResponsesOutput{{Type: "message", Role: "assistant", Content: []ResponsesContentPart{
			{Type: "refusal", Refusal: refusalText},
		}}},
	}}
	delta := &ResponsesStreamEvent{Type: "response.refusal.delta", Delta: "I can't "}
	done := &ResponsesStreamEvent{Type: "response.refusal.done", Refusal: refusalText}
	part := func(output, index int, text string) *ResponsesStreamEvent {
		return &ResponsesStreamEvent{Type: "response.content_part.done", OutputIndex: output, ContentIndex: index,
			Part: &ResponsesContentPart{Type: "refusal", Refusal: text}}
	}
	emptyTerminal := &ResponsesStreamEvent{Type: "response.completed", Response: &ResponsesResponse{Status: "completed"}}
	for _, tc := range []struct {
		name  string
		input []*ResponsesStreamEvent
		want  string
	}{
		{"deltas and repeated final payloads", []*ResponsesStreamEvent{
			delta, {Type: "response.refusal.delta", Delta: "help with that."}, done, terminal,
		}, refusalText},
		{"missing suffix", []*ResponsesStreamEvent{delta, done, emptyTerminal}, refusalText},
		{"done only", []*ResponsesStreamEvent{done, emptyTerminal}, refusalText},
		{"part snapshot only", []*ResponsesStreamEvent{part(0, 0, refusalText), emptyTerminal}, refusalText},
		{"empty refusal part", []*ResponsesStreamEvent{part(0, 0, ""), emptyTerminal}, ""},
		{"part completes partial delta", []*ResponsesStreamEvent{delta, part(0, 0, refusalText), emptyTerminal}, refusalText},
		{"repeated snapshots", []*ResponsesStreamEvent{delta, done, part(0, 0, refusalText), part(0, 0, refusalText), terminal}, refusalText},
		{"conflicting snapshot", []*ResponsesStreamEvent{delta, part(0, 0, "Other"), emptyTerminal}, delta.Delta},
		{"distinct refusal parts", []*ResponsesStreamEvent{
			part(0, 0, "First. "), part(0, 1, "Second. "), part(0, 1, "Second. "), part(1, 0, "Third."), emptyTerminal,
		}, "First. Second. Third."},
		{"empty done", []*ResponsesStreamEvent{{Type: "response.refusal.done"}, emptyTerminal}, ""},
		{"empty done before terminal", []*ResponsesStreamEvent{{Type: "response.refusal.done"}, terminal}, refusalText},
		{"terminal only", []*ResponsesStreamEvent{terminal}, refusalText},
		{"refusal after text", []*ResponsesStreamEvent{
			{Type: "response.output_text.delta", Delta: "Preface. "},
			{Type: "response.refusal.done", ContentIndex: 1, Refusal: refusalText}, emptyTerminal,
		}, "Preface. " + refusalText},
		{"terminal refusal after text", []*ResponsesStreamEvent{
			{Type: "response.output_text.delta", Delta: "Preface. "}, terminal,
		}, "Preface. " + refusalText},
	} {
		t.Run(tc.name, func(t *testing.T) {
			input := append([]*ResponsesStreamEvent{responsesCreated()}, tc.input...)
			requireMessagesRefusal(t, feedResponsesEvents(input...), tc.want)
		})
	}
}

func TestResponsesEventToAnthropicEvents_IgnoresUnrelatedPartSnapshots(t *testing.T) {
	events := feedResponsesEvents(
		responsesCreated(),
		&ResponsesStreamEvent{Type: "response.output_text.delta", Delta: "Hello"},
		&ResponsesStreamEvent{Type: "response.content_part.done"},
		&ResponsesStreamEvent{Type: "response.content_part.done", Part: &ResponsesContentPart{Type: "output_text", Text: "Hello", Refusal: "ignored"}},
		&ResponsesStreamEvent{Type: "response.completed", Response: &ResponsesResponse{Status: "completed"}},
		&ResponsesStreamEvent{Type: "response.content_part.done", Part: &ResponsesContentPart{Type: "refusal", Refusal: "late"}},
	)
	requireAnthropicBlockLifecycle(t, events)
	require.Equal(t, "Hello", collectAnthropicText(events))
	require.Equal(t, "message_stop", events[len(events)-1].Type)
	require.Equal(t, "end_turn", events[len(events)-2].Delta.StopReason)
}

func TestResponsesEventToAnthropicEvents_RepeatedRefusalDoesNotCloseNextBlock(t *testing.T) {
	state := NewResponsesEventToAnthropicState()
	part := &ResponsesStreamEvent{Type: "response.content_part.done", Part: &ResponsesContentPart{Type: "refusal", Refusal: refusalText}}
	ResponsesEventToAnthropicEvents(responsesCreated(), state)
	ResponsesEventToAnthropicEvents(part, state)
	ResponsesEventToAnthropicEvents(&ResponsesStreamEvent{Type: "response.output_text.delta", ContentIndex: 1, Delta: "Next"}, state)
	require.Empty(t, ResponsesEventToAnthropicEvents(part, state))
	require.True(t, state.ContentBlockOpen)
}

func TestFinalizeResponsesAnthropicStream_Refusal(t *testing.T) {
	state := NewResponsesEventToAnthropicState()
	ResponsesEventToAnthropicEvents(responsesCreated(), state)
	events := ResponsesEventToAnthropicEvents(&ResponsesStreamEvent{Type: "response.refusal.delta", Delta: refusalText}, state)
	require.Equal(t, refusalText, collectAnthropicText(events))
	events = append(events, FinalizeResponsesAnthropicStream(state)...)
	requireMessagesRefusal(t, events, refusalText)
	require.Empty(t, ResponsesEventToAnthropicEvents(&ResponsesStreamEvent{Type: "response.refusal.done", Refusal: refusalText}, state))
}

func requireMessagesRefusal(t *testing.T, events []AnthropicStreamEvent, wantText string) {
	t.Helper()
	requireAnthropicBlockLifecycle(t, events)
	require.Equal(t, wantText, collectAnthropicText(events))
	require.GreaterOrEqual(t, len(events), 2)
	require.Equal(t, "message_stop", events[len(events)-1].Type)
	delta := events[len(events)-2]
	require.Equal(t, "message_delta", delta.Type)
	require.NotNil(t, delta.Delta)
	require.Equal(t, "refusal", delta.Delta.StopReason)
}
