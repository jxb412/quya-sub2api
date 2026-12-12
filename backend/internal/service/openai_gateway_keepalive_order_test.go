package service

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	"github.com/gin-gonic/gin"
)

// Let the scanner queue the next events, then stall the first full buffer
// across a timer tick. The end of that event is still pending after Write.
type slowResponsesSink struct {
	*httptest.ResponseRecorder
	started, held bool
}

func (s *slowResponsesSink) delay(n int) {
	if !s.started {
		s.started = true
		time.Sleep(80 * time.Millisecond)
	} else if n >= 4096 && !s.held {
		s.held = true
		time.Sleep(10300 * time.Millisecond)
	}
}

func (s *slowResponsesSink) Write(p []byte) (int, error) {
	s.delay(len(p))
	return s.ResponseRecorder.Write(p)
}

func (s *slowResponsesSink) WriteString(p string) (int, error) {
	s.delay(len(p))
	return s.ResponseRecorder.WriteString(p)
}

func TestOpenAIResponseFlush_KeepaliveAfterSlowBufferedWrite(t *testing.T) {
	// Both the pending tick and the next line can win the select. Exercise
	// multiple streams concurrently and require actual inter-event heartbeats.
	const lanes = 24
	var beats atomic.Int32
	var wg sync.WaitGroup
	for _, kind := range []string{"response.function_call_arguments.delta", "response.output_item.done", "response.output_text.delta"} {
		events := []string{"event: response.output_text.delta\ndata: {\"type\":\"response.output_text.delta\",\"delta\":\"warm\"}"}
		var output []string
		var deltas strings.Builder
		for i := range 4 {
			value := strings.Repeat(string(rune('a'+i)), 5800)
			data := fmt.Sprintf(`{"type":%q,"delta":%q}`, kind, value)
			if kind == "response.output_item.done" {
				item := fmt.Sprintf(`{"type":"function_call","id":"fixture%d","name":"do_fixture","arguments":"{\"p\":\"%s\"}"}`, i, value)
				output = append(output, item)
				data = fmt.Sprintf(`{"type":%q,"output_index":%d,"item":%s}`, kind, i, item)
			} else {
				_, _ = deltas.WriteString(value)
			}
			events = append(events, "event: "+kind+"\ndata: "+data)
		}
		// Include the terminal output so the gateway need not reconstruct it.
		switch kind {
		case "response.output_text.delta":
			output = append(output, fmt.Sprintf(`{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}`, "warm"+deltas.String()))
		case "response.function_call_arguments.delta":
			output = append(output, fmt.Sprintf(`{"type":"function_call","name":"do_fixture","arguments":%q}`, deltas.String()))
		}
		terminal := fmt.Sprintf(`{"type":"response.completed","response":{"created_at":1700000000,"status":"completed","usage":{"input_tokens":1,"output_tokens":1},"output":[%s]}}`, strings.Join(output, ","))
		events = append(events, "event: response.completed\ndata: "+terminal)
		input := strings.Join(events, "\n\n") + "\n\n"
		for _, interval := range []int{10, 0} {
			for lane := range lanes {
				wg.Go(func() {
					sink := &slowResponsesSink{ResponseRecorder: httptest.NewRecorder()}
					c, _ := gin.CreateTestContext(sink)
					c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
					resp := &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(input))}
					svc := &OpenAIGatewayService{cfg: &config.Config{Gateway: config.GatewayConfig{StreamKeepaliveInterval: interval, StreamDataIntervalTimeout: 300}}, toolCorrector: NewCodexToolCorrector()}
					account := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}
					_, err := svc.handleStreamingResponse(t.Context(), resp, c, account, time.Now(), "gpt-6.2-astra", "gpt-6.2-astra")
					label := fmt.Sprintf("%s interval=%d lane=%d", kind, interval, lane)
					if err != nil || !sink.held {
						t.Errorf("%s: slow write=%t, handler error=%v", label, sink.held, err)
						return
					}
					body, complete := strings.CutSuffix(sink.Body.String(), "\n\n")
					if !complete {
						t.Errorf("%s: missing final SSE boundary", label)
						return
					}
					n := 0
					for frame := range strings.SplitSeq(body, "\n\n") {
						if frame == ":" && interval > 0 {
							if n > 0 && n < len(events) {
								beats.Add(1)
							}
							continue
						}
						_, data, ok := strings.Cut(frame, "\ndata: ")
						if !ok || !json.Valid([]byte(data)) || n >= len(events) || frame != events[n] {
							t.Errorf("%s: damaged or out-of-order event %d (%d bytes)", label, n, len(frame))
							return
						}
						n++
					}
					if n != len(events) {
						t.Errorf("%s: got %d events, want %d", label, n, len(events))
					}
				})
			}
		}
	}
	wg.Wait()
	t.Logf("inter-event heartbeats=%d, streams per interval=%d", beats.Load(), 3*lanes)
	if beats.Load() == 0 {
		t.Error("no heartbeat exercised after first output")
	}
}
