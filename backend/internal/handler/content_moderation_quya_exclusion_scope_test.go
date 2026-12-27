//go:build unit

package handler

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/Wei-Shaw/sub2api/internal/securityaudit"
	middleware2 "github.com/Wei-Shaw/sub2api/internal/server/middleware"
	"github.com/Wei-Shaw/sub2api/internal/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func TestQuyaDeferredModerationPreservesAccountScopeAcrossFailover(t *testing.T) {
	gin.SetMode(gin.TestMode)
	for _, useCoordinator := range []bool{false, true} {
		for _, scope := range []string{"pro_family", "team_family", "credential_type", "account_id"} {
			t.Run(scope+map[bool]string{false: "/legacy", true: "/coordinator"}[useCoordinator], func(t *testing.T) {
				modSvc, coord := newDeferredModerationTestSuite(t, nil)
				selected := &service.Account{ID: 303, Platform: service.PlatformOpenAI, Type: service.AccountTypeOAuth}
				var update service.UpdateContentModerationConfigInput
				switch scope {
				case "pro_family":
					plans := []string{"pro"}
					update.AccountPlanTypes = &plans
					selected.Credentials = map[string]any{"plan_type": "PRO_500"}
				case "team_family":
					plans := []string{"team"}
					update.AccountPlanTypes = &plans
					selected.Credentials = map[string]any{"plan_type": "SELF-Serve_Business Usage-Based"}
				case "credential_type":
					types := []string{service.AccountTypeAPIKey}
					update.AccountTypes = &types
					selected.Type = service.AccountTypeAPIKey
				case "account_id":
					ids := []int64{101, selected.ID}
					update.AccountIDs = &ids
				}
				_, err := modSvc.UpdateConfig(context.Background(), update)
				require.NoError(t, err)
				if !useCoordinator {
					coord = nil
				}
				groupID := int64(7)
				apiKey := &service.APIKey{ID: 11, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI}}
				c, _ := gin.CreateTestContext(httptest.NewRecorder())
				c.Request = httptest.NewRequest(http.MethodPost, "/v1/chat/completions", nil)
				body := []byte(`{"messages":[{"role":"user","content":"risky-secret"}]}`)
				decision := runSecurityAudit(c, nil, coord, modSvc, apiKey, middleware2.AuthSubject{UserID: 99}, service.ContentModerationProtocolOpenAIChat, "gpt-6.2-sol", body, "http")
				require.NotNil(t, decision)
				require.True(t, decision.AllowNextStage)

				// Exclusion wins even when the same account matches an inclusion.
				excluded := *selected
				excluded.ID = 101
				bindContentModerationAccountScope(c, &excluded)
				require.Nil(t, checkSelectedAccountModeration(c, excluded.ID))

				// An out-of-scope allow must not be reused for an in-scope failover.
				outOfScope := &service.Account{ID: 202, Type: service.AccountTypeOAuth, Credentials: map[string]any{"plan_type": "professional"}}
				bindContentModerationAccountScope(c, outOfScope)
				require.Nil(t, checkSelectedAccountModeration(c, outOfScope.ID))
				bindContentModerationAccountScope(c, selected)
				decision = checkSelectedAccountModeration(c, selected.ID)
				require.NotNil(t, decision, "selected account must be checked with its own plan/type/ID")
				require.False(t, decision.AllowNextStage)
				require.Equal(t, securityaudit.DecisionBlock, decision.Kind)
			})
		}
	}
}

func TestQuyaDeferredModerationWSRetryDropsPreviousAccountScope(t *testing.T) {
	gin.SetMode(gin.TestMode)
	modSvc, _ := newDeferredModerationTestSuite(t, nil)
	plans := []string{"pro"}
	_, err := modSvc.UpdateConfig(context.Background(), service.UpdateContentModerationConfigInput{AccountPlanTypes: &plans})
	require.NoError(t, err)
	groupID := int64(7)
	apiKey := &service.APIKey{ID: 11, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI}}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodGet, "/v1/responses", nil)
	bindContentModerationAccountScope(c, &service.Account{ID: 101, Type: service.AccountTypeOAuth, Credentials: map[string]any{"plan_type": "plus"}})
	require.Nil(t, resetWSRetryAccountModeration(c, nil, modSvc, apiKey, middleware2.AuthSubject{UserID: 99}, service.ContentModerationProtocolOpenAIResponses, "gpt-6.2-sol", []byte(`{"input":"risky-secret"}`)))
	raw, exists := c.Get(pendingAccountModerationContextKey)
	require.True(t, exists)
	pending := raw.(*pendingAccountModeration)
	require.Zero(t, pending.input.AccountID)
	require.Empty(t, pending.input.AccountPlanType)
	require.Empty(t, pending.input.AccountType)
	require.False(t, pending.input.AccountSelectionResolved)
	bindContentModerationAccountScope(c, &service.Account{ID: 303, Type: service.AccountTypeOAuth, Credentials: map[string]any{"plan_type": "pro20"}})
	decision := checkSelectedAccountModeration(c, 303)
	require.NotNil(t, decision)
	require.False(t, decision.AllowNextStage)
}

func TestQuyaOAuthRetryRunsDeferredModeration(t *testing.T) {
	gin.SetMode(gin.TestMode)
	modSvc, coord := newDeferredModerationTestSuite(t, nil)
	plans := []string{"pro"}
	_, err := modSvc.UpdateConfig(context.Background(), service.UpdateContentModerationConfigInput{AccountPlanTypes: &plans})
	require.NoError(t, err)
	groupID := int64(7)
	apiKey := &service.APIKey{ID: 11, GroupID: &groupID, Group: &service.Group{ID: groupID, Platform: service.PlatformOpenAI}}
	subject := middleware2.AuthSubject{UserID: 99}
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/responses", nil)
	body := []byte(`{"input":"risky-secret"}`)
	h := &OpenAIGatewayHandler{contentModerationService: modSvc, securityAuditCoordinator: coord}
	decision := h.checkSecurityAudit(c, nil, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, "gpt-6.2-sol", body)
	require.NotNil(t, decision)
	require.True(t, decision.AllowNextStage)
	audit := h.openAIOAuthRetryAudit(c, nil, apiKey, subject, service.ContentModerationProtocolOpenAIResponses, "gpt-6.2-sol", body)
	allowed, err := audit(&service.Account{ID: 101, Type: service.AccountTypeOAuth, Credentials: map[string]any{"plan_type": "pro20"}})
	require.NoError(t, err)
	require.True(t, allowed)
	excluded := []int64{}
	_, err = modSvc.UpdateConfig(context.Background(), service.UpdateContentModerationConfigInput{ExcludedAccountIDs: &excluded})
	require.NoError(t, err)
	allowed, err = audit(&service.Account{ID: 101, Type: service.AccountTypeOAuth, Credentials: map[string]any{"plan_type": "pro20"}})
	require.ErrorIs(t, err, errOpenAIOAuthRetryAuditBlocked)
	require.False(t, allowed)
}
