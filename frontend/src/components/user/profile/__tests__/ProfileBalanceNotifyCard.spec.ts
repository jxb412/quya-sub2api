import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { enableAutoUnmount, flushPromises, mount, type VueWrapper } from '@vue/test-utils'
import ProfileBalanceNotifyCard from '../ProfileBalanceNotifyCard.vue'

const { sendNotifyEmailCode, verifyNotifyEmail, getProfile, updateProfile, toggleNotifyEmail, removeNotifyEmail, showError } = vi.hoisted(() => ({
  showError: vi.fn(),
  updateProfile: vi.fn(),
  toggleNotifyEmail: vi.fn(),
  removeNotifyEmail: vi.fn(),
  sendNotifyEmailCode: vi.fn(),
  verifyNotifyEmail: vi.fn(),
  getProfile: vi.fn()
}))

vi.mock('@/api', () => ({
  userAPI: { sendNotifyEmailCode, verifyNotifyEmail, getProfile, updateProfile, toggleNotifyEmail, removeNotifyEmail }
}))
vi.mock('@/stores/auth', () => ({ useAuthStore: () => ({ user: { id: 1 } }) }))
vi.mock('@/stores/app', () => ({
  useAppStore: () => ({ showSuccess: vi.fn(), showError })
}))
vi.mock('vue-i18n', () => ({ useI18n: () => ({ t: (key: string) => key }) }))

enableAutoUnmount(afterEach)

const deferred = () => {
  let resolve!: () => void
  const promise = new Promise<void>((done) => { resolve = done })
  return { promise, resolve }
}

const pendingRows = (wrapper: VueWrapper) => wrapper.findAll('.bg-yellow-50')
const pendingEmails = (wrapper: VueWrapper) => pendingRows(wrapper).map(row => row.get('span').text())

const button = (wrapper: VueWrapper, text: string) =>
  wrapper.findAll('button').find(item => item.text() === text)!

const baseProps = {
  enabled: false, threshold: null, extraEmails: [], systemDefaultThreshold: 5, balance: 10,
  sender: 'sender@example.org', primaryEmail: 'primary@example.org'
}
const extra = { email: 'extra@example.org', disabled: false, verified: true }
const toggle = '#balance-notify-switch'
const amount = '#balance-notify-threshold'
const primary = '#balance-notify-primary'

