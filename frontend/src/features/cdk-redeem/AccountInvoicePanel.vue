<template>
  <div class="space-y-6">
    <section class="card space-y-5 p-6">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.invoiceDownload.title') }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.invoiceDownload.hint') }}
        </p>
      </div>

      <div class="rounded-xl border border-primary-200 bg-primary-50/70 p-4 text-xs text-primary-900 dark:border-primary-800/60 dark:bg-primary-900/15 dark:text-primary-200">
        <p class="font-medium">{{ t('cdkRedeem.redeem.sessionGuideTitle') }}</p>
        <p class="mt-1 leading-relaxed text-primary-800 dark:text-primary-300">
          {{ t('cdkRedeem.redeem.sessionGuideStep2Prefix') }}
          <a
            href="https://chatgpt.com/api/auth/session"
            target="_blank"
            rel="noopener noreferrer"
            class="font-mono underline hover:opacity-80"
          >
            https://chatgpt.com/api/auth/session
          </a>
          · {{ t('cdkRedeem.invoiceDownload.privacyNote') }}
        </p>
      </div>

      <form class="space-y-4" @submit.prevent="handleQuery">
        <div>
          <label for="cdk-invoice-session" class="input-label">
            {{ t('cdkRedeem.invoiceDownload.inputLabel') }}
          </label>
          <textarea
            id="cdk-invoice-session"
            v-model="sessionInput"
            data-testid="invoice-session-input"
            rows="6"
            spellcheck="false"
            class="input mt-1 font-mono text-xs"
            :placeholder="t('cdkRedeem.invoiceDownload.inputPlaceholder')"
            :disabled="loading"
          ></textarea>
        </div>

        <div
          v-if="retryCountdown > 0"
          data-testid="invoice-rate-limit"
          class="rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-sm text-amber-800 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200"
        >
          {{ t('cdkRedeem.errors.RATE_LIMITED_WITH_RETRY', { seconds: retryCountdown }) }}
        </div>

        <div
          v-else-if="errorMessage"
          data-testid="invoice-error"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ errorMessage }}
        </div>

        <button
          type="submit"
          data-testid="invoice-query-btn"
          class="btn btn-primary"
          :disabled="loading || retryCountdown > 0 || !sessionInput.trim()"
        >
          <span
            v-if="loading"
            class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
          ></span>
          {{ loading ? t('cdkRedeem.invoiceDownload.querying') : t('cdkRedeem.invoiceDownload.queryButton') }}
        </button>
      </form>
    </section>

    <section
      v-if="hasQueried"
      data-testid="invoice-list-card"
      class="card space-y-4 p-6"
    >
      <div class="flex flex-wrap items-center justify-between gap-2">
        <div class="space-y-0.5">
          <h3 class="text-base font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.invoiceDownload.listTitle') }}
          </h3>
          <p v-if="accountEmail" class="text-xs text-gray-500 dark:text-gray-400">
            {{ accountEmail }}
          </p>
        </div>
        <span class="rounded-full bg-gray-100 px-3 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-300">
          {{ t('cdkRedeem.lookup.totalCount', { count: invoices.length }) }}
        </span>
      </div>

      <div
        v-if="invoices.length === 0"
        data-testid="invoice-empty-state"
        class="rounded-xl border border-dashed border-gray-200 px-4 py-8 text-center text-sm text-gray-500 dark:border-dark-700 dark:text-gray-400"
      >
        {{ t('cdkRedeem.invoiceDownload.empty') }}
      </div>

      <div v-else class="overflow-x-auto">
        <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
          <thead>
            <tr class="text-left text-xs font-medium uppercase tracking-wider text-gray-500 dark:text-gray-400">
              <th class="py-2.5 pr-4">{{ t('cdkRedeem.invoiceDownload.colDate') }}</th>
              <th class="py-2.5 pr-4">{{ t('cdkRedeem.invoiceDownload.colPlan') }}</th>
              <th class="py-2.5 pr-4">{{ t('cdkRedeem.invoiceDownload.colAmount') }}</th>
              <th class="py-2.5 pr-4">{{ t('cdkRedeem.invoiceDownload.colStatus') }}</th>
              <th class="py-2.5 text-right">{{ t('cdkRedeem.invoiceDownload.colAction') }}</th>
            </tr>
          </thead>
          <tbody class="divide-y divide-gray-100 dark:divide-dark-700/70">
            <tr v-for="item in invoices" :key="item.id">
              <td class="whitespace-nowrap py-3 pr-4 text-gray-700 dark:text-gray-300">
                {{ formatCDKDateTime(item.created_at) }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4 font-medium text-gray-900 dark:text-white">
                {{ formatCDKPlanTier(item.plan) || '-' }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4 font-mono text-gray-900 dark:text-white">
                {{ formatCDKInvoiceAmount(item.amount, item.currency) }}
              </td>
              <td class="whitespace-nowrap py-3 pr-4">
                <span
                  class="rounded-full px-2.5 py-0.5 text-xs font-medium"
                  :class="statusBadgeClass(item.status)"
                >
                  {{ formatStatus(item.status) }}
                </span>
              </td>
              <td class="whitespace-nowrap py-3 text-right">
                <button
                  v-if="item.downloadable"
                  type="button"
                  :data-testid="`download-invoice-btn-${item.id}`"
                  class="btn btn-primary btn-sm"
                  :disabled="downloadingId !== null || retryCountdown > 0"
                  @click="handleDownload(item)"
                >
                  <span
                    v-if="downloadingId === item.id"
                    class="mr-1.5 h-3.5 w-3.5 animate-spin rounded-full border-2 border-white border-t-transparent"
                  ></span>
                  {{
                    downloadingId === item.id
                      ? t('cdkRedeem.invoiceDownload.downloadingPdf')
                      : t('cdkRedeem.invoiceDownload.downloadPdfButton')
                  }}
                </button>
                <span v-else class="text-xs text-gray-400 dark:text-gray-500">
                  {{ t('cdkRedeem.invoiceDownload.notAvailable') }}
                </span>
              </td>
            </tr>
          </tbody>
        </table>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cdkRedeemAPI, type CDKAccountInvoiceItem } from '@/api/cdkRedeem'
import { extractCDKErrorReason, extractCDKRetryAfter, resolveCDKErrorMessage } from './errorMessages'
import {
  formatCDKDateTime,
  formatCDKInvoiceAmount,
  formatCDKPlanTier,
  parseAndValidateInvoiceSessionInput,
} from './sessionValidation'

const { t } = useI18n()

const sessionInput = ref('')
const loading = ref(false)
const downloadingId = ref<string | null>(null)
const errorMessage = ref('')
const hasQueried = ref(false)
const accountEmail = ref('')
const invoices = ref<CDKAccountInvoiceItem[]>([])
const retryCountdown = ref(0)
let retryTimer: ReturnType<typeof setInterval> | null = null

function clearRetryTimer() {
  if (retryTimer !== null) {
    clearInterval(retryTimer)
    retryTimer = null
  }
  retryCountdown.value = 0
}

function startRateLimitCountdown(seconds: number) {
  clearRetryTimer()
  retryCountdown.value = Math.max(1, Math.ceil(seconds))
  retryTimer = setInterval(() => {
    if (retryCountdown.value <= 1) {
      clearRetryTimer()
    } else {
      retryCountdown.value -= 1
    }
  }, 1000)
}

function formatStatus(status: string | undefined): string {
  switch ((status || '').toLowerCase()) {
    case 'paid':
      return t('cdkRedeem.invoiceDownload.statusPaid')
    case 'open':
      return t('cdkRedeem.invoiceDownload.statusOpen')
    case 'void':
      return t('cdkRedeem.invoiceDownload.statusVoid')
    case 'draft':
      return t('cdkRedeem.invoiceDownload.statusDraft')
    default:
      return status || '-'
  }
}

function statusBadgeClass(status: string | undefined): string {
  switch ((status || '').toLowerCase()) {
    case 'paid':
      return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'
    case 'open':
      return 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200'
    default:
      return 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
  }
}

function handleError(err: unknown) {
  const e = err as { status?: number }
  const isRateLimited = e?.status === 429 || extractCDKErrorReason(err) === 'RATE_LIMITED'
  if (isRateLimited) {
    startRateLimitCountdown(extractCDKRetryAfter(err) ?? 60)
  } else {
    errorMessage.value = resolveCDKErrorMessage(err, t)
  }
}

async function handleQuery() {
  if (loading.value || retryCountdown.value > 0) return
  errorMessage.value = ''

  const validated = parseAndValidateInvoiceSessionInput(sessionInput.value)
  if (!validated.ok) {
    errorMessage.value = t(validated.errorKey)
    return
  }

  loading.value = true
  hasQueried.value = false
  accountEmail.value = ''
  invoices.value = []
  try {
    const res = await cdkRedeemAPI.listAccountInvoices(validated.session)
    accountEmail.value = res.account_email || ''
    invoices.value = Array.isArray(res.invoices) ? res.invoices : []
    hasQueried.value = true
  } catch (err) {
    handleError(err)
  } finally {
    loading.value = false
  }
}

function triggerBlobDownload(blob: Blob, filename: string) {
  const objectUrl = URL.createObjectURL(blob)
  try {
    const link = document.createElement('a')
    link.href = objectUrl
    link.download = filename
    link.rel = 'noopener noreferrer'
    document.body.appendChild(link)
    link.click()
    document.body.removeChild(link)
  } finally {
    URL.revokeObjectURL(objectUrl)
  }
}

async function handleDownload(item: CDKAccountInvoiceItem) {
  if (downloadingId.value !== null || retryCountdown.value > 0 || !item.downloadable) return
  errorMessage.value = ''

  const validated = parseAndValidateInvoiceSessionInput(sessionInput.value)
  if (!validated.ok) {
    errorMessage.value = t(validated.errorKey)
    return
  }

  downloadingId.value = item.id
  try {
    const { blob, filename } = await cdkRedeemAPI.downloadAccountInvoicePdf(validated.session, item.id)
    triggerBlobDownload(blob, filename)
  } catch (err) {
    handleError(err)
  } finally {
    downloadingId.value = null
  }
}

onBeforeUnmount(() => {
  clearRetryTimer()
})
</script>
