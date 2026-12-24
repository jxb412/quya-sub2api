package service

import "net/http"

func (s *OpenAIGatewayService) SetPluginManager(manager *PluginManager) {
	s.pluginManager = manager
}

// doOpenAIUpstream applies the explicit HTTP ctx_pool policy before dispatch.
// Otherwise, enabled OAuth plugins and the normal HTTP transport retain their
// existing routing. Every transport returns the same response parsing contract.
func (s *OpenAIGatewayService) doOpenAIUpstream(request *http.Request, proxyURL string, account *Account) (response *http.Response, err error) {
	stripQuyaProxyIdentityHeaders(request.Header)
	if account.conversationProxy != nil {
		request = request.WithContext(WithQuyaProxyPoolBound(request.Context()))
		proxyURL = account.conversationProxy.url
	}
	defer func() { logOpenAISyncUpstreamStreamResponse(request.Context(), account, response, err) }()
	if attempt := openAIHTTPWSAttemptFromContext(request.Context()); attempt != nil {
		response, handled, err := s.connectOpenAIHTTPWSPool(request, proxyURL, account, attempt)
		if handled {
			return response, err
		}
	}
	if s.pluginManager != nil {
		// 插件需要客户端自报身份（例如 BPS 降温通道只放行官方 Codex 客户端）：出站身份
		// 收口已把 UA/originator 改写为网关规范身份，这里补私有头透传，未接管即撤回。
		restoreClientIdentity := attachPluginClientIdentity(request)
		response, handled, err := s.pluginManager.RoundTripOpenAIOAuth(request.Context(), request, proxyURL, account)
		restoreClientIdentity()
		if handled {
			return response, err
		}
	}
	// Compress only what goes over the wire, after every step that reads or
	// rewrites the body (including plugins) has run.
	if account.IsOpenAIApiKey() {
		return doOpenAIAPIKeyHTTP(request, account, s.settingService, func(req *http.Request) (*http.Response, error) {
			return s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
		})
	}
	if err := applyCodexRequestCompression(request, account); err != nil {
		return nil, err
	}
	return s.httpUpstream.Do(request, proxyURL, account.ID, account.Concurrency)
}

// Account probes use the same API key compression policy as gateway traffic
// while retaining the probe's TLS profile and OAuth plugin routing.
func (s *AccountTestService) doOpenAIAccountTestUpstream(
	request *http.Request,
	proxyURL string,
	account *Account,
	useTLSFallback bool,
) (*http.Response, error) {
	if account != nil && account.IsOpenAIApiKey() {
		return doOpenAIAPIKeyHTTP(request, account, s.settingService, func(req *http.Request) (*http.Response, error) {
			if useTLSFallback {
				return s.httpUpstream.DoWithTLS(req, proxyURL, account.ID, account.Concurrency, s.tlsFPProfileService.ResolveTLSProfile(account))
			}
			return s.httpUpstream.Do(req, proxyURL, account.ID, account.Concurrency)
		})
	} else if s.pluginManager != nil {
		restoreClientIdentity := attachPluginClientIdentity(request)
		response, handled, err := s.pluginManager.RoundTripOpenAIOAuth(request.Context(), request, proxyURL, account)
		restoreClientIdentity()
		if handled {
			return response, err
		}
	}
	if useTLSFallback {
		return s.httpUpstream.DoWithTLS(
			request,
			proxyURL,
			account.ID,
			account.Concurrency,
			s.tlsFPProfileService.ResolveTLSProfile(account),
		)
	}
	return s.httpUpstream.Do(request, proxyURL, account.ID, account.Concurrency)
}
