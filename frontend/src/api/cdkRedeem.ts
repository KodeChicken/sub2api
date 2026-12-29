/**
 * Public white-label CDK Redemption API client.
 *
 * Uses a dedicated Axios instance so anonymous users never trigger the
 * authenticated apiClient's 401 token-refresh or login redirect behavior.
 */

import axios, { type AxiosError, type AxiosInstance, type AxiosResponse, type InternalAxiosRequestConfig } from 'axios'
import type { ApiResponse } from '@/types'
import { getLocale } from '@/i18n'
import { getAPIBaseURL } from './url'

export interface CDKRedeemAPIError {
  status: number
  code?: number | string
  reason?: string
  message: string
  metadata?: Record<string, unknown>
  retryAfter?: number
}

export interface CDKPreviewResponse {
  redemption_token: string
  credential_type: string
  product?: string
  plan?: string
  plan_id?: string
  title?: string
  expires_at?: string
  raw_summary?: string
}

export interface CDKPreflightRequest {
  redemption_token: string
  session: Record<string, unknown>
}

export interface CDKPreflightResponse {
  status: 'pricing' | 'ready'
  retry_after?: number
  preflight_token?: string
  account_email?: string
  product?: string
  plan?: string
  plan_id?: string
  billing_required?: boolean
}

export interface CDKBillingAddress {
  line1: string
  line2?: string
  city: string
  state: string
  postal_code: string
  country: string
}

export interface CDKCreateRedemptionRequest {
  preflight_token: string
  client_request_id: string
  billing_name?: string
  billing_address?: CDKBillingAddress
}

export type CDKRedemptionStatus =
  | 'pending'
  | 'queued'
  | 'processing'
  | 'requires_action'
  | 'needs_session'
  | 'cancelling'
  | 'completed'
  | 'failed'
  | 'cancelled'
  | (string & {})

export interface CDKRequiredAction {
  type: string
  expires_at?: string
}

export interface CDKSanitizedRedemption {
  id: string
  status: CDKRedemptionStatus
  product?: string
  plan?: string
  plan_id?: string
  account_email?: string
  billing_name?: string
  result_error_code?: string
  failure_reason?: string
  failure_code?: string
  message?: string
  required_action?: CDKRequiredAction | null
  created_at?: string
  updated_at?: string
  completed_at?: string
  expires_at?: string
  [key: string]: unknown
}

export interface CDKCreateRedemptionResponse {
  order: CDKSanitizedRedemption
  order_token: string
}

export interface CDKRedemptionEnvelope {
  order: CDKSanitizedRedemption
}

export interface CDKInvoice {
  id?: string
  number?: string
  invoice_number?: string
  status?: string
  product?: string
  plan?: string
  account_email?: string
  billing_name?: string
  billing_address?: Partial<CDKBillingAddress>
  issued_at?: string
  created_at?: string
  paid_at?: string
  hosted_invoice_url?: string
  invoice_pdf?: string
  pdf_url?: string
  [key: string]: unknown
}

export interface CDKInvoiceResponse {
  invoice: CDKInvoice
}

export interface CDKVerificationSessionResponse {
  provider: 'stripe'
  publishable_key: string
  client_secret: string
  expires_at?: string
}

export interface CDKVerificationCodeResponse {
  available: boolean
  code?: string
  expires_at?: string
}

export interface CDKCodeLookup {
  cdk_code?: string
  code?: string
  masked_code?: string
  status?: string
  product?: string
  plan?: string
  plan_id?: string
  title?: string
  credential_type?: string
  account_email?: string
  used_at?: string
  redeemed_at?: string
  expires_at?: string
  order_id?: string
  redemption_id?: string
  order?: CDKSanitizedRedemption
  [key: string]: unknown
}

export interface CDKCodeQueryResponse {
  lookup: CDKCodeLookup
  order_token?: string
}

