<template>
  <div class="border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-center justify-between gap-4">
      <label class="input-label mb-0" :for="id">{{ t('admin.accounts.openai.inputLimitEnabled') }}</label>
      <input
        v-if="bulk"
        v-model="apply"
        data-testid="openai-max-input-tokens-apply"
        type="checkbox"
        :aria-controls="id"
        :aria-label="t('admin.accounts.openai.applyMaxInputTokens')"
        class="rounded border-gray-300 text-primary-600 focus:ring-primary-500"
      />
    </div>
    <div class="mt-2 flex items-center gap-3">
      <button
        :id="id"
        data-testid="openai-input-limit-toggle"
        type="button"
        role="switch"
        :aria-checked="enabled"
        :aria-describedby="id + '-hint'"
        :disabled="bulk && !apply"
        :class="['relative inline-flex h-6 w-11 shrink-0 rounded-full border-2 border-transparent transition-colors disabled:opacity-50', enabled ? 'bg-primary-600' : 'bg-gray-200 dark:bg-dark-600']"
        @click="enabled = !enabled"
      >
        <span :class="['inline-block h-5 w-5 rounded-full bg-white shadow transition-transform', enabled ? 'translate-x-5' : 'translate-x-0']" />
      </button>
      <input
        v-model.number="limit"
        data-testid="openai-max-input-tokens"
        class="input w-36 disabled:opacity-50"
        type="number"
        min="1"
        :max="MAX_OPENAI_INPUT_TOKENS"
        step="1"
        required
        :disabled="!enabled || (bulk && !apply)"
        :aria-label="t('admin.accounts.openai.maxInputTokens')"
        :aria-describedby="id + '-hint'"
      />
      <span class="text-sm text-gray-500">Tokens</span>
    </div>
    <p :id="id + '-hint'" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
      {{ t('admin.accounts.openai.maxInputTokensDesc') }}
    </p>
  </div>
</template>

<script setup lang="ts">
import { useId } from 'vue'
import { useI18n } from 'vue-i18n'
import { MAX_OPENAI_INPUT_TOKENS } from '@/utils/openaiInputLimit'

defineProps<{ bulk?: boolean }>()
const limit = defineModel<number | ''>({ required: true })
const enabled = defineModel<boolean>('enabled', { required: true })
const apply = defineModel<boolean>('apply', { default: false })
const { t } = useI18n()
const id = useId()
</script>
