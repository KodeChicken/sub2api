<template>
  <div class="space-y-6">
    <section class="card space-y-5 p-6">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.accountCheck.title') }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.accountCheck.hint') }}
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
          · {{ t('cdkRedeem.redeem.sessionPrivacyNote') }}
        </p>
      </div>

      <form class="space-y-4" @submit.prevent="handleCheck">
        <div>
          <label for="cdk-check-session" class="input-label">
            {{ t('cdkRedeem.redeem.sessionLabel') }}
          </label>
          <textarea
            id="cdk-check-session"
            v-model="sessionInput"
            data-testid="account-check-input"
            rows="6"
            spellcheck="false"
            class="input mt-1 font-mono text-xs"
            :placeholder="t('cdkRedeem.redeem.sessionPlaceholder')"
            :disabled="loading"
          ></textarea>
        </div>

        <div
          v-if="retryCountdown > 0"
          data-testid="account-check-rate-limit"
          class="rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-sm text-amber-800 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200"
        >
          {{ t('cdkRedeem.errors.RATE_LIMITED_WITH_RETRY', { seconds: retryCountdown }) }}
        </div>

        <div
          v-else-if="errorMessage"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ errorMessage }}
        </div>

        <button
          type="submit"
          data-testid="account-check-btn"
          class="btn btn-primary"
          :disabled="loading || retryCountdown > 0 || !sessionInput.trim()"
        >
          <span
            v-if="loading"
            class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
          ></span>
          {{ loading ? t('cdkRedeem.accountCheck.checking') : t('cdkRedeem.accountCheck.checkButton') }}
        </button>
      </form>
    </section>

    <section
      v-if="result"
      data-testid="account-check-result"
      class="card space-y-5 p-6"
    >
      <dl class="grid grid-cols-1 gap-3 text-sm sm:grid-cols-3">
        <div class="rounded-xl border border-gray-200 bg-gray-50 p-3.5 dark:border-dark-700 dark:bg-dark-800/50">
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.accountEmail') }}</dt>
          <dd class="mt-1 break-all font-medium text-gray-900 dark:text-white">{{ result.account_email || '-' }}</dd>
        </div>
        <div class="rounded-xl border border-gray-200 bg-gray-50 p-3.5 dark:border-dark-700 dark:bg-dark-800/50">
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.accountCheck.accountStatus') }}</dt>
          <dd class="mt-1 font-medium text-gray-900 dark:text-white">{{ result.account_status || '-' }}</dd>
        </div>
        <div class="rounded-xl border border-gray-200 bg-gray-50 p-3.5 dark:border-dark-700 dark:bg-dark-800/50">
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.accountCheck.currentPlan') }}</dt>
          <dd class="mt-1 font-medium text-gray-900 dark:text-white">{{ result.current_plan || '-' }}</dd>
        </div>
      </dl>

      <!-- Plus 50% discount eligibility badge -->
      <div class="rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.accountCheck.discountTitle') }}
          </h3>
          <span
            data-testid="discount-eligibility-badge"
            class="rounded-full px-3 py-0.5 text-xs font-semibold"
            :class="
              result.plus_50_percent_discount.eligible
                ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'
                : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
            "
          >
            {{
              result.plus_50_percent_discount.eligible
                ? t('cdkRedeem.accountCheck.eligibleWithPercent', { percent: result.plus_50_percent_discount.percent_off })
                : t('cdkRedeem.accountCheck.notEligible')
            }}
          </span>
        </div>
        <p
          v-if="result.plus_50_percent_discount.reason"
          class="mt-2 text-xs text-gray-600 dark:text-gray-400"
        >
          {{ result.plus_50_percent_discount.reason }}
        </p>
      </div>

      <!-- Upgrade eligibility plans (strictly no price fields) -->
      <div class="space-y-3 rounded-xl border border-gray-200 p-4 dark:border-dark-700">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.accountCheck.upgradeTitle') }}
          </h3>
          <span
            class="rounded-full px-3 py-0.5 text-xs font-semibold"
            :class="
              result.upgrade.eligible
                ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'
                : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
            "
          >
            {{
              result.upgrade.eligible
                ? t('cdkRedeem.accountCheck.eligible')
                : t('cdkRedeem.accountCheck.notEligible')
            }}
          </span>
        </div>
        <p v-if="result.upgrade.reason" class="text-xs text-gray-600 dark:text-gray-400">
          {{ result.upgrade.reason }}
        </p>

        <ul v-if="result.upgrade.plans.length > 0" class="divide-y divide-gray-100 dark:divide-dark-700">
          <li
            v-for="plan in result.upgrade.plans"
            :key="plan.id"
            class="flex flex-wrap items-center justify-between gap-2 py-2.5"
          >
            <div class="min-w-0">
              <p class="text-sm font-medium text-gray-900 dark:text-white">
                {{ plan.label || plan.id }}
              </p>
              <p v-if="plan.reason" class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
                {{ plan.reason }}
              </p>
            </div>
            <span
              class="rounded-full px-2.5 py-0.5 text-xs font-medium"
              :class="
                plan.eligible
                  ? 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'
                  : 'bg-gray-100 text-gray-700 dark:bg-dark-700 dark:text-gray-300'
              "
            >
              {{
                plan.eligible
                  ? t('cdkRedeem.accountCheck.eligible')
                  : t('cdkRedeem.accountCheck.notEligible')
              }}
            </span>
          </li>
        </ul>
      </div>
    </section>
  </div>
</template>

<script setup lang="ts">
import { onBeforeUnmount, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { cdkRedeemAPI, type CDKAccountCheckResponse } from '@/api/cdkRedeem'
import { extractCDKErrorReason, extractCDKRetryAfter, resolveCDKErrorMessage } from './errorMessages'
import { parseAndValidateChatGPTSession } from './sessionValidation'

const { t } = useI18n()

const sessionInput = ref('')
const loading = ref(false)
const errorMessage = ref('')
const result = ref<CDKAccountCheckResponse | null>(null)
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

async function handleCheck() {
  if (loading.value || retryCountdown.value > 0) return
  errorMessage.value = ''

  const validated = parseAndValidateChatGPTSession(sessionInput.value)
  if (!validated.ok) {
    errorMessage.value = t(validated.errorKey)
    return
  }

  loading.value = true
  result.value = null
  try {
    result.value = await cdkRedeemAPI.checkAccount(validated.session)
  } catch (err) {
    const e = err as { status?: number }
    const isRateLimited = e?.status === 429 || extractCDKErrorReason(err) === 'RATE_LIMITED'
    if (isRateLimited) {
      startRateLimitCountdown(extractCDKRetryAfter(err) ?? 60)
    } else {
      errorMessage.value = resolveCDKErrorMessage(err, t)
    }
  } finally {
    loading.value = false
  }
}

onBeforeUnmount(() => {
  clearRetryTimer()
})
</script>
