import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import GroupDegradeRecoveryModal from '../GroupDegradeRecoveryModal.vue'

const groups = vi.hoisted(() => ({
  getAll: vi.fn(), getGroupDegradeRecovery: vi.fn(), setGroupDegradeRecovery: vi.fn(), runGroupDegradeRecovery: vi.fn()
}))
vi.mock('@/api/admin', () => ({ adminAPI: { groups } }))
vi.mock('@/api/admin/accounts', () => ({ getAntigravityDefaultModelMapping: vi.fn() }))
vi.mock('@/utils/format', () => ({ formatDateTime: (time: string) => time }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, args?: unknown) => args ? key + JSON.stringify(args) : key })
}))

const policy = {
  revision: 4, checks: ['quick', 'answer'], answer_question: 'bag',
  account_concurrency: 4, parallel_checks: false,
  check_profiles: { answer: { model: 'gpt-6.3-astra', effort: 'high' } }, legacy_group_ids: [1, 3]
}
const old = { account_id: 12, account_name: 'legacy-user', current_group_ids: [8, 9], restore_group_ids: [1, 3], legacy: true }
const moved = { account_id: 11, account_name: 'new-user', current_group_ids: [8], restore_group_ids: [1, 2], legacy: false }
const blocked = { ...moved, account_id: 13, account_name: 'paused-user', blocked: 'manual pause' }
const state = { policy, candidates: [old, moved, blocked], status: { running: false, busy: false } }
const running = { ...state, status: { running: true, busy: false, run_id: 'task' } }
const run = '[data-testid="recovery-run"]'
const save = '[data-testid="recovery-save"]'
const retryOnce = '[data-testid="degrade-answer-retry-once"]'
const legacy = (n: number) => `input[name="recovery-legacy"][value="${n}"]`
const check = (method: string) => `input[name="degrade-mode"][value="${method}"]`

function mountModal(accountId?: number) {
  return mount(GroupDegradeRecoveryModal, {
    props: { groupId: 1, accountId },
    global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } }
  })
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] })
  groups.getAll.mockResolvedValue([1, 2, 3, 8, 9].map(id => ({ id, name: 'Group' + id, platform: 'openai', status: 'active' })))
  groups.getGroupDegradeRecovery.mockResolvedValue(state)
  groups.runGroupDegradeRecovery.mockResolvedValue(running)
})
afterEach(() => { vi.useRealTimers() })

