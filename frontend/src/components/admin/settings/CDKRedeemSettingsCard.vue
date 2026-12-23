<template>
  <div class="card" data-testid="cdk-redeem-settings-card">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t('cdkRedeem.admin.title') }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
        {{ t('cdkRedeem.admin.description') }}
      </p>
    </div>

    <div class="space-y-5 p-6">
      <div v-if="loading" class="flex items-center gap-2 text-sm text-gray-500 dark:text-gray-400">
        <span class="h-4 w-4 animate-spin rounded-full border-2 border-primary-600 border-t-transparent"></span>
        <span>{{ t('common.loading') }}</span>
      </div>

      <template v-else>
        <div
          v-if="loadError"
          class="rounded-lg border border-amber-200 bg-amber-50 px-3.5 py-2.5 text-sm text-amber-800 dark:border-amber-800/60 dark:bg-amber-900/20 dark:text-amber-200"
        >
          {{ loadError }}
        </div>

        <div class="flex items-center justify-between gap-4">
          <div class="min-w-0">
            <label class="text-sm font-medium text-gray-700 dark:text-gray-300">
              {{ t('cdkRedeem.admin.enabledLabel') }}
            </label>
            <p class="mt-0.5 text-xs text-gray-500 dark:text-gray-400">
              {{ t('cdkRedeem.admin.enabledHint') }}
            </p>
          </div>
          <Toggle v-model="form.enabled" />
        </div>

        <div class="space-y-4 border-t border-gray-100 pt-4 dark:border-dark-700">
          <div>
            <label for="cdk-admin-base-url" class="input-label">
              {{ t('cdkRedeem.admin.apiBaseUrlLabel') }}
            </label>
            <input
              id="cdk-admin-base-url"
              v-model="form.api_base_url"
              type="url"
              class="input mt-1 font-mono text-sm"
              placeholder="https://example.com/api/v1"
            />
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('cdkRedeem.admin.apiBaseUrlHint') }}
            </p>
          </div>

          <div>
            <div class="flex flex-wrap items-center justify-between gap-2">
              <label for="cdk-admin-api-key" class="input-label">
                {{ t('cdkRedeem.admin.apiKeyLabel') }}
              </label>
              <div v-if="apiKeyConfigured" class="flex items-center gap-2">
                <code class="rounded bg-gray-100 px-2 py-0.5 font-mono text-xs text-gray-700 dark:bg-dark-700 dark:text-gray-200">
                  {{ apiKeyMasked || '********' }}
                </code>
                <button
                  type="button"
                  class="btn btn-secondary btn-sm text-xs"
                  :class="clearApiKey ? 'text-gray-700 dark:text-gray-200' : 'text-red-600 hover:text-red-700 dark:text-red-400'"
                  @click="toggleClearApiKey"
                >
                  {{ clearApiKey ? t('cdkRedeem.admin.undoClearKey') : t('cdkRedeem.admin.clearKey') }}
                </button>
              </div>
            </div>

            <div class="relative mt-1">
              <input
                id="cdk-admin-api-key"
                v-model="form.api_key"
                :type="showApiKey ? 'text' : 'password'"
                autocomplete="new-password"
                :disabled="clearApiKey"
                class="input pr-10 font-mono text-sm"
                :placeholder="
                  apiKeyConfigured
                    ? t('cdkRedeem.admin.apiKeyConfiguredPlaceholder')
                    : t('cdkRedeem.admin.apiKeyPlaceholder')
                "
              />
              <button
                type="button"
                class="absolute inset-y-0 right-0 flex items-center px-3 text-gray-400 hover:text-gray-600 dark:hover:text-gray-200"
                :aria-label="showApiKey ? t('cdkRedeem.admin.hideKey') : t('cdkRedeem.admin.showKey')"
                @click="showApiKey = !showApiKey"
              >
                <Icon :name="showApiKey ? 'eyeOff' : 'eye'" size="sm" />
              </button>
            </div>
            <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{
                clearApiKey
                  ? t('cdkRedeem.admin.clearKeyPendingHint')
                  : t('cdkRedeem.admin.apiKeyHint')
              }}
            </p>
          </div>
        </div>

        <div
          v-if="actionError"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ actionError }}
        </div>

        <div
          v-if="testResult"
          data-testid="cdk-admin-test-result"
          class="space-y-3 rounded-xl border p-4 text-sm"
          :class="
            testResult.ok
              ? 'border-emerald-200 bg-emerald-50 dark:border-emerald-800/60 dark:bg-emerald-900/20'
              : 'border-red-200 bg-red-50 dark:border-red-800/60 dark:bg-red-900/20'
          "
        >
          <div class="flex flex-wrap items-center gap-2">
            <Icon
              :name="testResult.ok ? 'checkCircle' : 'exclamationCircle'"
              size="md"
              :class="testResult.ok ? 'text-emerald-600 dark:text-emerald-400' : 'text-red-600 dark:text-red-400'"
            />
            <span
              class="font-semibold"
              :class="testResult.ok ? 'text-emerald-900 dark:text-emerald-200' : 'text-red-900 dark:text-red-200'"
            >
              {{ testResult.ok ? t('cdkRedeem.admin.testOk') : t('cdkRedeem.admin.testFailed') }}
            </span>
          </div>

          <dl v-if="testResult.ok" class="grid grid-cols-1 gap-3 text-xs sm:grid-cols-2">
            <div v-if="testResult.name">
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.admin.testAppName') }}</dt>
              <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">{{ testResult.name }}</dd>
            </div>
            <div v-if="testResult.rpm !== undefined">
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.admin.testRpm') }}</dt>
              <dd class="mt-0.5 font-mono font-medium text-gray-900 dark:text-white">{{ testResult.rpm }}</dd>
            </div>
            <div v-if="testResult.scopes?.length" class="sm:col-span-2">
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.admin.testScopes') }}</dt>
              <dd class="mt-1 flex flex-wrap gap-1.5">
                <span
                  v-for="scope in testResult.scopes"
                  :key="scope"
                  class="rounded bg-white px-2 py-0.5 font-mono text-[11px] text-emerald-800 ring-1 ring-emerald-200 dark:bg-dark-800 dark:text-emerald-200 dark:ring-emerald-800"
                >
                  {{ scope }}
                </span>
              </dd>
            </div>
            <div v-if="testResult.ip_allowlist?.length" class="sm:col-span-2">
              <dt class="text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.admin.testIpAllowlist') }}</dt>
              <dd class="mt-0.5 font-mono text-gray-800 dark:text-gray-200">
                {{ testResult.ip_allowlist.join(', ') }}
              </dd>
            </div>
          </dl>
        </div>

        <div class="flex flex-wrap items-center justify-end gap-2 border-t border-gray-100 pt-4 dark:border-dark-700">
          <button
            type="button"
            class="btn btn-secondary btn-sm"
            :disabled="testing || saving"
            @click="handleTest"
          >
            <span
              v-if="testing"
              class="mr-1.5 h-3.5 w-3.5 animate-spin rounded-full border-2 border-current border-t-transparent"
            ></span>
            {{ testing ? t('cdkRedeem.admin.testing') : t('cdkRedeem.admin.testButton') }}
          </button>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="saving || testing"
            @click="handleSave"
          >
            <span
              v-if="saving"
              class="mr-1.5 h-3.5 w-3.5 animate-spin rounded-full border-2 border-white border-t-transparent"
            ></span>
            {{ saving ? t('common.saving') : t('cdkRedeem.admin.saveButton') }}
          </button>
        </div>

        <!-- Public link footer -->
        <div class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-gray-200 bg-gray-50 px-4 py-3 text-xs dark:border-dark-700 dark:bg-dark-800/50">
          <div class="min-w-0 flex-1">
            <span class="font-medium text-gray-600 dark:text-gray-300">
              {{ t('cdkRedeem.admin.publicLinkLabel') }}
            </span>
            <code class="ml-2 break-all font-mono text-gray-900 dark:text-white">{{ publicRedeemUrl }}</code>
          </div>
          <div class="flex flex-shrink-0 items-center gap-2">
            <button
              type="button"
              class="btn btn-secondary btn-sm text-xs"
              @click="copyPublicLink"
            >
              <Icon :name="copied ? 'check' : 'copy'" size="xs" class="mr-1" />
              {{ copied ? t('cdkRedeem.verification.copied') : t('cdkRedeem.admin.copyLink') }}
            </button>
            <a
              :href="publicRedeemUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-secondary btn-sm text-xs"
            >
              {{ t('cdkRedeem.admin.openLink') }}
            </a>
          </div>
        </div>
      </template>
    </div>

    <TotpStepUpDialog :controller="stepUp" />
  </div>
