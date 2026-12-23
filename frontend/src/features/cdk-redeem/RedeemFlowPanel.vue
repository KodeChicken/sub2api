<template>
  <div class="space-y-6">
    <!-- 4-step indicator -->
    <ol class="grid grid-cols-2 gap-2 sm:grid-cols-4" aria-label="Redemption steps">
      <li
        v-for="item in stepItems"
        :key="item.number"
        class="flex items-center gap-2 rounded-xl border px-3 py-2 text-xs font-medium transition-colors"
        :class="
          step === item.number
            ? 'border-primary-500 bg-primary-50 text-primary-700 dark:border-primary-400 dark:bg-primary-900/20 dark:text-primary-300'
            : step > item.number
              ? 'border-emerald-200 bg-emerald-50 text-emerald-700 dark:border-emerald-800/60 dark:bg-emerald-900/20 dark:text-emerald-300'
              : 'border-gray-200 bg-white text-gray-500 dark:border-dark-700 dark:bg-dark-800/60 dark:text-dark-400'
        "
      >
        <span
          class="flex h-5 w-5 flex-shrink-0 items-center justify-center rounded-full text-[11px] font-bold"
          :class="
            step === item.number
              ? 'bg-primary-600 text-white'
              : step > item.number
                ? 'bg-emerald-600 text-white'
                : 'bg-gray-200 text-gray-600 dark:bg-dark-700 dark:text-dark-300'
          "
        >
          <Icon v-if="step > item.number" name="check" size="xs" />
          <template v-else>{{ item.number }}</template>
        </span>
        <span class="truncate">{{ item.label }}</span>
      </li>
    </ol>

    <!-- Step 1: Enter & Preview Code -->
    <section v-if="step === 1" class="card space-y-5 p-6">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t('cdkRedeem.redeem.step1Title') }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t('cdkRedeem.redeem.step1Hint') }}
        </p>
      </div>

      <form class="space-y-4" @submit.prevent="handlePreview">
        <div>
          <label for="cdk-code-input" class="input-label">
            {{ t('cdkRedeem.redeem.codeLabel') }}
          </label>
          <input
            id="cdk-code-input"
            v-model="codeInput"
            data-testid="cdk-code-input"
            type="text"
            autocomplete="off"
            spellcheck="false"
            :placeholder="t('cdkRedeem.redeem.codePlaceholder')"
            :disabled="previewLoading"
            class="input mt-1 font-mono"
          />
        </div>

        <div
          v-if="previewError"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ previewError }}
        </div>

        <div class="flex flex-wrap items-center gap-3">
          <button
            type="submit"
            data-testid="preview-submit-btn"
            class="btn btn-primary"
            :disabled="previewLoading || !codeInput.trim()"
          >
            <span
              v-if="previewLoading"
              class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
            ></span>
            {{ previewLoading ? t('cdkRedeem.redeem.previewing') : t('cdkRedeem.redeem.previewButton') }}
          </button>
        </div>
      </form>

      <div
        v-if="previewResult"
        data-testid="preview-result-card"
        class="space-y-3 rounded-xl border border-emerald-200 bg-emerald-50/70 p-4 dark:border-emerald-800/60 dark:bg-emerald-900/15"
      >
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div class="flex items-center gap-2">
            <Icon name="checkCircle" size="md" class="text-emerald-600 dark:text-emerald-400" />
            <h3 class="text-sm font-semibold text-emerald-900 dark:text-emerald-200">
              {{ previewResult.title || previewResult.product || t('cdkRedeem.redeem.previewReady') }}
            </h3>
          </div>
          <span
            v-if="previewResult.credential_type"
            class="rounded-full bg-emerald-100 px-2.5 py-0.5 text-xs font-medium text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200"
          >
            {{ previewResult.credential_type }}
          </span>
        </div>

        <dl class="grid grid-cols-1 gap-2 text-sm sm:grid-cols-2">
          <div v-if="previewResult.product">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.product') }}</dt>
            <dd class="font-medium text-gray-900 dark:text-white">{{ previewResult.product }}</dd>
          </div>
          <div v-if="previewResult.plan">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.plan') }}</dt>
            <dd class="font-medium text-gray-900 dark:text-white">{{ previewResult.plan }}</dd>
          </div>
          <div v-if="previewResult.expires_at">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.expiresAt') }}</dt>
            <dd class="font-medium text-gray-900 dark:text-white">
              {{ formatCDKDateTime(previewResult.expires_at) }}
            </dd>
          </div>
          <div v-if="previewResult.raw_summary" class="sm:col-span-2">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.summary') }}</dt>
            <dd class="text-gray-800 dark:text-gray-200">{{ previewResult.raw_summary }}</dd>
          </div>
        </dl>

        <div class="flex flex-wrap gap-2 pt-2">
          <button
            type="button"
            data-testid="step1-continue-btn"
            class="btn btn-primary btn-sm"
            @click="goToStep2"
          >
            {{ t('cdkRedeem.redeem.continueButton') }}
          </button>
          <button type="button" class="btn btn-secondary btn-sm" @click="resetFlow">
            {{ t('cdkRedeem.redeem.changeCode') }}
          </button>
        </div>
      </div>
    </section>

    <!-- Step 2: Paste ChatGPT Session & Preflight -->
    <section v-else-if="step === 2" class="card space-y-5 p-6">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.redeem.step2Title') }}
          </h2>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('cdkRedeem.redeem.step2Hint') }}
          </p>
        </div>
        <button type="button" class="btn btn-secondary btn-sm" @click="step = 1">
          {{ t('cdkRedeem.redeem.backButton') }}
        </button>
      </div>

      <!-- Session guide -->
      <div class="rounded-xl border border-primary-200 bg-primary-50/70 p-4 text-sm text-primary-900 dark:border-primary-800/60 dark:bg-primary-900/15 dark:text-primary-200">
        <p class="font-medium">{{ t('cdkRedeem.redeem.sessionGuideTitle') }}</p>
        <ol class="mt-2 list-inside list-decimal space-y-1 text-xs leading-relaxed text-primary-800 dark:text-primary-300">
          <li>{{ t('cdkRedeem.redeem.sessionGuideStep1') }}</li>
          <li>
            {{ t('cdkRedeem.redeem.sessionGuideStep2Prefix') }}
            <a
              href="https://chatgpt.com/api/auth/session"
              target="_blank"
              rel="noopener noreferrer"
              class="font-mono underline hover:opacity-80"
            >
              https://chatgpt.com/api/auth/session
            </a>
          </li>
          <li>{{ t('cdkRedeem.redeem.sessionGuideStep3') }}</li>
        </ol>
        <p class="mt-2 text-xs font-medium text-primary-700 dark:text-primary-300">
          {{ t('cdkRedeem.redeem.sessionPrivacyNote') }}
        </p>
      </div>

      <form class="space-y-4" @submit.prevent="handleStartPreflight">
        <div>
          <label for="cdk-session-input" class="input-label">
            {{ t('cdkRedeem.redeem.sessionLabel') }}
          </label>
          <textarea
            id="cdk-session-input"
            v-model="sessionInput"
            data-testid="cdk-session-input"
            rows="6"
            spellcheck="false"
            :placeholder="t('cdkRedeem.redeem.sessionPlaceholder')"
            :disabled="preflightLoading || pricingCountdown > 0"
            class="input mt-1 font-mono text-xs"
          ></textarea>
        </div>

        <div
          v-if="pricingCountdown > 0"
          data-testid="pricing-countdown-banner"
          class="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-200 bg-amber-50 p-4 dark:border-amber-800/60 dark:bg-amber-900/20"
        >
          <div class="flex items-center gap-2.5 text-sm text-amber-800 dark:text-amber-200">
            <span class="h-4 w-4 flex-shrink-0 animate-spin rounded-full border-2 border-amber-500 border-t-transparent"></span>
            <span>
              {{ t('cdkRedeem.redeem.pricingWaiting', { seconds: pricingCountdown, attempt: pricingRetries, max: MAX_PREFLIGHT_RETRIES }) }}
            </span>
          </div>
          <button
            type="button"
            data-testid="cancel-pricing-btn"
            class="btn btn-secondary btn-sm"
            @click="cancelPricingRetry"
          >
            {{ t('cdkRedeem.redeem.cancelWait') }}
          </button>
        </div>

        <div
          v-if="preflightError"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ preflightError }}
        </div>

        <div class="flex flex-wrap gap-3">
          <button
            type="submit"
            data-testid="preflight-submit-btn"
            class="btn btn-primary"
            :disabled="preflightLoading || pricingCountdown > 0 || !sessionInput.trim()"
          >
            <span
              v-if="preflightLoading"
              class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
            ></span>
            {{ preflightLoading ? t('cdkRedeem.redeem.preflighting') : t('cdkRedeem.redeem.preflightButton') }}
          </button>
        </div>
      </form>
    </section>

    <!-- Step 3: Review & Optional US Tax-Free Billing Address -->
    <section v-else-if="step === 3" class="card space-y-5 p-6">
      <div class="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.redeem.step3Title') }}
          </h2>
          <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
            {{ t('cdkRedeem.redeem.step3Hint') }}
          </p>
        </div>
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          :disabled="submittingOrder"
          @click="step = 2"
        >
          {{ t('cdkRedeem.redeem.backButton') }}
        </button>
      </div>

      <dl class="grid grid-cols-1 gap-3 rounded-xl border border-gray-200 bg-gray-50 p-4 text-sm sm:grid-cols-3 dark:border-dark-700 dark:bg-dark-800/50">
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.accountEmail') }}</dt>
          <dd class="mt-0.5 break-all font-medium text-gray-900 dark:text-white">
            {{ preflightResult?.account_email || sessionEmail || '-' }}
          </dd>
        </div>
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.product') }}</dt>
          <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">
            {{ preflightResult?.product || previewResult?.product || '-' }}
          </dd>
        </div>
        <div>
          <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.plan') }}</dt>
          <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">
            {{ preflightResult?.plan || previewResult?.plan || '-' }}
          </dd>
        </div>
      </dl>

      <!-- Collapsible billing details -->
      <div class="rounded-xl border border-gray-200 dark:border-dark-700">
        <button
          type="button"
          class="flex w-full items-center justify-between px-4 py-3 text-left text-sm font-medium text-gray-800 hover:bg-gray-50 dark:text-gray-100 dark:hover:bg-dark-800/50"
          @click="billingExpanded = !billingExpanded"
        >
          <span>
            {{ t('cdkRedeem.billing.sectionTitle') }}
            <span
              v-if="preflightResult?.billing_required"
              class="ml-2 rounded bg-amber-100 px-1.5 py-0.5 text-xs font-medium text-amber-800 dark:bg-amber-900/40 dark:text-amber-200"
            >
              {{ t('cdkRedeem.billing.requiredBadge') }}
            </span>
            <span v-else class="ml-2 text-xs font-normal text-gray-500 dark:text-gray-400">
              {{ t('cdkRedeem.billing.optionalBadge') }}
            </span>
          </span>
          <Icon
            name="chevronDown"
            size="sm"
            class="text-gray-400 transition-transform"
            :class="{ 'rotate-180': billingExpanded }"
          />
        </button>

        <div v-if="billingExpanded" class="space-y-4 border-t border-gray-200 p-4 dark:border-dark-700">
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ t('cdkRedeem.billing.taxFreeHint') }}
          </p>

          <div>
            <label for="cdk-billing-name" class="input-label">
              {{ t('cdkRedeem.billing.nameLabel') }}
            </label>
            <input
              id="cdk-billing-name"
              v-model="billingForm.name"
              type="text"
              class="input mt-1"
              :placeholder="t('cdkRedeem.billing.namePlaceholder')"
            />
          </div>

          <div class="grid grid-cols-1 gap-4 sm:grid-cols-2">
            <div class="sm:col-span-2">
              <label for="cdk-billing-line1" class="input-label">
                {{ t('cdkRedeem.billing.line1Label') }}
              </label>
              <input
                id="cdk-billing-line1"
                v-model="billingForm.line1"
                type="text"
                class="input mt-1"
                :placeholder="t('cdkRedeem.billing.line1Placeholder')"
              />
            </div>

            <div class="sm:col-span-2">
              <label for="cdk-billing-line2" class="input-label">
                {{ t('cdkRedeem.billing.line2Label') }}
              </label>
              <input
                id="cdk-billing-line2"
                v-model="billingForm.line2"
                type="text"
                class="input mt-1"
                :placeholder="t('cdkRedeem.billing.line2Placeholder')"
              />
            </div>

            <div>
              <label for="cdk-billing-city" class="input-label">
                {{ t('cdkRedeem.billing.cityLabel') }}
              </label>
              <input
                id="cdk-billing-city"
                v-model="billingForm.city"
                type="text"
                class="input mt-1"
                :placeholder="t('cdkRedeem.billing.cityPlaceholder')"
              />
            </div>

            <div>
              <label for="cdk-billing-state" class="input-label">
                {{ t('cdkRedeem.billing.stateLabel') }}
              </label>
              <select id="cdk-billing-state" v-model="billingForm.state" class="input mt-1">
                <option value="">{{ t('cdkRedeem.billing.statePlaceholder') }}</option>
                <option v-for="stateCode in US_TAX_FREE_STATES" :key="stateCode" :value="stateCode">
                  {{ stateCode }}
                </option>
              </select>
            </div>

            <div>
              <label for="cdk-billing-zip" class="input-label">
                {{ t('cdkRedeem.billing.postalCodeLabel') }}
              </label>
              <input
                id="cdk-billing-zip"
                v-model="billingForm.postal_code"
                type="text"
                class="input mt-1 font-mono"
                placeholder="97201"
              />
            </div>

            <div>
              <label class="input-label">{{ t('cdkRedeem.billing.countryLabel') }}</label>
              <input type="text" value="US" disabled class="input mt-1 bg-gray-100 dark:bg-dark-800" />
            </div>
          </div>
        </div>
      </div>

      <div
        v-if="submitError"
        class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
      >
        {{ submitError }}
      </div>

      <div class="flex flex-wrap gap-3">
        <button
          type="button"
          data-testid="submit-order-btn"
          class="btn btn-primary"
          :disabled="submittingOrder"
          @click="handleSubmitOrder"
        >
          <span
            v-if="submittingOrder"
            class="mr-2 h-4 w-4 animate-spin rounded-full border-2 border-white border-t-transparent"
          ></span>
          {{ submittingOrder ? t('cdkRedeem.redeem.submitting') : t('cdkRedeem.redeem.submitButton') }}
        </button>
      </div>
    </section>

    <!-- Step 4: Live Order Tracking -->
    <section v-else class="card space-y-5 p-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.order.title') }}
          </h2>
          <p class="mt-1 font-mono text-xs text-gray-500 dark:text-gray-400">
            {{ t('cdkRedeem.order.orderId') }}: {{ activeOrderId }}
          </p>
        </div>
        <span class="rounded-full px-3 py-1 text-xs font-semibold" :class="statusBadgeClass(currentOrder?.status)">
          {{ statusLabel(currentOrder?.status) }}
        </span>
      </div>

      <!-- Order token invalid error -->
      <div
        v-if="orderTokenInvalid"
        data-testid="order-token-invalid-alert"
        class="space-y-3 rounded-xl border border-red-200 bg-red-50 p-4 dark:border-red-800/60 dark:bg-red-900/20"
      >
        <p class="text-sm font-medium text-red-800 dark:text-red-200">
          {{ t('cdkRedeem.errors.CDK_ORDER_TOKEN_INVALID') }}
        </p>
        <button
          type="button"
          class="btn btn-primary btn-sm"
          @click="emit('go-lookup')"
        >
          {{ t('cdkRedeem.order.goToLookup') }}
        </button>
      </div>

      <template v-else>
        <!-- Order summary -->
        <dl class="grid grid-cols-1 gap-3 rounded-xl border border-gray-200 bg-gray-50 p-4 text-sm sm:grid-cols-2 dark:border-dark-700 dark:bg-dark-800/50">
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.accountEmail') }}</dt>
            <dd class="mt-0.5 break-all font-medium text-gray-900 dark:text-white">
              {{ currentOrder?.account_email || '-' }}
            </dd>
          </div>
          <div>
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.plan') }}</dt>
            <dd class="mt-0.5 font-medium text-gray-900 dark:text-white">
              {{ [currentOrder?.product, currentOrder?.plan].filter(Boolean).join(' · ') || '-' }}
            </dd>
          </div>
          <div v-if="currentOrder?.created_at">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.order.createdAt') }}</dt>
            <dd class="mt-0.5 text-gray-800 dark:text-gray-200">
              {{ formatCDKDateTime(currentOrder.created_at) }}
            </dd>
          </div>
          <div v-if="currentOrder?.updated_at">
            <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.order.updatedAt') }}</dt>
            <dd class="mt-0.5 text-gray-800 dark:text-gray-200">
              {{ formatCDKDateTime(currentOrder.updated_at) }}
            </dd>
          </div>
        </dl>

        <!-- Action required: security verification -->
        <div
          v-if="requiresVerification"
          data-testid="requires-action-banner"
          class="space-y-3 rounded-xl border border-amber-300 bg-amber-50 p-4 dark:border-amber-700/70 dark:bg-amber-900/20"
        >
          <div class="flex items-start gap-2.5">
            <Icon name="shield" size="md" class="mt-0.5 flex-shrink-0 text-amber-600 dark:text-amber-400" />
            <div class="min-w-0 flex-1">
              <p class="text-sm font-semibold text-amber-900 dark:text-amber-100">
                {{ t('cdkRedeem.order.verificationRequiredTitle') }}
              </p>
              <p class="mt-1 text-sm text-amber-800 dark:text-amber-200">
                {{ t('cdkRedeem.order.verificationRequiredHint') }}
              </p>
              <p
                v-if="currentOrder?.required_action?.expires_at"
                class="mt-1 text-xs text-amber-700 dark:text-amber-300"
              >
                {{ t('cdkRedeem.verification.codeExpiresAt', { time: formatCDKDateTime(currentOrder.required_action.expires_at) }) }}
              </p>
            </div>
          </div>
          <button
            type="button"
            data-testid="open-verification-btn"
            class="btn btn-primary btn-sm"
            @click="verificationModalOpen = true"
          >
            {{ t('cdkRedeem.order.openVerification') }}
          </button>
        </div>

        <!-- Needs refreshed session -->
        <div
          v-if="currentOrder?.status === 'needs_session'"
          data-testid="needs-session-panel"
          class="space-y-3 rounded-xl border border-primary-200 bg-primary-50/70 p-4 dark:border-primary-800/60 dark:bg-primary-900/15"
        >
          <p class="text-sm font-semibold text-primary-900 dark:text-primary-200">
            {{ t('cdkRedeem.order.needsSessionTitle') }}
          </p>
          <p class="text-xs text-primary-800 dark:text-primary-300">
            {{ t('cdkRedeem.order.needsSessionHint') }}
          </p>
          <textarea
            v-model="refreshSessionInput"
            rows="4"
            spellcheck="false"
            class="input font-mono text-xs"
            :placeholder="t('cdkRedeem.redeem.sessionPlaceholder')"
          ></textarea>
          <p v-if="refreshSessionError" class="text-xs text-red-600 dark:text-red-400">
            {{ refreshSessionError }}
          </p>
          <button
            type="button"
            class="btn btn-primary btn-sm"
            :disabled="refreshingSession || !refreshSessionInput.trim()"
            @click="handleRefreshSession"
          >
            {{ refreshingSession ? t('cdkRedeem.order.refreshingSession') : t('cdkRedeem.order.submitRefreshedSession') }}
          </button>
        </div>

        <!-- Completed state -->
        <div
          v-if="currentOrder?.status === 'completed'"
          data-testid="order-completed-card"
          class="space-y-3 rounded-xl border border-emerald-200 bg-emerald-50 p-4 dark:border-emerald-800/60 dark:bg-emerald-900/20"
        >
          <div class="flex items-start gap-2.5">
            <Icon name="checkCircle" size="md" class="mt-0.5 flex-shrink-0 text-emerald-600 dark:text-emerald-400" />
            <div>
              <p class="text-sm font-semibold text-emerald-900 dark:text-emerald-200">
                {{ t('cdkRedeem.order.completedTitle') }}
              </p>
              <p class="mt-1 text-sm text-emerald-800 dark:text-emerald-300">
                {{ t('cdkRedeem.order.completedHint') }}
              </p>
            </div>
          </div>

          <div class="flex flex-wrap gap-2">
            <button
              type="button"
              data-testid="view-invoice-btn"
              class="btn btn-primary btn-sm"
              :disabled="invoiceLoading"
              @click="handleFetchInvoice"
            >
              {{ invoiceLoading ? t('common.loading') : t('cdkRedeem.invoice.viewButton') }}
            </button>
            <button type="button" class="btn btn-secondary btn-sm" @click="resetFlow">
              {{ t('cdkRedeem.order.startNew') }}
            </button>
          </div>
        </div>

        <!-- Invoice display -->
        <div
          v-if="invoice"
          data-testid="invoice-card"
          class="space-y-3 rounded-xl border border-gray-200 bg-white p-4 dark:border-dark-700 dark:bg-dark-800/60"
        >
          <h3 class="text-sm font-semibold text-gray-900 dark:text-white">
            {{ t('cdkRedeem.invoice.title') }}
          </h3>
          <dl class="grid grid-cols-1 gap-2 text-sm sm:grid-cols-2">
            <div v-if="invoice.invoice_number || invoice.number || invoice.id">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.invoice.number') }}</dt>
              <dd class="font-mono text-gray-900 dark:text-white">
                {{ invoice.invoice_number || invoice.number || invoice.id }}
              </dd>
            </div>
            <div v-if="invoice.status">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.invoice.status') }}</dt>
              <dd class="text-gray-900 dark:text-white">{{ invoice.status }}</dd>
            </div>
            <div v-if="invoice.account_email">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.redeem.accountEmail') }}</dt>
              <dd class="break-all text-gray-900 dark:text-white">{{ invoice.account_email }}</dd>
            </div>
            <div v-if="invoice.billing_name">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.billing.nameLabel') }}</dt>
              <dd class="text-gray-900 dark:text-white">{{ invoice.billing_name }}</dd>
            </div>
            <div v-if="invoice.paid_at || invoice.issued_at || invoice.created_at">
              <dt class="text-xs text-gray-500 dark:text-gray-400">{{ t('cdkRedeem.invoice.date') }}</dt>
              <dd class="text-gray-900 dark:text-white">
                {{ formatCDKDateTime(invoice.paid_at || invoice.issued_at || invoice.created_at) }}
              </dd>
            </div>
          </dl>
          <div v-if="safeHostedInvoiceUrl || safeInvoicePdfUrl" class="flex flex-wrap gap-2 pt-1">
            <a
              v-if="safeHostedInvoiceUrl"
              :href="safeHostedInvoiceUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-secondary btn-sm"
            >
              {{ t('cdkRedeem.invoice.openHosted') }}
            </a>
            <a
              v-if="safeInvoicePdfUrl"
              :href="safeInvoicePdfUrl"
              target="_blank"
              rel="noopener noreferrer"
              class="btn btn-secondary btn-sm"
            >
              {{ t('cdkRedeem.invoice.downloadPdf') }}
            </a>
          </div>
        </div>

        <!-- Failed / Cancelled state -->
        <div
          v-if="currentOrder?.status === 'failed' || currentOrder?.status === 'cancelled'"
          class="space-y-3 rounded-xl border border-red-200 bg-red-50 p-4 dark:border-red-800/60 dark:bg-red-900/20"
        >
          <p class="text-sm font-semibold text-red-900 dark:text-red-200">
            {{
              currentOrder.status === 'cancelled'
                ? t('cdkRedeem.order.cancelledTitle')
                : t('cdkRedeem.order.failedTitle')
            }}
          </p>
          <p v-if="failureMessage" class="text-sm text-red-700 dark:text-red-300">
            {{ failureMessage }}
          </p>
          <button type="button" class="btn btn-secondary btn-sm" @click="resetFlow">
            {{ t('cdkRedeem.order.startNew') }}
          </button>
        </div>

        <!-- Non-terminal polling indicator & cancel control -->
        <div
          v-if="currentOrder && !isTerminal"
          class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 pt-4 dark:border-dark-700"
        >
          <div class="flex items-center gap-2 text-xs text-gray-500 dark:text-gray-400">
            <span class="h-3.5 w-3.5 animate-spin rounded-full border-2 border-primary-500 border-t-transparent"></span>
            <span>{{ t('cdkRedeem.order.pollingHint') }}</span>
          </div>

          <div v-if="currentOrder.status !== 'cancelling'" class="flex items-center gap-2">
            <template v-if="confirmingCancel">
              <span class="text-xs text-gray-600 dark:text-gray-300">
                {{ t('cdkRedeem.order.cancelConfirmHint') }}
              </span>
              <button
                type="button"
                class="btn btn-danger btn-sm"
                :disabled="cancellingOrder"
                @click="handleCancelOrder"
              >
                {{ cancellingOrder ? t('cdkRedeem.order.cancelling') : t('cdkRedeem.order.confirmCancel') }}
              </button>
              <button
                type="button"
                class="btn btn-secondary btn-sm"
                :disabled="cancellingOrder"
                @click="confirmingCancel = false"
              >
                {{ t('common.cancel') }}
              </button>
            </template>
            <button
              v-else
              type="button"
              class="btn btn-secondary btn-sm text-red-600 hover:text-red-700 dark:text-red-400"
              @click="confirmingCancel = true"
            >
              {{ t('cdkRedeem.order.cancelButton') }}
            </button>
          </div>
        </div>

        <div
          v-if="orderError"
          class="rounded-lg border border-red-200 bg-red-50 px-3.5 py-2.5 text-sm text-red-700 dark:border-red-800/60 dark:bg-red-900/20 dark:text-red-300"
        >
          {{ orderError }}
        </div>
      </template>
    </section>

    <StripeVerificationModal
      :show="verificationModalOpen"
      :order-id="activeOrderId"
      :order-token="activeOrderToken"
      @close="verificationModalOpen = false"
      @completed="handleVerificationCompleted"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/icons/Icon.vue'
