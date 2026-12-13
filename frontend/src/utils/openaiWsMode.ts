export const OPENAI_WS_MODE_OFF = 'off'
export const OPENAI_WS_MODE_CTX_POOL = 'ctx_pool'
export const OPENAI_WS_MODE_PASSTHROUGH = 'passthrough'
export const OPENAI_WS_MODE_HTTP_BRIDGE = 'http_bridge'

export type OpenAIWSMode =
  | typeof OPENAI_WS_MODE_OFF
  | typeof OPENAI_WS_MODE_CTX_POOL
  | typeof OPENAI_WS_MODE_PASSTHROUGH
  | typeof OPENAI_WS_MODE_HTTP_BRIDGE

const OPENAI_WS_MODES = new Set<OpenAIWSMode>([
  OPENAI_WS_MODE_OFF,
  OPENAI_WS_MODE_CTX_POOL,
  OPENAI_WS_MODE_PASSTHROUGH,
  OPENAI_WS_MODE_HTTP_BRIDGE
])

export interface OpenAIWSConnectionPolicy {
  timeoutMs: number | ''
  retryCount: number | ''
  dialRate: number | ''
  dialBurst: number | ''
  dialConcurrent: number | ''
  httpReplayEnabled: boolean
  unsupportedCacheEnabled: boolean
  unsupportedCacheTTL: number | ''
}

export type OpenAIWSConnectionSelection = Record<keyof OpenAIWSConnectionPolicy, boolean>

function validConnectionTimeout(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= 60000
}

function validConnectionRetries(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 0 && value <= 10
}

function validDialRate(value: unknown): value is number {
  return typeof value === 'number' && value >= 0.1 && value <= 100
}

function validDialCount(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= 100
}

export function validWSUnsupportedCacheTTL(value: unknown): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= 86400
}

export function readOpenAIWSConnectionPolicy(extra?: Record<string, unknown> | null): OpenAIWSConnectionPolicy {
  return {
    timeoutMs: validConnectionTimeout(extra?.openai_ws_connect_timeout_ms) ? extra.openai_ws_connect_timeout_ms : 5000,
    retryCount: validConnectionRetries(extra?.openai_ws_connect_retry_count) ? extra.openai_ws_connect_retry_count : 3,
    dialRate: validDialRate(extra?.openai_ws_dial_rate) ? extra.openai_ws_dial_rate : 0.9,
    dialBurst: validDialCount(extra?.openai_ws_dial_burst) ? extra.openai_ws_dial_burst : 2,
    dialConcurrent: validDialCount(extra?.openai_ws_dial_concurrent) ? extra.openai_ws_dial_concurrent : 2,
    httpReplayEnabled: extra?.openai_ws_http_replay_enabled === true,
    unsupportedCacheEnabled: extra?.openai_ws_unsupported_cache_enabled !== false,
    unsupportedCacheTTL: validWSUnsupportedCacheTTL(extra?.openai_ws_unsupported_cache_ttl_seconds)
      ? extra.openai_ws_unsupported_cache_ttl_seconds : 60
  }
}

export function openAIWSConnectionError(policy: OpenAIWSConnectionPolicy, apply?: OpenAIWSConnectionSelection) {
  if ((!apply || apply.dialRate) && !validDialRate(policy.dialRate)) {
    return 'admin.accounts.openai.wsDialRateInvalid'
  }
  if ((!apply || apply.dialBurst) && !validDialCount(policy.dialBurst)) {
    return 'admin.accounts.openai.wsDialBurstInvalid'
  }
  if ((!apply || apply.dialConcurrent) && !validDialCount(policy.dialConcurrent)) {
    return 'admin.accounts.openai.wsDialConcurrentInvalid'
  }
  if ((!apply || apply.timeoutMs) && !validConnectionTimeout(policy.timeoutMs)) {
    return 'admin.accounts.openai.wsConnectTimeoutInvalid'
  }
  if ((!apply || apply.retryCount) && !validConnectionRetries(policy.retryCount)) {
    return 'admin.accounts.openai.wsConnectRetryCountInvalid'
  }
  if ((!apply || apply.unsupportedCacheTTL) && !validWSUnsupportedCacheTTL(policy.unsupportedCacheTTL)) {
    return 'admin.accounts.openai.wsUnsupportedCacheTTLInvalid'
  }
  return null
}

export function openAIWSConnectionExtra(policy: OpenAIWSConnectionPolicy, apply?: OpenAIWSConnectionSelection) {
  const extra: Record<string, unknown> = {}
  if (!apply || apply.timeoutMs) extra.openai_ws_connect_timeout_ms = policy.timeoutMs
  if (!apply || apply.retryCount) extra.openai_ws_connect_retry_count = policy.retryCount
  if (!apply || apply.dialRate) extra.openai_ws_dial_rate = policy.dialRate
  if (!apply || apply.dialBurst) extra.openai_ws_dial_burst = policy.dialBurst
  if (!apply || apply.dialConcurrent) extra.openai_ws_dial_concurrent = policy.dialConcurrent
  if (!apply || apply.httpReplayEnabled) extra.openai_ws_http_replay_enabled = policy.httpReplayEnabled
  if (!apply || apply.unsupportedCacheEnabled) extra.openai_ws_unsupported_cache_enabled = policy.unsupportedCacheEnabled
  if (!apply || apply.unsupportedCacheTTL) extra.openai_ws_unsupported_cache_ttl_seconds = policy.unsupportedCacheTTL
  return extra
}

