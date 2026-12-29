<template>
  <BaseDialog :show="true" :title="t(single ? 'admin.groups.recovery.single' : 'admin.groups.recovery.title')"
    :width="single ? 'normal' : 'wide'" @close="!writing && emit('close')">
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <div class="flex items-center justify-between gap-2">
        <strong class="break-all">{{ t('admin.groups.recovery.source', { id: groupId }) }} {{ groupName }}</strong>
        <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="!!pending || (dirty && !error)" @click="request('load')">
          {{ t('common.refresh') }}
        </button>
      </div>
      <p v-if="error" role="alert" class="text-amber-700 dark:text-amber-300">{{ error }}</p>
      <p v-if="pending === 'load'" role="status">{{ t('common.loading') }}</p>
      <template v-if="state">
        <p class="rounded-lg bg-primary-50 p-3 text-xs leading-relaxed text-primary-800 dark:bg-primary-900/30 dark:text-primary-200">
          {{ t('admin.groups.recovery.hint') }}
        </p>
        <div v-if="single">
          <p v-if="!policy.revision" role="alert" class="text-amber-700 dark:text-amber-300">{{ t('admin.groups.recovery.configure') }}</p>
          <template v-else>
            <div v-for="method in policy.checks" :key="method" class="flex justify-between gap-2 py-1">
              <span class="shrink-0">{{ t(`admin.groups.degradeCheck.${method}`) }}</span>
              <span class="break-all text-right">{{ profileText(method) }}</span>
            </div>
            <p v-if="hasAnswer" class="text-xs text-gray-500 dark:text-gray-400">
              {{ questionText }}
              <span v-if="policy.answer_retry_once"> · {{ t('admin.groups.degradeCheck.answerRetryOnce') }} (max)</span>
            </p>
            <p v-if="policy.knowledge_date_retries" class="text-xs text-gray-500 dark:text-gray-400">
              {{ t('admin.groups.degradeCheck.knowledgeDateRetrySummary', { count: policy.knowledge_date_retries }) }}
            </p>
            <p v-if="policy.checks.length > 1" class="mt-1 text-xs text-gray-500 dark:text-gray-400">
              {{ policy.parallel_checks ? t('admin.groups.degradeCheck.parallelHint', { count: policy.checks.length })
                : t('admin.groups.degradeCheck.serialHint') }}
            </p>
          </template>
        </div>
        <fieldset v-else class="space-y-4" :disabled="locked">
          <GroupDegradeMethods v-model="draft" recovery />
          <div class="space-y-2 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
            <h4 class="font-medium">{{ t('admin.groups.recovery.legacyTitle') }}</h4>
            <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">{{ t('admin.groups.recovery.legacyHint') }}</p>
            <p v-if="!policy.revision && policy.legacy_group_ids?.length" class="text-xs text-amber-700 dark:text-amber-300">
              {{ t('admin.groups.recovery.prefilled') }}
            </p>
            <div class="grid max-h-36 gap-2 overflow-y-auto sm:grid-cols-2">
              <label v-for="group in groups" :key="group.id" class="flex items-center gap-2 break-all text-xs">
                <input v-model="legacy" type="checkbox" name="recovery-legacy" :value="group.id"
                  :disabled="legacy.length >= 50 && !legacy.includes(group.id)" class="rounded text-primary-600" />
                #{{ group.id }} {{ group.name }}
              </label>
            </div>
            <p v-if="!validLegacy" role="alert" class="text-xs text-red-600 dark:text-red-400">{{ t('admin.groups.recovery.requireSource') }}</p>
            <button v-for="id in invalidIDs" :key="id" type="button" class="btn btn-secondary btn-sm"
              @click="legacy = legacy.filter(value => value !== id)">{{ t('admin.groups.degradeCheck.removeTarget', { id }) }} ×</button>
          </div>
        </fieldset>
        <section class="space-y-2">
          <div v-if="!single" class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="font-medium">{{ t('admin.groups.recovery.selection', { count: selected.length, total: candidates.length }) }}</h4>
            <label class="flex items-center gap-2 text-xs">
              <input type="checkbox" data-testid="recovery-all" class="rounded text-primary-600" :disabled="locked || !eligible.length || eligible.length > 500"
                :checked="!!eligible.length && selected.length === eligible.length" @change="toggleAll" />
              {{ t('admin.groups.recovery.all') }}
            </label>
          </div>
          <p v-if="!candidates.length" class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.recovery.empty') }}</p>
          <div v-else class="max-h-64 divide-y divide-gray-200 overflow-y-auto rounded-lg border border-gray-200 dark:divide-dark-600 dark:border-dark-600">
            <label v-for="row in candidates" :key="row.account_id" class="flex items-start gap-2 p-2.5">
              <input v-if="!single" v-model="selected" type="checkbox" :value="row.account_id" name="recover-account"
                class="mt-0.5 rounded text-primary-600" :disabled="locked || !!row.blocked || (row.legacy && !legacy.length) || (selected.length >= 500 && !selected.includes(row.account_id))" />
              <span class="min-w-0 space-y-1 break-all">
                <span class="block font-medium">#{{ row.account_id }} {{ row.account_name }}</span>
                <span class="block text-xs text-gray-500 dark:text-gray-400">
                  {{ t('admin.groups.recovery.from', { groups: groupText(row.current_group_ids) }) }}
                  → {{ t(row.legacy ? 'admin.groups.recovery.legacyTarget' : 'admin.groups.recovery.target',
                    { groups: groupText(row.legacy ? legacy : row.restore_group_ids) }) }}
                </span>
                <span v-if="row.legacy && !legacy.length" class="block text-xs text-amber-700 dark:text-amber-300">{{ t('admin.groups.recovery.noLegacy') }}</span>
                <span v-else-if="row.blocked && !(row.legacy && dirty)" class="block text-xs text-amber-700 dark:text-amber-300">{{ row.blocked }}</span>
              </span>
            </label>
          </div>
          <p v-if="!single && (!policy.revision || dirty)" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.groups.recovery.saveFirst') }}</p>
          <p v-if="eligible.length > 500" class="text-xs text-amber-700 dark:text-amber-300">{{ t('admin.groups.recovery.limit') }}</p>
        </section>
        <p v-if="running || state.status.busy" role="status" class="text-primary-600 dark:text-primary-400">
          {{ t(running ? 'admin.groups.degradeCheck.running' : 'admin.groups.recovery.busy') }}
        </p>
        <p v-else-if="state.status.last_error" role="alert" class="text-red-600 dark:text-red-400">{{ state.status.last_error }}</p>
        <section v-if="last && results.length" class="space-y-2 rounded-lg bg-gray-50 p-3 text-xs dark:bg-dark-800" aria-live="polite">
          <h4 class="font-medium">{{ t('admin.groups.degradeCheck.finished', { time: formatDateTime(last.finished_at) }) }}</h4>
          <p v-if="!single">{{ t('admin.groups.recovery.summary', { count: last.restored, total: last.total }) }}</p>
          <ul class="max-h-48 space-y-2 overflow-y-auto">
            <li v-for="row in results" :key="row.account_id" class="break-all">
              <strong :class="row.status === 'restored' ? 'text-emerald-700 dark:text-emerald-400' : 'text-amber-700 dark:text-amber-300'">
                {{ t(`admin.groups.recovery.${row.status}`) }}
              </strong>
              #{{ row.account_id }} {{ row.account_name }} · {{ row.message }}
            </li>
          </ul>
        </section>
      </template>
    </div>
    <template #footer>
      <span v-if="saved && !dirty" role="status" class="mr-auto text-xs text-emerald-600">{{ t('common.saved') }}</span>
      <button type="button" class="btn btn-secondary btn-sm" :disabled="writing" @click="emit('close')">{{ t('common.close') }}</button>
      <button v-if="!single" type="button" class="btn btn-secondary btn-sm" data-testid="recovery-save" :disabled="!canSave" @click="request('save')">
        {{ t('admin.groups.recovery.save') }}
      </button>
      <button type="button" class="btn btn-primary btn-sm" data-testid="recovery-run" :disabled="!canRun" @click="request('run')">
        {{ single ? t('admin.groups.recovery.single') : t('admin.groups.recovery.run', { count: selected.length }) }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { GroupDegradeRecoveryPolicy, GroupDegradeRecoveryState } from '@/api/admin/groups'
import BaseDialog from '@/components/common/BaseDialog.vue'
import type { AdminGroup } from '@/types'
import { formatDateTime } from '@/utils/format'
import GroupDegradeMethods from './GroupDegradeMethods.vue'
import { checkOrder, editableMethods, useDegradeMethods } from './groupDegradeMethods'

const props = defineProps<{ groupId: number; groupName?: string; accountId?: number }>()
const emit = defineEmits<{ close: []; completed: [] }>()
const { t } = useI18n()
const single = computed(() => props.accountId !== undefined)
const groups = ref<AdminGroup[]>([])
const groupNames = computed(() => new Map(groups.value.map(g => [g.id, g.name])))
const state = ref<GroupDegradeRecoveryState>()
const draft = ref(editableMethods(['quick']))
const { validMode, validProfiles, hasAnswer, methodOptions, profileText, activeProfiles } = useDegradeMethods(draft)
const legacy = ref<number[]>([])
const selected = ref<number[]>([])
const saved = ref(false)
const error = ref('')
const baseline = ref('')
type Operation = 'load' | 'save' | 'run' | 'poll'
const pending = ref<Operation>()
const writing = computed(() => pending.value === 'save' || pending.value === 'run')
const running = computed(() => !!state.value?.status.running || pending.value === 'run')
const locked = computed(() => !state.value || !!error.value || !!pending.value || running.value || state.value.status.busy)
const last = computed(() => state.value?.status.last_run)
const results = computed(() => (last.value?.items ?? []).filter(row => !single.value || row.account_id === props.accountId))
const candidates = computed(() => (state.value?.candidates ?? []).filter(row => !single.value || row.account_id === props.accountId))
const eligible = computed(() => candidates.value.filter(row => !row.blocked && (!row.legacy || legacy.value.length > 0)).map(row => row.account_id))
const invalidIDs = computed(() => legacy.value.filter(id => !groupNames.value.has(id)))
const validLegacy = computed(() => !legacy.value.length || (legacy.value.length <= 50 && !invalidIDs.value.length && legacy.value.includes(props.groupId)))
const questionText = computed(() => {
  if (draft.value.answer_question === 'bag') return t('admin.groups.degradeCheck.questionBag')
  if (draft.value.answer_question === 'arithmetic') return t('admin.groups.degradeCheck.questionArithmetic')
  return t('admin.groups.degradeCheck.questionRandom')
})
const policy = computed<GroupDegradeRecoveryPolicy>(() => ({
  revision: state.value?.policy.revision ?? 0,
  checks: checkOrder.filter(method => draft.value.checks.includes(method)),
  check_profiles: Object.fromEntries(activeProfiles.value.map(method => [method, { ...draft.value.check_profiles[method] }])),
  ...methodOptions.value,
  legacy_group_ids: [...legacy.value]
}))
const dirty = computed(() => !!state.value && baseline.value !== JSON.stringify(policy.value))
const ready = computed(() => !locked.value && validMode.value && validProfiles.value)
const canSave = computed(() => !single.value && ready.value && validLegacy.value && (!policy.value.revision || dirty.value))
const canRun = computed(() => ready.value && policy.value.revision > 0 && !dirty.value && selected.value.length > 0 &&
  selected.value.length <= 500 && selected.value.every(id => eligible.value.includes(id)) &&
  (!single.value || (selected.value.length === 1 && selected.value[0] === props.accountId)))

function groupText(ids?: number[]) {
  return ids?.map(id => ('#' + id + ' ' + (groupNames.value.get(id) ?? '')).trim()).join(', ') || '—'
}

function toggleAll() {
  selected.value = selected.value.length === eligible.value.length ? [] : [...eligible.value]
}

let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined
async function request(operation: Operation) {
  if (pending.value || (operation === 'run' && !canRun.value) || (operation === 'save' && !canSave.value)) return
  const id = props.groupId
  const current = generation
  const wasRunning = running.value
  clearTimeout(timer)
  pending.value = operation
  saved.value = false
  error.value = ''
  try {
    const api = adminAPI.groups
    let value: GroupDegradeRecoveryState
    if (operation === 'run') {
      const old = candidates.value.filter(row => row.legacy && selected.value.includes(row.account_id))
      value = await api.runGroupDegradeRecovery(id, {
        revision: policy.value.revision,
        account_ids: [...selected.value],
        ...(old.length ? { legacy_current_groups: Object.fromEntries(old.map(row => [row.account_id, row.current_group_ids ?? []])) } : {})
      })
    } else if (operation === 'save') {
      value = await api.setGroupDegradeRecovery(id, policy.value)
    } else if (operation === 'load') {
      const [data, all] = await Promise.all([api.getGroupDegradeRecovery(id), api.getAll('openai')])
      if (current !== generation) return
      groups.value = all.filter(g => g.platform === 'openai' && g.status === 'active')
      value = data
    } else {
      value = await api.getGroupDegradeRecovery(id)
    }
    if (current !== generation) return
    state.value = value
    draft.value = editableMethods(value.policy.checks ?? [], value.policy)
    legacy.value = [...(value.policy.legacy_group_ids ?? [])]
    baseline.value = JSON.stringify(policy.value)
    selected.value = single.value ? [...eligible.value] :
      operation === 'save' ? selected.value.filter(id => eligible.value.includes(id)) : []
    saved.value = operation === 'save'
    if (!value.status.running && (wasRunning || operation === 'run')) emit('completed')
    if (value.status.running || value.status.busy) {
      timer = setTimeout(() => { void request('poll') }, 2500)
    }
  } catch (cause) {
    if (current !== generation) return
    const { status, message } = (cause ?? {}) as { status?: number; message?: string }
    error.value = status === 409 ? t('admin.groups.degradeCheck.conflict')
      : status === 400 && message ? message : t('admin.groups.degradeCheck.requestFailed')
  } finally {
    if (current === generation) pending.value = undefined
  }
}

watch([() => props.groupId, () => props.accountId], (_, __, cleanup) => {
  pending.value = undefined
  state.value = undefined
  selected.value = []
  void request('load')
  cleanup(() => {
    generation++
    clearTimeout(timer)
  })
}, { immediate: true })
</script>