import { sanitizeUrl } from '@/utils/url'
import {
  cdkRedeemAPI,
  type CDKCreateRedemptionRequest,
  type CDKInvoice,
  type CDKPreflightResponse,
  type CDKPreviewResponse,
  type CDKSanitizedRedemption,
} from '@/api/cdkRedeem'
import StripeVerificationModal from './StripeVerificationModal.vue'
import { extractCDKErrorReason, resolveCDKErrorMessage } from './errorMessages'
import {
  US_TAX_FREE_STATES,
  US_ZIP_REGEX,
  clearActiveOrderRef,
  formatCDKDateTime,
  generateClientUUID,
  isTerminalOrderStatus,
  parseAndValidateChatGPTSession,
  saveActiveOrderRef,
  type ActiveOrderRef,
} from './sessionValidation'

const MAX_PREFLIGHT_RETRIES = 15
const ORDER_POLL_INTERVAL_MS = 3000

const emit = defineEmits<{
  (e: 'go-lookup'): void
  (e: 'active-order-changed', ref: ActiveOrderRef | null): void
}>()

const { t } = useI18n()

const step = ref<1 | 2 | 3 | 4>(1)

// Step 1 state
const codeInput = ref('')
const previewLoading = ref(false)
const previewError = ref('')
const previewResult = ref<CDKPreviewResponse | null>(null)