export interface CDKCodeBatchResultItem {
  cdk_code?: string
  code?: string
  masked_code?: string
  found?: boolean
  status?: string
  product?: string
  plan?: string
  plan_id?: string
  title?: string
  account_email?: string
  used_at?: string
  redeemed_at?: string
  expires_at?: string
  message_code?: string
  reason?: string
  message?: string
  lookup?: CDKCodeLookup
  [key: string]: unknown
}

export interface CDKCodeBatchQueryResponse {
  total: number
  max: number
  results: CDKCodeBatchResultItem[]
}

export interface CDKDiscountEligibility {
  eligible: boolean
  percent_off: number
  reason?: string
}

export interface CDKUpgradePlan {
  id: string
  label: string
  eligible: boolean
  reason?: string
}

export interface CDKAccountCheckResponse {
  account_email: string
  account_status: string
  current_plan: string
  plus_50_percent_discount: CDKDiscountEligibility
  upgrade: {
    eligible: boolean
    reason?: string
    plans: CDKUpgradePlan[]
  }
}

export interface CDKAccountInvoiceItem {
  id: string
  created_at: string
  amount: number
  currency: string
  status: string
  plan?: string
  downloadable: boolean
}

export interface CDKAccountInvoiceListResponse {
  account_email?: string
  invoices: CDKAccountInvoiceItem[]
}

export interface CDKDownloadedInvoiceBlob {
  blob: Blob
  filename: string
}

export const cdkRedeemClient: AxiosInstance = axios.create({
  baseURL: getAPIBaseURL(),
  timeout: 30000,
  headers: {
    'Content-Type': 'application/json',
  },
})

function parsePositiveSeconds(value: unknown): number | undefined {
  if (typeof value === 'number' && Number.isFinite(value) && value > 0) {
    return Math.ceil(value)
  }
  if (typeof value === 'string') {
    const trimmed = value.trim()
    if (/^\d+$/.test(trimmed)) {
      const parsed = Number(trimmed)
      if (parsed > 0) return parsed
    }
  }
  return undefined
}

function extractRetryAfter(headers: unknown, metadata?: Record<string, unknown>): number | undefined {
  const headerMap = headers as Record<string, unknown> | undefined
  const fromHeader = parsePositiveSeconds(headerMap?.['retry-after'] ?? headerMap?.['Retry-After'])
  if (fromHeader !== undefined) return fromHeader
  return parsePositiveSeconds(metadata?.retry_after ?? metadata?.retry_after_seconds)
}

function buildError(
  status: number,
  payload: Record<string, unknown>,
  fallbackMessage: string,
  headers?: unknown,
): CDKRedeemAPIError {
  const metadata =
    payload.metadata && typeof payload.metadata === 'object' && !Array.isArray(payload.metadata)
      ? (payload.metadata as Record<string, unknown>)
      : undefined
  const reason = typeof payload.reason === 'string' && payload.reason.trim() ? payload.reason.trim() : undefined
  const code =
    typeof payload.code === 'number' || typeof payload.code === 'string'
      ? payload.code
      : undefined
  const message =
    typeof payload.message === 'string' && payload.message.trim()
      ? payload.message
      : typeof payload.detail === 'string' && payload.detail.trim()
        ? payload.detail
        : fallbackMessage

  return {
    status,
    code,
    reason,
    message,
    metadata,
    retryAfter: extractRetryAfter(headers, metadata),
  }
}

cdkRedeemClient.interceptors.request.use(
  (config: InternalAxiosRequestConfig) => {
    if (config.headers) {
      config.headers['Accept-Language'] = getLocale()
    }
    return config
  },
  (error) => Promise.reject(error),
)

