package service

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	// GroupDegradeProbeModel identifies the calibrated fast-check model.
	GroupDegradeProbeModel   = "gpt-6.2-astra"
	groupDegradeProbeBody    = `{"model":"` + GroupDegradeProbeModel + `","instructions":"OK","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"1"}]}],"reasoning":{"effort":"minimal"},"stream":true,"store":false}`
	groupDegradeNormal       = "normal"
	groupDegradeDegraded     = "degraded"
	groupDegradeInconclusive = "inconclusive"
	groupDegradeHTTP         = "oauth_minimal"
	groupDegradeWS           = "oauth_minimal_ws"
	groupDegradeBodyLimit    = 16 << 10
)

type groupDegradeOutcome struct {
	verdict, reason, message, method string
	usedWS                           bool
}

func groupProbeUnknown(reason string) groupDegradeOutcome {
	return groupDegradeOutcome{verdict: groupDegradeInconclusive, reason: reason, message: "本次探测结果不确定，未暂停账号", method: groupDegradeHTTP}
}

type groupProbeBatchKey struct{}

// Shared only by the parallel checks of one account in one run. A failed
// preparation is shared too: never race OAuth refreshes or proxy selection.
type groupProbeBatch struct {
	once          sync.Once
	accountID     int64
	proxy         *quyaConversationProxy
	token, reason string
}

func (s *OpenAIGatewayService) prepareGroupProbe(ctx context.Context, account *Account) (*Account, string, string) {
	batch, _ := ctx.Value(groupProbeBatchKey{}).(*groupProbeBatch)
	if batch == nil || account == nil || account.ID != batch.accountID {
		return s.resolveGroupProbe(ctx, account)
	}
	batch.once.Do(func() {
		prepared, token, reason := s.resolveGroupProbe(ctx, account)
		batch.token, batch.reason = token, reason
		if prepared != nil {
			batch.proxy = prepared.conversationProxy
		}
	})
	if ctx.Err() != nil {
		return nil, "", "cancelled"
	}
	if batch.reason != "" {
		return nil, "", batch.reason
	}
	local := *account
	local.conversationProxy = batch.proxy
	return &local, batch.token, ""
}

func (s *OpenAIGatewayService) resolveGroupProbe(ctx context.Context, account *Account) (*Account, string, string) {
	if s == nil || s.httpUpstream == nil || account == nil || !account.IsOpenAIOAuth() ||
		account.IsCredentialShadow() || account.IsOpenAIAgentIdentity() || account.IsOpenAIPersonalAccessToken() {
		return nil, "", "unsupported_account"
	}
	if ctx.Err() != nil {
		return nil, "", "cancelled"
	}
	if account.ProxyID != nil && account.Proxy == nil {
		return nil, "", "proxy_unavailable"
	}
	// Do not let a diagnostic invoke the provider's permanent-disable path
	// when an expired OAuth account has no means of refreshing.
	if expiry := account.GetCredentialAsTime("expires_at"); expiry != nil && !time.Now().Before(*expiry) && strings.TrimSpace(account.GetOpenAIRefreshToken()) == "" {
		return nil, "", "token_unavailable"
	}
	pool, err := ReadQuyaProxyPool(account)
	if err != nil {
		return nil, "", "proxy_unavailable"
	}
	if pool != nil && account.conversationProxy == nil {
		// A stable internal identity keeps the probe independent of customer
		// conversations. Both attempts must use the same account and egress.
		account, err = s.bindQuyaProxyIdentity(ctx, account, pool, "quya:group-degrade-probe")
		if err != nil {
			return nil, "", "proxy_unavailable"
		}
	}
	token, _, err := s.GetAccessToken(ctx, account)
	if err != nil || strings.TrimSpace(token) == "" {
		return nil, "", "token_unavailable"
	}
	return account, strings.TrimSpace(token), ""
}