// Step 2 state
const sessionInput = ref('')
const sessionEmail = ref('')
const parsedSession = ref<Record<string, unknown> | null>(null)
const preflightLoading = ref(false)
const preflightError = ref('')
const preflightResult = ref<CDKPreflightResponse | null>(null)
const pricingCountdown = ref(0)
const pricingRetries = ref(0)
let pricingTimer: ReturnType<typeof setInterval> | null = null

// Step 3 state
const billingExpanded = ref(false)
const billingForm = reactive({
  name: '',
  line1: '',
  line2: '',
  city: '',
  state: '',
  postal_code: '',
})
const clientRequestId = ref('')
const submitIdempotencyKey = ref('')
const submittingOrder = ref(false)
const submitError = ref('')

// Step 4 state
const activeOrderId = ref('')
const activeOrderToken = ref('')
const currentOrder = ref<CDKSanitizedRedemption | null>(null)
const orderError = ref('')
const orderTokenInvalid = ref(false)
const verificationModalOpen = ref(false)
const autoOpenedForOrderId = ref('')
const refreshSessionInput = ref('')
const refreshSessionError = ref('')
const refreshIdempotencyKey = ref('')
const refreshingSession = ref(false)
const confirmingCancel = ref(false)
const cancelIdempotencyKey = ref('')
const cancellingOrder = ref(false)
const invoiceLoading = ref(false)
const invoice = ref<CDKInvoice | null>(null)
let orderPollTimer: ReturnType<typeof setInterval> | null = null

