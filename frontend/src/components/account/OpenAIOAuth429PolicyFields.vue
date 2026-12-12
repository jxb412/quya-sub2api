<template>
  <!-- 2026-12-02: separate same-account retry and API-key fallback; bulk edits
       opt into each field so unrelated account settings remain untouched. -->
  <section class="space-y-4 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div>
      <div class="flex items-center justify-between gap-4">
        <label class="input-label mb-0" :for="idPrefix + '-retry-toggle'">{{ t('admin.accounts.openai.oauth429Retry') }}</label>
        <input v-if="bulk" v-model="applyRetryEnabled" :id="idPrefix + '-apply-retry'" type="checkbox"
          :aria-label="t('admin.accounts.openai.oauth429ApplyRetry')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <p class="my-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.oauth429RetryDesc') }}</p>
      <button :id="idPrefix + '-retry-toggle'" data-testid="openai-oauth429-retry-toggle" type="button" role="switch"
        :aria-checked="retryEnabled" :disabled="bulk && !applyRetryEnabled"
        :class="['relative inline-flex h-6 w-11 rounded-full border-2 border-transparent transition-colors disabled:opacity-50', retryEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
        @click="retryEnabled = !retryEnabled">
        <span :class="['inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', retryEnabled ? 'translate-x-5' : 'translate-x-0']" />
      </button>
    </div>
    <div>
      <div class="flex items-center justify-between gap-4">
        <label class="input-label mb-0" :for="idPrefix + '-retry-count'">{{ t('admin.accounts.openai.oauth429RetryCount') }}</label>
        <input v-if="bulk" v-model="applyRetryCount" :id="idPrefix + '-apply-count'" type="checkbox"
          :aria-label="t('admin.accounts.openai.oauth429ApplyCount')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <input :id="idPrefix + '-retry-count'" v-model.number="retryCount" data-testid="openai-oauth429-retry-count"
        class="input mt-2 w-28" type="number" min="1" max="10" step="1" required
        :disabled="bulk ? !applyRetryCount : !retryEnabled" />
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.oauth429RetryCountDesc') }}</p>
    </div>
    <div>
      <div class="flex items-center justify-between gap-4">
        <label class="input-label mb-0" :for="idPrefix + '-retry-interval'">{{ t('admin.accounts.openai.oauth429RetryInterval') }}</label>
        <input v-if="bulk" v-model="applyRetryInterval" :id="idPrefix + '-apply-interval'" type="checkbox"
          :aria-label="t('admin.accounts.openai.oauth429ApplyInterval')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <input :id="idPrefix + '-retry-interval'" v-model.number="retryIntervalMs" data-testid="openai-oauth429-retry-interval"
        class="input mt-2 w-28" type="number" min="0" max="60000" step="1" required
        :disabled="bulk ? !applyRetryInterval : !retryEnabled" />
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.oauth429RetryIntervalDesc') }}</p>
    </div>
    <div>
      <div class="flex items-center justify-between gap-4">
        <label class="input-label mb-0" :for="idPrefix + '-fallback-toggle'">{{ t('admin.accounts.openai.oauth429ApiKeyFallback') }}</label>
        <input v-if="bulk" v-model="applyApiKeyFallback" :id="idPrefix + '-apply-fallback'" type="checkbox"
          :aria-label="t('admin.accounts.openai.oauth429ApplyFallback')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <p class="my-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.oauth429ApiKeyFallbackDesc') }}</p>
      <button :id="idPrefix + '-fallback-toggle'" data-testid="openai-oauth429-fallback-toggle" type="button" role="switch"
        :aria-checked="apiKeyFallbackEnabled" :disabled="bulk && !applyApiKeyFallback"
        :class="['relative inline-flex h-6 w-11 rounded-full border-2 border-transparent transition-colors disabled:opacity-50', apiKeyFallbackEnabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
        @click="apiKeyFallbackEnabled = !apiKeyFallbackEnabled">
        <span :class="['inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', apiKeyFallbackEnabled ? 'translate-x-5' : 'translate-x-0']" />
      </button>
    </div>
  </section>
</template>

<script setup lang="ts">
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { validOpenAIOAuth429RetryCount, validOpenAIOAuth429RetryInterval } from '@/utils/openaiOAuth429Policy'

const props = withDefaults(defineProps<{ bulk?: boolean; idPrefix: string }>(), { bulk: false })
const retryEnabled = defineModel<boolean>('retryEnabled', { required: true })
const retryCount = defineModel<number | ''>('retryCount', { required: true })
const retryIntervalMs = defineModel<number | ''>('retryIntervalMs', { required: true })
const apiKeyFallbackEnabled = defineModel<boolean>('apiKeyFallbackEnabled', { required: true })
const applyRetryEnabled = defineModel<boolean>('applyRetryEnabled', { default: false })
const applyRetryCount = defineModel<boolean>('applyRetryCount', { default: false })
const applyRetryInterval = defineModel<boolean>('applyRetryInterval', { default: false })
const applyApiKeyFallback = defineModel<boolean>('applyApiKeyFallback', { default: false })
const { t } = useI18n()

// A disabled field must not trap a single-account form after an incomplete edit.
// Bulk count changes remain independent and must still pass their own validation.
watch(retryEnabled, (enabled) => {
  if (props.bulk || enabled) return
  if (!validOpenAIOAuth429RetryCount(retryCount.value)) retryCount.value = 3
  if (!validOpenAIOAuth429RetryInterval(retryIntervalMs.value)) retryIntervalMs.value = 500
})
</script>
