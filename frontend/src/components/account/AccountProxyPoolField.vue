<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import type { ProxyPoolForm } from './accountProxyPool'

const model = defineModel<ProxyPoolForm>({ required: true })
const { t } = useI18n()
</script>

<template>
  <fieldset class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
    <label class="flex items-center gap-2 text-sm font-medium">
      <input v-model="model.enabled" data-testid="proxy-pool-enabled" type="checkbox" class="rounded" />
      {{ t('admin.accounts.proxyPool.title') }}
    </label>
    <p class="input-hint">{{ t('admin.accounts.proxyPool.hint') }}</p>
    <template v-if="model.enabled">
      <div class="grid gap-3 sm:grid-cols-2">
        <label class="input-label">
          {{ t('admin.accounts.proxyPool.scope') }}
          <select v-model="model.scope" data-testid="proxy-pool-scope" class="input mt-1">
            <option value="device">{{ t('admin.accounts.proxyPool.device') }}</option>
            <option value="conversation">{{ t('admin.accounts.proxyPool.conversation') }}</option>
          </select>
        </label>
        <label class="input-label">
          {{ t('admin.accounts.proxyPool.selection') }}
          <select v-model="model.selection" data-testid="proxy-pool-selection" class="input mt-1">
            <option value="random">{{ t('admin.accounts.proxyPool.random') }}</option>
            <option value="round_robin">{{ t('admin.accounts.proxyPool.roundRobin') }}</option>
          </select>
        </label>
      </div>
      <p class="input-hint">{{ t('admin.accounts.proxyPool.identity', {
        header: model.scope === 'device' ? 'X-Quya-Device-ID' : 'X-Quya-Conversation-ID'
      }) }}</p>
      <label class="input-label">
        {{ t('admin.accounts.proxyPool.addresses') }}
        <textarea
          v-model="model.addressText"
          data-testid="proxy-pool-addresses"
          class="input mt-1 font-mono"
          rows="4"
          spellcheck="false"
          autocomplete="off"
          autocapitalize="off"
          placeholder="socks5h://proxy.example.com:1080"
        />
      </label>
      <p class="input-hint">{{ t('admin.accounts.proxyPool.format') }}</p>
      <p v-if="model.savedCount" class="input-hint">{{ t('admin.accounts.proxyPool.keep', { count: model.savedCount }) }}</p>
    </template>
    <label v-else-if="model.savedCount" class="flex items-center gap-2 text-sm">
      <input v-model="model.clearSaved" type="checkbox" class="rounded" />
      {{ t('admin.accounts.proxyPool.clear', { count: model.savedCount }) }}
    </label>
  </fieldset>
</template>
