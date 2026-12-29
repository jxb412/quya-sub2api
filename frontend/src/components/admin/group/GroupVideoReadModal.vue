<template>
  <BaseDialog
    :show="true"
    :title="t('admin.groups.videoRead.title')"
    :show-close-button="!saving"
    :close-on-escape="!saving"
    @close="emit('close')"
  >
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <strong class="block break-all text-base text-gray-900 dark:text-white">{{ group.name }}</strong>
      <p v-if="loading" role="status">{{ t('common.loading') }}</p>
      <div v-if="error" role="alert" class="flex items-center justify-between gap-2 rounded-lg bg-amber-50 p-3 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
        {{ error }}
        <button v-if="!policy" type="button" class="btn btn-secondary btn-sm shrink-0" @click="load">
          {{ t('common.refresh') }}
        </button>
      </div>
      <form v-if="policy" id="group-video-read" @submit.prevent="save">
        <fieldset :disabled="saving" class="space-y-4">
          <div class="flex items-center justify-between gap-4">
            <div>
              <label for="group-video-enabled" class="font-medium">{{ t('admin.groups.videoRead.enable') }}</label>
              <p class="input-hint">{{ t('admin.groups.videoRead.accessHint') }}</p>
            </div>
            <Toggle id="group-video-enabled" v-model="policy.enabled" />
          </div>
          <fieldset class="space-y-3">
            <legend class="mb-2 font-medium">{{ t('admin.groups.videoRead.rate') }}</legend>
            <label class="flex items-start gap-2">
              <input v-model="custom" type="radio" name="video-read-rate" :value="false" class="mt-1 text-primary-600" />
              <span>
                {{ t('admin.groups.videoRead.follow', { rate: group.rate_multiplier }) }}
                <span class="input-hint block">{{ t('admin.groups.videoRead.followHint') }}</span>
              </span>
            </label>
            <label class="flex items-start gap-2">
              <input v-model="custom" type="radio" name="video-read-rate" :value="true" class="mt-1 text-primary-600" />
              <span>
                {{ t('admin.groups.videoRead.custom') }}
                <span class="input-hint block">{{ t('admin.groups.videoRead.customHint') }}</span>
              </span>
            </label>
            <div v-if="custom" class="ml-6">
              <input
                v-model.number="rate"
                type="number"
                min="0"
                max="10000"
                step="0.0001"
                required
                class="input max-w-36"
                :aria-label="t('admin.groups.videoRead.rate')"
                :aria-invalid="!validRate"
              />
              <p v-if="!validRate" role="alert" class="mt-1 text-xs text-red-600 dark:text-red-400">
                {{ t('admin.groups.videoRead.invalid') }}
              </p>
              <p class="input-hint">{{ t('admin.groups.videoRead.customRequest') }}</p>
            </div>
            <p class="input-hint">{{ t('admin.groups.videoRead.peakHint') }}</p>
          </fieldset>
        </fieldset>
      </form>
    </div>
    <template #footer>
      <div class="flex justify-end gap-2">
        <button type="button" class="btn btn-secondary" :disabled="saving" @click="emit('close')">
          {{ t('common.cancel') }}
        </button>
        <button type="submit" form="group-video-read" class="btn btn-primary" :disabled="!policy || saving || !validRate">
          {{ t(saving ? 'common.saving' : 'common.save') }}
        </button>
      </div>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, onMounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { GroupVideoReadPolicy } from '@/api/admin/groups'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Toggle from '@/components/common/Toggle.vue'
import { useAppStore } from '@/stores/app'
import type { AdminGroup } from '@/types'

const props = defineProps<{ group: AdminGroup }>()
const emit = defineEmits<{ close: [] }>()
const { t } = useI18n()
const app = useAppStore()
const policy = ref<GroupVideoReadPolicy>()
const custom = ref(false)
const rate = ref<number | ''>('')
const loading = ref(false)
const saving = ref(false)
const error = ref('')
const validRate = computed(() => {
  const value = rate.value
  return !custom.value || (typeof value === 'number' && value >= 0 && value <= 10000 &&
    Number(value.toFixed(4)) === value)
})

async function load() {
  loading.value = true
  error.value = ''
  try {
    const data = await adminAPI.groups.getGroupVideoRead(props.group.id)
    policy.value = { ...data }
    custom.value = data.rate_multiplier !== null
    rate.value = data.rate_multiplier ?? props.group.rate_multiplier
  } catch {
    error.value = t('admin.groups.videoRead.loadFailed')
  } finally {
    loading.value = false
  }
}

async function save() {
  if (saving.value || !policy.value || !validRate.value) return
  saving.value = true
  error.value = ''
  try {
    await adminAPI.groups.setGroupVideoRead(props.group.id, {
      enabled: policy.value.enabled,
      revision: policy.value.revision,
      rate_multiplier: custom.value ? Number(rate.value) : null
    })
    app.showSuccess(t('admin.groups.videoRead.saved'))
    emit('close')
  } catch (cause) {
    if ((cause as { status?: number } | null)?.status === 409) {
      policy.value = undefined
      error.value = t('admin.groups.videoRead.conflict')
    } else {
      error.value = t('admin.groups.videoRead.saveFailed')
    }
  } finally {
    saving.value = false
  }
}

onMounted(load)
</script>