// Always try HTTP first, regardless of the normal ctx_pool preference. Neither
// rate limits nor permission errors authorize a change of transport.
func (s *OpenAIGatewayService) probeGroupDegrade(ctx context.Context, account *Account) groupDegradeOutcome {
	ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	account, token, reason := s.prepareGroupProbe(ctx, account)
	if reason != "" {
		return groupProbeUnknown(reason)
	}
	out, retry := s.groupDegradeAttempt(ctx, account, token, false)
	if !retry || ctx.Err() != nil || s.cfg == nil || !s.cfg.Gateway.OpenAIWS.ModeRouterV2Enabled ||
		!explicitOpenAIHTTPWSCtxPool(account) ||
		s.getOpenAIWSProtocolResolver().Resolve(account).Transport != OpenAIUpstreamTransportResponsesWebsocketV2 ||
		(s.pluginManager != nil && s.pluginManager.ShouldRouteOpenAIOAuth(account)) ||
		s.resolveUpstreamProtocolFor(ctx, account, APIProtocolResponses, GroupDegradeProbeModel) != APIProtocolResponses {
		return out
	}
	ws, _ := s.groupDegradeAttempt(ctx, account, token, true)
	ws.method, ws.usedWS = groupDegradeWS, true
	return ws
}

func (s *OpenAIGatewayService) buildGroupProbeRequest(ctx context.Context, account *Account, token, body string, attempt *openAIHTTPWSAttempt) (*http.Request, error) {
	ctx = context.WithValue(ctx, openAIHTTPWSAttemptContextKey{}, attempt)
	ctx = WithHTTPUpstreamRedirectsDisabled(WithHTTPUpstreamProfile(ctx, HTTPUpstreamProfileOpenAI))
	if account.conversationProxy != nil {
		ctx = WithQuyaProxyPoolBound(ctx)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, chatgptCodexURL, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Host = req.URL.Host
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Accept-Encoding", "identity")
	setOpenAIChatGPTAccountHeaders(req.Header, account)
	identity := resolveCodexOutboundIdentity(s.codexIdentityOverrideUA(account))
	req.Header.Set("User-Agent", identity.userAgent)
	req.Header.Set("Originator", identity.originator)
	req.Header.Set("Version", identity.version)
	account.ApplyHeaderOverrides(ctx, req.Header)
	return req, nil
}

// A single pool acquisition retains the dial budget and 403 cooldown without
// permitting a second HTTP replay. No request or response data is persisted.
func (s *OpenAIGatewayService) groupDegradeAttempt(ctx context.Context, account *Account, token string, ws bool) (groupDegradeOutcome, bool) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	if ctx.Err() != nil {
		return groupProbeUnknown("cancelled"), false
	}
	var attempt *openAIHTTPWSAttempt
	if ws {
		attempt = &openAIHTTPWSAttempt{scope: "group-degrade:" + uuid.NewString(), clientCtx: ctx}
	}
	req, err := s.buildGroupProbeRequest(ctx, account, token, groupDegradeProbeBody, attempt)
	if err != nil {
		return groupProbeUnknown("request_build_failed"), false
	}
	defer func() { _ = req.Body.Close() }()
	proxy := resolveAccountProxyURL(account)
	var resp *http.Response
	if ws {
		resp, err = s.doOpenAIHTTPWSPool(req, proxy, account)
	} else {
		resp, err = s.doOpenAIUpstream(req, proxy, account)
	}
	if resp != nil && resp.Body != nil {
		defer func() { _ = resp.Body.Close() }()
	}
	if err != nil {
		var op *net.OpError
		retry := resp == nil && !groupProbeRefused(err.Error()) && !openAIUpstreamRequestMayHaveReachedUpstreamViaPlugin(err) &&
			(errors.Is(err, context.DeadlineExceeded) || errors.As(err, &op) || isOpenAIUpstreamConnectionResetError(err))
		return groupProbeUnknown("network_error"), retry
	}
	if resp == nil {
		return groupProbeUnknown("upstream_unavailable"), false
	}
	if ws && !attempt.sent.Load() {
		return groupProbeUnknown(fmt.Sprintf("ws_handshake_%d", resp.StatusCode)), false
	}
	if stream, ok := resp.Body.(*openAIHTTPWSSSEBody); ok {
		// A diagnostic response has no customer continuation. Do not retain
		// its IDs or start a detached sticky-account write on completion.
		stream.onComplete = nil
	}
	out, retry := classifyGroupProbeResponse(resp)
	if ctx.Err() != nil {
		return groupProbeUnknown("cancelled"), false
	}
	return out, retry
}

