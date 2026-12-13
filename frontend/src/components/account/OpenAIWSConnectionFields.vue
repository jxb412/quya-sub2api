<template>
  <section class="mt-4 space-y-4 rounded-lg border border-gray-200 p-4 dark:border-dark-600">
    <h4 v-if="bulk" class="input-label mb-0">{{ t('admin.accounts.openai.wsConnectPolicy') }}</h4>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsConnectFallbackDesc') }}</p>
    <div class="grid gap-4 sm:grid-cols-3">
      <div v-for="field in dialFields" :key="field.key">
        <div class="flex items-center justify-between gap-2">
          <label class="input-label mb-0" :for="idPrefix + '-dial-' + field.key">{{ t(field.label) }}</label>
          <input v-if="bulk" :id="idPrefix + '-apply-dial-' + field.key" v-model="field.apply" type="checkbox"
            :aria-label="t('admin.accounts.openai.wsDialApply', { field: t(field.label) })"
            class="rounded border-gray-300 text-primary-600" />
        </div>
        <input :id="idPrefix + '-dial-' + field.key" v-model.number="field.value" :data-testid="'openai-ws-dial-' + field.key"
          class="input mt-2 w-full" type="number" :min="field.min" max="100" :step="field.step" required
          :disabled="bulk && !field.apply" />
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t(field.description) }}</p>
      </div>
    </div>
    <div class="grid gap-4 sm:grid-cols-2">
      <div>
        <div class="flex items-center justify-between gap-2">
          <label class="input-label mb-0" :for="idPrefix + '-timeout'">{{ t('admin.accounts.openai.wsConnectTimeout') }}</label>
          <input v-if="bulk" :id="idPrefix + '-apply-timeout'" v-model="applyTimeout" type="checkbox"
            :aria-label="t('admin.accounts.openai.wsApplyTimeout')" class="rounded border-gray-300 text-primary-600" />
        </div>
        <input :id="idPrefix + '-timeout'" v-model.number="timeoutMs" data-testid="openai-ws-connect-timeout"
          class="input mt-2 w-28" type="number" min="1" max="60000" step="1" required :disabled="bulk && !applyTimeout" />
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsConnectTimeoutDesc') }}</p>
      </div>
      <div>
        <div class="flex items-center justify-between gap-2">
          <label class="input-label mb-0" :for="idPrefix + '-retries'">{{ t('admin.accounts.openai.wsConnectRetryCount') }}</label>
          <input v-if="bulk" :id="idPrefix + '-apply-retries'" v-model="applyRetries" type="checkbox"
            :aria-label="t('admin.accounts.openai.wsApplyRetries')" class="rounded border-gray-300 text-primary-600" />
        </div>
        <input :id="idPrefix + '-retries'" v-model.number="retryCount" data-testid="openai-ws-connect-retries"
          class="input mt-2 w-28" type="number" min="0" max="10" step="1" required :disabled="bulk && !applyRetries" />
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsConnectRetryCountDesc') }}</p>
      </div>
    </div>
    <div>
      <div class="flex items-center justify-between gap-2">
        <label class="input-label mb-0" :for="idPrefix + '-cache'">{{ t('admin.accounts.openai.wsUnsupportedCache') }}</label>
        <input v-if="bulk" :id="idPrefix + '-apply-cache'" v-model="applyCache" type="checkbox"
          :aria-label="t('admin.accounts.openai.wsApplyUnsupportedCache')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <p class="my-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsUnsupportedCacheDesc') }}</p>
      <Toggle :id="idPrefix + '-cache'" v-model="unsupportedCacheEnabled" data-testid="openai-ws-unsupported-cache"
        :disabled="bulk && !applyCache" class="disabled:cursor-not-allowed disabled:opacity-50" />
    </div>
    <div>
      <div class="flex items-center justify-between gap-2">
        <label class="input-label mb-0" :for="idPrefix + '-cache-ttl'">{{ t('admin.accounts.openai.wsUnsupportedCacheTTL') }}</label>
        <input v-if="bulk" :id="idPrefix + '-apply-cache-ttl'" v-model="applyCacheTTL" type="checkbox"
          :aria-label="t('admin.accounts.openai.wsApplyUnsupportedCacheTTL')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <input :id="idPrefix + '-cache-ttl'" v-model.number="unsupportedCacheTTL" data-testid="openai-ws-unsupported-cache-ttl"
        class="input mt-2 w-28" type="number" min="1" max="86400" step="1" required
        :disabled="bulk ? !applyCacheTTL : !unsupportedCacheEnabled" />
      <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsUnsupportedCacheTTLDesc') }}</p>
    </div>
    <div>
      <div class="flex items-center justify-between gap-2">
        <label class="input-label mb-0" :for="idPrefix + '-replay'">{{ t('admin.accounts.openai.wsHttpReplay') }}</label>
        <input v-if="bulk" :id="idPrefix + '-apply-replay'" v-model="applyReplay" type="checkbox"
          :aria-label="t('admin.accounts.openai.wsApplyReplay')" class="rounded border-gray-300 text-primary-600" />
      </div>
      <p class="my-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.wsHttpReplayDesc') }}</p>
      <Toggle :id="idPrefix + '-replay'" v-model="httpReplayEnabled" data-testid="openai-ws-http-replay"
        :disabled="bulk && !applyReplay" class="disabled:cursor-not-allowed disabled:opacity-50" />
    </div>
  </section>
