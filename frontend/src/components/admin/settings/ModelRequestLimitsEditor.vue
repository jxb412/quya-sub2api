<template>
  <section class="card" data-testid="model-request-limits">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t("admin.settings.modelRequestLimits.title") }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
        {{ t("admin.settings.modelRequestLimits.description") }}
      </p>
    </div>
    <div class="space-y-4 p-6">
      <p v-if="rules.length === 0" class="text-sm text-gray-500 dark:text-gray-400">
        {{ t("admin.settings.modelRequestLimits.empty") }}
      </p>
      <fieldset
        v-for="(rule, i) in rules"
        :key="rule.id"
        class="min-w-0 rounded-lg border border-gray-200 p-4 dark:border-dark-600"
      >
        <legend class="px-1 text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t("admin.settings.modelRequestLimits.rule", { index: i + 1 }) }}
        </legend>
        <div class="grid grid-cols-2 gap-4 lg:grid-cols-4">
          <label class="col-span-2">
            <span class="input-label">{{ t("admin.settings.modelRequestLimits.models") }}</span>
            <textarea
              :value="rule.models.join('\n')"
              class="input w-full font-mono"
              rows="3"
              spellcheck="false"
              required
              @input="rule.models = ($event.target as HTMLTextAreaElement).value.split('\n')"
            />
          </label>
          <label>
            <span class="input-label">{{ t("admin.settings.modelRequestLimits.window") }}</span>
            <input v-model.number="rule.window_seconds" type="number" min="1" max="3600" step="1" class="input" required />
          </label>
          <label>
            <span class="input-label">{{ t("admin.settings.modelRequestLimits.count") }}</span>
            <input v-model.number="rule.max_requests" type="number" min="1" max="10000" step="1" class="input" required />
          </label>
        </div>
        <div class="mt-3 flex items-center justify-between gap-3">
          <div class="flex items-center gap-2">
            <Toggle
              v-model="rule.enabled"
              :aria-label="t('admin.settings.modelRequestLimits.enable', { index: i + 1 })"
            />
            <span class="text-sm text-gray-600 dark:text-gray-300">
              {{ rule.enabled ? t("admin.settings.modelRequestLimits.on") : t("admin.settings.modelRequestLimits.off") }}
            </span>
          </div>
          <button
            type="button"
            class="btn btn-secondary btn-sm text-red-600 dark:text-red-400"
            @click="rules = rules.filter((_, index) => index !== i)"
          >{{ t("common.delete") }}</button>
        </div>
      </fieldset>
      <div class="flex flex-wrap items-center gap-3">
        <button
          type="button"
          class="btn btn-secondary btn-sm"
          data-testid="add-model-request-limit"
          :disabled="rules.length >= MAX_MODEL_REQUEST_LIMITS"
          @click="addRule"
        >{{ t("admin.settings.modelRequestLimits.add") }}</button>
        <span class="text-xs text-gray-500 dark:text-gray-400">
          {{ rules.length }} / {{ MAX_MODEL_REQUEST_LIMITS }}
        </span>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from "vue-i18n";
import type { ModelRequestLimit } from "@/api/admin/settings";
import Toggle from "@/components/common/Toggle.vue";
import { MAX_MODEL_REQUEST_LIMITS } from "./modelRequestLimits";

const { t } = useI18n();
const rules = defineModel<ModelRequestLimit[]>({ required: true });

function addRule() {
  const id = globalThis.crypto?.randomUUID?.() ?? `${Date.now()}-${Math.random().toString(36).slice(2)}`;
  rules.value = [...rules.value, { id, enabled: true, models: [], window_seconds: 60, max_requests: 10 }];
}
</script>