// HTTP errors are only meaningful when complete. A broken or oversized
// response must not leave a valid-looking prefix that changes scheduling.
func classifyGroupProbeResponse(resp *http.Response) (groupDegradeOutcome, bool) {
	status := resp.StatusCode
	unknown := groupProbeUnknown(fmt.Sprintf("http_%d", status))
	serverError := status >= 500 && status < 600 && resp.Header.Get("Retry-After") == ""
	if status != http.StatusOK && status != http.StatusBadRequest && status != http.StatusNotFound && !serverError {
		return unknown, false
	}
	if resp.Body == nil {
		return unknown, serverError
	}
	reader := io.LimitReader(resp.Body, groupDegradeBodyLimit+1)
	var data []byte
	if status == http.StatusOK && !strings.HasPrefix(strings.ToLower(resp.Header.Get("Content-Type")), "application/json") {
		data = groupProbeFirstEvent(reader)
	} else {
		var err error
		data, err = io.ReadAll(reader)
		if err != nil || len(data) > groupDegradeBodyLimit || resp.ContentLength > 0 && int64(len(data)) != resp.ContentLength {
			return groupProbeUnknown("invalid_body"), false
		}
	}
	if serverError {
		// Some proxies wrap a denied request in 502. Honor the refusal
		// and any Retry-After instead of attempting a different transport.
		return unknown, !groupProbeRefused(string(data)) && !openAIRateLimitHasOutputOrUsage(data)
	}
	if !gjson.ValidBytes(data) {
		return groupProbeUnknown("unrecognized_response"), false
	}
	return groupProbeClassifyJSON(status, gjson.ParseBytes(data)), false
}

func groupProbeFirstEvent(r io.Reader) []byte {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), groupDegradeBodyLimit)
	for {
		data := readGroupProbeEvent(scanner)
		switch gjson.GetBytes(data, "type").Str {
		case "response.created", "response.completed", "error", "response.failed":
			return data
		case "rate_limits.updated", "session.created":
			continue
		default:
			return nil
		}
	}
}

// No verdict may be based on an unterminated, malformed or ambiguous event.
func readGroupProbeEvent(scanner *bufio.Scanner) []byte {
	var data []byte
	var event string
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			if len(data) == 0 {
				event = ""
				continue
			}
			if !gjson.ValidBytes(data) {
				return nil
			}
			kind := gjson.GetBytes(data, "type").Str
			if kind == "" || event != "" && event != kind {
				return nil
			}
			return data
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimPrefix(line, "data:")...)
			data = append(data, '\n')
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
	}
	return nil
}

