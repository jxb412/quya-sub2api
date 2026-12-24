<template>
  <section class="card min-w-0">
    <div class="border-b border-gray-100 px-6 py-4 dark:border-dark-700">
      <h2 class="text-lg font-semibold text-gray-900 dark:text-white">
        {{ t("admin.settings.apiKeyZstd.title") }}
      </h2>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
        {{ t("admin.settings.apiKeyZstd.description") }}
      </p>
    </div>
    <div class="space-y-5 p-6">
      <div class="flex flex-wrap items-center justify-between gap-3">
        <div>
          <label for="api-key-zstd-concurrency" class="input-label">
            {{ t("admin.settings.apiKeyZstd.limit") }}
          </label>
          <p id="api-key-zstd-hint" class="text-xs text-gray-500 dark:text-gray-400">
            {{ t("admin.settings.apiKeyZstd.limitHint") }}
          </p>
        </div>
        <input
          id="api-key-zstd-concurrency"
          :value="Number.isFinite(concurrency) ? concurrency : ''"
          type="number"
          min="1"
          max="32"
          step="1"
          required
          class="input max-w-32"
          aria-describedby="api-key-zstd-hint"
          @input="concurrency = ($event.target as HTMLInputElement).valueAsNumber"
        />
      </div>
      <div class="space-y-3 border-t border-gray-100 pt-4 dark:border-dark-700" :aria-busy="loading">
        <div class="flex flex-wrap items-center justify-between gap-2">
          <div>
            <h3 class="text-sm font-medium text-gray-800 dark:text-gray-200">
              {{ t("admin.settings.apiKeyZstd.window") }}
            </h3>
            <p v-if="stats" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ clock.format(stats.window_start * 1000) }} – {{ clock.format(stats.window_end * 1000) }}
              · {{ t("admin.settings.apiKeyZstd.delay") }}
            </p>
          </div>
          <button type="button" class="btn btn-secondary btn-sm" :disabled="loading" @click="refresh">
            <Icon name="refresh" size="sm" :class="{ 'animate-spin': loading }" />
            {{ t(loading ? "common.loading" : "common.refresh") }}
          </button>
        </div>
        <p v-if="failed" role="alert" class="text-sm text-amber-700 dark:text-amber-400">
          {{ t("admin.settings.apiKeyZstd.loadFailed") }}
        </p>
        <p v-else-if="stats && !stats.total.requests && !stats.total.fallbacks" class="text-sm text-gray-500 dark:text-gray-400">
          {{ t("admin.settings.apiKeyZstd.empty") }}
        </p>
        <template v-else-if="stats">
          <div class="overflow-x-auto rounded-lg border border-gray-200 dark:border-dark-700">
            <table class="w-full text-right text-sm tabular-nums text-gray-700 dark:text-gray-200"
              :aria-label="t('admin.settings.apiKeyZstd.window')">
              <thead class="bg-gray-50 text-xs text-gray-500 dark:bg-dark-800 dark:text-gray-400">
                <tr>
                  <th v-for="key in columns" :key="key" scope="col" class="px-3 py-2 font-medium first:text-left">
                    {{ t(`admin.settings.apiKeyZstd.${key}`) }}
                  </th>
                </tr>
              </thead>
              <tbody class="divide-y divide-gray-100 whitespace-nowrap dark:divide-dark-700">
                <tr
                  v-for="(row, index) in [stats.total, ...stats.accounts]"
                  :key="row.account_id"
                  :class="{ 'bg-primary-50/60 font-semibold dark:bg-primary-900/20': index === 0 }"
                >
                  <th scope="row" class="px-3 py-3 text-left font-medium">
                    {{ index === 0 ? t("admin.settings.apiKeyZstd.total") : '#' + row.account_id }}
                  </th>
                  <td class="px-3 py-3">{{ row.requests.toLocaleString(locale) }}</td>
                  <td class="px-3 py-3">
                    {{ row.compressed.toLocaleString(locale) }}
                    <span class="block text-xs text-primary-700 dark:text-primary-400">
                      {{ row.requests ? percent.format(row.compressed / row.requests) : "—" }}
                    </span>
                  </td>
                  <td v-for="key in reasons" :key="key" class="px-3 py-3"
                    :class="{ 'text-amber-700 dark:text-amber-400': row[key] > 0 }">
                    {{ row[key].toLocaleString(locale) }}
                  </td>
                  <td class="px-3 py-3">
                    {{ formatBytes(row.original_bytes) }} → {{ formatBytes(row.compressed_bytes) }}
                    <span class="block text-xs text-emerald-700 dark:text-emerald-400">
                      {{ row.original_bytes ? percent.format(1 - row.compressed_bytes / row.original_bytes) : "—" }}
                    </span>
                  </td>
                  <td class="px-3 py-3">{{ row.compressed ? row.avg_ms.toFixed(2) + " ms" : "—" }}</td>
                </tr>
              </tbody>
            </table>
          </div>
          <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
            {{ t("admin.settings.apiKeyZstd.scope") }}
          </p>
        </template>
      </div>
    </div>
  </section>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { useI18n } from "vue-i18n";
import { adminAPI } from "@/api";
import type { OpenAIKeyZstdStats } from "@/api/admin/settings";
import Icon from "@/components/icons/Icon.vue";
import { formatBytes } from "@/utils/format";

const { t, locale } = useI18n();
const concurrency = defineModel<number>({ required: true });
const stats = ref<OpenAIKeyZstdStats>();
const loading = ref(false);
const failed = ref(false);
const reasons = ["busy", "too_large", "other", "fallbacks"] as const;
const columns = ["account", "requests", "compressed", ...reasons, "traffic", "avg"];
const clock = computed(() => new Intl.DateTimeFormat(locale.value, { timeStyle: "medium", hour12: false }));
const percent = computed(() => new Intl.NumberFormat(locale.value, { style: "percent", maximumFractionDigits: 3 }));

async function refresh() {
  loading.value = true;
  failed.value = false;
  try {
    stats.value = await adminAPI.settings.getOpenAIKeyZstdStats();
  } catch {
    failed.value = true;
  } finally {
    loading.value = false;
  }
}

onMounted(refresh);
</script>
