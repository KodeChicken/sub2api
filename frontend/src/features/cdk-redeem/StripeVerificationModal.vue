<template>
  <BaseDialog
    :show="show"
    :title="t('cdkRedeem.verification.title')"
    width="normal"
    :close-on-click-outside="false"
    @close="handleClose"
  >
    <div class="space-y-4">
      <p class="text-sm text-gray-600 dark:text-gray-300">
        {{ t('cdkRedeem.verification.subtitle') }}
      </p>

      <!-- Highlighted one-time verification code banner above the challenge frame -->
      <div
        v-if="verificationCode"
        data-testid="verification-code-banner"
        class="rounded-xl border border-amber-300 bg-amber-50 p-4 dark:border-amber-700/70 dark:bg-amber-900/20"
      >
        <div class="flex flex-wrap items-center justify-between gap-3">
          <div class="min-w-0">
            <p class="text-xs font-medium uppercase tracking-wide text-amber-700 dark:text-amber-300">
              {{ t('cdkRedeem.verification.codeLabel') }}
            </p>
            <p
              data-testid="verification-code-value"
              class="mt-1 select-all font-mono text-2xl font-bold tracking-[0.2em] text-amber-950 dark:text-amber-100"
            >
              {{ verificationCode }}
            </p>
          </div>
          <button
            type="button"
            data-testid="copy-verification-code-btn"
            class="btn btn-primary btn-sm flex-shrink-0"
            @click="copyCode"
          >
            <Icon :name="copied ? 'check' : 'copy'" size="sm" class="mr-1.5" />
            {{ copied ? t('cdkRedeem.verification.copied') : t('cdkRedeem.verification.copyCode') }}
          </button>
        </div>
        <p class="mt-2.5 text-sm text-amber-800 dark:text-amber-200">
          {{ t('cdkRedeem.verification.codeGuide') }}
        </p>
        <p v-if="verificationCodeExpiresAt" class="mt-1 text-xs text-amber-700/80 dark:text-amber-300/80">
          {{ t('cdkRedeem.verification.codeExpiresAt', { time: formatCDKDateTime(verificationCodeExpiresAt) }) }}
        </p>
      </div>

      <div
        v-else-if="pollingCode"
        class="flex items-center gap-2 rounded-lg border border-gray-200 bg-gray-50 px-3.5 py-2.5 text-xs text-gray-600 dark:border-dark-700 dark:bg-dark-800/60 dark:text-gray-300"
      >
        <span class="h-3.5 w-3.5 flex-shrink-0 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"></span>
        <span>{{ t('cdkRedeem.verification.waitingCode') }}</span>
      </div>

      <!-- Verification lifecycle status -->
      <div
        v-if="loadingSession || handlingChallenge || submittingResult"
        class="flex flex-col items-center justify-center rounded-xl border border-gray-200 bg-gray-50 px-4 py-8 text-center dark:border-dark-700 dark:bg-dark-800/40"
      >
        <div class="h-8 w-8 animate-spin rounded-full border-4 border-primary-500 border-t-transparent"></div>
        <p class="mt-3 text-sm font-medium text-gray-800 dark:text-gray-100">
          {{ statusMessage }}
        </p>
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.verification.keepWindowOpen') }}
        </p>
      </div>

      <div
        v-else-if="errorMessage"
        class="rounded-xl border border-red-200 bg-red-50 p-4 dark:border-red-800/60 dark:bg-red-900/20"
      >
        <div class="flex items-start gap-2.5">
          <Icon name="exclamationCircle" size="md" class="mt-0.5 flex-shrink-0 text-red-600 dark:text-red-400" />
          <div class="min-w-0 flex-1">
            <p class="text-sm font-medium text-red-800 dark:text-red-200">
              {{ t('cdkRedeem.verification.failedTitle') }}
            </p>
            <p class="mt-1 text-sm text-red-700 dark:text-red-300">{{ errorMessage }}</p>
          </div>
        </div>
      </div>

      <div
        v-else
        class="rounded-xl border border-emerald-200 bg-emerald-50 p-4 text-sm text-emerald-800 dark:border-emerald-800/60 dark:bg-emerald-900/20 dark:text-emerald-200"
      >
        {{ t('cdkRedeem.verification.readyHint') }}
      </div>
    </div>

    <template #footer>
      <div class="flex w-full items-center justify-end gap-2">
        <button type="button" class="btn btn-secondary btn-sm" @click="handleClose">
          {{ t('common.close') }}
        </button>
        <button
          v-if="errorMessage"
          type="button"
          class="btn btn-primary btn-sm"
          :disabled="loadingSession || handlingChallenge || submittingResult"
          @click="startVerification"
        >
          {{ t('cdkRedeem.verification.retry') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { useClipboard } from '@/composables/useClipboard'
import { cdkRedeemAPI, type CDKSanitizedRedemption } from '@/api/cdkRedeem'
import { resolveCDKErrorMessage } from './errorMessages'
import { formatCDKDateTime } from './sessionValidation'
import { getStripeInstance } from './stripeLoader'

const CODE_POLL_INTERVAL_MS = 3000

const props = defineProps<{
  show: boolean
  orderId: string
  orderToken: string
}>()

const emit = defineEmits<{
  (e: 'close'): void
  (e: 'completed', order: CDKSanitizedRedemption): void
}>()

const { t } = useI18n()
const { copied, copyToClipboard } = useClipboard()

const loadingSession = ref(false)
const handlingChallenge = ref(false)
const submittingResult = ref(false)
const pollingCode = ref(false)
const verificationCode = ref('')
const verificationCodeExpiresAt = ref('')
const errorMessage = ref('')

let codePollTimer: ReturnType<typeof setInterval> | null = null
let activeRunId = 0

const statusMessage = computed(() => {
  if (submittingResult.value) return t('cdkRedeem.verification.submittingResult')
  if (handlingChallenge.value) return t('cdkRedeem.verification.handlingChallenge')
  return t('cdkRedeem.verification.initializing')
})

function stopCodePolling() {
  if (codePollTimer !== null) {
    clearInterval(codePollTimer)
    codePollTimer = null
  }
  pollingCode.value = false
}

function resetState() {
  loadingSession.value = false
  handlingChallenge.value = false
  submittingResult.value = false
  verificationCode.value = ''
  verificationCodeExpiresAt.value = ''
  errorMessage.value = ''
}

async function fetchVerificationCode(runId: number) {
  if (!props.show || !props.orderId || !props.orderToken || runId !== activeRunId) return
  try {
    const result = await cdkRedeemAPI.getVerificationCode(props.orderId, props.orderToken)
    if (runId !== activeRunId || !props.show) return
    if (result.available && result.code) {
      verificationCode.value = result.code
      verificationCodeExpiresAt.value = result.expires_at || ''
    }
  } catch {
    // Keep polling silently while verification session is active
  }
}

function startCodePolling(runId: number) {
  stopCodePolling()
  pollingCode.value = true
  void fetchVerificationCode(runId)
  codePollTimer = setInterval(() => {
    void fetchVerificationCode(runId)
  }, CODE_POLL_INTERVAL_MS)
}

async function startVerification() {
  if (!props.show || !props.orderId || !props.orderToken) return

  const runId = ++activeRunId
  resetState()
  loadingSession.value = true
  startCodePolling(runId)

  try {
    const session = await cdkRedeemAPI.createVerificationSession(props.orderId, props.orderToken)
    if (runId !== activeRunId || !props.show) return

    const stripe = await getStripeInstance(session.publishable_key)
    if (runId !== activeRunId || !props.show) return

    if (!stripe) {
      errorMessage.value = t('cdkRedeem.verification.sdkLoadFailed')
      return
    }

    loadingSession.value = false
    handlingChallenge.value = true

    const actionResult = await stripe.handleNextAction({ clientSecret: session.client_secret })
    if (runId !== activeRunId || !props.show) return

    if (actionResult.error) {
      errorMessage.value = actionResult.error.message || t('cdkRedeem.verification.failedTitle')
      return
    }

    handlingChallenge.value = false
    submittingResult.value = true

    const updated = await cdkRedeemAPI.submitVerificationResult(props.orderId, props.orderToken)
    if (runId !== activeRunId) return

    stopCodePolling()
    emit('completed', updated.order)
    emit('close')
  } catch (err) {
    if (runId !== activeRunId || !props.show) return
    errorMessage.value = resolveCDKErrorMessage(err, t, 'cdkRedeem.errors.VERIFICATION_UNAVAILABLE')
  } finally {
    if (runId === activeRunId) {
      loadingSession.value = false
      handlingChallenge.value = false
      submittingResult.value = false
    }
  }
}

async function copyCode() {
  if (!verificationCode.value) return
  await copyToClipboard(verificationCode.value, t('cdkRedeem.verification.copied'))
}

function handleClose() {
  activeRunId += 1
  stopCodePolling()
  emit('close')
}

watch(
  () => [props.show, props.orderId, props.orderToken] as const,
  ([isOpen, orderId, orderToken]) => {
    if (isOpen && orderId && orderToken) {
      void startVerification()
    } else {
      activeRunId += 1
      stopCodePolling()
    }
  },
  { immediate: true },
)

onBeforeUnmount(() => {
  activeRunId += 1
  stopCodePolling()
})
</script>