const stepItems = computed(() => [
  { number: 1, label: t('cdkRedeem.steps.preview') },
  { number: 2, label: t('cdkRedeem.steps.session') },
  { number: 3, label: t('cdkRedeem.steps.confirm') },
  { number: 4, label: t('cdkRedeem.steps.track') },
])

const isTerminal = computed(() => isTerminalOrderStatus(currentOrder.value?.status))

const requiresVerification = computed(() => {
  const order = currentOrder.value
  if (!order || isTerminalOrderStatus(order.status)) return false
  return order.status === 'requires_action' || order.required_action?.type === 'payment_verification'
})

const failureMessage = computed(() => {
  const order = currentOrder.value
  if (!order) return ''
  const errCode = order.result_error_code || order.failure_code
  if (errCode) {
    return resolveCDKErrorMessage({ reason: errCode, message: order.failure_reason || order.message }, t)
  }
  return order.failure_reason || order.message || ''
})

const safeHostedInvoiceUrl = computed(() =>
  sanitizeUrl(invoice.value?.hosted_invoice_url || '', { allowRelative: false }),
)
const safeInvoicePdfUrl = computed(() =>
  sanitizeUrl(invoice.value?.invoice_pdf || invoice.value?.pdf_url || '', { allowRelative: false }),
)

