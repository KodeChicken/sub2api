import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'
import { defineComponent, h, reactive } from 'vue'
import { createPinia, setActivePinia } from 'pinia'
import { flushPromises, mount } from '@vue/test-utils'
import { createI18n } from 'vue-i18n'

import zh from '@/i18n/locales/zh'
import en from '@/i18n/locales/en'
import type { PublicSettings } from '@/types'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import CDKRedeemView from '../CDKRedeemView.vue'
import { ACTIVE_ORDER_STORAGE_KEY } from '../sessionValidation'

const routeState = reactive<{ query: Record<string, string> }>({ query: {} })

vi.mock('vue-router', async () => {
  const actual = await vi.importActual<typeof import('vue-router')>('vue-router')
  return {
    ...actual,
    useRoute: () => routeState,
  }
})

const {
  previewCode,
  preflight,
  createRedemption,
  getRedemption,
  refreshAccountSession,
  cancelRedemption,
  getInvoice,
  createVerificationSession,
  getVerificationCode,
  submitVerificationResult,
  queryCode,
  batchQueryCodes,
  checkAccount,
  handleNextAction,
  getStripeInstance,
  copyToClipboard,
} = vi.hoisted(() => ({
  previewCode: vi.fn(),
  preflight: vi.fn(),
  createRedemption: vi.fn(),
  getRedemption: vi.fn(),
  refreshAccountSession: vi.fn(),
  cancelRedemption: vi.fn(),
  getInvoice: vi.fn(),
  createVerificationSession: vi.fn(),
  getVerificationCode: vi.fn(),
  submitVerificationResult: vi.fn(),
  queryCode: vi.fn(),
  batchQueryCodes: vi.fn(),
  checkAccount: vi.fn(),
  handleNextAction: vi.fn(),
  getStripeInstance: vi.fn(),
  copyToClipboard: vi.fn(),
}))

vi.mock('@/api/cdkRedeem', () => ({
  cdkRedeemAPI: {
    previewCode,
    preflight,
    createRedemption,
    getRedemption,
    refreshAccountSession,
    cancelRedemption,
    getInvoice,
    createVerificationSession,
    getVerificationCode,
    submitVerificationResult,
    queryCode,
    batchQueryCodes,
    checkAccount,
  },
}))

vi.mock('../stripeLoader', () => ({
  getStripeInstance,
  clearStripeCache: vi.fn(),
}))

vi.mock('@/composables/useClipboard', () => ({
  useClipboard: () => ({
    copied: { value: false },
    copyToClipboard,
  }),
}))

const AppLayoutStub = defineComponent({
  name: 'AppLayout',
  template: '<div data-testid="app-layout-shell"><slot /></div>',
})

const BaseDialogStub = defineComponent({
  name: 'BaseDialog',
  props: {
    show: { type: Boolean, default: false },
    title: { type: String, default: '' },
  },
  emits: ['close'],
  setup(props, { slots }) {
    return () =>
      props.show
        ? h('div', { 'data-testid': 'base-dialog-stub', role: 'dialog' }, [
            h('h3', props.title),
            slots.default?.(),
            slots.footer?.(),
          ])
        : null
  },
})

const RouterLinkStub = defineComponent({
  name: 'RouterLink',
  props: {
    to: { type: [String, Object], required: true },
  },
  setup(props, { slots }) {
    return () =>
      h('a', { href: typeof props.to === 'string' ? props.to : '/login' }, slots.default?.())
  },
})

const SAMPLE_SESSION_JSON = JSON.stringify({
  user: { email: 'alice@example.com' },
  accessToken: 'tok_sample_access_123',
})

function buildPublicSettings(overrides: Partial<PublicSettings> = {}): PublicSettings {
  return {
    registration_enabled: true,
    email_verify_enabled: false,
    force_email_on_third_party_signup: false,
    registration_email_suffix_whitelist: [],
    promo_code_enabled: true,
    password_reset_enabled: false,
    invitation_code_enabled: false,
    turnstile_enabled: false,
    turnstile_site_key: '',
    site_name: 'TestSite',
    site_logo: '',
    site_subtitle: '',
    api_base_url: '',
    contact_info: '',
    doc_url: '',
    home_content: '',
    compact_home_enabled: false,
    hide_ccs_import_button: false,
    payment_enabled: false,
    risk_control_enabled: false,
    table_default_page_size: 20,
    table_page_size_options: [10, 20, 50],
    custom_menu_items: [],
    custom_endpoints: [],
    linuxdo_oauth_enabled: false,
    wechat_oauth_enabled: false,
    oidc_oauth_enabled: false,
    oidc_oauth_provider_name: 'OIDC',
    github_oauth_enabled: false,
    google_oauth_enabled: false,
    backend_mode_enabled: false,
    version: '1.0.0',
    balance_low_notify_enabled: false,
    account_quota_notify_enabled: false,
    balance_low_notify_threshold: 0,
    channel_monitor_enabled: true,
    channel_monitor_default_interval_seconds: 60,
    available_channels_enabled: false,
    subscription_enabled: true,
    payment_balance_disabled: false,
    model_plaza_enabled: false,
    model_plaza_require_auth: false,
    plugin_management_enabled: false,
    cdk_redeem_enabled: true,
    service_quota_enabled: false,
    affiliate_enabled: false,
    ...overrides,
  }
}

