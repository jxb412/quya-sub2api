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
      <fieldset data-testid="video-read-nodes">
        <legend class="mb-1 text-sm font-medium text-gray-700 dark:text-gray-300">
          {{ t("admin.settings.videoReadPolicy.servers") }}
        </legend>
        <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.videoReadPolicy.serversHint") }}
        </p>
        <div v-if="options.length" class="flex flex-wrap items-center gap-2">
          <button
            type="button"
            class="rounded-lg border px-3 py-2 text-sm"
            :class="!selected.length ? activeClass : idleClass"
            :aria-pressed="!selected.length"
            :disabled="!selected.length"
            @click="policy = { ...policy, allowed_node_ids: [] }"
          >
            {{ t("admin.settings.videoReadPolicy.allServers") }}
          </button>
          <label
            v-for="node in options"
            :key="node"
            class="inline-flex items-center gap-2 rounded-lg border px-3 py-2 text-sm"
            :class="selected.includes(node) ? activeClass : idleClass"
          >
            <input
              type="checkbox"
              class="rounded border-gray-300 text-primary-600 dark:border-dark-500 dark:bg-dark-800"
              :value="node"
              :checked="selected.includes(node)"
              :disabled="selected.length === 1 && selected[0] === node"
              @change="toggleNode(node)"
            />
            <span class="break-all">{{ node }}</span>
            <span v-if="node === currentNode" class="text-xs">{{ t("admin.settings.videoReadPolicy.currentServer") }}</span>
            <span v-else-if="!nodeIds?.includes(node)" class="text-xs text-amber-600">{{ t("admin.settings.videoReadPolicy.unlisted") }}</span>
          </label>
        </div>
        <p v-if="!currentNode" class="mt-2 text-xs text-amber-600 dark:text-amber-400">
          {{ t("admin.settings.videoReadPolicy.noIdentity") }}
        </p>
        <p v-if="selected.length" class="mt-2 text-xs text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.videoReadPolicy.routeHint") }}
        </p>
      </fieldset>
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
      <div class="grid gap-4 sm:grid-cols-2 xl:grid-cols-4">
        <label>
          <span class="input-label">{{ t("admin.settings.videoReadPolicy.maxVideos") }}</span>
          <select
            name="max_videos"
            :value="policy.max_videos ?? 3"
            class="input"
            @change="policy = { ...policy, max_videos: Number(($event.target as HTMLSelectElement).value) }"
          >
            <option v-for="n in 3" :key="n" :value="n">{{ n }}</option>
          </select>
        </label>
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
      <div data-testid="video-read-member-limits">
        <div class="mb-1 flex items-center justify-between gap-2">
          <h3 class="text-sm font-medium text-gray-700 dark:text-gray-300">
            {{ t("admin.settings.videoReadPolicy.memberLimits") }}
          </h3>
          <span class="text-xs text-gray-500 dark:text-gray-400">{{ userLimitIds.length }} / 1,000</span>
        </div>
        <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.videoReadPolicy.memberLimitsHint") }}
        </p>
        <OpenAIFastPolicyUserSelector
          :model-value="userLimitIds"
          :max-selected="1000"
          :search-placeholder="t('admin.settings.videoReadPolicy.addMemberLimit')"
          search-by-id
          active-only
          @update:model-value="setLimitMembers"
        >
          <template #selected="{ users, remove }">
            <div v-if="userLimitIds.length" class="mb-3 max-h-80 space-y-2 overflow-y-auto">
              <div
                v-for="limit in policy.user_limits"
                :key="limit.user_id"
                class="grid grid-cols-2 items-center gap-3 rounded-lg bg-gray-50 p-3 sm:grid-cols-[minmax(0,1fr)_7rem_7rem_auto] dark:bg-dark-800"
              >
                <div class="col-span-2 min-w-0 text-sm text-gray-700 sm:col-span-1 dark:text-gray-300">
                  <div class="truncate font-medium" :title="users[limit.user_id]?.email">{{ users[limit.user_id]?.email }}</div>
                  <span class="text-xs text-gray-500 dark:text-gray-400">#{{ limit.user_id }}</span>
                </div>
                <label v-for="field in memberFields" :key="field">
                  <span class="input-label">{{ t(`admin.settings.videoReadPolicy.${field}`) }}</span>
                  <input
                    type="number"
                    min="1"
                    max="1000"
                    step="1"
                    class="input input-sm"
                    required
                    :name="`video-${field}-${limit.user_id}`"
                    :value="limit[field]"
                    @input="setMemberLimit(limit.user_id, field, ($event.target as HTMLInputElement).valueAsNumber)"
                  />
                </label>
                <button
                  type="button"
                  class="col-span-2 text-sm text-red-600 hover:underline sm:col-span-1 dark:text-red-400"
                  @click="remove(limit.user_id)"
                >
                  {{ t("admin.settings.videoReadPolicy.resetLimit") }}
                </button>
              </div>
            </div>
          </template>
        </OpenAIFastPolicyUserSelector>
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
import { computed } from "vue";
import { useI18n } from "vue-i18n";
import type { VideoReadPolicy } from "@/api/admin/settings";
import Toggle from "@/components/common/Toggle.vue";
import OpenAIFastPolicyUserSelector from "@/views/admin/settings/OpenAIFastPolicyUserSelector.vue";

const { t } = useI18n();
const props = defineProps<{ currentNode?: string; nodeIds?: string[] }>();
const policy = defineModel<VideoReadPolicy>({ required: true });
const selected = computed(() => policy.value.allowed_node_ids ?? []);
// Keep saved IDs visible even when a deployment's list has changed.
const options = computed(() => [...new Set([
  ...(props.nodeIds ?? []), ...(props.currentNode ? [props.currentNode] : []), ...selected.value,
])]);
const activeClass = "border-primary-400 bg-primary-50 text-primary-700 dark:border-primary-600 dark:bg-primary-900/20 dark:text-primary-300";
const idleClass = "cursor-pointer border-gray-200 text-gray-700 dark:border-dark-600 dark:text-gray-300";
function toggleNode(node: string) {
  const ids = selected.value.includes(node)
    ? selected.value.filter((id) => id !== node)
    : [...selected.value, node];
  // Expanding access to every server requires an explicit action.
  if (ids.length) policy.value = { ...policy.value, allowed_node_ids: ids };
}
const limits = ["oauth_concurrency", "user_rpm", "user_concurrency"] as const;
const memberFields = ["rpm", "concurrency"] as const;
const userLimitIds = computed(() => (policy.value.user_limits ?? []).map((item) => item.user_id));

function setLimitMembers(ids: number[]) {
  const current = policy.value;
  const existing = new Map(current.user_limits?.map((item) => [item.user_id, item]));
  policy.value = {
    ...current,
    user_limits: ids.map((user_id) => existing.get(user_id) ?? {
      user_id, rpm: current.user_rpm, concurrency: current.user_concurrency,
    }),
  };
}

function setMemberLimit(userId: number, field: typeof memberFields[number], value: number) {
  policy.value = {
    ...policy.value,
    user_limits: policy.value.user_limits?.map((item) =>
      item.user_id === userId ? { ...item, [field]: value } : item),
  };
}
</script>