watch(refreshSessionInput, () => {
  refreshIdempotencyKey.value = ''
})

function clearPricingTimer() {
  if (pricingTimer !== null) {
    clearInterval(pricingTimer)
    pricingTimer = null
  }
  pricingCountdown.value = 0
}

function clearOrderPollTimer() {
  if (orderPollTimer !== null) {
    clearInterval(orderPollTimer)
    orderPollTimer = null
  }
}

function statusLabel(status: string | undefined): string {
  switch (status) {
    case 'pending':
      return t('cdkRedeem.status.pending')
    case 'queued':
      return t('cdkRedeem.status.queued')
    case 'processing':
      return t('cdkRedeem.status.processing')
    case 'requires_action':
      return t('cdkRedeem.status.requiresAction')
    case 'needs_session':
      return t('cdkRedeem.status.needsSession')
    case 'cancelling':
      return t('cdkRedeem.status.cancelling')
    case 'completed':
      return t('cdkRedeem.status.completed')
    case 'failed':
      return t('cdkRedeem.status.failed')
    case 'cancelled':
      return t('cdkRedeem.status.cancelled')
    default:
      return status || t('cdkRedeem.status.pending')
  }
}

function statusBadgeClass(status: string | undefined): string {
  switch (status) {
    case 'completed':
      return 'bg-emerald-100 text-emerald-800 dark:bg-emerald-900/40 dark:text-emerald-200'
    case 'requires_action':
    case 'needs_session':
      return 'bg-amber-100 text-amber-800 dark:bg-amber-900/40 dark:text-amber-200'
    case 'failed':
    case 'cancelled':
      return 'bg-red-100 text-red-800 dark:bg-red-900/40 dark:text-red-200'
    default:
      return 'bg-primary-100 text-primary-800 dark:bg-primary-900/40 dark:text-primary-200'
  }
}

