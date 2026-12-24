import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminGroup } from '@/types'
import GroupDegradeCheckModal from '../GroupDegradeCheckModal.vue'

const groups = vi.hoisted(() => ({
  getGroupDegradeCheck: vi.fn(),
  setGroupDegradeCheck: vi.fn(),
  runGroupDegradeCheck: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups } }))
vi.mock('@/utils/format', () => ({ formatDateTime: (time: string) => time }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, args?: unknown) => args ? key + JSON.stringify(args) : key })
}))

const policy = {
  enabled: true, mode: 'quick', confirm_rounds: 2,
  interval_minutes: 0, auto_pause: false, verify_answer: false, revision: 5
}
const idle = { policy, status: { running: false } }
const active = { policy, status: { running: true } }
const group = (id: number) => ({ id, name: 'group-' + id, platform: 'openai' }) as AdminGroup
const run = '[data-testid="degrade-run"]'
const save = '[data-testid="degrade-save"]'

function open() {
  return mount(GroupDegradeCheckModal, {
    props: { group: group(1) },
    global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' }, Icon: true } }
  })
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  groups.getGroupDegradeCheck.mockResolvedValue(idle)
  groups.runGroupDegradeCheck.mockResolvedValue(active)
})
afterEach(() => { vi.useRealTimers() })

describe('group downgrade checks', () => {
  it('requires an enabled, saved policy and uses the returned revision for manual checks', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, enabled: false } })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="degrade-enabled"]').setValue(true)
    await wrapper.findAll('input[name="degrade-action"]')[1].setValue()
    for (const value of ['-1', '1.5', '1441', '']) {
      await wrapper.get('#degrade-interval').setValue(value)
      expect(wrapper.get(save).attributes('disabled')).toBeDefined()
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    }
    await wrapper.get('#degrade-interval').setValue('1440')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, interval_minutes: 1440, auto_pause: true }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    await wrapper.get('section input[type="checkbox"]').setValue(true)
    await wrapper.get(run).trigger('click')
    await wrapper.get(run).trigger('click')
    await flushPromises()
    expect(groups.runGroupDegradeCheck).toHaveBeenCalledTimes(1)
    expect(groups.runGroupDegradeCheck).toHaveBeenCalledWith(1, { include_paused: true, revision: 6 })
  })

  it('defaults answer verification to off, requires saving a change, and persists explicit opt-out', async () => {
    const legacy = { enabled: true, interval_minutes: 0, auto_pause: false, revision: 5 }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: legacy })
    const wrapper = open()
    await flushPromises()
    const check = wrapper.get<HTMLInputElement>('[data-testid="degrade-verify-answer"]')
    expect(check.element.checked).toBe(false)
    expect(wrapper.get<HTMLInputElement>('input[value="quick"]').element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>('#degrade-rounds').element.value).toBe('2')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    for (const [revision, enabled] of [[5, true], [6, false]] as const) {
      await check.setValue(enabled)
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
      const expected = { ...policy, verify_answer: enabled, revision }
      groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: revision + 1 } })
      await wrapper.get(save).trigger('click')
      await flushPromises()
      expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, expected)
      expect(check.element.checked).toBe(enabled)
      expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    }
  })

  it('switches to independent questions without retaining the quick-check verification flag', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, verify_answer: true } })
    const wrapper = open()
    await flushPromises()
    await wrapper.get('input[value="answer"]').setValue()
    expect(wrapper.find('[data-testid="degrade-verify-answer"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('degradeCheck.questionRules')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, mode: 'answer', verify_answer: false }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get('input[value="quick"]').setValue()
    expect(wrapper.get<HTMLInputElement>('[data-testid="degrade-verify-answer"]').element.checked).toBe(false)
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
  })

  it('accepts only 1–10 whole rounds and requires saving when this is the only change', async () => {
    const wrapper = open()
    await flushPromises()
    for (const value of ['', '0', '1.5', '11']) {
      await wrapper.get('#degrade-rounds').setValue(value)
      expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.invalidRounds')
      expect(wrapper.get(save).attributes('disabled')).toBeDefined()
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    }
    for (const [revision, rounds] of [[5, 1], [6, 10]]) {
      await wrapper.get('#degrade-rounds').setValue(String(rounds))
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
      const expected = { ...policy, confirm_rounds: rounds, revision }
      groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: revision + 1 } })
      await wrapper.get(save).trigger('click')
      await flushPromises()
      expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, expected)
      expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    }
  })

  it('polls without concurrent requests, displays the completed report, and stops polling', async () => {
    let settle!: (state: unknown) => void
    groups.getGroupDegradeCheck.mockResolvedValueOnce(active)
      .mockReturnValueOnce(new Promise(resolve => { settle = resolve }))
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await vi.advanceTimersByTimeAsync(10000)
    expect(groups.getGroupDegradeCheck).toHaveBeenCalledTimes(2)
    settle({
      policy,
      status: {
        running: false, last_run: {
          finished_at: '2026-12-24T12:00:00Z', total: 10, normal: 5, degraded: 1, paused: 1, inconclusive: 1,
          answer_checks: 4, pending: 3,
          degraded_accounts: [{ account_id: 42, account_name: 'test', message: 'Unexpected model', paused: true }]
        }
      },
      interception_stats: { total_accounts: 7, today_accounts: 3 }
    })
    await flushPromises()
    expect(wrapper.text()).toContain('#42 test')
    expect(wrapper.text()).toContain('Unexpected model')
    expect(wrapper.text()).toContain('degradeCheck.answerChecks{"count":4}')
    expect(wrapper.text()).toContain('degradeCheck.pending3')
    expect(wrapper.text()).toContain('"total":7,"today":3')
    expect(wrapper.emitted('completed')).toHaveLength(1)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await vi.advanceTimersByTimeAsync(10000)
    expect(groups.getGroupDegradeCheck).toHaveBeenCalledTimes(2)
  })

  it('requires a fresh read after conflicting changes, with no automatic write retry', async () => {
    groups.runGroupDegradeCheck.mockRejectedValueOnce({ status: 409 })
    const wrapper = open()
    await flushPromises()
    await wrapper.get(run).trigger('click')
    await flushPromises()
    expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.conflict')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, revision: 9 } })
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(groups.runGroupDegradeCheck).toHaveBeenCalledTimes(1)
    await wrapper.get(run).trigger('click')
    expect(groups.runGroupDegradeCheck).toHaveBeenLastCalledWith(1, { include_paused: false, revision: 9 })
  })

  it('ignores late starts from a different group and cancels polls on close', async () => {
    let resolveStart!: (value: unknown) => void
    groups.runGroupDegradeCheck.mockReturnValueOnce(new Promise(resolve => { resolveStart = resolve }))
    const wrapper = open()
    await flushPromises()
    await wrapper.get('section input[type="checkbox"]').setValue(true)
    await wrapper.get(run).trigger('click')
    await wrapper.setProps({ group: group(2) })
    await flushPromises()
    resolveStart(active)
    await vi.advanceTimersByTimeAsync(10000)
    expect(groups.getGroupDegradeCheck.mock.calls).toEqual([[1], [2]])
    await wrapper.get(run).trigger('click')
    await flushPromises()
    expect(groups.runGroupDegradeCheck).toHaveBeenLastCalledWith(2, { include_paused: false, revision: 5 })
    wrapper.unmount()
    await vi.advanceTimersByTimeAsync(10000)
    expect(groups.getGroupDegradeCheck).toHaveBeenCalledTimes(2)
  })
})