</template>

<script setup lang="ts">
import { computed, onMounted, reactive, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import Icon from '@/components/icons/Icon.vue'
import TotpStepUpDialog from '@/components/auth/TotpStepUpDialog.vue'
import { useClipboard } from '@/composables/useClipboard'
import { isStepUpCancelled, useStepUp } from '@/composables/useStepUp'
import { useAppStore } from '@/stores'
import { extractApiErrorMessage } from '@/utils/apiError'
import {
  cdkRedeemAdminAPI,
  type CDKRedeemAdminConfigUpdate,
  type CDKRedeemAdminTestResult,
} from '@/api/admin/cdkRedeem'

const { t } = useI18n()
const appStore = useAppStore()
const stepUp = useStepUp()
const { copied, copyToClipboard } = useClipboard()

const loading = ref(true)
const loadError = ref('')
const saving = ref(false)
const testing = ref(false)
const actionError = ref('')
const showApiKey = ref(false)
const apiKeyConfigured = ref(false)
const apiKeyMasked = ref('')
const clearApiKey = ref(false)
const testResult = ref<CDKRedeemAdminTestResult | null>(null)

const form = reactive({
  enabled: false,
  api_base_url: '',
  api_key: '',
})

const publicRedeemUrl = computed(() => {
  const origin = typeof window !== 'undefined' ? window.location.origin : ''
  return `${origin}/cdk-redeem`
})

function toggleClearApiKey() {
  clearApiKey.value = !clearApiKey.value
  if (clearApiKey.value) {
    form.api_key = ''
  }
}

async function loadConfig() {
  loading.value = true
  loadError.value = ''
  try {
    const config = await cdkRedeemAdminAPI.getConfig()
    form.enabled = Boolean(config.enabled)
    form.api_base_url = config.api_base_url || ''
    form.api_key = ''
    apiKeyConfigured.value = Boolean(config.api_key_configured)
    apiKeyMasked.value = config.api_key_masked || ''
    clearApiKey.value = false
  } catch (err) {
    // Store load failure locally so SettingsView mounts cleanly without unexpected global error toasts
    loadError.value = extractApiErrorMessage(err, t('cdkRedeem.admin.loadFailed'))
  } finally {
    loading.value = false
  }
}

async function handleSave() {
  if (saving.value || testing.value) return
  saving.value = true
  actionError.value = ''
  try {
    const payload: CDKRedeemAdminConfigUpdate = {
      enabled: form.enabled,
      api_base_url: form.api_base_url.trim(),
      ...(clearApiKey.value
        ? { clear_api_key: true }
        : form.api_key.trim()
          ? { api_key: form.api_key.trim() }
          : {}),
    }

    const updated = await stepUp.run(() => cdkRedeemAdminAPI.updateConfig(payload))
    form.enabled = Boolean(updated.enabled)
    form.api_base_url = updated.api_base_url || ''
    form.api_key = ''
    apiKeyConfigured.value = Boolean(updated.api_key_configured)
    apiKeyMasked.value = updated.api_key_masked || ''
    clearApiKey.value = false

    await appStore.fetchPublicSettings(true)
    appStore.showSuccess(t('cdkRedeem.admin.saveSuccess'))
  } catch (err) {
    if (!isStepUpCancelled(err)) {
      actionError.value = extractApiErrorMessage(err, t('cdkRedeem.admin.saveFailed'))
    }
  } finally {
    saving.value = false
  }
}

async function handleTest() {
  if (testing.value || saving.value) return
  testing.value = true
  actionError.value = ''
  testResult.value = null
  try {
    const payload = {
      ...(form.api_base_url.trim() ? { api_base_url: form.api_base_url.trim() } : {}),
      ...(!clearApiKey.value && form.api_key.trim() ? { api_key: form.api_key.trim() } : {}),
    }
    testResult.value = await stepUp.run(() => cdkRedeemAdminAPI.testConnection(payload))
  } catch (err) {
    if (!isStepUpCancelled(err)) {
      actionError.value = extractApiErrorMessage(err, t('cdkRedeem.admin.testFailed'))
    }
  } finally {
    testing.value = false
  }
}

async function copyPublicLink() {
  await copyToClipboard(publicRedeemUrl.value, t('cdkRedeem.admin.linkCopied'))
}

onMounted(() => {
  void loadConfig()
})
</script>
