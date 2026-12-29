/**
 * Localized white-label error mapping for CDK Redemption backend reason codes.
 * Uses an explicit switch so locale key completeness tests verify every key statically.
 */

type TranslateFn = (key: string, params?: Record<string, unknown>) => string

interface ErrorShape {
  status?: number
  reason?: string
  code?: string | number
  message?: string
  retryAfter?: number
  retry_after_seconds?: number
  metadata?: Record<string, unknown>
}

export function extractCDKErrorReason(err: unknown): string | undefined {
  if (!err || typeof err !== 'object') return undefined
  const e = err as ErrorShape
  if (typeof e.reason === 'string' && e.reason.trim()) {
    return e.reason.trim()
  }
  return undefined
}

export function extractCDKRetryAfter(err: unknown): number | undefined {
  if (!err || typeof err !== 'object') return undefined
  const e = err as ErrorShape
  const candidates = [
    e.retryAfter,
    e.retry_after_seconds,
    e.metadata?.retry_after,
    e.metadata?.retry_after_seconds,
  ]
  for (const raw of candidates) {
    if (typeof raw === 'number' && Number.isFinite(raw) && raw > 0) {
      return Math.ceil(raw)
    }
    if (typeof raw === 'string' && /^\d+$/.test(raw.trim())) {
      const parsed = Number(raw.trim())
      if (parsed > 0) return parsed
    }
  }
  return undefined
}

export function resolveCDKErrorMessage(
  err: unknown,
  t: TranslateFn,
  fallbackKey = 'cdkRedeem.errors.UNKNOWN',
): string {
  const e = err && typeof err === 'object' ? (err as ErrorShape) : undefined
  const reason = extractCDKErrorReason(err)
  const retryAfter = extractCDKRetryAfter(err)

  if ((reason === 'RATE_LIMITED' || e?.status === 429) && retryAfter && retryAfter > 0) {
    return t('cdkRedeem.errors.RATE_LIMITED_WITH_RETRY', { seconds: retryAfter })
  }

  switch (reason) {
    case 'CDK_LOCKED':
      return t('cdkRedeem.errors.CDK_LOCKED')
    case 'INVALID_CODE':
      return t('cdkRedeem.errors.INVALID_CODE')
    case 'CODE_NOT_FOUND':
      return t('cdkRedeem.errors.CODE_NOT_FOUND')
    case 'CODE_ALREADY_USED':
      return t('cdkRedeem.errors.CODE_ALREADY_USED')
    case 'CODE_EXPIRED':
      return t('cdkRedeem.errors.CODE_EXPIRED')
    case 'SESSION_TOKEN_EXPIRED':
      return t('cdkRedeem.errors.SESSION_TOKEN_EXPIRED')
    case 'SESSION_TOKEN_INVALID':
      return t('cdkRedeem.errors.SESSION_TOKEN_INVALID')
    case 'INVALID_BILLING_NAME':
      return t('cdkRedeem.errors.INVALID_BILLING_NAME')
    case 'INVALID_BILLING_ADDRESS':
      return t('cdkRedeem.errors.INVALID_BILLING_ADDRESS')
    case 'ACCOUNT_COOLDOWN':
      return t('cdkRedeem.errors.ACCOUNT_COOLDOWN')
    case 'VERIFICATION_UNAVAILABLE':
      return t('cdkRedeem.errors.VERIFICATION_UNAVAILABLE')
    case 'VERIFICATION_NOT_COMPLETED':
      return t('cdkRedeem.errors.VERIFICATION_NOT_COMPLETED')
    case 'IDEMPOTENCY_CONFLICT':
      return t('cdkRedeem.errors.IDEMPOTENCY_CONFLICT')
    case 'OUTCOME_UNKNOWN':
      return t('cdkRedeem.errors.OUTCOME_UNKNOWN')
    case 'RATE_LIMITED':
      return t('cdkRedeem.errors.RATE_LIMITED')
    case 'CDK_UPSTREAM_UNAVAILABLE':
      return t('cdkRedeem.errors.CDK_UPSTREAM_UNAVAILABLE')
    case 'CDK_ORDER_TOKEN_INVALID':
      return t('cdkRedeem.errors.CDK_ORDER_TOKEN_INVALID')
    case 'CDK_REDEEM_DISABLED':
      return t('cdkRedeem.errors.CDK_REDEEM_DISABLED')
    case 'INVOICE_NOT_FOUND':
      return t('cdkRedeem.errors.INVOICE_NOT_FOUND')
    default:
      break
  }

  if (e?.status === 429) {
    return t('cdkRedeem.errors.RATE_LIMITED')
  }

  if (e?.message && typeof e.message === 'string' && e.message.trim() && (e.status === undefined || e.status < 500)) {
    return e.message.trim()
  }

  if (fallbackKey === 'cdkRedeem.errors.UNKNOWN') {
    return t('cdkRedeem.errors.UNKNOWN')
  }
  return t(fallbackKey)
}
