import { describe, expect, it } from 'vitest'

import en from '../locales/en/admin/accounts'
import zh from '../locales/zh/admin/accounts'

describe('OpenAI WS mode locale descriptions', () => {
  it('documents global switches and the context-pool fallback for other modes', () => {
    // Quya keeps ctx_pool available without the optional mode router.
    expect(zh.accounts.openai.wsModeDesc).toContain('全局 WS 与账号类型开关')
    expect(zh.accounts.openai.wsModeDesc).toContain('透传和 HTTP 桥接需开启网关模式路由')
    expect(zh.accounts.openai.wsModeDesc).toContain('未开启时沿用上下文池')
    expect(en.accounts.openai.wsModeDesc).toContain('global WS and account-type switches')
    expect(en.accounts.openai.wsModeDesc).toContain('Passthrough and HTTP Bridge require the gateway mode router')
    expect(en.accounts.openai.wsModeDesc).toContain('otherwise, they retain context-pool behavior')
  })
})
