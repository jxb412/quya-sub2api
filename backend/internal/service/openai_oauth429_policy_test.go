//go:build unit

package service

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/config"
	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
	"github.com/gorilla/websocket"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
)

func TestOpenAIOAuth429PolicyGettersAndValidation(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken} {
		t.Run(accountType, func(t *testing.T) {
			a := &Account{Platform: PlatformOpenAI, Type: accountType}
			require.Equal(t, 3, a.OpenAIOAuth429RetryLimit())
			require.False(t, a.OpenAIOAuth429APIKeyFallbackEnabled())
			for _, count := range []any{1, int64(10), float64(5), json.Number("7")} {
				a.Extra = map[string]any{OpenAIOAuth429RetryCountExtraKey: count, OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true}
				require.NoError(t, ValidateOpenAIOAuth429Extra(a.Platform, a.Type, a.Extra))
				parsed, _ := openAIOAuth429RetryCount(count)
				require.Equal(t, parsed, a.OpenAIOAuth429RetryLimit())
				require.True(t, a.OpenAIOAuth429APIKeyFallbackEnabled())
			}
			for _, invalid := range []any{nil, true, "3", 0, 11, -1, 1.5, math.NaN(), math.Inf(1), json.Number("invalid")} {
				a.Extra = map[string]any{OpenAIOAuth429RetryCountExtraKey: invalid}
				require.Equal(t, 3, a.OpenAIOAuth429RetryLimit())
				require.Equal(t, http.StatusBadRequest, infraerrors.Code(ValidateOpenAIOAuth429Extra(a.Platform, a.Type, a.Extra)))
			}
			a.Extra = map[string]any{OpenAIOAuth429RetryEnabledExtraKey: false, OpenAIOAuth429RetryCountExtraKey: 10, OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true}
			require.Zero(t, a.OpenAIOAuth429RetryLimit())
			require.True(t, a.OpenAIOAuth429APIKeyFallbackEnabled())
			for _, key := range []string{OpenAIOAuth429RetryEnabledExtraKey, OpenAIOAuth429APIKeyFallbackEnabledExtraKey} {
				require.Error(t, ValidateOpenAIOAuth429Extra(a.Platform, a.Type, map[string]any{key: "true"}))
			}
		})
	}
	for _, account := range []*Account{nil, {Platform: PlatformOpenAI, Type: AccountTypeAPIKey}, {Platform: PlatformAnthropic, Type: AccountTypeOAuth}} {
		require.Zero(t, account.OpenAIOAuth429RetryLimit())
		require.False(t, account.OpenAIOAuth429APIKeyFallbackEnabled())
		if account != nil {
			require.Error(t, ValidateOpenAIOAuth429Extra(account.Platform, account.Type, map[string]any{OpenAIOAuth429RetryEnabledExtraKey: true}))
		}
	}
}

func TestOpenAIOAuth429PolicyFailoverMetadataWithoutCooldown(t *testing.T) {
	for _, accountType := range []string{AccountTypeOAuth, AccountTypeSetupToken} {
		for _, limit := range []int{0, 1, 10} {
			repo := &oauth429RateLimitRepo{}
			rateLimits := NewRateLimitService(repo, nil, &config.Config{}, nil, nil)
			svc := &OpenAIGatewayService{rateLimitService: rateLimits}
			rateLimits.SetAccountRuntimeBlocker(svc)
			account := &Account{ID: 429, Platform: PlatformOpenAI, Type: accountType, Extra: map[string]any{OpenAIOAuth429RetryEnabledExtraKey: limit != 0, OpenAIOAuth429RetryCountExtraKey: max(1, limit)}}
			body := []byte(`{"error":{"type":"rate_limit_error","message":"retry later"}}`)
			disabled := svc.handleOpenAIAccountUpstreamError(context.Background(), account, 429, nil, body)
			err := svc.newOpenAIAccountFailoverError(account, 429, nil, body, "retry later", disabled, false)
			require.False(t, disabled)
			require.True(t, err.IsOpenAIOAuth429Retry(), "disabled retry still carries the fallback classification")
			require.Equal(t, limit > 0, err.RetryableOnSameAccount)
			require.Equal(t, limit, err.SameAccountRetryMax)
			require.Equal(t, 500*time.Millisecond, err.SameAccountRetryDelay)
			for _, ms := range []int{0, 150, 60000} {
				account.Extra[OpenAIOAuth429RetryIntervalMSExtraKey] = ms
				retry := svc.newOpenAIAccountFailoverError(account, 429, http.Header{"Retry-After": {"120"}}, body, "retry later", disabled, false)
				require.True(t, retry.IsOpenAIOAuth429Retry())
				want := time.Duration(ms) * time.Millisecond
				require.Equal(t, want, retry.SameAccountRetryDelay)

				ws := svc.newOpenAIWSRateLimitFailoverError(account, nil, body, "retry later")
				require.True(t, ws.IsOpenAIOAuth429Retry())
				require.Equal(t, want, ws.SameAccountRetryDelay)
				dial := &openAIWSDialError{StatusCode: http.StatusTooManyRequests, ResponseBody: body}
				handshake := svc.openAIWSHandshakeRateLimit(t.Context(), account, dial, "gpt-5.2")
				require.True(t, handshake.IsOpenAIOAuth429Retry())
				require.Equal(t, want, handshake.SameAccountRetryDelay)
			}
			svc.RecordOpenAIOAuth429RetriesExhausted(account, err)
			require.False(t, svc.isOpenAIAccountRuntimeBlocked(account))
			require.Zero(t, repo.setRateLimitedCalls+repo.setRateLimitedIfLaterCalls)
		}
	}
}

