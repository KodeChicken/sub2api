<template>
  <div class="space-y-6">
    <!-- Single code lookup -->
    <section class="card space-y-4 p-6">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.lookup.singleTitle') }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.lookup.singleHint') }}
        </p>
      </div>

      <form class="flex flex-col gap-3 sm:flex-row" @submit.prevent="handleSingleLookup">
        <input
          v-model="singleCode"
          data-testid="lookup-single-input"
          type="text"
          autocomplete="off"
          spellcheck="false"
          class="input flex-1 font-mono"
          :placeholder="t('cdkRedeem.redeem.codePlaceholder')"
          :disabled="singleLoading"
        />
        <button
          type="submit"
          data-testid="lookup-single-btn"
          class="btn btn-primary sm:w-auto"
          :disabled="singleLoading || !singleCode.trim()"
        >
          <span
            v-if="singleLoading"
            class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
          ></span>
          {{ singleLoading ? t('cdkRedeem.lookup.querying') : t('cdkRedeem.lookup.queryButton') }}
        </button>
      </form>

      <div
        v-if="singleError"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ singleError }}
      </div>

      <div
        v-if="singleResult"
        data-testid="lookup-single-result"
        class="space-y-4 rounded-xl border border-gray-200 bg-gray-50 p-4 dark:border-dark-700 dark:bg-dark-800/50"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <p class="font-mono text-sm font-medium text-gray-900 dark:text-white">
            {{ singleResult.lookup.cdk_code || singleResult.lookup.masked_code || singleResult.lookup.code || t('cdkRedeem.lookup.codeFallback') }}
          </p>
          <span class="rounded-full bg-primary-100 px-2.5 py-0.5 text-xs font-semibold text-primary-800 dark:bg-primary-900/40 dark:text-primary-200">
            {{ singleResult.lookup.status || '-' }}
          </span>
        </div>

        <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-2">
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.plan') }}</dt>
            <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">
              {{
                [singleResult.lookup.product, singleResult.lookup.plan || singleResult.lookup.title]
                  .filter(Boolean)
                  .join(' · ') || '-'
              }}
            </dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.accountEmail') }}</dt>
            <dd class="mt-0.5 break-all font-medium text-gray-900 dark:text-white">
              {{ singleResult.lookup.account_email || singleResult.lookup.order?.account_email || '-' }}
            </dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.lookup.usedAt') }}</dt>
            <dd class="mt-0.5 text-gray-800 dark:text-gray-200">
              {{ formatCDKDateTime(singleResult.lookup.used_at || singleResult.lookup.redeemed_at) }}
            </dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.expiresAt') }}</dt>
            <dd class="mt-0.5 text-gray-800 dark:text-gray-200">
              {{ formatCDKDateTime(singleResult.lookup.expires_at) }}
            </dd>
          </div>
        </dl>

        <button
          v-if="canResumeSingle"
          type="button"
          data-testid="lookup-resume-order-btn"
          class="btn btn-primary btn-sm"
          @click="handleResumeSingle"
        >
          {{ t('cdkRedeem.lookup.resumeOrder') }}
        </button>
      </div>
    </section>

    <!-- Batch code lookup -->
    <section class="card space-y-4 p-6">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.lookup.batchTitle') }}
          </h2>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('cdkRedeem.lookup.batchHint', { max: BATCH_MAX }) }}
          </p>
        </div>
        <span
          class="rounded-full px-2.5 py-0.5 text-xs font-medium"
          :class="
            parsedBatchCodes.length > BATCH_MAX
              ? 'bg-red-100 text-red-700 dark:bg-red-900/40 dark:text-red-300'
              : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
          "
        >
          {{ parsedBatchCodes.length }} / {{ BATCH_MAX }}
        </span>
      </div>

      <form class="space-y-3" @submit.prevent="handleBatchLookup">
        <textarea
          v-model="batchInput"
          data-testid="lookup-batch-input"
          rows="5"
          spellcheck="false"
          class="input font-mono text-xs"
          :placeholder="t('cdkRedeem.lookup.batchPlaceholder')"
          :disabled="batchLoading"
        ></textarea>

        <div
          v-if="batchValidationError"
          class="rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-sm text-amber-800 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200"
        >
          {{ batchValidationError }}
        </div>

        <div
          v-if="batchError"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ batchError }}
        </div>

        <button
          type="submit"
          data-testid="lookup-batch-btn"
          class="btn btn-primary"
          :disabled="batchLoading || parsedBatchCodes.length === 0 || parsedBatchCodes.length > BATCH_MAX"
        >
          <span
            v-if="batchLoading"
            class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
          ></span>
          {{ batchLoading ? t('cdkRedeem.lookup.querying') : t('cdkRedeem.lookup.batchQueryButton') }}
        </button>
      </form>

      <div v-if="batchResult" class="space-y-3 pt-2">
        <div class="flex flex-wrap gap-2">
          <span class="rounded-full bg-gray-100 px-3 py-1 text-xs font-medium text-gray-800 dark:bg-dark-700 dark:text-gray-200">
            {{ t('cdkRedeem.lookup.totalCount', { count: batchResult.total }) }}
          </span>
          <span
            v-for="entry in batchSummary"
            :key="entry.status"
            class="rounded-full bg-primary-50 px-3 py-1 text-xs font-medium text-primary-700 dark:bg-primary-900/30 dark:text-primary-300"
          >
            {{ entry.status }}: {{ entry.count }}
          </span>
        </div>

        <div class="overflow-x-auto rounded-xl border border-gray-200 dark:border-dark-700">
          <table class="min-w-full divide-y divide-gray-200 text-sm dark:divide-dark-700">
            <thead class="bg-gray-50 dark:bg-dark-800">
              <tr>
                <th class="px-4 py-2.5 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('cdkRedeem.lookup.colCode') }}
                </th>
                <th class="px-4 py-2.5 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('cdkRedeem.lookup.colStatus') }}
                </th>
                <th class="px-4 py-2.5 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('cdkRedeem.lookup.colPlan') }}
                </th>
                <th class="px-4 py-2.5 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('cdkRedeem.lookup.colEmail') }}
                </th>
                <th class="px-4 py-2.5 text-left text-xs font-medium text-gray-500 dark:text-gray-400">
                  {{ t('cdkRedeem.lookup.colTime') }}
                </th>
              </tr>
            </thead>
            <tbody class="divide-y divide-gray-100 bg-white dark:divide-dark-800 dark:bg-dark-900/40">
              <tr v-for="(item, idx) in normalizedBatchRows" :key="`${item.code}-${idx}`">
                <td class="whitespace-nowrap px-4 py-2.5 font-mono text-xs text-gray-900 dark:text-white">
                  {{ item.code }}
                </td>
                <td class="whitespace-nowrap px-4 py-2.5">
                  <span class="rounded bg-gray-100 px-2 py-0.5 text-xs font-medium text-gray-700 dark:bg-dark-700 dark:text-gray-200">
                    {{ item.status }}
                  </span>
                </td>
                <td class="whitespace-nowrap px-4 py-2.5 text-xs text-gray-700 dark:text-gray-300">
                  {{ item.plan }}
                </td>
                <td class="px-4 py-2.5 text-xs text-gray-700 dark:text-gray-300">
                  {{ item.email }}
                </td>
                <td class="whitespace-nowrap px-4 py-2.5 text-xs text-gray-500 dark:text-gray-400">
                  {{ item.time }}
                </td>
              </tr>
            </tbody>
          </table>
        </div>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import {
  cdkRedeemAPI,
  type CDKCodeBatchQueryResponse,
  type CDKCodeQueryResponse,
  type CDKSanitizedRedemption,
} from '@/api/cdkRedeem'
import { resolveCDKErrorMessage } from './errorMessages'
import { extractLookupOrderId, formatCDKDateTime } from './sessionValidation'

