package service

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestGroupDegradeConcurrencySettings(t *testing.T) {
	ctx := t.Context()
	f := &degradeFakeDB{}
	s := newDegradeTestService(t, f)
	for _, limit := range []int{-1, 1, 5, 12, 24, 33} {
		for _, mode := range []string{"quick", "answer", "both", "custom", "profiled"} {
			p := GroupDegradePolicy{Mode: mode, ConfirmRounds: 1, AccountConcurrency: limit}
			if mode == "custom" || mode == "profiled" {
				p.Checks = []string{"quick", "dingdong"}
			}
			if mode == "profiled" {
				p.CheckProfiles = map[string]GroupDegradeProfile{"dingdong": {Model: GroupDegradeAnswerModel, Effort: "low"}}
			}
			_, err := s.Update(ctx, 8, p)
			require.Error(t, err, "accepted %s limit %d", mode, limit)
		}
		_, err := s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: []string{"quick"}, AccountConcurrency: limit})
		require.ErrorIs(t, err, errRecoveryPolicy)
	}
	require.Empty(t, f.raw)

	// A concurrency change is not a new detection rule. Keep the next run,
	// previously owned pauses and an unrelated account's pending confirmation.
	_, err := s.Update(ctx, 8, GroupDegradePolicy{Mode: "both", ConfirmRounds: 2, Enabled: true,
		AutoPause: true, RecheckMinutes: 10, IntervalMinutes: 60})
	require.NoError(t, err)
	before, prev, err := s.load(ctx, 8)
	require.NoError(t, err)
	next, recheck := time.Now().UTC().Add(15*time.Minute), time.Now().UTC().Add(2*time.Minute)
	before.NextRunAt, before.NextRecheckAt = &next, &recheck
	before.Streaks = map[int64]degradeStreak{1: {Count: 1}}
	require.NoError(t, s.save(ctx, 8, prev, before))
	peer := newDegradeTestService(t, f)
	_, err = peer.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{
		Checks: []string{"quick", "answer"}, AccountConcurrency: 8, ParallelChecks: true,
	})
	require.NoError(t, err)
	current := before
	for _, change := range []struct {
		limit    int
		parallel bool
	}{{16, false}, {16, true}, {0, false}} {
		p := current.Policy
		p.AccountConcurrency, p.ParallelChecks = change.limit, change.parallel
		_, err = s.Update(ctx, 8, p)
		require.NoError(t, err)
		current, _, err = peer.load(ctx, 8)
		require.NoError(t, err)
		require.Equal(t, p.AccountConcurrency, current.Policy.AccountConcurrency)
		require.Equal(t, p.ParallelChecks, current.Policy.ParallelChecks)
		require.Equal(t, before.NextRunAt, current.NextRunAt)
		require.Equal(t, before.NextRecheckAt, current.NextRecheckAt)
		require.Equal(t, before.RecheckEpoch, current.RecheckEpoch)
		require.Equal(t, before.Streaks, current.Streaks)
		require.Equal(t, 8, current.Recovery.Policy.AccountConcurrency)
		require.True(t, current.Recovery.Policy.ParallelChecks)
	}
	p := current.Policy
	p.ConfirmRounds, p.AccountConcurrency = 1, 32
	_, err = s.Update(ctx, 8, p)
	require.NoError(t, err)
	changed, _, err := peer.load(ctx, 8)
	require.NoError(t, err)
	require.Empty(t, changed.Streaks, "a simultaneous threshold edit must still reset confirmations")
}