func TestOpenAIOAuth429PolicyAdminWrites(t *testing.T) {
	ctx := context.Background()
	for _, method := range []string{"create", "update", "extra", "bulk"} {
		t.Run(method+" rejects invalid before write", func(t *testing.T) {
			repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}}
			svc := &adminServiceImpl{accountRepo: repo}
			extra := map[string]any{OpenAIOAuth429RetryCountExtraKey: 2.5}
			var err error
			switch method {
			case "create":
				_, err = svc.CreateAccount(ctx, &CreateAccountInput{Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: extra, SkipDefaultGroupBind: true})
			case "update":
				_, err = svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: extra})
			case "extra":
				err = svc.UpdateAccountExtra(ctx, 1, extra)
			case "bulk":
				_, err = svc.BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: extra})
			}
			require.Equal(t, http.StatusBadRequest, infraerrors.Code(err))
			require.Nil(t, repo.createdAccount)
			require.Zero(t, repo.updateExtraCalls+repo.bulkUpdateCalls)
		})
	}
	t.Run("partial full update preserves disabled and fallback", func(t *testing.T) {
		repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
			OpenAIOAuth429RetryEnabledExtraKey: false, OpenAIOAuth429RetryCountExtraKey: 9, OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true,
		}}}
		svc := &adminServiceImpl{accountRepo: repo}
		account, err := svc.UpdateAccount(ctx, 1, &UpdateAccountInput{Extra: map[string]any{OpenAIOAuth429RetryCountExtraKey: 2}})
		require.NoError(t, err)
		require.Zero(t, account.OpenAIOAuth429RetryLimit())
		require.Equal(t, 2, account.Extra[OpenAIOAuth429RetryCountExtraKey])
		require.True(t, account.OpenAIOAuth429APIKeyFallbackEnabled())
	})
	t.Run("bulk rejects mixed target types atomically", func(t *testing.T) {
		repo := &longContextBillingRepoStub{accounts: []*Account{{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth}, {ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey}}}
		_, err := (&adminServiceImpl{accountRepo: repo}).BulkUpdateAccounts(ctx, &BulkUpdateAccountsInput{AccountIDs: []int64{1, 2}, Extra: map[string]any{OpenAIOAuth429RetryEnabledExtraKey: false}})
		require.Error(t, err)
		require.Zero(t, repo.bulkUpdateCalls)
	})
	t.Run("bulk patch does not add omitted keys", func(t *testing.T) {
		repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeSetupToken}}
		input := &BulkUpdateAccountsInput{AccountIDs: []int64{1}, Extra: map[string]any{OpenAIOAuth429RetryEnabledExtraKey: false}}
		_, err := (&adminServiceImpl{accountRepo: repo}).BulkUpdateAccounts(ctx, input)
		require.NoError(t, err)
		require.Equal(t, false, input.Extra[OpenAIOAuth429RetryEnabledExtraKey])
		require.NotContains(t, input.Extra, OpenAIOAuth429RetryCountExtraKey)
		require.NotContains(t, input.Extra, OpenAIOAuth429APIKeyFallbackEnabledExtraKey)
	})
}

