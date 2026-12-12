<template>
  <div data-testid="openai-ws-403-settings" class="space-y-3 border-t border-gray-200 pt-4 dark:border-dark-600">
    <div class="flex items-center justify-between gap-2">
      <label class="input-label mb-0" :for="idPrefix + '-enabled'">{{ t('admin.accounts.openai.ws403Enabled') }}</label>
      <input v-if="apply" :id="idPrefix + '-apply-enabled'" v-model="apply.enabled" type="checkbox"
        :aria-label="t('admin.accounts.openai.ws403Apply', { field: t('admin.accounts.openai.ws403Enabled') })"
        class="rounded border-gray-300 text-primary-600" />
    </div>
    <p class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.accounts.openai.ws403Desc') }}</p>
    <Toggle :id="idPrefix + '-enabled'" v-model="policy.enabled" data-testid="openai-ws-403-enabled"
      :disabled="apply && !apply.enabled" class="disabled:cursor-not-allowed disabled:opacity-50" />
    <div class="grid gap-4 sm:grid-cols-3">
      <div v-for="field in ws403NumericFields" :key="field.key">
        <div class="flex items-center justify-between gap-2">
          <label class="input-label mb-0" :for="idPrefix + '-' + field.key">{{ t(field.label) }}</label>
          <input v-if="apply" :id="idPrefix + '-apply-' + field.key" v-model="apply[field.key]" type="checkbox"
            :aria-label="t('admin.accounts.openai.ws403Apply', { field: t(field.label) })"
            class="rounded border-gray-300 text-primary-600" />
        </div>
        <input :id="idPrefix + '-' + field.key" v-model.number="policy[field.key]" :data-testid="'openai-ws-403-' + field.key"
          class="input mt-2 w-full" type="number" min="1" :max="field.max" step="1" required
          :disabled="apply ? !apply[field.key] : !policy.enabled" />
        <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
          {{ t('admin.accounts.openai.ws403Range', { max: field.max, initial: field.initial }) }}
        </p>
      </div>
    </div>
  </div>
</template>

<script setup lang="ts">
import { watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Toggle from '@/components/common/Toggle.vue'
import { validWS403Value, ws403NumericFields, type WS403Policy, type WS403Selection } from '@/utils/openaiWsMode'

defineProps<{ idPrefix: string }>()
const policy = defineModel<WS403Policy>({ required: true })
const apply = defineModel<WS403Selection>('apply')
const { t } = useI18n()

watch(() => policy.value.enabled, enabled => {
  if (apply.value || enabled) return
  for (const field of ws403NumericFields) {
    if (!validWS403Value(policy.value[field.key], field.max)) policy.value[field.key] = field.initial
  }
})
</script>