</template>

<script setup lang="ts">
import { reactive, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { validWSUnsupportedCacheTTL } from '@/utils/openaiWsMode'
import Toggle from '@/components/common/Toggle.vue'

const props = defineProps<{ idPrefix: string; bulk?: boolean }>()
const dialRate = defineModel<number | ''>('dialRate', { required: true })
const dialBurst = defineModel<number | ''>('dialBurst', { required: true })
const dialConcurrent = defineModel<number | ''>('dialConcurrent', { required: true })
const applyDialRate = defineModel<boolean>('applyDialRate', { default: false })
const applyDialBurst = defineModel<boolean>('applyDialBurst', { default: false })
const applyDialConcurrent = defineModel<boolean>('applyDialConcurrent', { default: false })
const dialFields = reactive([
  {
    key: 'rate', value: dialRate, apply: applyDialRate, min: 0.1, step: 'any',
    label: 'admin.accounts.openai.wsDialRate', description: 'admin.accounts.openai.wsDialRateDesc'
  },
  {
    key: 'burst', value: dialBurst, apply: applyDialBurst, min: 1, step: 1,
    label: 'admin.accounts.openai.wsDialBurst', description: 'admin.accounts.openai.wsDialBurstDesc'
  },
  {
    key: 'concurrent', value: dialConcurrent, apply: applyDialConcurrent, min: 1, step: 1,
    label: 'admin.accounts.openai.wsDialConcurrent', description: 'admin.accounts.openai.wsDialConcurrentDesc'
  }
])
const unsupportedCacheEnabled = defineModel<boolean>('unsupportedCacheEnabled', { required: true })
const unsupportedCacheTTL = defineModel<number | ''>('unsupportedCacheTtl', { required: true })
const applyCache = defineModel<boolean>('applyCache', { default: false })
const applyCacheTTL = defineModel<boolean>('applyCacheTtl', { default: false })
const timeoutMs = defineModel<number | ''>('timeoutMs', { required: true })
const retryCount = defineModel<number | ''>('retryCount', { required: true })
const httpReplayEnabled = defineModel<boolean>('httpReplayEnabled', { required: true })
const applyTimeout = defineModel<boolean>('applyTimeout', { default: false })
const applyRetries = defineModel<boolean>('applyRetries', { default: false })
const applyReplay = defineModel<boolean>('applyReplay', { default: false })
const { t } = useI18n()

watch(unsupportedCacheEnabled, enabled => {
  if (!props.bulk && !enabled && !validWSUnsupportedCacheTTL(unsupportedCacheTTL.value)) {
    unsupportedCacheTTL.value = 60
  }
})
</script>
