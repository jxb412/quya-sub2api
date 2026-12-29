import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount } from '@vue/test-utils'
import type { AdminGroup } from '@/types'
import GroupVideoReadModal from '../GroupVideoReadModal.vue'

const groups = vi.hoisted(() => ({ getGroupVideoRead: vi.fn(), setGroupVideoRead: vi.fn() }))
const showSuccess = vi.hoisted(() => vi.fn())
vi.mock('@/api/admin', () => ({ adminAPI: { groups } }))
vi.mock('@/stores/app', () => ({ useAppStore: () => ({ showSuccess }) }))
vi.mock('vue-i18n', () => ({
  useI18n: () => ({ t: (key: string, params?: { rate: number }) => key + (params?.rate ?? '') })
}))

const group = { id: 42, name: 'Pro', platform: 'openai', rate_multiplier: 1.75 } as AdminGroup
const defaults = { enabled: true, rate_multiplier: null, revision: 0 }
const save = 'button[type="submit"]'
const custom = 'input[type="radio"][value="true"]'
const follow = 'input[type="radio"][value="false"]'
const rate = 'input[type="number"]'

function open() {
  return mount(GroupVideoReadModal, {
    props: { group },
    global: { stubs: { BaseDialog: { template: '<div><slot /><slot name="footer" /></div>' } } }
  })
}

enableAutoUnmount(afterEach)
beforeEach(() => {
  vi.resetAllMocks()
  groups.getGroupVideoRead.mockResolvedValue(defaults)
})

describe('group video analysis', () => {
  it('follows the current group rate, validates custom input and submits an explicit free rate', async () => {
    const wrapper = open()
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    await flushPromises()
    expect(groups.getGroupVideoRead).toHaveBeenCalledWith(group.id)
    expect(wrapper.get<HTMLInputElement>(follow).element.checked).toBe(true)
    expect(wrapper.text()).toContain('follow1.75')
    await wrapper.get(custom).setValue()
    expect(wrapper.get<HTMLInputElement>(rate).element.value).toBe('1.75')
    for (const value of ['', '-1', '10000.1', '0.00001', '2.12345']) {
      await wrapper.get(rate).setValue(value)
      expect(wrapper.get(save).attributes('disabled')).toBeDefined()
      await wrapper.get('form').trigger('submit')
    }
    expect(groups.setGroupVideoRead).not.toHaveBeenCalled()
    await wrapper.get(rate).setValue('0.0003')
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    await wrapper.get(rate).setValue('0')
    expect(wrapper.get(save).attributes('disabled')).toBeUndefined()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(groups.setGroupVideoRead).toHaveBeenCalledWith(group.id, { ...defaults, rate_multiplier: 0 })
    expect(wrapper.emitted('close')).toHaveLength(1)
  })

  it('keeps an explicit zero when disabling and requires a refresh on a concurrent edit', async () => {
    const free = { enabled: true, rate_multiplier: 0, revision: 2 }
    groups.getGroupVideoRead.mockResolvedValueOnce(free)
      .mockResolvedValueOnce({ ...free, rate_multiplier: 2.5, revision: 3 })
    groups.setGroupVideoRead.mockRejectedValueOnce({ status: 409 })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(rate).element.value).toBe('0')
    await wrapper.get('[role="switch"]').trigger('click')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(groups.setGroupVideoRead).toHaveBeenCalledWith(group.id, { ...free, enabled: false })
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.get('[role="alert"]').text()).toContain('videoRead.conflict')
    expect(wrapper.emitted('close')).toBeUndefined()
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    expect(wrapper.get<HTMLInputElement>(rate).element.value).toBe('2.5')
    await wrapper.get(follow).setValue()
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(groups.setGroupVideoRead).toHaveBeenLastCalledWith(group.id, { ...defaults, revision: 3 })
  })

  it('prevents writes on load failure and retains an edited rate after a failed save', async () => {
    groups.getGroupVideoRead.mockRejectedValueOnce({ status: 503 })
    groups.setGroupVideoRead.mockRejectedValueOnce({ status: 503 })
    const wrapper = open()
    await flushPromises()
    expect(wrapper.get(save).attributes('disabled')).toBeDefined()
    expect(wrapper.find('form').exists()).toBe(false)
    await wrapper.get('[role="alert"] button').trigger('click')
    await flushPromises()
    await wrapper.get(custom).setValue()
    await wrapper.get(rate).setValue('0.42')
    await wrapper.get('form').trigger('submit')
    await flushPromises()
    expect(groups.setGroupVideoRead).toHaveBeenCalledWith(group.id, { ...defaults, rate_multiplier: 0.42 })
    expect(wrapper.get('[role="alert"]').text()).toContain('videoRead.saveFailed')
    expect(wrapper.get<HTMLInputElement>(rate).element.value).toBe('0.42')
    expect(showSuccess).not.toHaveBeenCalled()
    expect(wrapper.emitted('close')).toBeUndefined()
  })
})