cdkRedeemClient.interceptors.response.use(
  (response: AxiosResponse) => {
    const body = response.data as ApiResponse<unknown>
    if (body && typeof body === 'object' && 'code' in body) {
      if (body.code === 0) {
        response.data = body.data
        return response
      }
      return Promise.reject(
        buildError(
          response.status,
          body as unknown as Record<string, unknown>,
          'Request failed',
          response.headers,
        ),
      )
    }
    return response
  },
  async (error: AxiosError<ApiResponse<unknown>>) => {
    if (error.code === 'ERR_CANCELED' || axios.isCancel(error)) {
      return Promise.reject(error)
    }

    if (error.response) {
      let payload: Record<string, unknown> = {}
      const rawData = error.response.data as unknown
      if (rawData instanceof Blob) {
        try {
          const text = await rawData.text()
          const parsed = JSON.parse(text) as unknown
          if (parsed && typeof parsed === 'object' && !Array.isArray(parsed)) {
            payload = parsed as Record<string, unknown>
          }
        } catch {
          payload = {}
        }
      } else if (rawData && typeof rawData === 'object' && !Array.isArray(rawData)) {
        payload = rawData as Record<string, unknown>
      }
      return Promise.reject(
        buildError(error.response.status, payload, error.message || 'Request failed', error.response.headers),
      )
    }

    const networkError: CDKRedeemAPIError = {
      status: 0,
      code: error.code || 'ERR_NETWORK',
      message: error.message || 'Network error',
    }
    return Promise.reject(networkError)
  },
)

function orderPath(id: string, suffix = ''): string {
  return `/cdk-redeem/redemptions/${encodeURIComponent(id)}${suffix}`
}

function parseDownloadFilename(contentDisposition: unknown, fallbackId: string): string {
  if (typeof contentDisposition === 'string' && contentDisposition.trim()) {
    const utf8Match = contentDisposition.match(/filename\*\s*=\s*UTF-8''([^;]+)/i)
    if (utf8Match?.[1]) {
      try {
        const decoded = decodeURIComponent(utf8Match[1].trim())
        if (decoded) return decoded
      } catch {
        // Ignore malformed percent-encoding and try quoted filename
      }
    }
    const quotedMatch = contentDisposition.match(/filename\s*=\s*"([^"]+)"/i)
    if (quotedMatch?.[1]?.trim()) {
      return quotedMatch[1].trim()
    }
    const plainMatch = contentDisposition.match(/filename\s*=\s*([^;]+)/i)
    if (plainMatch?.[1]?.trim()) {
      return plainMatch[1].trim()
    }
  }
  const safeId = fallbackId.replace(/[^A-Za-z0-9._-]+/g, '_') || 'document'
  return `Invoice-${safeId}.pdf`
}

