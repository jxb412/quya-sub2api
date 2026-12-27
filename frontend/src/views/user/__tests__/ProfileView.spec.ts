import { flushPromises, mount } from '@vue/test-utils'
import { beforeEach, describe, expect, it, vi } from 'vitest'
import ProfileView from '@/views/user/ProfileView.vue'

const {
  fetchPublicSettingsMock,
  refreshUserMock,
  authState
} = vi.hoisted(() => ({
  fetchPublicSettingsMock: vi.fn(),
  refreshUserMock: vi.fn(),
  authState: {
    user: null as Record<string, unknown> | null,
    refreshUser: vi.fn()
  }
}))

vi.mock('@/stores/auth', () => ({
  useAuthStore: () => authState
}))

vi.mock('@/stores/app', () => ({
  useAppStore: () => ({
    fetchPublicSettings: fetchPublicSettingsMock
  })
}))

vi.mock('@/utils/format', () => ({
  formatDate: () => 'April 2026'
}))

vi.mock('vue-i18n', async (importOriginal) => {
  const actual = await importOriginal<typeof import('vue-i18n')>()
  return {
    ...actual,
    useI18n: () => ({
      t: (key: string) => key
    })
  }
})

describe('ProfileView', () => {
  beforeEach(() => {
    refreshUserMock.mockReset()
    fetchPublicSettingsMock.mockReset()
    refreshUserMock.mockResolvedValue(undefined)
    authState.refreshUser = refreshUserMock
    authState.user = {
      id: 1,
      username: 'alice',
      email: 'alice@example.com',
      role: 'user',
      balance: 10,
      concurrency: 2,
      status: 'active',
      allowed_groups: null,
      balance_notify_enabled: true,
      balance_notify_threshold: null,
      balance_notify_extra_emails: [],
      created_at: '2026-04-20T00:00:00Z',
      updated_at: '2026-04-20T00:00:00Z'
    }
    fetchPublicSettingsMock.mockResolvedValue({
      contact_info: '',
      balance_low_notify_enabled: false,
      balance_low_notify_threshold: 0,
      linuxdo_oauth_enabled: true,
      wechat_oauth_enabled: true,
      wechat_oauth_open_enabled: true,
      wechat_oauth_mp_enabled: false,
      oidc_oauth_enabled: true,
      oidc_oauth_provider_name: 'OIDC'
    })
  })

  it('renders the simplified single-column profile shell without separate stat cards', async () => {
    const wrapper = mount(ProfileView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          StatCard: { template: '<div class="stat-card" />' },
          ProfileInfoCard: { template: '<div data-testid="profile-info-card" />' },
          ProfileBalanceNotifyCard: { template: '<div data-testid="profile-balance-notify-card" />' },
          ProfilePasswordForm: { template: '<div data-testid="profile-password-form" />' },
          ProfileTotpCard: { template: '<div data-testid="profile-totp-card" />' },
          Icon: true
        }
      }
    })

    await flushPromises()

    expect(wrapper.findAll('.stat-card')).toHaveLength(0)
    expect(wrapper.get('[data-testid="profile-shell"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-info-card')
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-password-form')
    expect(wrapper.get('[data-testid="profile-shell"]').html()).toContain('profile-totp-card')
    expect(wrapper.find('[data-testid="profile-balance-notify-card"]').exists()).toBe(false)
  })

  it('places opt-in settings by the profile and passes only the verified address and the sender', async () => {
    // The HTML shell on a different node still reports the old, disabled switch.
    fetchPublicSettingsMock.mockImplementation(async (force = false) => force
      ? { balance_low_notify_enabled: true, balance_low_notify_threshold: 0 }
      : { balance_low_notify_enabled: false, balance_low_notify_threshold: 20 })
    authState.user = {
      ...authState.user, balance_notify_enabled: undefined, balance_notify_sender: 'sender@example.org',
      balance_notify_primary_email: 'verified@example.org', balance_notify_primary: true,
      balance_notify_unsubscribed: ['extra@example.org']
    }
    const wrapper = mount(ProfileView, {
      global: {
        stubs: {
          AppLayout: { template: '<div><slot /></div>' },
          ProfileInfoCard: { template: '<div data-testid="profile-info-card" />' },
          ProfileBalanceNotifyCard: {
            name: 'ProfileBalanceNotifyCard',
            props: ['enabled', 'balance', 'sender', 'primary', 'primaryEmail', 'systemDefaultThreshold', 'unsubscribed'],
            template: '<div data-testid="balance-card" />'
          },
          ProfilePasswordForm: true, ProfileTotpCard: true, ProfilePasskeyCard: true
        }
      }
    })
    await flushPromises()
    const card = wrapper.getComponent({ name: 'ProfileBalanceNotifyCard' })
    expect(card.props()).toMatchObject({
      enabled: false, balance: 10, sender: 'sender@example.org', primary: true,
      primaryEmail: 'verified@example.org', systemDefaultThreshold: 0, unsubscribed: ['extra@example.org']
    })
    expect(wrapper.get('[data-testid="profile-info-card"]').element.nextElementSibling).toBe(card.element)
  })
})
