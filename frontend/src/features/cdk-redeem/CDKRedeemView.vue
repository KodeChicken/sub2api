<template>
  <AppLayout v-if="useAppLayout">
    <div class="mx-auto max-w-4xl space-y-6">
      <div v-if="isServiceDisabled" data-testid="cdk-redeem-disabled" class="card p-10 text-center">
        <div class="mx-auto mb-4 flex h-14 w-14 items-center justify-center rounded-2xl bg-gray-100 dark:bg-dark-800">
          <Icon name="lock" size="lg" class="text-gray-500 dark:text-gray-400" />
        </div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.disabled.title') }}
        </h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.disabled.description') }}
        </p>
      </div>

      <template v-else>
        <!-- Saved order resume banner -->
        <div
          v-if="showResumeBanner"
          data-testid="resume-order-banner"
          class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-primary-200 bg-primary-50 px-4 py-3 text-sm dark:border-primary-800/60 dark:bg-primary-900/20"
        >
          <p class="text-primary-900 dark:text-primary-200">
            {{ t('cdkRedeem.resumeBanner.message', { id: savedOrderRef?.orderId || '' }) }}
          </p>
          <div class="flex items-center gap-2">
            <button type="button" class="btn btn-primary btn-sm" @click="resumeSavedOrder">
              {{ t('cdkRedeem.resumeBanner.resumeButton') }}
            </button>
            <button type="button" class="btn btn-secondary btn-sm" @click="dismissSavedOrder">
              {{ t('cdkRedeem.resumeBanner.dismissButton') }}
            </button>
          </div>
        </div>

        <!-- Tabs -->
        <div
          class="inline-flex w-full rounded-xl border border-gray-200 bg-white p-1 shadow-sm sm:w-auto dark:border-dark-700 dark:bg-dark-800"
          role="tablist"
        >
          <button
            v-for="tab in tabs"
            :key="tab.key"
            type="button"
            role="tab"
            :data-testid="`cdk-tab-${tab.key}`"
            :aria-selected="activeTab === tab.key"
            class="flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-colors sm:flex-none"
            :class="
              activeTab === tab.key
                ? 'bg-primary-600 text-white shadow-sm'
                : 'text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-700 dark:hover:text-white'
            "
            @click="activeTab = tab.key"
          >
            {{ tab.label }}
          </button>
        </div>

        <RedeemFlowPanel
          v-show="activeTab === 'redeem'"
          ref="redeemFlowRef"
          @go-lookup="activeTab = 'lookup'"
          @active-order-changed="handleActiveOrderChanged"
        />
        <CodeLookupPanel
          v-show="activeTab === 'lookup'"
          @resume-order="handleResumeFromLookup"
        />
        <AccountCheckPanel v-show="activeTab === 'check'" />
        <AccountInvoicePanel v-show="activeTab === 'invoice'" />
      </template>
    </div>
  </AppLayout>

  <div v-else class="min-h-screen bg-gray-50 dark:bg-dark-950">
    <CDKPublicNavBar />
    <main class="mx-auto max-w-4xl space-y-6 px-4 py-6 sm:px-6 lg:px-8 lg:py-10">
      <div class="space-y-1">
        <h1 class="text-2xl font-bold tracking-tight text-gray-900 dark:text-white">
          {{ t('cdkRedeem.pageTitle') }}
        </h1>
        <p class="text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.pageSubtitle') }}
        </p>
      </div>

      <div v-if="isServiceDisabled" data-testid="cdk-redeem-disabled" class="card p-10 text-center">
        <div class="mx-auto mb-4 flex h-14 w-14 items-center justify-center rounded-2xl bg-gray-100 dark:bg-dark-800">
          <Icon name="lock" size="lg" class="text-gray-500 dark:text-gray-400" />
        </div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.disabled.title') }}
        </h2>
        <p class="mt-2 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.disabled.description') }}
        </p>
      </div>

      <template v-else>
        <!-- Saved order resume banner -->
        <div
          v-if="showResumeBanner"
          data-testid="resume-order-banner"
          class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-primary-200 bg-primary-50 px-4 py-3 text-sm dark:border-primary-800/60 dark:bg-primary-900/20"
        >
          <p class="text-primary-900 dark:text-primary-200">
            {{ t('cdkRedeem.resumeBanner.message', { id: savedOrderRef?.orderId || '' }) }}
          </p>
          <div class="flex items-center gap-2">
            <button type="button" class="btn btn-primary btn-sm" @click="resumeSavedOrder">
              {{ t('cdkRedeem.resumeBanner.resumeButton') }}
            </button>
            <button type="button" class="btn btn-secondary btn-sm" @click="dismissSavedOrder">
              {{ t('cdkRedeem.resumeBanner.dismissButton') }}
            </button>
          </div>
        </div>

        <!-- Tabs -->
        <div
          class="inline-flex w-full rounded-xl border border-gray-200 bg-white p-1 shadow-sm sm:w-auto dark:border-dark-700 dark:bg-dark-800"
          role="tablist"
        >
          <button
            v-for="tab in tabs"
            :key="tab.key"
            type="button"
            role="tab"
            :data-testid="`cdk-tab-${tab.key}`"
            :aria-selected="activeTab === tab.key"
            class="flex-1 rounded-lg px-4 py-2 text-sm font-medium transition-colors sm:flex-none"
            :class="
              activeTab === tab.key
                ? 'bg-primary-600 text-white shadow-sm'
                : 'text-gray-600 hover:bg-gray-100 hover:text-gray-900 dark:text-gray-300 dark:hover:bg-dark-700 dark:hover:text-white'
            "
            @click="activeTab = tab.key"
          >
            {{ tab.label }}
          </button>
        </div>

        <RedeemFlowPanel
          v-show="activeTab === 'redeem'"
          ref="redeemFlowRef"
          @go-lookup="activeTab = 'lookup'"
          @active-order-changed="handleActiveOrderChanged"
        />
        <CodeLookupPanel
          v-show="activeTab === 'lookup'"
          @resume-order="handleResumeFromLookup"
        />
        <AccountCheckPanel v-show="activeTab === 'check'" />
        <AccountInvoicePanel v-show="activeTab === 'invoice'" />
      </template>
    </main>
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { useI18n } from 'vue-i18n'
import AppLayout from '@/components/layout/AppLayout.vue'
import Icon from '@/components/icons/Icon.vue'
import { useAppStore } from '@/stores/app'
import { useAuthStore } from '@/stores/auth'
import type { CDKSanitizedRedemption } from '@/api/cdkRedeem'
import CDKPublicNavBar from './CDKPublicNavBar.vue'
import RedeemFlowPanel from './RedeemFlowPanel.vue'
import CodeLookupPanel from './CodeLookupPanel.vue'
import AccountCheckPanel from './AccountCheckPanel.vue'
import AccountInvoicePanel from './AccountInvoicePanel.vue'
import {
  clearActiveOrderRef,
  loadActiveOrderRef,
  saveActiveOrderRef,
  type ActiveOrderRef,
} from './sessionValidation'