func groupProbeRefused(raw string) bool {
	lower := strings.ToLower(raw)
	for _, marker := range []string{"unauthorized", "forbidden", "access denied", "authentication", "invalid_api_key", "token_expired", "token_revoked", "rate_limit", "usage_limit", "rate limit", "too many", "quota"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return groupProbeDeniedStatus.MatchString(lower)
}

var (
	groupProbeDeniedStatus = regexp.MustCompile(`\b(?:401|403|429)\b`)
	groupProbeModelID      = regexp.MustCompile(`^(?:gpt-[0-9]|codex)[a-z0-9._-]{1,127}$`)
	groupProbeEfforts      = regexp.MustCompile(`^'(?:none|low|medium|high|xhigh|max)'(?:(?:,\s*(?:(?:and|or)\s+)?|\s+(?:and|or)\s+)'(?:none|low|medium|high|xhigh|max)')*\.?$`)
)

// Only structured, unambiguous signals from this fixed request can change
// a verdict. Never expose upstream messages, account identifiers or tokens.
func groupProbeClassifyJSON(status int, doc gjson.Result) groupDegradeOutcome {
	unknown := groupProbeUnknown("unrecognized_response")
	response := doc.Get("response")
	if !doc.IsObject() || hasDuplicateJSONObjectKeys(doc) || hasDuplicateJSONObjectKeys(response) {
		return unknown
	}
	for _, path := range []string{"status", "status_code", "error.status", "error.status_code", "response.error.status", "response.error.status_code"} {
		if code := doc.Get(path).Int(); code != 0 && code != 400 && code != 404 {
			return unknown
		}
	}
	upstreamErr := doc.Get("error")
	if nested := response.Get("error"); nested.Type != gjson.Null {
		if upstreamErr.Type != gjson.Null {
			return unknown
		}
		upstreamErr = nested
	}
	if status == http.StatusOK {
		switch doc.Get("type").Str {
		case "response.created", "response.completed":
			if upstreamErr.Type != gjson.Null || !response.IsObject() || hasDuplicateJSONObjectKeys(response.Get("reasoning")) {
				return unknown
			}
			actual := strings.ToLower(strings.TrimSpace(response.Get("model").Str))
			if !groupProbeModelID.MatchString(actual) {
				return unknown
			}
			if state := response.Get("status").Str; state != "" && state != "in_progress" && state != "completed" && state != "queued" {
				return unknown
			}
			if actual != GroupDegradeProbeModel {
				_, err := time.Parse(time.DateOnly, strings.TrimPrefix(actual, GroupDegradeProbeModel+"-"))
				if !strings.HasPrefix(actual, GroupDegradeProbeModel+"-") || err != nil {
					return groupProbeAbnormal("silent_model_rewrite", "探测返回的模型与请求不符")
				}
			}
			if effort := response.Get("reasoning.effort"); effort.Exists() && effort.Str != "minimal" {
				return unknown
			}
			return groupProbeAbnormal("oauth_minimal_accepted", "探测模型异常接受了 minimal 推理档位")
		case "error", "response.failed":
			// Apply the same structured validation rules as HTTP 400/404.
		default:
			return unknown
		}
	}
	if !upstreamErr.IsObject() || hasDuplicateJSONObjectKeys(upstreamErr) || groupProbeRefused(upstreamErr.Raw) {
		return unknown
	}
	code := strings.ToLower(upstreamErr.Get("code").Str)
	param := strings.ToLower(upstreamErr.Get("param").Str)
	kind := strings.ToLower(upstreamErr.Get("type").Str)
	if kind != "" && kind != "invalid_request_error" && kind != "not_found_error" && kind != "invalid_request" {
		return unknown
	}
	if (param == "" || param == "model") && (code == "model_not_found" || upstreamErr.Get("subreason").Str == "model_not_in_accessible_catalog") {
		return groupProbeAbnormal("model_not_accessible", "上游明确报告探测模型不可访问")
	}
	if status == http.StatusNotFound || (code != "" && code != "unsupported_value" && code != "invalid_value") {
		return unknown
	}
	message := strings.ToLower(upstreamErr.Get("message").Str)
	implicitEffort := param == "" && strings.Contains(message, GroupDegradeProbeModel) && strings.Contains(message, "'minimal'")
	if param != "reasoning.effort" && !implicitEffort {
		return unknown
	}
	_, list, ok := strings.Cut(message, "supported values are:")
	if !ok || !groupProbeEfforts.MatchString(strings.TrimSpace(list)) {
		return unknown
	}
	if strings.Contains(list, "'none'") {
		return groupProbeAbnormal("oauth_minimal_none_supported", "探测模型异常支持 none 推理档位")
	}
	if strings.Contains(list, "'low'") && strings.Contains(list, "'medium'") && strings.Contains(list, "'high'") {
		return groupDegradeOutcome{verdict: groupDegradeNormal, reason: "oauth_minimal_normal", message: "探测模型的推理档位符合预期", method: groupDegradeHTTP}
	}
	return unknown
}

func groupProbeAbnormal(reason, message string) groupDegradeOutcome {
	return groupDegradeOutcome{verdict: groupDegradeDegraded, reason: reason, message: message, method: groupDegradeHTTP}
}
