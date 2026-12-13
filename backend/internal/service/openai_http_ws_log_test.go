package service

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/pkg/ctxkey"
	"github.com/stretchr/testify/require"
)

func TestHTTPWSHandshakeLogsJoinFallbackAndReuse(t *testing.T) {
	sink, done := captureStructuredLog(t)
	defer done()
	const requestID = "d381d95d-78f3-442b-aa2b-068c0974835b"
	const clientID = "e55a3873-c4cb-4b64-a643-a2155ac01dc9"
	d := &httpWSTestDialer{status: 403, errorBody: `{"error":{"code":"permission_denied","message":"secret-example"}}`}
	s, account := newHTTPWSTestService(t, d)
	account.Extra = map[string]any{OpenAIWSConnectRetryCountExtraKey: 0, OpenAIWSDialBurstExtraKey: 3}
	call := func() *http.Response {
		t.Helper()
		req, attempt := newHTTPWSTestRequest(t, "test", `{"input":"secret-example"}`)
		ctx := context.WithValue(req.Context(), ctxkey.RequestID, requestID)
		ctx = context.WithValue(ctx, ctxkey.ClientRequestID, clientID)
		resp, handled, err := s.connectOpenAIHTTPWSPool(req.WithContext(ctx), "http://secret-example.invalid", account, attempt)
		require.NoError(t, err)
		require.Equal(t, resp != nil, handled)
		return resp
	}
	require.Nil(t, call())
	d.status = 0
	d.dialErr = errors.New("secret-example")
	require.Nil(t, call())
	d.dialErr = nil
	for range 2 {
		resp := call()
		require.NotNil(t, resp)
		_, err := io.ReadAll(resp.Body)
		require.NoError(t, err)
		require.NoError(t, resp.Body.Close())
	}

	sink.mu.Lock()
	defer sink.mu.Unlock()
	var reasons []string
	var reuse []bool
	fallbacks := 0
	for _, event := range sink.events {
		fields := event.Fields
		if fields["request_id"] != requestID {
			continue
		}
		require.Equal(t, clientID, fields["client_request_id"])
		require.Equal(t, account.ID, fields["account_id"])
		data, err := json.Marshal(event)
		require.NoError(t, err)
		require.NotContains(t, string(data), "secret-example")
		require.NotContains(t, string(data), "test-token")
		if hint, ok := fields["handshake_hint"].(string); ok {
			require.True(t, (&OpsSystemLogSink{}).shouldIndex(event))
			reasons = append(reasons, hint)
			require.Equal(t, "request", fields["dial_source"])
			require.Equal(t, false, fields["connection_reused"])
			require.EqualValues(t, 1, fields["connection_attempt"])
			if hint == "access_denied" {
				require.EqualValues(t, 403, fields["status"])
				require.EqualValues(t, 12, fields["retry_after_seconds"])
			}
		}
		if fields["write_ok"] == true {
			reuse = append(reuse, fields["connection_reused"] == true)
		}
		if fields["fallback"] == "ws_connection_exhausted" {
			require.True(t, (&OpsSystemLogSink{}).shouldIndex(event))
			fallbacks++
		}
	}
	require.Equal(t, []string{"access_denied", "transport_error"}, reasons)
	require.Equal(t, 2, fallbacks)
	require.Equal(t, []bool{false, true}, reuse)
	require.NotContains(t, openAIHTTPWSLogID("private-secret-example"), "secret-example")
}
