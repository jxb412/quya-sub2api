import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminGroup } from '@/types'
import zh from '@/i18n/locales/zh/admin/overview'
import en from '@/i18n/locales/en/admin/overview'
import GroupDegradeCheckModal from '../GroupDegradeCheckModal.vue'

const groups = vi.hoisted(() => ({
  getAll: vi.fn(),
  getGroupDegradeCheck: vi.fn(),
  setGroupDegradeCheck: vi.fn(),
  runGroupDegradeCheck: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups } }))
vi.mock('@/api/admin/accounts', () => ({ getAntigravityDefaultModelMapping: vi.fn() }))
vi.mock('@/utils/format', () => ({ formatDateTime: (time: string) => time }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, args?: unknown) => args ? key + JSON.stringify(args) : key })
}))

const policy = {
  enabled: true, mode: 'quick', confirm_rounds: 2,
  account_concurrency: 4, parallel_checks: false,
  interval_minutes: 0, auto_pause: false, recheck_minutes: 0, verify_answer: false, revision: 5,
  enable_sync_on_reassign: false
}
const idle = { policy, status: { running: false } }
const active = { policy, status: { running: true } }
const group = (id: number) => ({ id, name: 'group-' + id, platform: 'openai' }) as AdminGroup
const run = '[data-testid="degrade-run"]'
const save = '[data-testid="degrade-save"]'
const reassign = 'input[name="degrade-action"][value="reassign"]'
const enableSync = '[data-testid="degrade-enable-sync-on-reassign"]'
const recheck = '[data-testid="degrade-recheck"]'
const minutes = '#degrade-recheck-minutes'
const picker = '[data-testid="degrade-targets"]'
const question = '#degrade-answer-question'
const method = (name: string) => `input[name="degrade-mode"][value="${name}"]`
const accountConcurrency = '[data-testid="degrade-account-concurrency"]'
const parallelChecks = '[data-testid="degrade-parallel-checks"]'
const verifyAnswer = '[data-testid="degrade-verify-answer"]'
const retryOnce = '[data-testid="degrade-answer-retry-once"]'
const dateRetry = '[data-testid="degrade-date-retry"]'
const dateRetries = '[data-testid="degrade-date-retries"]'
const profiles = '[data-testid="degrade-check-profiles"]'
const model = (name: string) => `[data-testid="degrade-model-${name}"]`
const effort = (name: string) => `[data-testid="degrade-effort-${name}"]`
const reset = (name: string) => `[data-testid="degrade-reset-${name}"]`
const destination = (id: number) => ({ ...group(id), status: 'active' })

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
  groups.getAll.mockResolvedValue([destination(2), destination(3)])
  groups.runGroupDegradeCheck.mockResolvedValue(active)
})
afterEach(() => { vi.useRealTimers() })

