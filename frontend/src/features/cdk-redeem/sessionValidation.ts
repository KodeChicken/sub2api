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
