/**
 * Pure helpers for ChatGPT Session JSON validation, US tax-free billing validation,
 * idempotency UUID generation, and minimal order-tracking reference storage.
 *
 * Security invariant: full redemption codes and session JSON are NEVER written
 * to localStorage or sessionStorage. Only { orderId, orderToken } may be stored
 * in sessionStorage so the user can keep tracking an active order across reloads.
 */

import type { CDKCodeLookup } from '@/api/cdkRedeem'

export const US_TAX_FREE_STATES = ['AK', 'DE', 'MT', 'NH', 'OR'] as const
export type USTaxFreeState = (typeof US_TAX_FREE_STATES)[number]

export const US_ZIP_REGEX = /^\d{5}(-\d{4})?$/

export const ACTIVE_ORDER_STORAGE_KEY = 'cdk_redeem_active_order'

export interface ActiveOrderRef {
  orderId: string
  orderToken: string
}

export type SessionValidationResult =
  | {
      ok: true
      session: Record<string, unknown>
      email: string
    }
  | {
      ok: false
      errorKey:
        | 'cdkRedeem.validation.sessionRequired'
        | 'cdkRedeem.validation.sessionInvalidJson'
        | 'cdkRedeem.validation.sessionMissingEmail'
        | 'cdkRedeem.validation.sessionMissingToken'
    }

export function parseAndValidateChatGPTSession(raw: string): SessionValidationResult {
  const trimmed = raw.trim()
  if (!trimmed) {
    return { ok: false, errorKey: 'cdkRedeem.validation.sessionRequired' }
  }

  let parsed: unknown
  try {
    parsed = JSON.parse(trimmed)
  } catch {
    return { ok: false, errorKey: 'cdkRedeem.validation.sessionInvalidJson' }
  }

  if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
    return { ok: false, errorKey: 'cdkRedeem.validation.sessionInvalidJson' }
  }

  const session = parsed as Record<string, unknown>
  const user = session.user
  const email =
    user && typeof user === 'object' && !Array.isArray(user)
      ? (user as Record<string, unknown>).email
      : undefined

  if (typeof email !== 'string' || !email.trim() || !email.includes('@')) {
    return { ok: false, errorKey: 'cdkRedeem.validation.sessionMissingEmail' }
  }

  const accessToken = session.accessToken
  const sessionToken = session.sessionToken
  const hasAccessToken = typeof accessToken === 'string' && accessToken.trim().length > 0
  const hasSessionToken = typeof sessionToken === 'string' && sessionToken.trim().length > 0

  if (!hasAccessToken && !hasSessionToken) {
    return { ok: false, errorKey: 'cdkRedeem.validation.sessionMissingToken' }
  }

  return {
    ok: true,
    session,
    email: email.trim(),
  }
}

export function generateClientUUID(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID()
  }
  const bytes = new Uint8Array(16)
  if (typeof crypto !== 'undefined' && typeof crypto.getRandomValues === 'function') {
    crypto.getRandomValues(bytes)
  } else {
    for (let i = 0; i < bytes.length; i++) {
      bytes[i] = Math.floor(Math.random() * 256)
    }
  }
  bytes[6] = (bytes[6] & 0x0f) | 0x40
  bytes[8] = (bytes[8] & 0x3f) | 0x80
  const hex = Array.from(bytes, (b) => b.toString(16).padStart(2, '0')).join('')
  return `${hex.slice(0, 8)}-${hex.slice(8, 12)}-${hex.slice(12, 16)}-${hex.slice(16, 20)}-${hex.slice(20)}`
}

export function saveActiveOrderRef(ref: ActiveOrderRef): void {
  const orderId = ref.orderId.trim()
  const orderToken = ref.orderToken.trim()
  if (!orderId || !orderToken) return
  try {
    sessionStorage.setItem(ACTIVE_ORDER_STORAGE_KEY, JSON.stringify({ orderId, orderToken }))
  } catch {
    // Ignore storage quota or privacy-mode restrictions
  }
}

export function loadActiveOrderRef(): ActiveOrderRef | null {
  try {
    const raw = sessionStorage.getItem(ACTIVE_ORDER_STORAGE_KEY)
    if (!raw) return null
    const parsed = JSON.parse(raw) as Partial<ActiveOrderRef> | null
    if (
      parsed &&
      typeof parsed.orderId === 'string' &&
      parsed.orderId.trim() &&
      typeof parsed.orderToken === 'string' &&
      parsed.orderToken.trim()
    ) {
      return {
        orderId: parsed.orderId.trim(),
        orderToken: parsed.orderToken.trim(),
      }
    }
    return null
  } catch {
    return null
  }
}

export function clearActiveOrderRef(): void {
  try {
    sessionStorage.removeItem(ACTIVE_ORDER_STORAGE_KEY)
  } catch {
    // Ignore storage errors
  }
}

export function extractLookupOrderId(lookup: CDKCodeLookup | null | undefined): string {
  if (!lookup) return ''
  if (lookup.order && typeof lookup.order.id === 'string' && lookup.order.id.trim()) {
    return lookup.order.id.trim()
  }
  if (typeof lookup.order_id === 'string' && lookup.order_id.trim()) {
    return lookup.order_id.trim()
  }
  if (typeof lookup.redemption_id === 'string' && lookup.redemption_id.trim()) {
    return lookup.redemption_id.trim()
  }
  return ''
}

export function isTerminalOrderStatus(status: string | undefined): boolean {
  return status === 'completed' || status === 'failed' || status === 'cancelled'
}

export function formatCDKDateTime(value: string | undefined | null): string {
  if (!value) return '-'
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  return date.toLocaleString()
}