func TestOpenAIOAuth429PolicyAccountTypeTransition(t *testing.T) {
	for _, fromType := range []string{AccountTypeOAuth, AccountTypeSetupToken} {
		for _, extraMode := range []string{"omitted", "empty", "echoed"} {
			t.Run(fromType+"/"+extraMode, func(t *testing.T) {
				repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: fromType, Extra: map[string]any{
					OpenAIOAuth429RetryEnabledExtraKey: false, OpenAIOAuth429RetryCountExtraKey: 10, OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true,
				}}}
				input := &UpdateAccountInput{Type: AccountTypeAPIKey}
				switch extraMode {
				case "empty":
					input.Extra = map[string]any{}
				case "echoed":
					input.Extra = repo.account.Extra
				}
				svc := &adminServiceImpl{accountRepo: repo}
				updated, err := svc.UpdateAccount(context.Background(), 1, input)
				require.NoError(t, err)
				require.Equal(t, AccountTypeAPIKey, updated.Type)
				for _, key := range openAIOAuth429PolicyExtraKeys {
					require.NotContains(t, updated.Extra, key)
				}
				// A subsequent ordinary full-object save must remain valid.
				_, err = svc.UpdateAccount(context.Background(), 1, &UpdateAccountInput{Extra: updated.Extra})
				require.NoError(t, err)
			})
		}
	}
	t.Run("OAuth to setup token retains policy", func(t *testing.T) {
		repo := &longContextBillingRepoStub{account: &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Extra: map[string]any{
			OpenAIOAuth429RetryEnabledExtraKey: false, OpenAIOAuth429RetryCountExtraKey: 7, OpenAIOAuth429APIKeyFallbackEnabledExtraKey: true,
		}}}
		account, err := (&adminServiceImpl{accountRepo: repo}).UpdateAccount(context.Background(), 1, &UpdateAccountInput{Type: AccountTypeSetupToken, Extra: map[string]any{}})
		require.NoError(t, err)
		require.Zero(t, account.OpenAIOAuth429RetryLimit())
		require.Equal(t, 7, account.Extra[OpenAIOAuth429RetryCountExtraKey])
		require.True(t, account.OpenAIOAuth429APIKeyFallbackEnabled())
	})
}

func TestOpenAIOAuth429APIKeyFallbackSchedulerEligibility(t *testing.T) {
	ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
	scheduler := &defaultOpenAIAccountScheduler{service: &OpenAIGatewayService{}}
	for _, accountType := range []string{AccountTypeAPIKey, AccountTypeOAuth, AccountTypeSetupToken} {
		a := &Account{ID: 1, Platform: PlatformOpenAI, Type: accountType, Status: StatusActive, Schedulable: true}
		legacy := isOpenAICompatibleAccountEligibleForRequestBeforeProfit(ctx, a, PlatformOpenAI, "", false, "")
		advanced := scheduler.isAccountRequestCompatible(ctx, a, OpenAIAccountScheduleRequest{})
		require.Equal(t, accountType == AccountTypeAPIKey, legacy)
		require.Equal(t, accountType == AccountTypeAPIKey, advanced)
		require.True(t, isOpenAICompatibleAccountEligibleForRequestBeforeProfit(WithOpenAIOAuth429APIKeyFallback(ctx, false), a, PlatformOpenAI, "", false, ""))
	}
	for _, restrict := range []string{"sync", "inbound", "model", "request_filter"} {
		a := &Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Extra: map[string]any{}}
		requestCtx := WithOpenAIInboundRequestPolicy(ctx, OpenAIInboundProtocolResponses, nil, RequestTypeSync)
		switch restrict {
		case "sync":
			a.Extra["openai_disable_sync"] = true
		case "inbound":
			a.Extra["openai_inbound_capabilities"] = []string{"messages"}
		case "model":
			a.Credentials = map[string]any{"model_mapping": map[string]any{"different-model": "different-model"}}
		case "request_filter":
			requestCtx = WithOpenAIInboundRequestPolicy(ctx, OpenAIInboundProtocolResponses, func(*Account) bool { return false }, RequestTypeSync)
		}
		require.False(t, isOpenAICompatibleAccountEligibleForRequestBeforeProfit(requestCtx, a, PlatformOpenAI, "gpt-6.2-sol", false, ""), restrict)
		require.False(t, scheduler.isAccountRequestCompatible(requestCtx, a, OpenAIAccountScheduleRequest{RequestedModel: "gpt-6.2-sol"}), restrict)
	}
	require.False(t, openAIOAuth429APIKeyFallbackAllowsAccount(ctx, &Account{Platform: PlatformGrok, Type: AccountTypeAPIKey}))
}