export const cdkRedeemAPI = {
  async previewCode(code: string): Promise<CDKPreviewResponse> {
    const { data } = await cdkRedeemClient.post<CDKPreviewResponse>('/cdk-redeem/previews', { code })
    return data
  },

  async preflight(payload: CDKPreflightRequest): Promise<CDKPreflightResponse> {
    const { data } = await cdkRedeemClient.post<CDKPreflightResponse>('/cdk-redeem/preflights', payload)
    return data
  },

  async createRedemption(
    payload: CDKCreateRedemptionRequest,
    idempotencyKey: string,
  ): Promise<CDKCreateRedemptionResponse> {
    const { data } = await cdkRedeemClient.post<CDKCreateRedemptionResponse>(
      '/cdk-redeem/redemptions',
      payload,
      {
        headers: {
          'Idempotency-Key': idempotencyKey,
        },
      },
    )
    return data
  },

  async getRedemption(id: string, orderToken: string): Promise<CDKRedemptionEnvelope> {
    const { data } = await cdkRedeemClient.get<CDKRedemptionEnvelope>(orderPath(id), {
      headers: {
        'X-CDK-Order-Token': orderToken,
      },
    })
    return data
  },

  async refreshAccountSession(
    id: string,
    orderToken: string,
    session: Record<string, unknown>,
    idempotencyKey: string,
  ): Promise<CDKRedemptionEnvelope> {
    const { data } = await cdkRedeemClient.put<CDKRedemptionEnvelope>(
      orderPath(id, '/account-session'),
      { session },
      {
        headers: {
          'X-CDK-Order-Token': orderToken,
          'Idempotency-Key': idempotencyKey,
        },
      },
    )
    return data
  },

  async cancelRedemption(
    id: string,
    orderToken: string,
    idempotencyKey: string,
  ): Promise<CDKRedemptionEnvelope> {
    const { data } = await cdkRedeemClient.post<CDKRedemptionEnvelope>(
      orderPath(id, '/cancellations'),
      {},
      {
        headers: {
          'X-CDK-Order-Token': orderToken,
          'Idempotency-Key': idempotencyKey,
        },
      },
    )
    return data
  },

  async getInvoice(id: string, orderToken: string): Promise<CDKInvoiceResponse> {
    const { data } = await cdkRedeemClient.get<CDKInvoiceResponse>(orderPath(id, '/invoice'), {
      headers: {
        'X-CDK-Order-Token': orderToken,
      },
    })
    return data
  },

  async createVerificationSession(
    id: string,
    orderToken: string,
  ): Promise<CDKVerificationSessionResponse> {
    const { data } = await cdkRedeemClient.post<CDKVerificationSessionResponse>(
      orderPath(id, '/verification-sessions'),
      {},
      {
        headers: {
          'X-CDK-Order-Token': orderToken,
        },
      },
    )
    return data
  },

  async getVerificationCode(
    id: string,
    orderToken: string,
  ): Promise<CDKVerificationCodeResponse> {
    const { data } = await cdkRedeemClient.get<CDKVerificationCodeResponse>(
      orderPath(id, '/verification-code'),
      {
        headers: {
          'X-CDK-Order-Token': orderToken,
        },
      },
    )
    return data
  },

  async submitVerificationResult(
    id: string,
    orderToken: string,
  ): Promise<CDKRedemptionEnvelope> {
    const { data } = await cdkRedeemClient.post<CDKRedemptionEnvelope>(
      orderPath(id, '/verification-results'),
      {},
      {
        headers: {
          'X-CDK-Order-Token': orderToken,
        },
      },
    )
    return data
  },

  async queryCode(code: string): Promise<CDKCodeQueryResponse> {
    const { data } = await cdkRedeemClient.post<CDKCodeQueryResponse>('/cdk-redeem/code-queries', {
      code,
    })
    return data
  },

  async batchQueryCodes(codes: string[]): Promise<CDKCodeBatchQueryResponse> {
    const { data } = await cdkRedeemClient.post<CDKCodeBatchQueryResponse>(
      '/cdk-redeem/code-batch-queries',
      { codes },
    )
    return data
  },

  async checkAccount(session: Record<string, unknown>): Promise<CDKAccountCheckResponse> {
    const { data } = await cdkRedeemClient.post<CDKAccountCheckResponse>(
      '/cdk-redeem/account-checks',
      { session },
    )
    return data
  },

  async listAccountInvoices(
    session: Record<string, unknown>,
  ): Promise<CDKAccountInvoiceListResponse> {
    const { data } = await cdkRedeemClient.post<CDKAccountInvoiceListResponse>(
      '/cdk-redeem/account-invoices',
      { session },
    )
    return data
  },

  async downloadAccountInvoicePdf(
    session: Record<string, unknown>,
    invoiceId: string,
  ): Promise<CDKDownloadedInvoiceBlob> {
    const response = await cdkRedeemClient.post<Blob>(
      '/cdk-redeem/account-invoices/download',
      { session, invoice_id: invoiceId },
      { responseType: 'blob' },
    )
    const filename = parseDownloadFilename(response.headers?.['content-disposition'], invoiceId)
    return {
      blob: response.data,
      filename,
    }
  },
}

export default cdkRedeemAPI