describe('manual recovery', () => {
  it('saves batch concurrency separately and previews the selected execution mode for single-account recovery', async () => {
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({
      ...state, policy: { ...policy, account_concurrency: undefined, parallel_checks: undefined }
    })
    const limit = '[data-testid="degrade-account-concurrency"]'
    const toggle = '[data-testid="degrade-parallel-checks"]'
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[name="recover-account"][value="11"]').setValue(true)
    expect(wrapper.get<HTMLSelectElement>(limit).element.value).toBe('4')
    expect(wrapper.get<HTMLInputElement>(toggle).element.checked).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(limit).setValue('16')
    await wrapper.get(toggle).setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, account_concurrency: 16, parallel_checks: true }
    const saved = { ...state, policy: { ...expected, revision: 5 } }
    groups.setGroupDegradeRecovery.mockResolvedValueOnce(saved)
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeRecovery).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get<HTMLSelectElement>(limit).element.value).toBe('16')
    expect(wrapper.get<HTMLInputElement>(toggle).element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    groups.getGroupDegradeRecovery.mockResolvedValueOnce(saved)
    const single = mountModal(11)
    await flushPromises()
    expect(single.text()).toContain('parallelHint{"count":2}')
    expect(single.find(limit).exists()).toBe(false)
    expect(single.find(toggle).exists()).toBe(false)
    await single.get(run).trigger('click')
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledWith(1, { revision: 5, account_ids: [11] })
  })

  it('saves the recovery methods separately and sends only the selected accounts with their previewed legacy memberships', async () => {
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { revision: 0, checks: ['quick'], legacy_group_ids: [1, 3] } })
    const wrapper = mountModal()
    await flushPromises()
    expect(wrapper.text()).toContain('recovery.prefilled')
    expect(wrapper.find('[data-testid="degrade-verify-answer"]').exists()).toBe(false)
    await wrapper.get('[data-testid="recovery-all"]').setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    expect(wrapper.get('input[name="recover-account"][value="13"]').attributes('disabled')).toBeDefined()
    await wrapper.get(check('dingdong')).setValue(true)
    await wrapper.get(check('answer')).setValue(true)
    await wrapper.get('#degrade-answer-question').setValue('bag')
    await wrapper.get('[data-testid="degrade-effort-answer"]').setValue('high')
    await wrapper.get('[data-testid="degrade-model-dingdong"]').setValue('bad model')
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get('[data-testid="degrade-model-dingdong"]').setValue('provider/gpt-test')
    await wrapper.get(legacy(1)).setValue(false)
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await wrapper.get(legacy(1)).setValue(true)
    const saved = {
      ...policy, revision: 1, legacy_group_ids: [3, 1], checks: ['quick', 'answer', 'dingdong'],
      check_profiles: { ...policy.check_profiles, dingdong: { model: 'provider/gpt-test', effort: 'low' } }
    }
    groups.setGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: saved })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeRecovery).toHaveBeenCalledWith(1, { ...saved, revision: 0 })
    await wrapper.get(run).trigger('click')
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledWith(1, {
      revision: 1, account_ids: [12, 11], legacy_current_groups: { 12: [8, 9] }
    })
  })

  it('saves the retry separately and blocks recovery until the changed policy is saved', async () => {
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[name="recover-account"][value="11"]').setValue(true)
    expect(wrapper.get<HTMLInputElement>(retryOnce).element.checked).toBe(false)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(retryOnce).setValue(true)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    const expected = { ...policy, answer_retry_once: true }
    groups.setGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { ...expected, revision: 5 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeRecovery).toHaveBeenCalledWith(1, expected)
    expect(wrapper.get<HTMLInputElement>(retryOnce).element.checked).toBe(true)
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(check('answer')).setValue(false)
    expect(wrapper.find(retryOnce).exists()).toBe(false)
    const quick = {
      revision: 5, checks: ['quick'], check_profiles: {}, legacy_group_ids: [1, 3],
      account_concurrency: 4, parallel_checks: false
    }
    groups.setGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { ...quick, revision: 6 } })
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeRecovery.mock.calls[1][1]).toStrictEqual(quick)
  })

  it('saves date retries alongside answer retries and previews the saved count on the single-account page', async () => {
    const dateRetry = '[data-testid="degrade-date-retry"]'
    const dateRetries = '[data-testid="degrade-date-retries"]'
    const wrapper = mountModal()
    await flushPromises()
    await wrapper.get('input[name="recover-account"][value="11"]').setValue(true)
    await wrapper.get(retryOnce).setValue(true)
    await wrapper.get(check('knowledge_date')).setValue(true)
    await wrapper.get(dateRetry).setValue(true)
    await wrapper.get(dateRetries).setValue('2')
    await wrapper.get('[data-testid="degrade-effort-knowledge_date"]').setValue('max')
    const expected = {
      ...policy, checks: [...policy.checks, 'knowledge_date'], answer_retry_once: true, knowledge_date_retries: 2,
      check_profiles: { ...policy.check_profiles, knowledge_date: { model: 'gpt-6.3-astra', effort: 'max' } }
    }
    const saved = { ...state, policy: { ...expected, revision: 5 } }
    groups.setGroupDegradeRecovery.mockResolvedValueOnce(saved)
    await wrapper.get(save).trigger('click')
    await flushPromises()
    expect(groups.setGroupDegradeRecovery.mock.calls[0][1]).toStrictEqual(expected)
    expect(wrapper.get<HTMLSelectElement>(dateRetries).element.value).toBe('2')
    expect(wrapper.get(run).attributes('disabled')).toBeUndefined()
    await wrapper.get(dateRetries).setValue('1')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    groups.getGroupDegradeRecovery.mockResolvedValueOnce(saved)
    const single = mountModal(11)
    await flushPromises()
    expect(single.find(dateRetry).exists()).toBe(false)
    expect(single.text()).toContain('gpt-6.3-astra · max')
    expect(single.text()).toContain('knowledgeDateRetrySummary{"count":2}')
    await single.get(run).trigger('click')
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledWith(1, { revision: 5, account_ids: [11] })
  })

  it('uses the saved settings read-only for just the requested legacy account and refreshes after completion', async () => {
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { ...policy, answer_retry_once: true } })
    const wrapper = mountModal(12)
    await flushPromises()
    expect(wrapper.find(save).exists()).toBe(false)
    expect(wrapper.find(check('quick')).exists()).toBe(false)
    expect(wrapper.find(retryOnce).exists()).toBe(false)
    expect(wrapper.text()).toContain('degradeCheck.answerRetryOnce (max)')
    expect(wrapper.text()).toContain('gpt-6.3-astra · high')
    expect(wrapper.text()).toContain('legacy-user')
    expect(wrapper.text()).toContain('Group3')
    expect(wrapper.text()).not.toContain('new-user')
    await wrapper.get(run).trigger('click')
    await flushPromises()
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledWith(1, {
      revision: 4, account_ids: [12], legacy_current_groups: { 12: [8, 9] }
    })
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({
      ...state, candidates: [moved], status: { running: false, last_run: {
        finished_at: '2026-12-28T12:00:00Z', items: [{ account_id: 12, status: 'restored', message: 'done' }]
      } }
    })
    await vi.advanceTimersByTimeAsync(2600)
    await flushPromises()
    expect(wrapper.text()).toContain('recovery.restored')
    expect(wrapper.emitted('completed')).toHaveLength(1)
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
  })

  it('does not run with missing settings, missing legacy targets or manual pauses', async () => {
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { ...policy, revision: 0 } })
    const first = mountModal(11)
    await flushPromises()
    expect(first.text()).toContain('recovery.configure')
    expect(first.get(run).attributes('disabled')).toBeDefined()
    groups.getGroupDegradeRecovery.mockResolvedValueOnce({ ...state, policy: { ...policy, legacy_group_ids: [] } })
    const second = mountModal(12)
    const third = mountModal(13)
    await flushPromises()
    expect(second.text()).toContain('recovery.noLegacy')
    expect(third.text()).toContain('manual pause')
    expect(second.get(run).attributes('disabled')).toBeDefined()
    expect(third.get(run).attributes('disabled')).toBeDefined()
    expect(groups.runGroupDegradeRecovery).not.toHaveBeenCalled()
  })

  it('blocks stale single-account previews without replaying a POST', async () => {
    groups.runGroupDegradeRecovery.mockRejectedValueOnce({ status: 409 })
    const wrapper = mountModal(11)
    await flushPromises()
    await wrapper.get(run).trigger('click')
    await flushPromises()
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledWith(1, { revision: 4, account_ids: [11] })
    expect(wrapper.text()).toContain('degradeCheck.conflict')
    expect(wrapper.get(run).attributes('disabled')).toBeDefined()
    await vi.advanceTimersByTimeAsync(5000)
    expect(groups.runGroupDegradeRecovery).toHaveBeenCalledTimes(1)
  })
})