func TestGroupDegradeAccountConcurrency(t *testing.T) {
	for _, tc := range []struct {
		configured, want int
		recovery         bool
	}{{0, 4, false}, {4, 4, false}, {8, 8, false}, {16, 16, false}, {32, 32, false},
		{0, 4, true}, {8, 8, true}, {32, 32, true}} {
		t.Run(fmt.Sprintf("limit=%d/recovery=%t", tc.configured, tc.recovery), func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				f := &degradeFakeDB{}
				ids := make([]int64, tc.want+2)
				for i := range ids {
					ids[i] = int64(i + 1)
					f.rows = append(f.rows, recoveryAccount(ids[i]))
				}
				s := newDegradeTestService(t, f)
				var started atomic.Int32
				release := make(chan struct{})
				s.probe = func(ctx context.Context, _ *Account) groupDegradeOutcome {
					started.Add(1)
					select {
					case <-release:
					case <-ctx.Done():
					}
					return groupDegradeOutcome{verdict: groupDegradeNormal}
				}
				ctx := t.Context()
				if tc.recovery {
					_, err := s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: []string{"quick"}, AccountConcurrency: tc.configured})
					require.NoError(t, err)
					_, err = s.RunRecovery(ctx, 8, GroupDegradeRecoveryRequest{Revision: 1, AccountIDs: ids})
					require.NoError(t, err)
				} else {
					_, err := s.Update(ctx, 8, GroupDegradePolicy{Mode: "quick", ConfirmRounds: 1, Enabled: true, AccountConcurrency: tc.configured})
					require.NoError(t, err)
					_, err = s.Run(ctx, 8, 1, false)
					require.NoError(t, err)
				}
				// Fill the window, then let exactly one account finish. Queued
				// work should start immediately without waiting for a full batch.
				synctest.Wait()
				require.EqualValues(t, tc.want, started.Load())
				release <- struct{}{}
				synctest.Wait()
				require.EqualValues(t, tc.want+1, started.Load())
				close(release)
				s.wg.Wait()
				require.EqualValues(t, len(ids), started.Load())
				require.Len(t, f.guards, len(ids))
			})
		})
	}
}

// Hold each real probe at the HTTP boundary so the test can complete the
// checks out of order and observe precisely when a retry becomes eligible.
type degradeProbeTransport struct {
	HTTPUpstream
	GatewayCache
	binds   atomic.Int32
	calls   chan string
	replies map[string]chan string
}

func (m *degradeProbeTransport) BindQuyaProxy(_ context.Context, _ int64, _, _, _ string, urls []string) (string, error) {
	m.binds.Add(1)
	return urls[0], nil
}

func (m *degradeProbeTransport) Do(req *http.Request, proxy string, id int64, _ int) (*http.Response, error) {
	if id != 10 || proxy != "http://proxy.test:8080" || req.Header.Get("Authorization") != "Bearer fixture" {
		return nil, fmt.Errorf("unexpected account or proxy")
	}
	body, err := io.ReadAll(req.Body)
	if err != nil {
		return nil, err
	}
	doc := gjson.ParseBytes(body)
	key := doc.Get("reasoning.effort").Str
	if doc.Get("input.0.content.0.text").Str == "叮咚鸡" {
		key = "dingdong"
	}
	m.calls <- key
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case answer := <-m.replies[key]:
		status, raw := http.StatusOK, groupAnswerStream(answer)
		if key == "minimal" {
			status, raw = http.StatusBadRequest, groupProbeUnsupported
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(raw))}, nil
	}
}