const BATCH_MAX = 100

const emit = defineEmits<{
  (e: 'resume-order', payload: { orderId: string; orderToken: string; order?: CDKSanitizedRedemption }): void
}>()

const { t } = useI18n()

const singleCode = ref('')
const singleLoading = ref(false)
const singleError = ref('')
const singleResult = ref<CDKCodeQueryResponse | null>(null)

const batchInput = ref('')
const batchLoading = ref(false)
const batchError = ref('')
const batchResult = ref<CDKCodeBatchQueryResponse | null>(null)

const parsedBatchCodes = computed(() =>
  batchInput.value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean),
)

const batchValidationError = computed(() => {
  if (parsedBatchCodes.value.length > BATCH_MAX) {
    return t('cdkRedeem.lookup.batchMaxExceeded', { max: BATCH_MAX })
  }
  return ''
})

const singleOrderId = computed(() => extractLookupOrderId(singleResult.value?.lookup))
const canResumeSingle = computed(() =>
  Boolean(singleResult.value?.order_token && singleOrderId.value),
)

const normalizedBatchRows = computed(() => {
  const results = batchResult.value?.results ?? []
  return results.map((item) => {
    const nested = item.lookup
    const status =
      item.status ||
      nested?.status ||
      (item.found === false ? t('cdkRedeem.lookup.notFound') : item.message_code || item.reason || '-')
    const plan =
      [item.product || nested?.product, item.plan || nested?.plan || item.title || nested?.title]
        .filter(Boolean)
        .join(' · ') || '-'
    const email = item.account_email || nested?.account_email || nested?.order?.account_email || '-'
    const usedAt = item.used_at || item.redeemed_at || nested?.used_at || nested?.redeemed_at
    const expiresAt = item.expires_at || nested?.expires_at
    return {
      code: item.cdk_code || item.masked_code || nested?.cdk_code || nested?.masked_code || item.code || nested?.code || '-',
      status,
      plan,
      email,
      time: usedAt ? formatCDKDateTime(usedAt) : formatCDKDateTime(expiresAt),
    }
  })
})

const batchSummary = computed(() => {
  const counts = new Map<string, number>()
  for (const row of normalizedBatchRows.value) {
    counts.set(row.status, (counts.get(row.status) || 0) + 1)
  }
  return Array.from(counts, ([status, count]) => ({ status, count }))
})

async function handleSingleLookup() {
  const code = singleCode.value.trim()
  if (!code || singleLoading.value) return
  singleLoading.value = true
  singleError.value = ''
  singleResult.value = null
  try {
    singleResult.value = await cdkRedeemAPI.queryCode(code)
  } catch (err) {
    singleError.value = resolveCDKErrorMessage(err, t)
  } finally {
    singleLoading.value = false
  }
}

function handleResumeSingle() {
  if (!singleResult.value?.order_token || !singleOrderId.value) return
  emit('resume-order', {
    orderId: singleOrderId.value,
    orderToken: singleResult.value.order_token,
    order: singleResult.value.lookup.order,
  })
}

async function handleBatchLookup() {
  const codes = parsedBatchCodes.value
  if (codes.length === 0 || codes.length > BATCH_MAX || batchLoading.value) return
  batchLoading.value = true
  batchError.value = ''
  batchResult.value = null
  try {
    batchResult.value = await cdkRedeemAPI.batchQueryCodes(codes)
  } catch (err) {
    batchError.value = resolveCDKErrorMessage(err, t)
  } finally {
    batchLoading.value = false
  }
}
</script>