func TestOpenAIOAuth429APIKeyFallbackSkipsOAuthStickyAndForeignGroup(t *testing.T) {
	for _, advanced := range []string{"false", "true"} {
		for _, sticky := range []string{"session", "previous_response"} {
			t.Run(advanced+"/"+sticky, func(t *testing.T) {
				ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
				groupID := int64(9)
				accounts := []Account{
					{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeOAuth, Status: StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID}},
					{ID: 2, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID}},
					{ID: 3, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, Priority: -100, GroupIDs: []int64{10}},
				}
				cache := &schedulerTestGatewayCache{sessionBindings: map[string]int64{"openai:fallback-test": 1}}
				cfg := &config.Config{RunMode: config.RunModeStandard}
				cfg.Gateway.OpenAIWS.StickySessionTTLSeconds = 1800
				cfg.Gateway.OpenAIWS.StickyResponseIDTTLSeconds = 3600
				svc := &OpenAIGatewayService{accountRepo: schedulerGroupAwareOpenAIAccountRepo{schedulerTestOpenAIAccountRepo{accounts: accounts}}, cache: cache, cfg: cfg, rateLimitService: newOpenAIAdvancedSchedulerRateLimitService(advanced), concurrencyService: NewConcurrencyService(schedulerTestConcurrencyCache{})}
				previous := ""
				if sticky == "previous_response" {
					previous = "resp_oauth_429"
					require.NoError(t, svc.getOpenAIWSStateStore().BindResponseAccount(ctx, groupID, previous, 1, time.Hour))
				}
				selection, _, err := svc.SelectAccountWithScheduler(ctx, &groupID, previous, "fallback-test", "gpt-6.2-sol", nil, OpenAIUpstreamTransportAny, false)
				require.NoError(t, err)
				require.Equal(t, int64(2), selection.Account.ID)
				if selection.ReleaseFunc != nil {
					selection.ReleaseFunc()
				}
			})
		}
	}
}

func TestOpenAIOAuth429APIKeyFallbackFreshDBRechecksTypeAndGroup(t *testing.T) {
	ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
	groupID := int64(9)
	stale := Account{ID: 1, Platform: PlatformOpenAI, Type: AccountTypeAPIKey, Status: StatusActive, Schedulable: true, Concurrency: 1, GroupIDs: []int64{groupID}}
	for _, change := range []string{"type", "group", "sync"} {
		fresh := stale
		switch change {
		case "type":
			fresh.Type = AccountTypeOAuth
		case "group":
			fresh.GroupIDs = []int64{10}
		case "sync":
			fresh.Extra = map[string]any{"openai_disable_sync": true}
		}
		svc := &OpenAIGatewayService{accountRepo: schedulerTestOpenAIAccountRepo{accounts: []Account{fresh}}, cfg: &config.Config{RunMode: config.RunModeStandard}, schedulerSnapshot: &SchedulerSnapshotService{cache: &openAISnapshotCacheStub{}}}
		requestCtx := WithOpenAIInboundRequestPolicy(ctx, OpenAIInboundProtocolResponses, nil, RequestTypeSync)
		require.Nil(t, svc.recheckSelectedOpenAIAccountFromDB(requestCtx, &stale, &groupID, PlatformOpenAI, "gpt-6.2-sol", false, ""), change)
	}
}

func TestOpenAIOAuth429APIKeyFallbackWSHandshakeUsesHandlerBudget(t *testing.T) {
	for _, status := range []int{429, 503} {
		svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
		dialer := &httpWSTestDialer{status: status, errorBody: `{"error":{"type":"server_error","message":"retry later"}}`}
		svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
		c, rec := newHTTPWSPolicyTestContext("/v1/responses")
		ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
		result, err := svc.Forward(ctx, c, account, []byte(`{"model":"gpt-6.1-sol","stream":false,"input":"hello"}`))
		require.Nil(t, result)
		var failover *UpstreamFailoverError
		require.ErrorAs(t, err, &failover)
		require.Equal(t, status, failover.StatusCode)
		require.True(t, failover.ShouldRetryNextAccount())
		require.Equal(t, 1, dialer.count)
		require.Empty(t, upstream.requests)
		require.Empty(t, rec.Body.String())
	}
}

func TestOpenAIOAuth429APIKeyFallbackWSConnectionFailureOnlyOneDial(t *testing.T) {
	dialer := &httpWSTestDialer{dialErr: errors.New("connection refused")}
	svc, account := newHTTPWSTestService(t, dialer)
	req, attempt := newHTTPWSTestRequest(t, "fallback-request", `{"input":[]}`)
	req = req.WithContext(WithOpenAIOAuth429APIKeyFallback(req.Context(), true))
	resp, handled, err := svc.connectOpenAIHTTPWSPool(req, "", account, attempt)
	require.NoError(t, err)
	require.Nil(t, resp)
	require.False(t, handled)
	require.True(t, attempt.fallback.Load())
	require.False(t, attempt.sent.Load())
	require.Equal(t, 1, dialer.count)
}