describe('group downgrade checks', () => {
  it('defaults legacy checks to four accounts and only runs a changed limit after saving', async () => {
    const legacy = { ...policy, account_concurrency: undefined, parallel_checks: undefined, verify_answer: true }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: legacy })
    const wrapper = open()
    await flushPromises()
    const limit = wrapper.get<HTMLSelectElement>(accountConcurrency)
    expect(limit.element.value).toBe('4')
    expect(limit.findAll('option').map(option => option.text())).toEqual(['4', '8', '16', '32'])
    expect(wrapper.get<HTMLInputElement>(parallelChecks).element.checked).toBe(false)
    expect(wrapper.get(parallelChecks).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await limit.setValue('8')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, account_concurrency: 8, verify_answer: true }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(limit.element.value).toBe('8')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
  })

  it('persists parallel checks for multiple methods and clears the switch on saving just one', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, mode: 'both', account_concurrency: 0 } })
    const wrapper = open()
    await flushPromises()
    const toggle = wrapper.get<HTMLInputElement>(parallelChecks)
    expect(wrapper.get<HTMLSelectElement>(accountConcurrency).element.value).toBe('4')
    expect(toggle.element.checked).toBe(false)
    await toggle.setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    expect(wrapper.get('#degrade-parallel-hint').text()).toContain('parallelHint{"count":2}')
    await wrapper.get(accountConcurrency).setValue('32')
    const enabled = { ...policy, mode: 'both', account_concurrency: 32, parallel_checks: true }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...enabled, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, enabled)
    expect(toggle.element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(method('answer')).setValue(false)
    expect(toggle.element.checked).toBe(false)
    expect(toggle.attributes('disabled')).toBeDefined()
    await wrapper.get(accountConcurrency).setValue('4')
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, revision: 7 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, { ...policy, revision: 6 })
    await wrapper.get(method('answer')).setValue(true)
    expect(toggle.element.checked).toBe(false)
  })

  it('keeps rechecks opt-in for legacy policies and validates separate minutes even with manual-only checks', async () => {
    const legacy = { ...policy, auto_pause: true, recheck_minutes: undefined }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: legacy })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(recheck).element.checked).toBe(false)
    expect(wrapper.find(minutes).exists()).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(recheck).setValue(true)
    expect(wrapper.get<HTMLInputElement>(minutes).element.value).toBe('30')
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    for (const n of ['0', '-1', '0.5', '1441', '']) {
      await wrapper.get(minutes).setValue(n)
      expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.invalidRecheck')
      expect(wrapper.get(save).attributes('disabled')).toBeDefined()
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    }
    for (const [revision, n] of [[5, 1], [6, 1440], [7, 0]]) {
      if (n) await wrapper.get(minutes).setValue(String(n))
      else await wrapper.get(recheck).setValue(false)
      const expected = { ...policy, auto_pause: true, revision, recheck_minutes: n }
      groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: revision + 1 } })
      await wrapper.get(save).trigger('click')
      await flushPromises()
      expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, expected)
      expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    }
    expect(wrapper.find(minutes).exists()).toBe(false)
  })

  it.each(['mark', 'reassign'])('clears saved recheck minutes when changing the action to %s', async action => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, auto_pause: true, recheck_minutes: 45 } })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(minutes).element.value).toBe('45')
    await wrapper.get('input[name="degrade-action"][value="' + action + '"]').setValue()
    await flushPromises()
    expect(wrapper.find(recheck).exists()).toBe(false)
    expect(wrapper.find(minutes).exists()).toBe(false)
    if (action === 'reassign') await wrapper.get(picker + ' input[value="2"]').setValue(true)
    const expected = action === 'reassign' ? { ...policy, reassign_group_ids: [2] } : policy
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
  })

  it('keeps the recheck summary and schedule separate from the ordinary report', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({
      policy: { ...policy, auto_pause: true, recheck_minutes: 30 },
      status: {
        running: false,
        last_run: { finished_at: '2026-12-25T10:00:00Z', total: 9, paused: 5 },
        next_recheck_at: '2026-12-25T11:00:00Z',
        last_recheck: { trigger: 'recheck', finished_at: '2026-12-25T10:30:00Z', total: 5, resumed: 3, waiting: 2 }
      }
    })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.text()).toContain('degradeCheck.finished{"time":"2026-12-25T10:00:00Z"}')
    expect(wrapper.text()).toContain('degradeCheck.noSchedule')
    const report = wrapper.get('[data-testid="degrade-recheck-status"]')
    expect(report.text()).toContain('degradeCheck.nextRecheck{"time":"2026-12-25T11:00:00Z"}')
    expect(report.text()).toContain('degradeCheck.lastRecheck{"time":"2026-12-25T10:30:00Z"}')
    expect(report.text()).toContain('degradeCheck.resumed{"count":3}')
    expect(report.text()).toContain('degradeCheck.waiting{"count":2}')
    await wrapper.setProps({ group: group(2) })
    await flushPromises()
    expect(wrapper.find('[data-testid="degrade-recheck-status"]').exists()).toBe(false)
    expect(wrapper.find(recheck).exists()).toBe(false)
  })

  it('keeps legacy reassignment opt-in and requires saving before running with a changed sync policy', async () => {
    const legacy = { ...policy, reassign_group_ids: [2, 3], enable_sync_on_reassign: undefined }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: legacy })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(enableSync).element.checked).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    for (const [revision, enabled] of [[5, true], [6, false]] as const) {
      await wrapper.get(enableSync).setValue(enabled)
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
      const expected = { ...legacy, revision, enable_sync_on_reassign: enabled }
      groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: revision + 1 } })
      await wrapper.get(save).trigger('click')
      await flushPromises()
      expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, expected)
      expect(wrapper.get<HTMLInputElement>(enableSync).element.checked).toBe(enabled)
      expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    }
  })

  it.each(['mark', 'pause'])('clears the sync override on switching to %s, even before saving', async action => {
    const enabled = { ...policy, reassign_group_ids: [2], enable_sync_on_reassign: true }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: enabled })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(enableSync).element.checked).toBe(true)
    const other = wrapper.get('input[name="degrade-action"][value="' + action + '"]')
    await other.setValue()
    expect(wrapper.find(enableSync).exists()).toBe(false)
    await wrapper.get(reassign).setValue()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(enableSync).element.checked).toBe(false)
    await other.setValue()
    const expected = { ...policy, auto_pause: action === 'pause', reassign_group_ids: [] }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
  })

  it('loads only other active OpenAI groups on demand and saves multiple filtered selections instead of pausing', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, auto_pause: true } })
    groups.getAll.mockResolvedValueOnce([
      destination(1), { ...destination(2), name: 'Fresh' }, destination(3),
      { ...destination(4), status: 'inactive' }, { ...destination(5), platform: 'gemini' }
    ])
    const wrapper = open()
    await flushPromises()
    expect(groups.getAll).not.toHaveBeenCalled()
    expect(wrapper.get<HTMLInputElement>(reassign).element.checked).toBe(false)
    await wrapper.get(reassign).setValue()
    await flushPromises()
    expect(groups.getAll).toHaveBeenCalledWith('openai')
    const panel = wrapper.get(picker)
    expect(panel.findAll('input[type="checkbox"]').map(el => el.attributes('value'))).toEqual(['2', '3'])
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await panel.get('input[type="search"]').setValue('fresh')
    expect(panel.findAll('input[type="checkbox"]')).toHaveLength(1)
    await panel.get('input[value="2"]').setValue(true)
    await panel.get('input[type="search"]').setValue('#3')
    expect(panel.findAll('input[type="checkbox"]')).toHaveLength(1)
    await panel.get('input[value="3"]').setValue(true)
    const expected = { ...policy, reassign_group_ids: [2, 3] }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get('input[name="degrade-action"][value="pause"]').setValue()
    expect(wrapper.find(picker).exists()).toBe(false)
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, auto_pause: true, revision: 7 } })
    await wrapper.get(save).trigger('click')
    expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1,
      { ...policy, auto_pause: true, reassign_group_ids: [], revision: 6 })
  })

  it('prevents checks with unverified or stale destinations until administrators explicitly remove them', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, reassign_group_ids: [2, 4] } })
    groups.getAll.mockRejectedValueOnce(new Error('unavailable'))
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(reassign).element.checked).toBe(true)
    expect(wrapper.get(picker).text()).toContain('degradeCheck.targetsFailed')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await wrapper.get(picker + ' button').trigger('click')
    await flushPromises()
    expect(wrapper.get(picker).text()).toContain('degradeCheck.invalidTargets')
    expect(wrapper.get(picker + ' [role="alert"] button').text()).toContain('#4')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await wrapper.get('#degrade-interval').setValue('5')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get(picker + ' [role="alert"] button').trigger('click')
    const expected = { ...policy, interval_minutes: 5, reassign_group_ids: [2] }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
  })

  it('keeps the draft editable on reassignment loops and catches targets disabled during editing', async () => {
    const wrapper = open()
    await flushPromises()
    await wrapper.get(reassign).setValue()
    await flushPromises()
    await wrapper.get(picker + ' input[value="2"]').setValue(true)
    groups.setGroupDegradeCheck.mockRejectedValueOnce({ status: 400, reason: 'GROUP_DEGRADE_CYCLE' })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(wrapper.get(picker).text()).toContain('degradeCheck.targetCycle')
    expect(wrapper.get<HTMLInputElement>(picker + ' input[value="2"]').element.checked).toBe(true)
    await wrapper.get(picker + ' input[value="2"]').setValue(false)
    await wrapper.get(picker + ' input[value="3"]').setValue(true)
    expect(wrapper.get(picker).text()).not.toContain('degradeCheck.targetCycle')
    groups.setGroupDegradeCheck.mockRejectedValueOnce({ status: 400, reason: 'GROUP_DEGRADE_TARGETS' })
    groups.getAll.mockResolvedValueOnce([destination(2)])
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(wrapper.get(picker).text()).toContain('degradeCheck.targetsChanged')
    expect(wrapper.get(picker).text()).toContain('#3 ×')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledTimes(2)
  })

  it('caps selections at 50 while allowing removal or switching back to mark-only', async () => {
    const candidates = Array.from({ length: 51 }, (_, i) => destination(i + 2))
    groups.getGroupDegradeCheck.mockResolvedValueOnce({
      ...idle, policy: { ...policy, reassign_group_ids: candidates.slice(0, 49).map(item => item.id) }
    })
    groups.getAll.mockResolvedValueOnce(candidates)
    const wrapper = open()
    await flushPromises()
    await wrapper.get(picker + ' input[value="51"]').setValue(true)
    expect(wrapper.get(picker + ' input[value="52"]').attributes('disabled')).toBeDefined()
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    await wrapper.get(picker + ' input[value="2"]').setValue(false)
    expect(wrapper.get(picker + ' input[value="52"]').attributes('disabled')).toBeUndefined()
    await wrapper.get('input[name="degrade-action"][value="mark"]').setValue()
    groups.setGroupDegradeCheck.mockResolvedValueOnce(idle)
    await wrapper.get(save).trigger('click')
    expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, { ...policy, reassign_group_ids: [] })
  })

  it('ignores a stale destination response after changing source groups and distinguishes previous results', async () => {
    let resolve!: (value: AdminGroup[]) => void
    groups.getAll.mockReturnValueOnce(new Promise(done => { resolve = done }))
    const wrapper = open()
    await flushPromises()
    await wrapper.get(reassign).setValue()
    groups.getGroupDegradeCheck.mockResolvedValueOnce({
      policy: { ...policy, reassign_group_ids: [3] },
      status: {
        running: false, last_run: {
          reassigned: 1, reassign_failed: 2, reassign_group_ids: [4, 5], enable_sync_on_reassign: true,
          degraded_accounts: [
            { account_id: 71, account_name: 'test', reassigned: true, message: 'Mismatch' },
            { account_id: 72, account_name: 'test-2', reassign_failed: true, message: 'Mismatch' }
          ]
        }
      }
    })
    await wrapper.setProps({ group: group(2) })
    await flushPromises()
    resolve([destination(9)])
    await flushPromises()
    expect(wrapper.get(picker).find('input[value="9"]').exists()).toBe(false)
    expect(wrapper.get<HTMLInputElement>(picker + ' input[value="3"]').element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    expect(wrapper.get('section').text()).toContain('degradeCheck.reassignedCount{"count":1}')
    expect(wrapper.get('section').text()).toContain('#4, #5')
    expect(wrapper.get('section').text()).toContain('degradeCheck.enableSyncOnReassign')
    expect(wrapper.get<HTMLInputElement>(enableSync).element.checked).toBe(false)
    expect(wrapper.get('section li').text()).toContain('degradeCheck.reassigned')
    expect(wrapper.get('section li:last-child').text()).toContain('degradeCheck.moveFailed')
    expect(wrapper.get('section [role="alert"]').text()).toContain('degradeCheck.reassignFailed{"count":2}')
  })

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

  it('saves both methods without the conditional verification flag and keeps the pause policy', async () => {
    const paused = { ...policy, verify_answer: true, auto_pause: true, recheck_minutes: 15 }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: paused })
    const wrapper = open()
    await flushPromises()
    const quick = wrapper.get<HTMLInputElement>('input[value="quick"]')
    const answer = wrapper.get<HTMLInputElement>('input[value="answer"]')
    expect(quick.element.closest('label')?.textContent).toContain('gpt-6.2-astra')
    expect(answer.element.closest('label')?.textContent).toContain('gpt-6.3-astra · low')
    expect(wrapper.text()).toContain('degradeCheck.verifyAnswer{"model":"gpt-6.3-astra · low"}')
    expect(quick.element.checked).toBe(true)
    expect(answer.element.checked).toBe(false)
    await answer.setValue(true)
    expect(wrapper.find('[data-testid="degrade-verify-answer"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('degradeCheck.bothHint')
    expect(wrapper.text()).toContain('degradeCheck.questionRules')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...paused, mode: 'both', verify_answer: false }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(quick.element.checked).toBe(true)
    expect(answer.element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await answer.setValue(false)
    expect(wrapper.get<HTMLInputElement>('[data-testid="degrade-verify-answer"]').element.checked).toBe(false)
    expect(wrapper.text()).toContain('degradeCheck.quickHint')
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
  })

  it('requires at least one method and can switch to questions only without retaining verification', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, verify_answer: true } })
    const wrapper = open()
    await flushPromises()
    await wrapper.get('input[value="quick"]').setValue(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.selectMethod')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await wrapper.get('input[value="answer"]').setValue(true)
    expect(wrapper.find('[data-testid="degrade-verify-answer"]').exists()).toBe(false)
    expect(wrapper.text()).toContain('degradeCheck.answerHint')
    expect(wrapper.text()).toContain('degradeCheck.questionRules')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, mode: 'answer', verify_answer: false }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get('input[value="quick"]').setValue(true)
    expect(wrapper.text()).toContain('degradeCheck.bothHint')
    expect(wrapper.find('[data-testid="degrade-verify-answer"]').exists()).toBe(false)
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
  })

  it('restores the conditional verification choice after temporarily adding a check', async () => {
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, verify_answer: true } })
    const wrapper = open()
    await flushPromises()
    await wrapper.get(method('answer')).setValue(true)
    await wrapper.get(question).setValue('bag')
    await wrapper.get(retryOnce).setValue(true)
    await wrapper.get(method('answer')).setValue(false)
    expect(wrapper.find(question).exists()).toBe(false)
    expect(wrapper.find(retryOnce).exists()).toBe(false)
    expect(wrapper.text()).not.toContain('degradeCheck.answerRetryRules')
    expect(wrapper.get<HTMLInputElement>(verifyAnswer).element.checked).toBe(true)
    expect(wrapper.text()).toContain('degradeCheck.questionRules')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(verifyAnswer).setValue(false)
    await wrapper.get(method('dingdong')).setValue(true)
    await wrapper.get(method('dingdong')).setValue(false)
    expect(wrapper.get<HTMLInputElement>(verifyAnswer).element.checked).toBe(false)
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
  })

  it('opts into a same-question retry for random questions and returns to the legacy mode when disabled', async () => {
    const original = { ...policy, mode: 'both' }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: original })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(retryOnce).element.checked).toBe(false)
    await wrapper.get(retryOnce).setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    expect(wrapper.get('#degrade-answer-rules').text()).toContain('degradeCheck.answerRetryRules')
    const enabled = { ...policy, mode: 'custom', checks: ['quick', 'answer'], answer_retry_once: true }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...enabled, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(enabled)
    expect(wrapper.get<HTMLInputElement>(retryOnce).element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(retryOnce).setValue(false)
    expect(wrapper.get('#degrade-answer-rules').text()).toContain('degradeCheck.questionRules')
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...original, revision: 7 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual({ ...original, revision: 6 })
  })

  it('keeps the initial effort and drops same-question retries when removing independent answers', async () => {
    const configured = {
      ...policy, mode: 'profiled', checks: ['quick', 'answer'], answer_question: 'bag', answer_retry_once: true,
      check_profiles: { answer: { model: 'gpt-6.3-astra', effort: 'xhigh' } }
    }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: configured })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(retryOnce).element.checked).toBe(true)
    expect(wrapper.get<HTMLSelectElement>(effort('answer')).element.value).toBe('xhigh')
    expect(wrapper.get('#degrade-answer-rules').text()).toContain('degradeCheck.answerRetryRules')
    await wrapper.get(method('answer')).setValue(false)
    expect(wrapper.find(retryOnce).exists()).toBe(false)
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...policy, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(policy)
  })

  it.each(['arithmetic', 'bag'])('saves a single fixed %s question and returns to the legacy random mode', async choice => {
    const wrapper = open()
    await flushPromises()
    await wrapper.get(method('quick')).setValue(false)
    await wrapper.get(method('answer')).setValue(true)
    expect(wrapper.get<HTMLSelectElement>(question).element.value).toBe('random')
    await wrapper.get(question).setValue(choice)
    expect(wrapper.text()).toContain('degradeCheck.fixedQuestionRules')
    expect(wrapper.text()).not.toContain('degradeCheck.questionRules')
    const expected = { ...policy, mode: 'custom', checks: ['answer'], answer_question: choice }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck).toHaveBeenLastCalledWith(1, expected)
    expect(wrapper.get<HTMLSelectElement>(question).element.value).toBe(choice)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(question).setValue('random')
    const random = { ...policy, revision: 6, mode: 'answer' }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...random, revision: 7 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls.at(-1)?.[1]).toStrictEqual(random)
  })

  it.each([
    ['knowledge_date', 'knowledgeDateHint', 'xhigh'],
    ['dingdong', 'dingdongHint', 'low']
  ])('supports %s alone and hides unselected question rules', async (name, hint, effort) => {
    const wrapper = open()
    await flushPromises()
    const input = wrapper.get<HTMLInputElement>(method(name))
    expect(input.element.closest('label')?.textContent).toContain(`gpt-6.3-astra · ${effort}`)
    await input.setValue(true)
    await wrapper.get(method('quick')).setValue(false)
    expect(wrapper.text()).toContain('degradeCheck.' + hint)
    expect(wrapper.text()).not.toContain('degradeCheck.questionRules')
    expect(wrapper.find(question).exists()).toBe(false)
    expect(wrapper.find(verifyAnswer).exists()).toBe(false)
    const expected = { ...policy, mode: 'custom', checks: [name] }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
    expect(input.element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await input.setValue(false)
    expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.selectMethod')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
  })

  it('opts into extra date checks, counts the initial question separately, and clears retries when disabled', async () => {
    const original = { ...policy, mode: 'custom', checks: ['knowledge_date'] }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: original })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(dateRetry).element.checked).toBe(false)
    expect(wrapper.find(dateRetries).exists()).toBe(false)
    await wrapper.get(dateRetry).setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    expect(wrapper.get<HTMLSelectElement>(dateRetries).element.value).toBe('1')
    expect(wrapper.get(dateRetries).findAll('option').map(o => o.text())).toEqual(['1', '2', '3'])
    await wrapper.get(dateRetries).setValue('3')
    expect(wrapper.get('#degrade-date-rules').text()).toContain('knowledgeDateRetryRules{"total":4}')
    expect(wrapper.text()).not.toContain('degradeCheck.knowledgeDateHint')
    const enabled = { ...original, knowledge_date_retries: 3 }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...enabled, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(enabled)
    expect(wrapper.get<HTMLSelectElement>(dateRetries).element.value).toBe('3')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(dateRetry).setValue(false)
    expect(wrapper.get('#degrade-date-rules').text()).toContain('knowledgeDateHint')
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...original, revision: 7 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual({ ...original, revision: 6 })
  })

  it('drops unselected date options without disturbing answer retries or blocking runs on an unchanged policy', async () => {
    const source = {
      ...policy, mode: 'profiled', checks: ['answer'], answer_retry_once: true,
      check_profiles: { answer: { model: 'gpt-6.3-astra', effort: 'xhigh' } }
    }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: source })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.find(dateRetry).exists()).toBe(false)
    await wrapper.get(method('knowledge_date')).setValue(true)
    await wrapper.get(dateRetry).setValue(true)
    await wrapper.get(method('knowledge_date')).setValue(false)
    expect(wrapper.find(dateRetries).exists()).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(question).setValue('bag')
    const expected = { ...source, answer_question: 'bag' }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
  })

  it('saves a stable four-check selection and drops a hidden fixed question without changing reassignment', async () => {
    const source = { ...policy, verify_answer: true, reassign_group_ids: [2], enable_sync_on_reassign: true }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: source })
    const wrapper = open()
    await flushPromises()
    for (const name of ['dingdong', 'answer', 'knowledge_date']) await wrapper.get(method(name)).setValue(true)
    await wrapper.get(question).setValue('bag')
    const checks = ['quick', 'answer', 'knowledge_date', 'dingdong']
    const expected = { ...source, mode: 'custom', checks, answer_question: 'bag', verify_answer: false }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
    for (const name of checks) expect(wrapper.get<HTMLInputElement>(method(name)).element.checked).toBe(true)
    expect(wrapper.text()).toContain('degradeCheck.bothHint')
    expect(wrapper.text()).toContain('degradeCheck.knowledgeDateHint')
    expect(wrapper.text()).toContain('degradeCheck.dingdongHint')
    await wrapper.get(method('quick')).setValue(false)
    await wrapper.get(method('quick')).setValue(true)
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(method('answer')).setValue(false)
    const next = { ...source, mode: 'custom', checks: ['quick', 'knowledge_date', 'dingdong'], verify_answer: false, revision: 6 }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...next, revision: 7 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual(next)
  })

  it('saves distinct profiles in check order, leaves quick fixed and only sends overrides', async () => {
    const source = { ...policy, reassign_group_ids: [2], enable_sync_on_reassign: true }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: source })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.find(profiles).exists()).toBe(false)
    for (const name of ['dingdong', 'knowledge_date', 'answer']) await wrapper.get(method(name)).setValue(true)
    expect(wrapper.get(method('quick')).element.closest('label')?.textContent).toContain('gpt-6.2-astra · minimal')
    expect(wrapper.find(model('quick')).exists()).toBe(false)
    expect(wrapper.find(effort('quick')).exists()).toBe(false)
    expect(wrapper.get(profiles).findAll('select')).toHaveLength(3)
    expect(wrapper.get(effort('answer')).findAll('option').map(option => option.text()))
      .toEqual(['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max'])
    expect(wrapper.get<HTMLInputElement>(model('answer')).element.value).toBe('gpt-6.3-astra')
    expect(wrapper.get<HTMLSelectElement>(effort('knowledge_date')).element.value).toBe('xhigh')
    expect(wrapper.get<HTMLSelectElement>(effort('dingdong')).element.value).toBe('low')
    const list = wrapper.get(model('answer')).attributes('list')
    expect(wrapper.get('#' + list).find('option[value="gpt-6.1-sol"]').exists()).toBe(true)
    await wrapper.get(question).setValue('bag')
    await wrapper.get(model('answer')).setValue('  provider/Model_A:2.1-x  ')
    await wrapper.get(effort('knowledge_date')).setValue('max')
    await wrapper.get(model('dingdong')).setValue('gpt-6.1-sol')
    await wrapper.get(effort('dingdong')).setValue('none')
    await wrapper.get(reset('dingdong')).trigger('click')
    expect(wrapper.get<HTMLInputElement>(model('dingdong')).element.value).toBe('gpt-6.3-astra')
    expect(wrapper.get<HTMLSelectElement>(effort('dingdong')).element.value).toBe('low')
    const expected = {
      ...source, mode: 'profiled', checks: ['quick', 'answer', 'knowledge_date', 'dingdong'], answer_question: 'bag',
      check_profiles: {
        answer: { model: 'provider/Model_A:2.1-x', effort: 'low' },
        knowledge_date: { model: 'gpt-6.3-astra', effort: 'max' }
      }
    }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
    expect(wrapper.get<HTMLSelectElement>(question).element.value).toBe('bag')
    expect(wrapper.get(method('answer')).element.closest('label')?.textContent).toContain('provider/Model_A:2.1-x · low')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get(reset('answer')).trigger('click')
    await wrapper.get(reset('knowledge_date')).trigger('click')
    const legacy = { ...source, mode: 'custom', revision: 6, checks: expected.checks, answer_question: 'bag' }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...legacy, revision: 7 } })
    await wrapper.get(save).trigger('click')
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual(legacy)
  })

  it('uses only the answer profile for conditional verification and removes it when verification is disabled', async () => {
    const source = { ...policy, auto_pause: true, recheck_minutes: 30 }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: source })
    const wrapper = open()
    await flushPromises()
    await wrapper.get(verifyAnswer).setValue(true)
    expect(wrapper.get(profiles).text()).toContain('degradeCheck.profileVerify')
    expect(wrapper.find(question).exists()).toBe(false)
    await wrapper.get(effort('answer')).setValue('high')
    await wrapper.get(method('answer')).setValue(true)
    expect(wrapper.get(profiles).text()).not.toContain('degradeCheck.profileVerify')
    await wrapper.get(question).setValue('arithmetic')
    await wrapper.get(method('answer')).setValue(false)
    expect(wrapper.text()).toContain('degradeCheck.verifyAnswer{"model":"gpt-6.3-astra · high"}')
    const expected = {
      ...source, mode: 'profiled', checks: ['quick'], verify_answer: true,
      check_profiles: { answer: { model: 'gpt-6.3-astra', effort: 'high' } }
    }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
    expect(wrapper.get<HTMLInputElement>(verifyAnswer).element.checked).toBe(true)
    expect(wrapper.get<HTMLSelectElement>(effort('answer')).element.value).toBe('high')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(verifyAnswer).setValue(false)
    expect(wrapper.find(profiles).exists()).toBe(false)
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...source, revision: 7 } })
    await wrapper.get(save).trigger('click')
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual({ ...source, revision: 6 })
  })

  it('validates only active model names, preserves temporary edits, and drops deselected profiles', async () => {
    const source = { ...policy, mode: 'answer' }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: source })
    const wrapper = open()
    await flushPromises()
    const input = wrapper.get(model('answer'))
    await input.setValue('  gpt-6.3-astra  ')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    for (const name of ['', '  ', 'a b', '模型', '/bad', 'x?y', 'x'.repeat(129)]) {
      await input.setValue(name)
      expect(wrapper.get('[role="alert"]').text()).toContain('degradeCheck.profileInvalidModel')
      expect(wrapper.get(save).attributes('disabled')).toBeDefined()
      expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    }
    await wrapper.get(reset('answer')).trigger('click')
    await wrapper.get(method('dingdong')).setValue(true)
    await wrapper.get(model('dingdong')).setValue('bad model')
    await wrapper.get(method('dingdong')).setValue(false)
    expect(wrapper.find('[role="alert"]').exists()).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(method('dingdong')).setValue(true)
    expect(wrapper.get<HTMLInputElement>(model('dingdong')).element.value).toBe('bad model')
    await wrapper.get(method('dingdong')).setValue(false)
    const name = '1' + 'a'.repeat(127)
    await input.setValue(name)
    const expected = {
      ...source, mode: 'profiled', checks: ['answer'],
      check_profiles: { answer: { model: name, effort: 'low' } }
    }
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...expected, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeCheck.mock.calls[0][1]).toStrictEqual(expected)
    await wrapper.get(reset('answer')).trigger('click')
    groups.setGroupDegradeCheck.mockResolvedValueOnce({ ...idle, policy: { ...source, revision: 7 } })
    await wrapper.get(save).trigger('click')
    expect(groups.setGroupDegradeCheck.mock.calls[1][1]).toStrictEqual({ ...source, revision: 6 })
  })

  it('locks active profile controls during checks and discards them on switching groups', async () => {
    const source = {
      ...policy, mode: 'profiled', checks: ['dingdong'],
      check_profiles: { dingdong: { model: 'gpt-6.1-sol', effort: 'none' } }
    }
    groups.getGroupDegradeCheck.mockResolvedValueOnce({ ...active, policy: source })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(model('dingdong')).element.value).toBe('gpt-6.1-sol')
    for (const control of [model, effort, reset]) {
      expect(wrapper.get(control('dingdong')).element.closest('fieldset:disabled')).not.toBeNull()
    }
    await wrapper.setProps({ group: group(2) })
    await flushPromises()
    expect(wrapper.find(profiles).exists()).toBe(false)
    await wrapper.get(method('dingdong')).setValue(true)
    expect(wrapper.get<HTMLInputElement>(model('dingdong')).element.value).toBe('gpt-6.3-astra')
    expect(wrapper.get<HTMLSelectElement>(effort('dingdong')).element.value).toBe('low')
  })

  it('describes the exact year and single-character checks in both locales', () => {
    for (const locale of [zh, en]) {
      const texts = locale.groups.degradeCheck
      expect(texts.knowledgeDateHint).toMatch(/你的知识库日期快速回答 不要查询资料.*2024.*2025/)
      expect(texts.knowledgeDateRetryRules).toMatch(/你的知识库日期快速回答 不要查询资料.*2024.*2025.*\{total\}/)
      expect(texts.dingdongHint).toMatch(/叮咚鸡.*“狗”/)
    }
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
