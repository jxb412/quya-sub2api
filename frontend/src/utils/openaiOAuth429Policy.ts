// 2026-12-02: expose bounded OAuth retries without changing legacy defaults;
// preserve explicit false because an absent retry flag means enabled.
export interface OpenAIOAuth429Policy {
  retryEnabled: boolean
  retryCount: number | ''
  retryIntervalMs: number | ''
  apiKeyFallbackEnabled: boolean
}

export function validOpenAIOAuth429RetryCount(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= 10
}

export function validOpenAIOAuth429RetryInterval(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value <= 60000
}

export function readOpenAIOAuth429Policy(extra?: Record<string, unknown> | null): OpenAIOAuth429Policy {
  return {
    retryEnabled: extra?.openai_oauth_429_retry_enabled !== false,
    retryCount: validOpenAIOAuth429RetryCount(extra?.openai_oauth_429_retry_count)
      ? extra.openai_oauth_429_retry_count : 3,
    retryIntervalMs: validOpenAIOAuth429RetryInterval(extra?.openai_oauth_429_retry_interval_ms)
      ? extra.openai_oauth_429_retry_interval_ms : 500,
    apiKeyFallbackEnabled: extra?.openai_oauth_429_api_key_fallback_enabled === true
  }
}

export function openAIOAuth429PolicyExtra(policy: OpenAIOAuth429Policy): Record<string, unknown> {
  return {
    openai_oauth_429_retry_enabled: policy.retryEnabled,
    openai_oauth_429_retry_count: policy.retryCount,
    openai_oauth_429_retry_interval_ms: policy.retryIntervalMs,
    openai_oauth_429_api_key_fallback_enabled: policy.apiKeyFallbackEnabled
  }
}