async function handlePreview() {
  const code = codeInput.value.trim()
  if (!code || previewLoading.value) return

  previewLoading.value = true
  previewError.value = ''
  previewResult.value = null

  try {
    previewResult.value = await cdkRedeemAPI.previewCode(code)
  } catch (err) {
    previewError.value = resolveCDKErrorMessage(err, t)
  } finally {
    previewLoading.value = false
  }
}

function goToStep2() {
  if (!previewResult.value) return
  preflightError.value = ''
  clearPricingTimer()
  pricingRetries.value = 0
  step.value = 2
}

function cancelPricingRetry() {
  clearPricingTimer()
  preflightError.value = t('cdkRedeem.redeem.pricingCancelled')
}

async function handleStartPreflight() {
  clearPricingTimer()
  pricingRetries.value = 0
  preflightError.value = ''

  const validated = parseAndValidateChatGPTSession(sessionInput.value)
  if (!validated.ok) {
    preflightError.value = t(validated.errorKey)
    return
  }

  parsedSession.value = validated.session
  sessionEmail.value = validated.email
  await runPreflight()
}

async function runPreflight() {
  if (!previewResult.value?.redemption_token || !parsedSession.value || preflightLoading.value) return

  preflightLoading.value = true
  preflightError.value = ''

  try {
    const res = await cdkRedeemAPI.preflight({
      redemption_token: previewResult.value.redemption_token,
      session: parsedSession.value,
    })

    if (res.status === 'pricing') {
      if (pricingRetries.value >= MAX_PREFLIGHT_RETRIES) {
        preflightError.value = t('cdkRedeem.redeem.pricingMaxRetries')
        return
      }
      pricingRetries.value += 1
      const waitSeconds = Math.max(1, Math.min(60, Math.ceil(res.retry_after || 3)))
      pricingCountdown.value = waitSeconds
      pricingTimer = setInterval(() => {
        if (pricingCountdown.value <= 1) {
          clearPricingTimer()
          void runPreflight()
        } else {
          pricingCountdown.value -= 1
        }
      }, 1000)
      return
    }

    preflightResult.value = res
    billingExpanded.value = Boolean(res.billing_required)
    clientRequestId.value = generateClientUUID()
    submitIdempotencyKey.value = generateClientUUID()
    submitError.value = ''
    step.value = 3
  } catch (err) {
    preflightError.value = resolveCDKErrorMessage(err, t)
  } finally {
    preflightLoading.value = false
  }
}

