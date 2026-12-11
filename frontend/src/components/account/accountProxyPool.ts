type Scope = 'device' | 'conversation'
type Selection = 'random' | 'round_robin'

export interface ProxyPoolForm {
  enabled: boolean
  scope: Scope
  selection: Selection
  addressText: string
  savedCount: number
  clearSaved: boolean
}

export function supportsProxyPool(platform?: string, type?: string, parentId?: number | null) {
  return platform === 'openai' && type === 'oauth' && parentId == null
}

export function readProxyPool(credentials?: Record<string, unknown>): ProxyPoolForm {
  const value = credentials?.quya_proxy_pool
  const pool = value && typeof value === 'object' ? value as Record<string, unknown> : {}
  return {
    enabled: pool.enabled === true,
    scope: pool.scope === 'conversation' ? 'conversation' : 'device',
    selection: pool.selection === 'round_robin' ? 'round_robin' : 'random',
    addressText: '',
    savedCount: typeof pool.url_count === 'number' ? pool.url_count : 0,
    clearSaved: false
  }
}

const addresses = (form: ProxyPoolForm) => form.addressText.split(/\r?\n/).map(line => line.trim()).filter(Boolean)

export function validateProxyPool(form: ProxyPoolForm): { key: string; line?: number } | undefined {
  if (!form.enabled) return
  const urls = addresses(form)
  if (!urls.length && !form.savedCount) return { key: 'required' }
  if (urls.length > 128) return { key: 'tooMany' }

  const seen = new Set<string>()
  const lines = form.addressText.split(/\r?\n/)
  for (let i = 0; i < lines.length; i++) {
    const url = lines[i].trim()
    if (!url) continue
    // The URL constructor removes explicit default ports (:80, :443).
    const match = /^(https?|socks5h?):\/\/([^@/?#\s]+@)?(\[[^\]]+\]|[^:/?#@\s]+):(\d+)\/?$/i.exec(url)
    if (!match || Number(match[4]) < 1 || Number(match[4]) > 65535 || new TextEncoder().encode(url).length > 2048) {
      return { key: 'invalid', line: i + 1 }
    }
    const [, scheme, userInfo = '', host, port] = match
    const protocol = scheme.toLowerCase().replace(/^socks5$/, 'socks5h')
    const endpoint = protocol + '://' + userInfo + host.toLowerCase() + ':' + Number(port)
    if (seen.has(endpoint)) return { key: 'duplicate', line: i + 1 }
    seen.add(endpoint)
  }
}

export function proxyPoolCredentialPatch(form: ProxyPoolForm, previous?: Record<string, unknown>): Record<string, unknown> {
  const urls = form.enabled ? addresses(form) : []
  const clear = !form.enabled && form.clearSaved && form.savedCount > 0
  const saved = readProxyPool(previous)
  if (!urls.length && !clear && form.enabled === saved.enabled &&
    (!form.enabled || (form.scope === saved.scope && form.selection === saved.selection))) return {}

  return {
    quya_proxy_pool: {
      enabled: form.enabled,
      scope: form.scope,
      selection: form.selection,
      ...(urls.length || clear ? { urls } : {})
    }
  }
}