describe('ProfileBalanceNotifyCard', () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.resetAllMocks()
    sendNotifyEmailCode.mockResolvedValue({})
    getProfile.mockResolvedValue({ id: 1, balance_notify_extra_emails: [] })
    updateProfile.mockImplementation(async (data) => ({ id: 1, ...data }))
  })

  afterEach(() => {
    vi.clearAllTimers()
    vi.useRealTimers()
  })

  it('requires an explicit save, sends the whole opt-in once, and disables without clearing the threshold', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, { props: baseProps })
    expect(wrapper.get('[data-testid="balance-notify-allowlist"]').text()).toContain(baseProps.sender)
    expect(wrapper.find(amount).exists()).toBe(false)
    await wrapper.get(toggle).setValue(true)
    expect(wrapper.get<HTMLInputElement>(primary).element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>(amount).element.value).toBe('5')
    expect(wrapper.text()).toContain('$10.00')
    await wrapper.get(toggle).setValue(false)
    expect(updateProfile).not.toHaveBeenCalled()
    await wrapper.get(toggle).setValue(true)
    await wrapper.get(amount).setValue('12.34')
    expect(wrapper.text()).toContain('profile.balanceNotify.alreadyLow')
    await wrapper.get(amount).trigger('keydown.enter')
    expect(updateProfile).not.toHaveBeenCalled()
    const request = deferred()
    updateProfile.mockReturnValueOnce(request.promise.then(() => ({ id: 1, balance_notify_enabled: true })))
    const save = button(wrapper, 'common.save')
    await save.trigger('click')
    await save.trigger('click')
    expect(updateProfile.mock.calls).toEqual([[
      { balance_notify_enabled: true, balance_notify_threshold: 12.34, balance_notify_primary: true }
    ]])
    request.resolve()
    await flushPromises()
    await wrapper.setProps({ threshold: 12.34, primary: true, enabled: true })
    await wrapper.get(toggle).setValue(false)
    await flushPromises()
    expect(updateProfile).toHaveBeenLastCalledWith({ balance_notify_enabled: false })
    expect(wrapper.find(amount).exists()).toBe(false)
    await wrapper.get(toggle).setValue(true)
    expect(wrapper.get<HTMLInputElement>(amount).element.value).toBe('12.34')
  })

  it('blocks invalid amounts and retains the draft across refresh and save failure', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, { props: baseProps })
    await wrapper.get(toggle).setValue(true)
    for (const value of ['', '-1', '0', '1e2', '0.001', '1.234', '1000000000000']) {
      await wrapper.get(amount).setValue(value)
      await button(wrapper, 'common.save').trigger('click')
      expect(button(wrapper, 'common.save').attributes('disabled')).toBeDefined()
    }
    expect(updateProfile).not.toHaveBeenCalled()
    for (const value of ['0.01', '999999999999.99']) {
      await wrapper.get(amount).setValue(value)
      expect(button(wrapper, 'common.save').attributes('disabled')).toBeUndefined()
    }
    await wrapper.setProps({ threshold: 100, extraEmails: [extra] })
    updateProfile.mockRejectedValueOnce(new Error('private delivery details'))
    await button(wrapper, 'common.save').trigger('click')
    await flushPromises()
    expect(showError).toHaveBeenCalledWith('profile.balanceNotify.saveFailed')
    expect(wrapper.get<HTMLInputElement>(amount).element.value).toBe('999999999999.99')
    expect(wrapper.get<HTMLInputElement>(primary).element.checked).toBe(true)
  })

  it('blocks activation if mail is unavailable but permits deactivation, reverting on failure', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, { props: { ...baseProps, sender: undefined } })
    expect(wrapper.get(toggle).attributes('disabled')).toBeDefined()
    expect(wrapper.find('[data-testid="balance-notify-allowlist"]').exists()).toBe(false)
    await wrapper.setProps({ enabled: true, primary: true })
    expect(wrapper.get(toggle).attributes('disabled')).toBeUndefined()
    await wrapper.get(amount).setValue('8')
    updateProfile.mockRejectedValueOnce(new Error('private delivery details'))
    await wrapper.get(toggle).setValue(false)
    await flushPromises()
    expect(updateProfile).toHaveBeenCalledWith({ balance_notify_enabled: false })
    expect(wrapper.get<HTMLInputElement>(toggle).element.checked).toBe(true)
    expect(wrapper.get<HTMLInputElement>(amount).element.value).toBe('8')
  })

  it('keeps existing extra-only recipients and prevents duplicate primary addresses', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, { props: { ...baseProps, enabled: true, extraEmails: [extra] } })
    expect(wrapper.get<HTMLInputElement>(primary).element.checked).toBe(false)
    await wrapper.get('input[type="email"]').setValue(baseProps.primaryEmail.toUpperCase())
    await button(wrapper, 'common.add').trigger('click')
    expect(showError).toHaveBeenCalledWith('profile.balanceNotify.emailDuplicate')
    expect(pendingRows(wrapper)).toHaveLength(0)
    await button(wrapper, 'common.save').trigger('click')
    expect(updateProfile).toHaveBeenCalledWith({
      balance_notify_enabled: true, balance_notify_threshold: 5, balance_notify_primary: false
    })
  })

  it('restores a legacy recipient on toggle failure and counts the same mailbox only once', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { ...baseProps, enabled: true, primaryEmail: extra.email, extraEmails: [extra] }
    })
    expect(wrapper.text().split(extra.email)).toHaveLength(2)
    const checkbox = wrapper.get<HTMLInputElement>('input[type="checkbox"]:not(#balance-notify-switch)')
    toggleNotifyEmail.mockRejectedValueOnce(new Error('unavailable'))
    await checkbox.setValue(false)
    await flushPromises()
    expect(toggleNotifyEmail).toHaveBeenCalledWith(extra.email, true)
    expect(checkbox.element.checked).toBe(true)
    expect(button(wrapper, 'common.save').attributes('disabled')).toBeUndefined()
  })

  it('allows a member without a verified primary address to first verify an extra address', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { ...baseProps, primaryEmail: undefined, extraEmails: [{ ...extra, disabled: true }] }
    })
    await wrapper.get(toggle).setValue(true)
    expect(wrapper.find(primary).exists()).toBe(false)
    expect(button(wrapper, 'common.save').attributes('disabled')).toBeDefined()
    const email = 'new@example.org'
    await wrapper.get(amount).setValue('25.01')
    await wrapper.get('input[type="email"]').setValue(email)
    await button(wrapper, 'common.add').trigger('click')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    await flushPromises()
    await pendingRows(wrapper)[0]!.get('input').setValue('123456')
    getProfile.mockResolvedValueOnce({ id: 1, balance_notify_enabled: false, balance_notify_extra_emails: [{ ...extra, email }] })
    await button(wrapper, 'profile.balanceNotify.verify').trigger('click')
    await flushPromises()
    expect(updateProfile).not.toHaveBeenCalled()
    await button(wrapper, 'common.save').trigger('click')
    expect(updateProfile).toHaveBeenCalledWith({
      balance_notify_enabled: true, balance_notify_threshold: 25.01, balance_notify_primary: false
    })
  })

  it('does not count unsubscribed addresses, allows removing them, and accepts an alternative recipient', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: {
        ...baseProps, primary: true, extraEmails: [extra],
        unsubscribed: [baseProps.primaryEmail.toUpperCase(), extra.email.toUpperCase()]
      }
    })
    await wrapper.get(toggle).setValue(true)
    const checkbox = wrapper.get<HTMLInputElement>(primary)
    expect(checkbox.element.checked).toBe(false)
    expect(checkbox.element.disabled).toBe(true)
    expect(wrapper.text().match(/profile\.balanceNotify\.unsubscribed(?!Hint)/g)).toHaveLength(2)
    expect(button(wrapper, 'common.save').attributes('disabled')).toBeDefined()
    const alternative = { ...extra, email: 'alternative@example.org' }
    getProfile.mockResolvedValueOnce({ id: 1, balance_notify_extra_emails: [alternative] })
    await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    await flushPromises()
    expect(removeNotifyEmail).toHaveBeenCalledWith(extra.email)
    await button(wrapper, 'common.save').trigger('click')
    expect(updateProfile).toHaveBeenCalledWith({
      balance_notify_enabled: true, balance_notify_threshold: 5, balance_notify_primary: false
    })
  })

  it('does not silently switch an existing extra-only user to the primary address after unsubscribe', async () => {
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { ...baseProps, extraEmails: [extra], unsubscribed: [extra.email] }
    })
    await wrapper.get(toggle).setValue(true)
    expect(wrapper.get<HTMLInputElement>(primary).element.checked).toBe(false)
    expect(button(wrapper, 'common.save').attributes('disabled')).toBeDefined()
    await wrapper.get(primary).setValue(true)
    expect(button(wrapper, 'common.save').attributes('disabled')).toBeUndefined()
  })

  it.each(['remove', 'unmount'])('does not start a pending email timer after %s', async (action) => {
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise)
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { ...baseProps, enabled: true }
    })
    await wrapper.get('input[type="email"]').setValue('new@example.com')
    await button(wrapper, 'common.add').trigger('click')
    await button(wrapper, 'profile.balanceNotify.sendCode').trigger('click')
    if (action === 'remove') await button(wrapper, 'profile.balanceNotify.removeEmail').trigger('click')
    else wrapper.unmount()

    request.resolve()
    await flushPromises()
    expect(vi.getTimerCount()).toBe(0)
  })

  it('does not start a saved email timer after unmount', async () => {
    const request = deferred()
    sendNotifyEmailCode.mockReturnValueOnce(request.promise)
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: {
        ...baseProps, enabled: true,
        extraEmails: [{ email: 'saved@example.com', disabled: false, verified: false }]
      }
    })
    await button(wrapper, 'profile.balanceNotify.verify').trigger('click')
    wrapper.unmount()
    request.resolve()
    await flushPromises()
    expect(vi.getTimerCount()).toBe(0)
  })

  it.each([0, 1])('removes only verified emails when request %i finishes first', async (first) => {
    const emails = ['first@example.com', 'second@example.com', 'third@example.com']
    const requests = [deferred(), deferred()]
    verifyNotifyEmail.mockImplementation((email: string) => requests[emails.indexOf(email)]!.promise)
    const wrapper = mount(ProfileBalanceNotifyCard, {
      props: { ...baseProps, enabled: true }
    })

    for (const email of emails) {
      await wrapper.get('input[type="email"]').setValue(email)
      await button(wrapper, 'common.add').trigger('click')
    }
    for (const row of pendingRows(wrapper)) {
      await row.findAll('button').find(item => item.text() === 'profile.balanceNotify.sendCode')!.trigger('click')
    }
    await flushPromises()
    for (const row of pendingRows(wrapper)) {
      await row.get('input').setValue('123456')
    }
    for (const row of pendingRows(wrapper).slice(0, 2)) {
      await row.findAll('button').find(item => item.text() === 'profile.balanceNotify.verify')!.trigger('click')
    }
    expect(verifyNotifyEmail.mock.calls).toEqual(emails.slice(0, 2).map(email => [email, '123456']))

    requests[first]!.resolve()
    await flushPromises()
    expect(pendingEmails(wrapper)).toEqual(emails.filter((_, index) => index !== first))

    requests[1 - first]!.resolve()
    await flushPromises()
    expect(pendingEmails(wrapper)).toEqual([emails[2]])
    expect((pendingRows(wrapper)[0]!.get('input').element as HTMLInputElement).value).toBe('123456')
    expect(getProfile).toHaveBeenCalledTimes(2)
  })
})