export const ws403NumericFields = [
  { key: 'threshold', extra: 'openai_ws_403_threshold', max: 100, initial: 2, label: 'admin.accounts.openai.ws403Threshold' },
  { key: 'window', extra: 'openai_ws_403_window_ms', max: 600000, initial: 5000, label: 'admin.accounts.openai.ws403Window' },
  { key: 'backoff', extra: 'openai_ws_403_backoff_ms', max: 600000, initial: 3000, label: 'admin.accounts.openai.ws403Backoff' }
] as const

export type WS403Policy = { enabled: boolean } & Record<typeof ws403NumericFields[number]['key'], number | ''>
export type WS403Selection = Record<keyof WS403Policy, boolean>

export function validWS403Value(value: unknown, max: number): value is number {
  return typeof value === 'number' && Number.isInteger(value) && value >= 1 && value <= max
}

export function readWS403Policy(extra?: Record<string, unknown> | null): WS403Policy {
  const policy = { enabled: extra?.openai_ws_403_backoff_enabled !== false } as WS403Policy
  for (const field of ws403NumericFields) {
    const value = extra?.[field.extra]
    policy[field.key] = validWS403Value(value, field.max) ? value : field.initial
  }
  return policy
}

export function ws403PolicyError(policy: WS403Policy, apply?: WS403Selection) {
  const invalid = ws403NumericFields.find(field =>
    (!apply || apply[field.key]) && !validWS403Value(policy[field.key], field.max)
  )
  if (!invalid) return null
  return invalid.key === 'threshold' ? 'admin.accounts.openai.ws403ThresholdInvalid' : 'admin.accounts.openai.ws403TimeInvalid'
}

export function ws403PolicyExtra(policy: WS403Policy, apply?: WS403Selection) {
  const extra: Record<string, unknown> = {}
  if (!apply || apply.enabled) extra.openai_ws_403_backoff_enabled = policy.enabled
  for (const field of ws403NumericFields) {
    if (!apply || apply[field.key]) extra[field.extra] = policy[field.key]
  }
  return extra
}

export interface ResolveOpenAIWSModeOptions {
  modeKey: string
  enabledKey: string
  fallbackEnabledKeys?: string[]
  defaultMode?: OpenAIWSMode
}

export const normalizeOpenAIWSMode = (mode: unknown): OpenAIWSMode | null => {
  if (typeof mode !== 'string') return null
  const normalized = mode.trim().toLowerCase()
  if (normalized === 'shared' || normalized === 'dedicated') {
    return OPENAI_WS_MODE_CTX_POOL
  }
  if (OPENAI_WS_MODES.has(normalized as OpenAIWSMode)) {
    return normalized as OpenAIWSMode
  }
  return null
}

export const openAIWSModeFromEnabled = (enabled: unknown): OpenAIWSMode | null => {
  if (typeof enabled !== 'boolean') return null
  return enabled ? OPENAI_WS_MODE_CTX_POOL : OPENAI_WS_MODE_OFF
}

export const isOpenAIWSModeEnabled = (mode: OpenAIWSMode): boolean => {
  return mode !== OPENAI_WS_MODE_OFF
}

export const resolveOpenAIWSModeHintKey = (
  mode: OpenAIWSMode
):
  | 'admin.accounts.openai.wsModeCtxPoolHint'
  | 'admin.accounts.openai.wsModePassthroughHint'
  | 'admin.accounts.openai.wsModeHttpBridgeHint'
  | null => {
  switch (mode) {
    case OPENAI_WS_MODE_CTX_POOL:
      return 'admin.accounts.openai.wsModeCtxPoolHint'
    case OPENAI_WS_MODE_PASSTHROUGH:
      return 'admin.accounts.openai.wsModePassthroughHint'
    case OPENAI_WS_MODE_HTTP_BRIDGE:
      return 'admin.accounts.openai.wsModeHttpBridgeHint'
    default:
      return null
  }
}

export const resolveOpenAIWSModeFromExtra = (
  extra: Record<string, unknown> | null | undefined,
  options: ResolveOpenAIWSModeOptions
): OpenAIWSMode => {
  const fallback = options.defaultMode ?? OPENAI_WS_MODE_OFF
  if (!extra) return fallback

  const mode = normalizeOpenAIWSMode(extra[options.modeKey])
  if (mode) return mode

  const enabledMode = openAIWSModeFromEnabled(extra[options.enabledKey])
  if (enabledMode) return enabledMode

  const fallbackKeys = options.fallbackEnabledKeys ?? []
  for (const key of fallbackKeys) {
    const modeFromFallbackKey = openAIWSModeFromEnabled(extra[key])
    if (modeFromFallbackKey) return modeFromFallbackKey
  }

  return fallback
}