const PLAN_TIER_MATCHERS: ReadonlyArray<[RegExp, string]> = [
  [/(?:^|[\s_-]|chatgpt)pro[\s_-]*200(?:$|[\s_-])/i, 'Pro 200'],
  [/(?:^|[\s_-]|chatgpt)pro[\s_-]*(?:100|lite)(?:$|[\s_-])/i, 'Pro 100'],
  [/(?:^|[\s_-]|chatgpt)plus(?:$|[\s_-])/i, 'Plus'],
  [/(?:^|[\s_-]|chatgpt)pro(?:$|[\s_-])/i, 'Pro'],
  [/(?:^|[\s_-]|chatgpt)team(?:$|[\s_-])/i, 'Team'],
  [/(?:^|[\s_-]|chatgpt)business(?:$|[\s_-])/i, 'Business'],
  [/(?:^|[\s_-]|chatgpt)go(?:$|[\s_-])/i, 'Go'],
]

export type InvoiceSessionInputResult =
  | {
      ok: true
      session: Record<string, unknown>
    }
  | {
      ok: false
      errorKey:
        | 'cdkRedeem.validation.invoiceTokenRequired'
        | 'cdkRedeem.validation.invoiceTokenInvalid'
    }

const SESSION_COOKIE_PREFIX = '__Secure-next-auth.session-token='

/**
 * Validates ChatGPT Session JSON (accessToken/sessionToken, email optional)
 * or a raw sessionToken / accessToken string for stateless invoice lookup.
 */
export function parseAndValidateInvoiceSessionInput(raw: string): InvoiceSessionInputResult {
  const trimmed = raw.trim()
  if (!trimmed) {
    return { ok: false, errorKey: 'cdkRedeem.validation.invoiceTokenRequired' }
  }

  if (trimmed.startsWith('{')) {
    let parsed: unknown
    try {
      parsed = JSON.parse(trimmed)
    } catch {
      return { ok: false, errorKey: 'cdkRedeem.validation.invoiceTokenInvalid' }
    }
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) {
      return { ok: false, errorKey: 'cdkRedeem.validation.invoiceTokenInvalid' }
    }
    const session = parsed as Record<string, unknown>
    const hasToken = [
      session.accessToken,
      session.access_token,
      session.sessionToken,
      session.session_token,
    ].some((value) => typeof value === 'string' && value.trim().length > 0)
    if (!hasToken) {
      return { ok: false, errorKey: 'cdkRedeem.validation.invoiceTokenInvalid' }
    }
    return { ok: true, session }
  }

  let token = trimmed
  if (/^bearer\s+/i.test(token)) {
    token = token.replace(/^bearer\s+/i, '').trim()
  }
  if (token.startsWith(SESSION_COOKIE_PREFIX)) {
    token = token.slice(SESSION_COOKIE_PREFIX.length).trim()
  }
  if (!token || /\s/.test(token)) {
    return { ok: false, errorKey: 'cdkRedeem.validation.invoiceTokenInvalid' }
  }

  const parts = token.split('.')
  if (parts.length === 3) {
    try {
      const normalized = parts[0].replace(/-/g, '+').replace(/_/g, '/')
      const padded = normalized + '='.repeat((4 - (normalized.length % 4)) % 4)
      const header = JSON.parse(atob(padded)) as Record<string, unknown>
      if (typeof header.alg === 'string' && header.alg.trim().toLowerCase() !== 'dir') {
        return { ok: true, session: { accessToken: token } }
      }
    } catch {
      // Fall through to treat as opaque/JWE sessionToken
    }
  }
  return { ok: true, session: { sessionToken: token } }
}

const ZERO_DECIMAL_CURRENCIES = new Set([
  'BIF',
  'CLP',
  'DJF',
  'GNF',
  'JPY',
  'KMF',
  'KRW',
  'MGA',
  'PYG',
  'RWF',
  'UGX',
  'VND',
  'VUV',
  'XAF',
  'XOF',
  'XPF',
])

const THREE_DECIMAL_CURRENCIES = new Set(['BHD', 'JOD', 'KWD', 'OMR', 'TND'])

/**
 * Formats Stripe minor-unit amounts into a clean display string such as
 * "SEK 896.00" or "CLP 86,365".
 */
export function formatCDKInvoiceAmount(amountMinor: number, currency: string): string {
  const code = (currency || '').trim().toUpperCase()
  if (!Number.isFinite(amountMinor)) {
    return code || '-'
  }
  const decimals = ZERO_DECIMAL_CURRENCIES.has(code)
    ? 0
    : THREE_DECIMAL_CURRENCIES.has(code)
      ? 3
      : 2
  const divisor = 10 ** decimals
  const major = amountMinor / divisor
  const formatted = major.toLocaleString('en-US', {
    minimumFractionDigits: decimals,
    maximumFractionDigits: decimals,
  })
  return code ? `${code} ${formatted}` : formatted
}

/**
 * Normalizes upstream plan_id / plan / title values to a clean tier label
 * (e.g. "Plus", "Pro 100", "Pro 200") without product prefix or region suffix.
 */
export function formatCDKPlanTier(
  planId?: string | null,
  plan?: string | null,
  fallback?: string | null,
): string {
  const candidates = [planId, plan, fallback]
    .map((value) => (typeof value === 'string' ? value.trim() : ''))
    .filter(Boolean)

  for (const candidate of candidates) {
    for (const [pattern, label] of PLAN_TIER_MATCHERS) {
      if (pattern.test(candidate)) {
        return label
      }
    }
  }

  if (candidates.length === 0) return ''
  return candidates[0]
    .replace(/^chatgpt\s+/i, '')
    .replace(/\s+[A-Z]{2}$/, '')
    .replace(/[_-]+/g, ' ')
    .replace(/\s{2,}/g, ' ')
    .trim()
}
