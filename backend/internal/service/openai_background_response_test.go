package service

import (
	"io"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHTTPWSPolicyBackgroundPendingReceipt(t *testing.T) {
	for _, tc := range []struct {
		name       string
		background bool
		response   string
		accepted   bool
	}{
		{"pending without usage", true, `{"id":"resp_pending","status":"in_progress"}`, true},
		{"ordinary response", false, `{"id":"resp_pending","status":"in_progress"}`, false},
		{"missing job ID", true, `{"status":"queued"}`, false},
		{"error", true, `{"id":"resp_pending","status":"queued","error":{"message":"failed"}}`, false},
		{"completed without usage", true, `{"id":"resp_pending","status":"completed"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			svc, account, upstream := newHTTPWSPolicyTestService(t, "https://upstream.example")
			c, rec := newHTTPWSPolicyTestContext("/v1/responses")
			upstream.resp.Body = io.NopCloser(strings.NewReader(tc.response))
			request := []byte(`{"background":false}`)
			if tc.background {
				request = []byte(`{"background":true}`)
			}
			result, err := svc.handleNonStreamingResponse(t.Context(), upstream.resp, c, account, "gpt-6.1-sol", "gpt-6.1-sol", request)
			if !tc.accepted {
				require.Error(t, err)
				require.Empty(t, rec.Body.String())
				return
			}
			require.NoError(t, err)
			require.Equal(t, "resp_pending", result.responseID)
			require.JSONEq(t, tc.response, rec.Body.String())
		})
	}
}