function buildBillingPayload():
  | { ok: true; billing_name?: string; billing_address?: CDKCreateRedemptionRequest['billing_address'] }
  | { ok: false; message: string } {
  const name = billingForm.name.trim()
  const line1 = billingForm.line1.trim()
  const line2 = billingForm.line2.trim()
  const city = billingForm.city.trim()
  const state = billingForm.state.trim().toUpperCase()
  const postalCode = billingForm.postal_code.trim()

  const anyAddressFilled = Boolean(line1 || line2 || city || state || postalCode)
  const required = Boolean(preflightResult.value?.billing_required)

  if (!required && !name && !anyAddressFilled) {
    return { ok: true }
  }

  if (required && !name) {
    return { ok: false, message: t('cdkRedeem.validation.billingNameRequired') }
  }

  if (required || anyAddressFilled) {
    if (!line1 || !city) {
      return { ok: false, message: t('cdkRedeem.validation.billingAddressIncomplete') }
    }
    if (!US_TAX_FREE_STATES.includes(state as (typeof US_TAX_FREE_STATES)[number])) {
      return { ok: false, message: t('cdkRedeem.validation.billingStateInvalid') }
    }
    if (!US_ZIP_REGEX.test(postalCode)) {
      return { ok: false, message: t('cdkRedeem.validation.billingZipInvalid') }
    }
    return {
      ok: true,
      billing_name: name || undefined,
      billing_address: {
        line1,
        line2: line2 || undefined,
        city,
        state,
        postal_code: postalCode,
        country: 'US',
      },
    }
  }

  return { ok: true, billing_name: name || undefined }
}

async function handleSubmitOrder() {
  if (!preflightResult.value?.preflight_token || submittingOrder.value) return

  submitError.value = ''
  const billing = buildBillingPayload()
  if (!billing.ok) {
    billingExpanded.value = true
    submitError.value = billing.message
    return
  }

  if (!clientRequestId.value) clientRequestId.value = generateClientUUID()
  if (!submitIdempotencyKey.value) submitIdempotencyKey.value = generateClientUUID()

  submittingOrder.value = true
  try {
    const payload: CDKCreateRedemptionRequest = {
      preflight_token: preflightResult.value.preflight_token,
      client_request_id: clientRequestId.value,
      ...(billing.billing_name ? { billing_name: billing.billing_name } : {}),
      ...(billing.billing_address ? { billing_address: billing.billing_address } : {}),
    }

    const res = await cdkRedeemAPI.createRedemption(payload, submitIdempotencyKey.value)

    // Clear raw session JSON from memory immediately after order creation
    sessionInput.value = ''
    parsedSession.value = null

    enterOrderTracking(res.order.id, res.order_token, res.order)
  } catch (err) {
    submitError.value = resolveCDKErrorMessage(err, t)
  } finally {
    submittingOrder.value = false
  }
}

function applyOrderState(order: CDKSanitizedRedemption) {
  currentOrder.value = order
  if (isTerminalOrderStatus(order.status)) {
    clearOrderPollTimer()
    clearActiveOrderRef()
    emit('active-order-changed', null)
    verificationModalOpen.value = false
    return
  }

  const needsVerify =
    order.status === 'requires_action' || order.required_action?.type === 'payment_verification'
  if (needsVerify && autoOpenedForOrderId.value !== order.id) {
    autoOpenedForOrderId.value = order.id
    verificationModalOpen.value = true
  }
}

