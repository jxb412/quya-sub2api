<template>
  <section class="card" data-testid="video-read-policy">
    <div class="flex items-center justify-between gap-4 border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <div>
        <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
          {{ t("admin.settings.videoReadPolicy.title") }}
        </h2>
        <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.videoReadPolicy.description") }}
        </p>
      </div>
      <Toggle
        :model-value="policy.enabled"
        :aria-label="t('admin.settings.videoReadPolicy.title')"
        @update:model-value="policy = { ...policy, enabled: $event }"
      />
    </div>
    <div class="space-y-5 p-6">
      <div data-testid="video-read-allowlist">
        <div class="mb-1 flex items-center justify-between gap-2">
          <h3 class="text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t("admin.settings.videoReadPolicy.allowlist") }}
          </h3>
          <span class="text-xs text-gray-500 dark:text-gray-400">{{ policy.allowed_user_ids?.length || 0 }} / 1,000</span>
        </div>
        <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.videoReadPolicy.allowlistHint") }}
        </p>
        <OpenAIFastPolicyUserSelector
          :model-value="policy.allowed_user_ids ?? []"
          :max-selected="1000"
          :search-placeholder="t('admin.settings.videoReadPolicy.search')"
          search-by-id
          active-only
          @update:model-value="policy = { ...policy, allowed_user_ids: $event }"
        />
      </div>
      <div class="grid gap-4 md:grid-cols-3">
        <label v-for="field in limits" :key="field">
          <span class="input-label">{{ t(`admin.settings.videoReadPolicy.${field}`) }}</span>
          <input
            :value="policy[field]"
            :name="field"
            type="number"
            min="1"
            max="1000"
            step="1"
            class="input"
            required
            @input="policy = { ...policy, [field]: ($event.target as HTMLInputElement).valueAsNumber }"
          />
        </label>
      </div>
      <div class="flex items-center justify-between gap-4 border-t border-gray-100 pt-5 dark:border-dark-700">
        <div>
          <h3 class="text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t("admin.settings.videoReadPolicy.fallback") }}
          </h3>
          <p class="mt-1 text-xs text-gray-500 dark:text-gray-400">
            {{ t("admin.settings.videoReadPolicy.fallbackHint") }}
          </p>
        </div>
        <Toggle
          :model-value="policy.api_key_fallback"
          :aria-label="t('admin.settings.videoReadPolicy.fallback')"
          @update:model-value="policy = { ...policy, api_key_fallback: $event }"
        />
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { useI18n } from "vue-i18n";
import type { VideoReadPolicy } from "@/api/admin/settings";
import Toggle from "@/components/common/Toggle.vue";
import OpenAIFastPolicyUserSelector from "@/views/admin/settings/OpenAIFastPolicyUserSelector.vue";

const { t } = useI18n();
const policy = defineModel<VideoReadPolicy>({ required: true });
const limits = ["oauth_concurrency", "user_rpm", "user_concurrency"] as const;
</script>
