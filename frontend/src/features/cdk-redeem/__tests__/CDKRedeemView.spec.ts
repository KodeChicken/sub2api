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
import {
  ACTIVE_ORDER_STORAGE_KEY,
  formatCDKInvoiceAmount,
  formatCDKPlanTier,
} from '../sessionValidation'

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
  listAccountInvoices,
  downloadAccountInvoicePdf,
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
  listAccountInvoices: vi.fn(),
  downloadAccountInvoicePdf: vi.fn(),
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
    listAccountInvoices,
    downloadAccountInvoicePdf,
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

    previewCode.mockResolvedValueOnce({
      redemption_token: 'rtok_123',
      credential_type: 'chatgpt_plus',
      product: 'gpt',
      plan: 'ChatGPT Plus PH',
      plan_id: 'plus',
      title: 'ChatGPT Plus PH',
      expires_at: '2027-01-01T00:00:00Z',
      raw_summary: 'region PH summary note',
    })

    preflight
      .mockResolvedValueOnce({
        status: 'pricing',
        retry_after: 2,
      })
      .mockResolvedValueOnce({
        status: 'ready',
        preflight_token: 'ptok_456',
        account_email: 'alice@example.com',
        product: 'ChatGPT',
        plan: 'Plus Monthly',
        billing_required: false,
      })

    createRedemption.mockResolvedValueOnce({
      order: {
        id: 'ord_789',
        status: 'processing',
        account_email: 'alice@example.com',
        product: 'ChatGPT',
        plan: 'Plus Monthly',
      },
      order_token: 'otok_secret',
    })

    getRedemption
      .mockResolvedValueOnce({
        order: {
          id: 'ord_789',
          status: 'processing',
          account_email: 'alice@example.com',
          product: 'ChatGPT',
          plan: 'Plus Monthly',
        },
      })
      .mockResolvedValueOnce({
        order: {
          id: 'ord_789',
          status: 'completed',
          account_email: 'alice@example.com',
          product: 'ChatGPT',
          plan: 'Plus Monthly',
        },
      })

    getInvoice.mockResolvedValueOnce({
      invoice: {
        invoice_number: 'INV-2026-0001',
        status: 'paid',
        account_email: 'alice@example.com',
      },
    })

    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    // Step 1: preview
    await wrapper.get('[data-testid="cdk-code-input"]').setValue('CODE-SENSITIVE-999')
    await wrapper.get('[data-testid="preview-submit-btn"]').trigger('submit')
    await flushPromises()

    expect(previewCode).toHaveBeenCalledWith('CODE-SENSITIVE-999')
    const previewCard = wrapper.get('[data-testid="preview-result-card"]')
    const previewCardText = previewCard.text()
    expect(previewCardText).toContain('Plus')
    expect(previewCardText).not.toContain('ChatGPT Plus PH')
    expect(previewCardText).not.toContain('PH')
    expect(previewCardText).not.toContain('过期时间')
    expect(previewCardText).not.toContain('摘要信息')
    expect(previewCardText).not.toContain('region PH summary note')
    expect(previewCard.get('dl').text()).not.toContain('gpt')

    await wrapper.get('[data-testid="step1-continue-btn"]').trigger('click')
    await flushPromises()

    // Step 2: session + pricing countdown auto-retry
    await wrapper.get('[data-testid="cdk-session-input"]').setValue(SAMPLE_SESSION_JSON)
    await wrapper.get('[data-testid="preflight-submit-btn"]').trigger('submit')
    await flushPromises()

    expect(preflight).toHaveBeenCalledTimes(1)
    expect(preflight).toHaveBeenNthCalledWith(1, {
      redemption_token: 'rtok_123',
      session: JSON.parse(SAMPLE_SESSION_JSON),
    })
    expect(wrapper.find('[data-testid="pricing-countdown-banner"]').exists()).toBe(true)

    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()

    expect(preflight).toHaveBeenCalledTimes(2)
    expect(wrapper.find('[data-testid="submit-order-btn"]').exists()).toBe(true)

    // Step 3: submit with idempotency headers
    await wrapper.get('[data-testid="submit-order-btn"]').trigger('click')
    await flushPromises()

    expect(createRedemption).toHaveBeenCalledTimes(1)
    const [reqPayload, idempKey] = createRedemption.mock.calls[0]
    expect(reqPayload.preflight_token).toBe('ptok_456')
    expect(typeof reqPayload.client_request_id).toBe('string')
    expect(reqPayload.client_request_id.length).toBeGreaterThanOrEqual(8)
    expect(idempKey.length).toBeGreaterThanOrEqual(8)
    expect(idempKey.length).toBeLessThanOrEqual(128)

    // Strict storage invariant: never store code or session JSON
    const rawSaved = sessionStorage.getItem(ACTIVE_ORDER_STORAGE_KEY)
    expect(rawSaved).toBe(JSON.stringify({ orderId: 'ord_789', orderToken: 'otok_secret' }))
    expect(rawSaved).not.toContain('CODE-SENSITIVE-999')
    expect(rawSaved).not.toContain('tok_sample_access_123')
    expect(localStorage.getItem(ACTIVE_ORDER_STORAGE_KEY)).toBeNull()

    // Step 4: poll to completion and view invoice
    await vi.advanceTimersByTimeAsync(3000)
    await flushPromises()

    expect(wrapper.find('[data-testid="order-completed-card"]').exists()).toBe(true)
    expect(sessionStorage.getItem(ACTIVE_ORDER_STORAGE_KEY)).toBeNull()

    await wrapper.get('[data-testid="view-invoice-btn"]').trigger('click')
    await flushPromises()

    expect(getInvoice).toHaveBeenCalledWith('ord_789', 'otok_secret')
    expect(wrapper.get('[data-testid="invoice-card"]').text()).toContain('INV-2026-0001')

    wrapper.unmount()
  })

  it('opens StripeVerificationModal on requires_action, shows & copies OTP, and submits result', async () => {
    vi.useFakeTimers()

    sessionStorage.setItem(
      ACTIVE_ORDER_STORAGE_KEY,
      JSON.stringify({ orderId: 'ord_verify', orderToken: 'otok_verify' }),
    )

    getRedemption.mockResolvedValue({
      order: {
        id: 'ord_verify',
        status: 'requires_action',
        account_email: 'alice@example.com',
        required_action: { type: 'payment_verification' },
      },
    })

    createVerificationSession.mockResolvedValueOnce({
      provider: 'stripe',
      publishable_key: 'pk_test_123',
      client_secret: 'pi_secret_123',
    })

    getVerificationCode.mockResolvedValue({
      available: true,
      code: '884920',
      expires_at: '2026-12-23T16:00:00Z',
    })

    let resolveAction!: (value: Record<string, unknown>) => void
    handleNextAction.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          resolveAction = resolve
        }),
    )

    submitVerificationResult.mockResolvedValueOnce({
      order: {
        id: 'ord_verify',
        status: 'processing',
        account_email: 'alice@example.com',
      },
    })

    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    // Resume from saved banner
    const resumeBanner = wrapper.get('[data-testid="resume-order-banner"]')
    await resumeBanner.find('button').trigger('click')
    await flushPromises()

    expect(wrapper.find('[data-testid="requires-action-banner"]').exists()).toBe(true)
    expect(wrapper.find('[data-testid="verification-code-banner"]').exists()).toBe(true)
    expect(wrapper.get('[data-testid="verification-code-value"]').text()).toBe('884920')
    expect(wrapper.text()).toContain('请复制上方一次性验证码')

    await wrapper.get('[data-testid="copy-verification-code-btn"]').trigger('click')
    expect(copyToClipboard).toHaveBeenCalledWith('884920', '已复制')

    // Complete verification challenge
    resolveAction({})
    await flushPromises()

    expect(submitVerificationResult).toHaveBeenCalledWith('ord_verify', 'otok_verify')
    expect(wrapper.find('[data-testid="base-dialog-stub"]').exists()).toBe(false)

    wrapper.unmount()
  })

  it('resumes Step 4 order tracking from single code lookup when order_token is present', async () => {
    queryCode.mockResolvedValueOnce({
      lookup: {
        masked_code: 'CODE-****-123',
        status: 'processing',
        product: 'ChatGPT',
        plan: 'Plus',
        account_email: 'bob@example.com',
        order: {
          id: 'ord_from_lookup',
          status: 'processing',
          account_email: 'bob@example.com',
        },
      },
      order_token: 'otok_lookup',
    })

    getRedemption.mockResolvedValue({
      order: {
        id: 'ord_from_lookup',
        status: 'processing',
        account_email: 'bob@example.com',
        product: 'ChatGPT',
        plan: 'Plus',
      },
    })

    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    await wrapper.get('[data-testid="cdk-tab-lookup"]').trigger('click')
    await wrapper.get('[data-testid="lookup-single-input"]').setValue('CODE-FULL-123')
    await wrapper.get('[data-testid="lookup-single-btn"]').trigger('submit')
    await flushPromises()

    expect(queryCode).toHaveBeenCalledWith('CODE-FULL-123')
    expect(wrapper.find('[data-testid="lookup-resume-order-btn"]').exists()).toBe(true)

    await wrapper.get('[data-testid="lookup-resume-order-btn"]').trigger('click')
    await flushPromises()

    expect(getRedemption).toHaveBeenCalledWith('ord_from_lookup', 'otok_lookup')
    expect(wrapper.text()).toContain('ord_from_lookup')
    expect(sessionStorage.getItem(ACTIVE_ORDER_STORAGE_KEY)).toBe(
      JSON.stringify({ orderId: 'ord_from_lookup', orderToken: 'otok_lookup' }),
    )

    wrapper.unmount()
  })

  it('renders account eligibility badges without price fields and handles 429 countdown', async () => {
    vi.useFakeTimers()

    checkAccount
      .mockResolvedValueOnce({
        account_email: 'alice@example.com',
        account_status: 'active',
        current_plan: 'free',
        plus_50_percent_discount: { eligible: true, percent_off: 50, reason: 'campaign' },
        upgrade: {
          eligible: true,
          reason: 'ready',
          plans: [{ id: 'plus', label: 'Plus', eligible: true, reason: 'available' }],
        },
      })
      .mockRejectedValueOnce({
        status: 429,
        reason: 'RATE_LIMITED',
        message: 'Too many requests',
        retryAfter: 5,
      })

    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    await wrapper.get('[data-testid="cdk-tab-check"]').trigger('click')
    await wrapper.get('[data-testid="account-check-input"]').setValue(SAMPLE_SESSION_JSON)
    await wrapper.get('[data-testid="account-check-btn"]').trigger('submit')
    await flushPromises()

    const resultText = wrapper.get('[data-testid="account-check-result"]').text()
    expect(resultText).toContain('alice@example.com')
    expect(resultText).toContain('Plus')
    expect(resultText).toContain('50%')
    expect(resultText).not.toMatch(/\$\d/)

    // Trigger 429 countdown
    await wrapper.get('[data-testid="account-check-btn"]').trigger('submit')
    await flushPromises()

    expect(wrapper.get('[data-testid="account-check-rate-limit"]').text()).toContain('5 秒')
    await vi.advanceTimersByTimeAsync(2000)
    await flushPromises()
    expect(wrapper.get('[data-testid="account-check-rate-limit"]').text()).toContain('3 秒')

    wrapper.unmount()
  })

  it('keeps rendered HTML and all CDK production sources strictly white-label', async () => {
    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    const rendered = wrapper.html().toLowerCase()
    const terms = forbiddenPatterns()

    for (const term of terms) {
      expect(rendered).not.toContain(term.toLowerCase())
    }

    const entries = Object.entries(cdkProductionSources)
    expect(entries.length).toBeGreaterThanOrEqual(10)

    for (const [path, source] of entries) {
      const lower = source.toLowerCase()
      for (const term of terms) {
        expect(lower, `${path} contains forbidden white-label term`).not.toContain(term.toLowerCase())
      }
    }

    wrapper.unmount()
  })

  it('normalizes plan tier without region or product prefix and hides expiry in lookup', async () => {
    expect(formatCDKPlanTier('plus', 'ChatGPT Plus PH')).toBe('Plus')
    expect(formatCDKPlanTier(undefined, 'ChatGPT Plus PH')).toBe('Plus')
    expect(formatCDKPlanTier('pro_100', 'ChatGPT Pro 100 US')).toBe('Pro 100')
    expect(formatCDKPlanTier(undefined, 'Pro100 TR')).toBe('Pro 100')
    expect(formatCDKPlanTier('pro_200', 'ChatGPT Pro 200')).toBe('Pro 200')
    expect(formatCDKPlanTier(undefined, 'Pro 200 JP')).toBe('Pro 200')

    queryCode.mockResolvedValueOnce({
      lookup: {
        cdk_code: 'CODE-LOOKUP-PH',
        status: 'consumed',
        product: 'gpt',
        plan: 'ChatGPT Plus PH',
        plan_id: 'plus',
        account_email: 'zh***@gmail.com',
        expires_at: '2027-01-01T00:00:00Z',
      },
    })
    batchQueryCodes.mockResolvedValueOnce({
      total: 1,
      max: 100,
      results: [
        {
          cdk_code: 'CODE-BATCH-US',
          status: 'consumed',
          product: 'gpt',
          plan: 'ChatGPT Pro 100 US',
          plan_id: 'pro_100',
          expires_at: '2027-01-01T00:00:00Z',
        },
      ],
    })

    const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
    await flushPromises()

    await wrapper.get('[data-testid="cdk-tab-lookup"]').trigger('click')
    await wrapper.get('[data-testid="lookup-single-input"]').setValue('CODE-LOOKUP-PH')
    await wrapper.get('[data-testid="lookup-single-btn"]').trigger('submit')
    await flushPromises()

    const singleText = wrapper.get('[data-testid="lookup-single-result"]').text()
    expect(singleText).toContain('Plus')
    expect(singleText).not.toContain('gpt')
    expect(singleText).not.toContain('ChatGPT Plus PH')
    expect(singleText).not.toContain('过期时间')

    await wrapper.get('[data-testid="lookup-batch-input"]').setValue('CODE-BATCH-US')
    await wrapper.get('[data-testid="lookup-batch-btn"]').trigger('submit')
    await flushPromises()

    const batchHeaderText = wrapper.get('thead').text()
    expect(batchHeaderText).toContain('套餐')
    expect(batchHeaderText).not.toContain('产品')
    const batchCells = wrapper.findAll('tbody td')
    expect(batchCells[2].text()).toBe('Pro 100')
    expect(batchCells[2].text()).not.toContain('gpt')
    expect(batchCells[2].text()).not.toContain('US')

    wrapper.unmount()
  })

  it('lists account invoices from Session JSON or raw sessionToken, downloads Invoice PDF, and leaves storage empty', async () => {
    vi.useFakeTimers()

    expect(formatCDKPlanTier('chatgptprolite')).toBe('Pro 100')
    expect(formatCDKInvoiceAmount(89600, 'sek')).toBe('SEK 896.00')
    expect(formatCDKInvoiceAmount(86365, 'clp')).toBe('CLP 86,365')

    const createObjectURLSpy = vi.fn(() => 'blob:mock-invoice')
    const revokeObjectURLSpy = vi.fn()
    const origCreateObjectURL = URL.createObjectURL
    const origRevokeObjectURL = URL.revokeObjectURL
    Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: createObjectURLSpy })
    Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: revokeObjectURLSpy })
    const clickSpy = vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => {})

    try {
      listAccountInvoices
        .mockResolvedValueOnce({
          account_email: 'buyer@example.com',
          invoices: [
            {
              id: 'in_sek_1',
              created_at: '2026-12-22T11:57:32Z',
              amount: 89600,
              currency: 'sek',
              status: 'paid',
              plan: 'chatgptprolite',
              downloadable: true,
            },
            {
              id: 'in_clp_2',
              created_at: '2026-11-26T00:00:00Z',
              amount: 86365,
              currency: 'clp',
              status: 'open',
              plan: 'chatgptprolite',
              downloadable: false,
            },
          ],
        })
        .mockRejectedValueOnce({
          status: 429,
          reason: 'RATE_LIMITED',
          message: 'Too many requests',
          retryAfter: 4,
        })

      downloadAccountInvoicePdf.mockResolvedValueOnce({
        blob: new Blob(['%PDF-1.4\n%%EOF'], { type: 'application/pdf' }),
        filename: 'Invoice-R44R5MEO-0001.pdf',
      })

      const wrapper = mountCDKView({ authenticated: false, cdkEnabled: true })
      await flushPromises()

      const invoiceTab = wrapper.get('[data-testid="cdk-tab-invoice"]')
      expect(invoiceTab.text()).toBe('下载账单')
      await invoiceTab.trigger('click')

      // Query with raw sessionToken (JWE format)
      const rawJwe = 'eyJhbGciOiJkaXIiLCJlbmMiOiJBMjU2R0NNIn0..nonce.cipher.tag'
      await wrapper.get('[data-testid="invoice-session-input"]').setValue(rawJwe)
      await wrapper.get('[data-testid="invoice-query-btn"]').trigger('submit')
      await flushPromises()

      expect(listAccountInvoices).toHaveBeenCalledWith({ sessionToken: rawJwe })
      const cardText = wrapper.get('[data-testid="invoice-list-card"]').text()
      expect(cardText).toContain('buyer@example.com')
      expect(cardText).toContain('Pro 100')
      expect(cardText).toContain('SEK 896.00')
      expect(cardText).toContain('CLP 86,365')
      expect(cardText).toContain('已支付')
      expect(cardText).toContain('待付款')

      // Download Invoice PDF for first row
      await wrapper.get('[data-testid="download-invoice-btn-in_sek_1"]').trigger('click')
      await flushPromises()

      expect(downloadAccountInvoicePdf).toHaveBeenCalledWith({ sessionToken: rawJwe }, 'in_sek_1')
      expect(createObjectURLSpy).toHaveBeenCalledTimes(1)
      expect(clickSpy).toHaveBeenCalledTimes(1)
      expect(revokeObjectURLSpy).toHaveBeenCalledWith('blob:mock-invoice')

      // Zero browser storage invariant
      expect(localStorage.length).toBe(0)
      expect(sessionStorage.length).toBe(0)

      // Trigger 429 countdown using full Session JSON
      await wrapper.get('[data-testid="invoice-session-input"]').setValue(SAMPLE_SESSION_JSON)
      await wrapper.get('[data-testid="invoice-query-btn"]').trigger('submit')
      await flushPromises()

      expect(wrapper.get('[data-testid="invoice-rate-limit"]').text()).toContain('4 秒')
      await vi.advanceTimersByTimeAsync(2000)
      await flushPromises()
      expect(wrapper.get('[data-testid="invoice-rate-limit"]').text()).toContain('2 秒')

      wrapper.unmount()
    } finally {
      clickSpy.mockRestore()
      Object.defineProperty(URL, 'createObjectURL', { configurable: true, value: origCreateObjectURL })
      Object.defineProperty(URL, 'revokeObjectURL', { configurable: true, value: origRevokeObjectURL })
    }
  })
})