func TestGroupDegradeParallelChecks(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		a := groupAnswerAccount()
		a.Status, a.Schedulable = StatusActive, true
		a.Credentials[QuyaProxyPoolCredentialKey] = map[string]any{"enabled": true, "urls": []string{"http://proxy.test:8080"}}
		f := &degradeFakeDB{rows: []Account{*a}}
		s := newDegradeTestService(t, f)
		m := &degradeProbeTransport{calls: make(chan string, 10), replies: make(map[string]chan string)}
		for _, key := range []string{"minimal", "low", "max", "xhigh", "dingdong"} {
			m.replies[key] = make(chan string, 1)
		}
		gw := &OpenAIGatewayService{httpUpstream: m, cache: m}
		s.probe, s.verify, s.textProbe = gw.probeGroupDegrade, gw.verifyGroupDegrade, gw.probeGroupText
		p := GroupDegradePolicy{Mode: "custom", Checks: []string{"dingdong", "knowledge_date", "answer", "quick"},
			Enabled: true, ConfirmRounds: 1, AutoPause: true, ParallelChecks: true,
			AnswerQuestion: "bag", AnswerRetryOnce: true, KnowledgeDateRetries: 2}
		_, err := s.Update(t.Context(), 8, p)
		require.NoError(t, err)
		_, err = s.Run(t.Context(), 8, 1, false)
		require.NoError(t, err)

		expect := func(keys ...string) {
			t.Helper()
			synctest.Wait()
			got := make([]string, len(m.calls))
			for i := range got {
				got[i] = <-m.calls
			}
			require.ElementsMatch(t, keys, got)
			require.Empty(t, f.applied, "the account must not be marked before every probe finishes")
		}
		expect("minimal", "low", "xhigh", "dingdong")
		m.replies["dingdong"] <- "没有命中"
		m.replies["xhigh"] <- "2024"
		expect("xhigh")
		m.replies["xhigh"] <- "2025"
		expect("xhigh")
		m.replies["xhigh"] <- "2026"
		m.replies["low"] <- "22"
		expect("max")
		m.replies["max"] <- "22"
		expect()
		m.replies["minimal"] <- ""
		s.wg.Wait()
		require.EqualValues(t, 1, m.binds.Load(), "one account must use one proxy binding for all checks and retries")
		require.Len(t, f.applied, 1)
		require.Equal(t, "answer_retry_wrong", f.applied[0].Reason)
		require.Regexp(t, "独立答题：.+；叮咚鸡：", f.applied[0].Message)
		require.NotContains(t, f.applied[0].Message, "知识库日期")
		doc, _, err := s.load(t.Context(), 8)
		require.NoError(t, err)
		require.Equal(t, 1, doc.LastRun.Paused)
		require.Equal(t, 1, doc.LastRun.AnswerChecks)
	})
}

func TestGroupDegradeSerialDefaultAndRecoveryCancellation(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := &degradeFakeDB{rows: []Account{recoveryAccount(1)}}
		s := newDegradeTestService(t, f)
		started := make(chan string, 4)
		resume := make(chan struct{}, 1)
		block := func(ctx context.Context, key string) groupDegradeOutcome {
			started <- key
			select {
			case <-ctx.Done():
			case <-resume:
			}
			// Even a late successful answer must not restore a cancelled job.
			return groupDegradeOutcome{verdict: groupDegradeNormal}
		}
		s.probe = func(ctx context.Context, _ *Account) groupDegradeOutcome { return block(ctx, "quick") }
		s.verify = func(ctx context.Context, _ *Account, _ string, _ GroupDegradeProfile, _ bool) groupDegradeOutcome {
			return block(ctx, "answer")
		}
		ctx := t.Context()
		_, err := s.Update(ctx, 8, GroupDegradePolicy{Mode: "both", Enabled: true, ConfirmRounds: 1})
		require.NoError(t, err)
		_, err = s.UpdateRecovery(ctx, 8, GroupDegradeRecoveryPolicy{Checks: []string{"quick", "answer"}, ParallelChecks: true})
		require.NoError(t, err)
		_, err = s.Run(ctx, 8, 1, false)
		require.NoError(t, err)
		for _, want := range []string{"quick", "answer"} {
			synctest.Wait()
			require.Len(t, started, 1)
			require.Equal(t, want, <-started)
			resume <- struct{}{}
		}
		s.wg.Wait()
		require.Len(t, f.applied, 1)
		f.guards = nil
		_, err = s.RunRecovery(ctx, 8, GroupDegradeRecoveryRequest{AccountIDs: []int64{1}, Revision: 1})
		require.NoError(t, err)
		synctest.Wait()
		require.Len(t, started, 2)
		s.Stop()
		require.Empty(t, f.guards)
	})
}