type TabKey = 'redeem' | 'lookup' | 'check' | 'invoice'

const route = useRoute()
const { t } = useI18n()
const appStore = useAppStore()
const authStore = useAuthStore()

const activeTab = ref<TabKey>('redeem')
const redeemFlowRef = ref<InstanceType<typeof RedeemFlowPanel> | null>(null)
const savedOrderRef = ref<ActiveOrderRef | null>(null)
const trackingSavedOrder = ref(false)

const useAppLayout = computed(() => authStore.isAuthenticated && route.query.standalone !== '1')

const isServiceDisabled = computed(() => {
  const loaded = appStore.publicSettingsLoaded || appStore.cachedPublicSettings !== null
  return loaded && appStore.cachedPublicSettings?.cdk_redeem_enabled !== true
})

const showResumeBanner = computed(() => Boolean(savedOrderRef.value && !trackingSavedOrder.value))

const tabs = computed(() => [
  { key: 'redeem' as TabKey, label: t('cdkRedeem.tabs.redeem') },
  { key: 'lookup' as TabKey, label: t('cdkRedeem.tabs.lookup') },
  { key: 'check' as TabKey, label: t('cdkRedeem.tabs.check') },
  { key: 'invoice' as TabKey, label: t('cdkRedeem.tabs.invoice') },
])

function handleActiveOrderChanged(orderRef: ActiveOrderRef | null) {
  savedOrderRef.value = orderRef
  trackingSavedOrder.value = Boolean(orderRef)
}

function resumeSavedOrder() {
  if (!savedOrderRef.value) return
  activeTab.value = 'redeem'
  trackingSavedOrder.value = true
  redeemFlowRef.value?.resumeOrder(savedOrderRef.value)
}

function dismissSavedOrder() {
  clearActiveOrderRef()
  savedOrderRef.value = null
  trackingSavedOrder.value = false
}

function handleResumeFromLookup(payload: {
  orderId: string
  orderToken: string
  order?: CDKSanitizedRedemption
}) {
  saveActiveOrderRef({ orderId: payload.orderId, orderToken: payload.orderToken })
  savedOrderRef.value = { orderId: payload.orderId, orderToken: payload.orderToken }
  trackingSavedOrder.value = true
  activeTab.value = 'redeem'
  redeemFlowRef.value?.resumeOrder(payload)
}

onMounted(() => {
  void appStore.fetchPublicSettings()
  savedOrderRef.value = loadActiveOrderRef()
})
</script>