func TestOpenAIOAuth429APIKeyFallbackWSDispatchedGenerationNeverReplayed(t *testing.T) {
	svc, account, upstream := newHTTPWSPolicyTestService(t, "https://unused.example")
	dialer := &httpWSTestDialer{events: []string{`{"type":"response.failed","response":{"id":"resp_sent","status":"failed","error":{"code":"rate_limit_exceeded","message":"slow down"}}}`}}
	svc.getOpenAIWSConnPool().setClientDialerForTest(dialer)
	c, _ := newHTTPWSPolicyTestContext("/v1/responses")
	ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
	_, err := svc.Forward(ctx, c, account, []byte(`{"model":"gpt-6.1-sol","stream":true,"input":"hello"}`))
	require.Error(t, err)
	var failover *UpstreamFailoverError
	if errors.As(err, &failover) {
		require.False(t, failover.ShouldRetryNextAccount())
		require.False(t, failover.RetryableOnSameAccount)
	}
	require.Equal(t, 1, dialer.count)
	require.Len(t, dialer.conns, 1)
	require.Len(t, dialer.conns[0].writes, 1)
	require.Empty(t, upstream.requests)
}

func TestOpenAIOAuth429APIKeyFallbackNativeWSCompatibilityRecovery(t *testing.T) {
	for _, tc := range []struct {
		name         string
		code         string
		repeated     bool
		wantAttempts int32
		wantSuccess  bool
	}{
		{name: "missing previous response fails explicitly", code: "previous_response_not_found", wantAttempts: 1},
		{name: "encrypted content recovers", code: "invalid_encrypted_content", wantAttempts: 2, wantSuccess: true},
		{name: "missing previous response is never replayed without history", code: "previous_response_not_found", repeated: true, wantAttempts: 1},
		{name: "encrypted recovery stays bounded", code: "invalid_encrypted_content", repeated: true, wantAttempts: 2},
		{name: "ordinary WS overload never reconnects", code: "websocket_connection_limit_reached", repeated: true, wantAttempts: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var attempts atomic.Int32
			requests := make(chan []byte, 8)
			upgrader := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				conn, err := upgrader.Upgrade(w, r, nil)
				if err != nil {
					return
				}
				defer func() { _ = conn.Close() }()
				_, body, err := conn.ReadMessage()
				if err != nil {
					return
				}
				requests <- body
				attempt := attempts.Add(1)
				if attempt == 1 || tc.repeated {
					_ = conn.WriteJSON(map[string]any{"type": "error", "error": map[string]any{"code": tc.code, "type": "invalid_request_error", "message": tc.code}})
					return
				}
				_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"response.completed","response":`+httpWSPolicyResponse+`}`))
			}))
			defer server.Close()
			svc, account, upstream := newHTTPWSPolicyTestService(t, server.URL)
			// Exercise native WS forwarding, independently of the HTTP ctx_pool adapter.
			svc.cfg.Gateway.OpenAIWS.ModeRouterV2Enabled = false
			account.Extra = map[string]any{"responses_websockets_v2_enabled": true}
			c, _ := newHTTPWSPolicyTestContext("/v1/responses")
			SetOpenAIClientTransport(c, OpenAIClientTransportWS)
			ctx := WithOpenAIOAuth429APIKeyFallback(context.Background(), true)
			body := []byte(`{"model":"gpt-6.1-sol","stream":false,"previous_response_id":"resp_missing","input":[{"type":"reasoning","encrypted_content":"fixture-ciphertext"},{"type":"input_text","text":"hello"}]}`)
			result, err := svc.Forward(ctx, c, account, body)
			if tc.wantSuccess {
				require.NoError(t, err)
				require.NotNil(t, result)
				require.Equal(t, "resp_http_ws_policy", result.RequestID)
			} else {
				require.Error(t, err)
			}
			require.Equal(t, tc.wantAttempts, attempts.Load())
			require.Empty(t, upstream.requests, "native WS must not replay via HTTP")
			first := <-requests
			require.True(t, gjson.GetBytes(first, "previous_response_id").Exists())
			if tc.wantAttempts == 2 {
				second := <-requests
				require.Equal(t, gjson.GetBytes(first, "previous_response_id").String(), gjson.GetBytes(second, "previous_response_id").String())
				if tc.code == "invalid_encrypted_content" {
					require.NotContains(t, string(second), "fixture-ciphertext")
				}
			}
		})
	}
}