function enterOrderTracking(orderId: string, orderToken: string, initialOrder?: CDKSanitizedRedemption) {
  clearPricingTimer()
  clearOrderPollTimer()
  activeOrderId.value = orderId
  activeOrderToken.value = orderToken
  orderError.value = ''
  orderTokenInvalid.value = false
  invoice.value = null
  confirmingCancel.value = false
  cancelIdempotencyKey.value = ''
  refreshSessionInput.value = ''
  refreshSessionError.value = ''
  refreshIdempotencyKey.value = ''
  autoOpenedForOrderId.value = ''
  step.value = 4

  saveActiveOrderRef({ orderId, orderToken })
  emit('active-order-changed', { orderId, orderToken })

  if (initialOrder) {
    applyOrderState(initialOrder)
  }

  if (!initialOrder || !isTerminalOrderStatus(initialOrder.status)) {
    void pollOrderOnce()
    orderPollTimer = setInterval(() => {
      void pollOrderOnce()
    }, ORDER_POLL_INTERVAL_MS)
  }
}

async function pollOrderOnce() {
  if (!activeOrderId.value || !activeOrderToken.value) return
  try {
    const res = await cdkRedeemAPI.getRedemption(activeOrderId.value, activeOrderToken.value)
    orderError.value = ''
    applyOrderState(res.order)
  } catch (err) {
    if (extractCDKErrorReason(err) === 'CDK_ORDER_TOKEN_INVALID') {
      clearOrderPollTimer()
      clearActiveOrderRef()
      emit('active-order-changed', null)
      orderTokenInvalid.value = true
      verificationModalOpen.value = false
      return
    }
    orderError.value = resolveCDKErrorMessage(err, t)
  }
}

function handleVerificationCompleted(order: CDKSanitizedRedemption) {
  applyOrderState(order)
  if (!isTerminalOrderStatus(order.status)) {
    void pollOrderOnce()
  }
}

async function handleRefreshSession() {
  if (!activeOrderId.value || !activeOrderToken.value || refreshingSession.value) return
  refreshSessionError.value = ''

  const validated = parseAndValidateChatGPTSession(refreshSessionInput.value)
  if (!validated.ok) {
    refreshSessionError.value = t(validated.errorKey)
    return
  }

  if (!refreshIdempotencyKey.value) {
    refreshIdempotencyKey.value = generateClientUUID()
  }

  refreshingSession.value = true
  try {
    const res = await cdkRedeemAPI.refreshAccountSession(
      activeOrderId.value,
      activeOrderToken.value,
      validated.session,
      refreshIdempotencyKey.value,
    )
    refreshSessionInput.value = ''
    refreshIdempotencyKey.value = ''
    applyOrderState(res.order)
  } catch (err) {
    refreshSessionError.value = resolveCDKErrorMessage(err, t)
  } finally {
    refreshingSession.value = false
  }
}

async function handleCancelOrder() {
  if (!activeOrderId.value || !activeOrderToken.value || cancellingOrder.value) return
  if (!cancelIdempotencyKey.value) {
    cancelIdempotencyKey.value = generateClientUUID()
  }

  cancellingOrder.value = true
  orderError.value = ''
  try {
    const res = await cdkRedeemAPI.cancelRedemption(
      activeOrderId.value,
      activeOrderToken.value,
      cancelIdempotencyKey.value,
    )
    confirmingCancel.value = false
    applyOrderState(res.order)
  } catch (err) {
    orderError.value = resolveCDKErrorMessage(err, t)
  } finally {
    cancellingOrder.value = false
  }
}

async function handleFetchInvoice() {
  if (!activeOrderId.value || !activeOrderToken.value || invoiceLoading.value) return
  invoiceLoading.value = true
  orderError.value = ''
  try {
    const res = await cdkRedeemAPI.getInvoice(activeOrderId.value, activeOrderToken.value)
    invoice.value = res.invoice
  } catch (err) {
    orderError.value = resolveCDKErrorMessage(err, t)
  } finally {
    invoiceLoading.value = false
  }
}

function resetFlow() {
  clearPricingTimer()
  clearOrderPollTimer()
  verificationModalOpen.value = false
  step.value = 1
  codeInput.value = ''
  previewError.value = ''
  previewResult.value = null
  sessionInput.value = ''
  sessionEmail.value = ''
  parsedSession.value = null
  preflightError.value = ''
  preflightResult.value = null
  pricingRetries.value = 0
  billingExpanded.value = false
  billingForm.name = ''
  billingForm.line1 = ''
  billingForm.line2 = ''
  billingForm.city = ''
  billingForm.state = ''
  billingForm.postal_code = ''
  clientRequestId.value = ''
  submitIdempotencyKey.value = ''
  submitError.value = ''
  activeOrderId.value = ''
  activeOrderToken.value = ''
  currentOrder.value = null
  orderError.value = ''
  orderTokenInvalid.value = false
  autoOpenedForOrderId.value = ''
  refreshSessionInput.value = ''
  refreshSessionError.value = ''
  refreshIdempotencyKey.value = ''
  confirmingCancel.value = false
  cancelIdempotencyKey.value = ''
  invoice.value = null
  clearActiveOrderRef()
  emit('active-order-changed', null)
}

function resumeOrder(payload: {
  orderId: string
  orderToken: string
  order?: CDKSanitizedRedemption
}) {
  enterOrderTracking(payload.orderId, payload.orderToken, payload.order)
}

defineExpose({
  resumeOrder,
})

onBeforeUnmount(() => {
  clearPricingTimer()
  clearOrderPollTimer()
})
</script>
