//go:build unit

package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

type writeDeadlineRecorder struct {
	*httptest.ResponseRecorder
	deadline time.Time
	limits   []time.Duration
}

func (r *writeDeadlineRecorder) SetWriteDeadline(deadline time.Time) error {
	r.deadline = deadline
	if !deadline.IsZero() {
		r.limits = append(r.limits, time.Until(deadline).Round(time.Second))
	}
	return nil
}

func TestGatewayWriteTimeoutRoutesAndLiveUpdates(t *testing.T) {
	normal, image := 120, 600
	settings := func(context.Context) (int, int) { return normal, image }
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, err := w.Write([]byte("part"))
		require.NoError(t, err)
		require.NoError(t, http.NewResponseController(w).Flush())
	})
	handler := withGatewayWriteTimeout(next, settings)
	check := func(path string, want time.Duration) {
		t.Helper()
		rec := &writeDeadlineRecorder{ResponseRecorder: httptest.NewRecorder()}
		handler.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, nil))
		require.True(t, rec.deadline.IsZero(), "deadline not cleared for %s", path)
		if want == 0 {
			require.Empty(t, rec.limits, path)
		} else {
			require.Equal(t, []time.Duration{want, want}, rec.limits, path)
		}
	}
	check("/v1/images/generations?size=1024x1024", 600*time.Second)
	check("/v1/images/edits", 600*time.Second)
	for _, path := range []string{"/v1/responses", "/v1/images/edits/other", "/v1/images/variations", "/images/generations", "/health"} {
		check(path, 120*time.Second)
	}
	normal, image = 31, 0
	check("/v1/images/edits", 0)
	check("/v1/responses", 31*time.Second)
	normal, image = 0, 3600
	check("/v1/images/generations", time.Hour)
	check("/v1/responses", 0)
}