function forbiddenPatterns(): string[] {
  return [
    ['cdki', '.link'].join(''),
    ['AI', 'CDK'].join(''),
    ['get', 'codex'].join(''),
    ['Mise', 'bako'].join(''),
    ['required_action', '.url'].join(''),
  ]
}

function mountCDKView(options?: {
  authenticated?: boolean
  cdkEnabled?: boolean
  standaloneQuery?: string
}) {
  const pinia = createPinia()
  setActivePinia(pinia)

  const i18n = createI18n({
    legacy: false,
    locale: 'zh',
    fallbackLocale: 'en',
    messages: { zh, en },
  })

  routeState.query = options?.standaloneQuery ? { standalone: options.standaloneQuery } : {}

  const appStore = useAppStore()
  const settings = buildPublicSettings({
    cdk_redeem_enabled: options?.cdkEnabled ?? true,
  })
  appStore.cachedPublicSettings = settings
  appStore.publicSettingsLoaded = true
  vi.spyOn(appStore, 'fetchPublicSettings').mockResolvedValue(settings)

  const authStore = useAuthStore()
  if (options?.authenticated) {
    authStore.token = 'jwt_test_token'
    authStore.user = {
      id: 1,
      username: 'tester',
      email: 'tester@example.com',
      role: 'user',
      balance: 0,
      concurrency: 1,
      status: 'active',
      allowed_groups: null,
      balance_notify_enabled: false,
      balance_notify_threshold: null,
      balance_notify_extra_emails: [],
      created_at: '2026-01-01T00:00:00Z',
      updated_at: '2026-01-01T00:00:00Z',
    }
  }

  return mount(CDKRedeemView, {
    global: {
      plugins: [pinia, i18n],
      stubs: {
        AppLayout: AppLayoutStub,
        BaseDialog: BaseDialogStub,
        RouterLink: RouterLinkStub,
        LocaleSwitcher: true,
      },
    },
  })
}

const cdkProductionSources = import.meta.glob(
  [
    '../*.{ts,vue}',
    '../../../api/cdkRedeem.ts',
    '../../../api/admin/cdkRedeem.ts',
    '../../../components/admin/settings/CDKRedeemSettingsCard.vue',
    '../../../i18n/locales/zh/cdkRedeem.ts',
    '../../../i18n/locales/en/cdkRedeem.ts',
  ],
  {
    query: '?raw',
    import: 'default',
    eager: true,
  },
) as Record<string, string>

describe('CDKRedeemView', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    localStorage.clear()
    sessionStorage.clear()
    copyToClipboard.mockResolvedValue(true)
    getStripeInstance.mockResolvedValue({ handleNextAction })
    handleNextAction.mockResolvedValue({})
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it('renders standalone shell with CDKPublicNavBar for unauthenticated visitors', async () => {
    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    expect(wrapper.find('[data-testid="app-layout-shell"]').exists()).toBe(false)
    expect(wrapper.find('header').exists()).toBe(true)
    expect(wrapper.text()).toContain('TestSite')
    expect(wrapper.text()).toContain('CDK 兑换中心')
    wrapper.unmount()
  })

  it('renders AppLayout when authenticated and standalone query is not set', async () => {
    const wrapper = mountCDKView({ authenticated: true, cdkEnabled: true })
    await flushPromises()

    expect(wrapper.find('[data-testid="app-layout-shell"]').exists()).toBe(true)
    expect(wrapper.find('header').exists()).toBe(false)
    wrapper.unmount()
  })

  it('forces standalone shell when authenticated with ?standalone=1', async () => {
    const wrapper = mountCDKView({ authenticated: true, cdkEnabled: true, standaloneQuery: '1' })
    await flushPromises()

    expect(wrapper.find('[data-testid="app-layout-shell"]').exists()).toBe(false)
    expect(wrapper.find('header').exists()).toBe(true)
    wrapper.unmount()
  })

  it('shows disabled notice card when cdk_redeem_enabled is false', async () => {
    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: false })
    await flushPromises()

    expect(wrapper.find('[data-testid="cdk-redeem-disabled"]').exists()).toBe(true)
    expect(wrapper.text()).toContain('兑换服务暂未开启')
    wrapper.unmount()
  })

  it('completes 4-step redemption flow with pricing retry, minimal sessionStorage, polling, and invoice', async () => {
    vi.useFakeTimers()
