<template>
  <BaseDialog :show="true" :title="t('admin.groups.degradeCheck.title')" @close="close">
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <div class="flex items-center justify-between gap-3">
        <strong class="break-all text-base text-gray-900 dark:text-white">{{ group.name }}</strong>
        <span class="badge badge-primary shrink-0">OAuth · gpt-6.2-astra</span>
      </div>
      <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
        {{ t('admin.groups.degradeCheck.description') }}
      </p>
      <div v-if="error" role="alert" class="flex items-center justify-between gap-2 rounded-lg bg-amber-50 p-3 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
        {{ error }}
        <button type="button" class="btn btn-secondary btn-sm shrink-0" :disabled="!!pending" @click="request('load')">
          {{ t('common.refresh') }}
        </button>
      </div>
      <p v-if="pending === 'load'" role="status">{{ t('common.loading') }}</p>
      <template v-if="state">
        <fieldset class="space-y-4" :disabled="locked">
          <label class="flex items-center gap-2 font-medium">
            <input v-model="draft.enabled" data-testid="degrade-enabled" type="checkbox" class="h-4 w-4 rounded text-primary-600" />
            {{ t('admin.groups.degradeCheck.enable') }}
          </label>
          <fieldset class="space-y-2">
            <legend class="font-medium">{{ t('admin.groups.degradeCheck.mode') }}</legend>
            <div class="flex flex-wrap gap-x-5 gap-y-2">
              <label v-for="mode in modes" :key="mode" class="flex items-center gap-2">
                <input type="radio" name="degrade-mode" :value="mode" :checked="draft.mode === mode"
                  @change="selectMode(mode)" />
                {{ t(`admin.groups.degradeCheck.${mode}`) }}
              </label>
            </div>
            <template v-if="draft.mode === 'quick'">
              <p class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                {{ t('admin.groups.degradeCheck.quickHint') }}
              </p>
              <label class="flex items-center gap-2">
                <input v-model="draft.verify_answer" type="checkbox" data-testid="degrade-verify-answer"
                  class="h-4 w-4 rounded text-primary-600" />
                {{ t('admin.groups.degradeCheck.verifyAnswer') }}
              </label>
            </template>
            <p v-else class="text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.degradeCheck.answerHint') }}</p>
            <p v-if="draft.mode === 'answer' || draft.verify_answer" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
              {{ t('admin.groups.degradeCheck.questionRules') }}
            </p>
          </fieldset>
          <div>
            <div class="flex items-center justify-between gap-3">
              <label for="degrade-interval" class="font-medium">{{ t('admin.groups.degradeCheck.interval') }}</label>
              <input id="degrade-interval" v-model.number="draft.interval_minutes" type="number"
                min="0" max="1440" step="1" required class="input max-w-24" :aria-invalid="!validInterval" />
            </div>
            <div class="mt-2 flex flex-wrap gap-1.5">
              <button
                v-for="minutes in [0, 5, 15, 30, 60]" :key="minutes"
                type="button" class="rounded-md border px-2 py-1 text-xs transition-colors"
                :aria-pressed="draft.interval_minutes === minutes"
                :class="draft.interval_minutes === minutes
                  ? 'border-primary-500 bg-primary-50 text-primary-700 dark:bg-primary-900/30 dark:text-primary-300'
                  : 'border-gray-200 hover:bg-gray-100 dark:border-dark-600 dark:hover:bg-dark-700'"
                @click="draft.interval_minutes = minutes"
              >
                {{ minutes ? t('admin.groups.degradeCheck.minutes', { minutes }) : t('admin.groups.degradeCheck.manual') }}
              </button>
            </div>
            <p class="mt-1.5 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.degradeCheck.intervalHint') }}</p>
            <p v-if="!validInterval" role="alert" class="mt-1 text-xs text-red-600">{{ t('admin.groups.degradeCheck.invalid') }}</p>
          </div>
          <div>
            <div class="flex items-center justify-between gap-3">
              <label for="degrade-rounds" class="font-medium">{{ t('admin.groups.degradeCheck.rounds') }}</label>
              <input id="degrade-rounds" v-model.number="draft.confirm_rounds" type="number"
                min="1" max="10" step="1" required class="input max-w-24" :aria-invalid="!validRounds"
                aria-describedby="degrade-rounds-hint" />
            </div>
            <p id="degrade-rounds-hint" class="mt-1.5 text-xs leading-relaxed text-gray-500 dark:text-gray-400">
              {{ t('admin.groups.degradeCheck.roundsHint') }}
            </p>
            <p v-if="!validRounds" role="alert" class="mt-1 text-xs text-red-600">{{ t('admin.groups.degradeCheck.invalidRounds') }}</p>
          </div>
          <fieldset>
            <legend class="mb-2 font-medium">{{ t('admin.groups.degradeCheck.onDetection') }}</legend>
            <div class="grid gap-2 sm:grid-cols-2">
              <label v-for="pause in [false, true]" :key="String(pause)"
                class="flex items-start gap-2 rounded-lg border p-2.5"
                :class="draft.auto_pause !== pause ? 'border-gray-200 dark:border-dark-600' :
                  pause ? 'border-amber-500 bg-amber-50 dark:bg-amber-950/30' : 'border-primary-500 bg-primary-50 dark:bg-primary-900/30'">
                <input v-model="draft.auto_pause" name="degrade-action" type="radio" :value="pause" class="mt-0.5" />
                <span>
                  {{ t(pause ? 'admin.groups.degradeCheck.pause' : 'admin.groups.degradeCheck.mark') }}
                  <span class="mt-1 block text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                    {{ t(pause ? 'admin.groups.degradeCheck.pauseHint' : 'admin.groups.degradeCheck.markHint') }}
                  </span>
                </span>
              </label>
            </div>
            <p class="mt-2 text-xs text-gray-500 dark:text-gray-400">{{ t('admin.groups.degradeCheck.clearHint') }}</p>
          </fieldset>
        </fieldset>
        <section class="space-y-2.5 rounded-xl bg-gray-50 p-3 text-xs dark:bg-dark-800">
          <div class="flex flex-wrap items-center justify-between gap-2">
            <h4 class="text-sm font-medium">{{ t('admin.groups.degradeCheck.status') }}</h4>
            <span v-if="running && !error" role="status" class="flex items-center gap-1 text-primary-600 dark:text-primary-400">
              <Icon name="refresh" size="xs" class="animate-spin" />
              {{ t('admin.groups.degradeCheck.running') }}
            </span>
            <span v-else-if="!error && state.status.next_run_at">
              {{ t('admin.groups.degradeCheck.next', { time: formatDateTime(state.status.next_run_at) }) }}
            </span>
            <span v-else-if="!error">{{ t('admin.groups.degradeCheck.noSchedule') }}</span>
          </div>
          <p v-if="state.status.last_error" class="break-words text-red-600 dark:text-red-400">{{ state.status.last_error }}</p>
          <template v-if="last">
            <div class="flex flex-wrap justify-between gap-2">
              <span>{{ t('admin.groups.degradeCheck.finished', { time: formatDateTime(last.finished_at) }) }}</span>
              <span>{{ t('admin.groups.degradeCheck.answerChecks', { count: last.answer_checks ?? 0 }) }} · {{ t('admin.groups.degradeCheck.ws_fallbacks') }} {{ last.ws_fallbacks ?? 0 }}</span>
            </div>
            <dl class="grid grid-cols-3 gap-2 text-center sm:grid-cols-6">
              <div v-for="key in counters" :key="key" class="rounded-lg bg-white px-1 py-2 dark:bg-dark-700">
                <dt class="text-gray-500 dark:text-gray-400">{{ t(`admin.groups.degradeCheck.${key}`) }}</dt>
                <dd class="mt-1 text-sm font-semibold tabular-nums"
                  :class="{ 'text-amber-600 dark:text-amber-400': key === 'degraded' && last.degraded }">
                  {{ last[key] ?? 0 }}
                </dd>
              </div>
            </dl>
            <ul v-if="last.degraded_accounts?.length" class="max-h-32 space-y-1 overflow-y-auto rounded-lg bg-amber-50 p-2 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
              <li v-for="item in last.degraded_accounts" :key="item.account_id" class="break-words">
                <strong>#{{ item.account_id }} {{ item.account_name }}</strong>
                <span v-if="item.paused"> · {{ t('admin.groups.degradeCheck.paused') }}</span>
                — {{ item.message || item.reason }}
              </li>
            </ul>
          </template>
          <p v-else-if="!running">{{ t('admin.groups.degradeCheck.never') }}</p>
          <p v-if="state.interception_stats" class="tabular-nums">
            {{ t('admin.groups.degradeCheck.interceptions', {
              total: state.interception_stats.total_accounts, today: state.interception_stats.today_accounts
            }) }}
          </p>
          <p v-else>{{ t('admin.groups.degradeCheck.unavailable') }}</p>
          <div class="flex flex-wrap items-center justify-between gap-2 border-t border-gray-200 pt-3 dark:border-dark-600">
            <label class="flex items-center gap-1.5">
              <input v-model="includePaused" type="checkbox" :disabled="!canRun" class="rounded text-primary-600" />
              {{ t('admin.groups.degradeCheck.includePaused') }}
            </label>
            <button type="button" class="btn btn-secondary btn-sm" data-testid="degrade-run" :disabled="!canRun" @click="request('run')">
              {{ t('admin.groups.degradeCheck.run') }}
            </button>
          </div>
          <p v-if="dirty || !state.policy.enabled">{{ t('admin.groups.degradeCheck.saveFirst') }}</p>
        </section>
      </template>
    </div>
    <template #footer>
      <span v-if="saved && !dirty" role="status" class="mr-auto text-sm text-emerald-600">{{ t('common.saved') }}</span>
      <button type="button" class="btn btn-secondary" :disabled="writing" @click="close">{{ t('common.close') }}</button>
      <button type="button" class="btn btn-primary" data-testid="degrade-save" :disabled="!canSave" @click="request('save')">
        {{ t(pending === 'save' ? 'common.saving' : 'common.save') }}
      </button>
    </template>
  </BaseDialog>
</template>

<script setup lang="ts">
import { computed, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import { adminAPI } from '@/api/admin'
import type { GroupDegradeCheckPolicy, GroupDegradeCheckState } from '@/api/admin/groups'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import type { AdminGroup } from '@/types'
import { formatDateTime } from '@/utils/format'

const { t } = useI18n()
const props = defineProps<{ group: AdminGroup }>()
const emit = defineEmits<{ close: []; completed: [] }>()
const counters = ['total', 'normal', 'pending', 'degraded', 'paused', 'inconclusive'] as const
const modes = ['quick', 'answer'] as const
type Operation = 'load' | 'save' | 'run' | 'poll'
const pending = ref<Operation>()
const saved = ref(false)
const error = ref('')
const includePaused = ref(false)
const state = ref<GroupDegradeCheckState>()
type Draft = Omit<GroupDegradeCheckPolicy, 'revision'>
function editablePolicy(policy?: GroupDegradeCheckPolicy): Draft {
  return {
    enabled: policy?.enabled ?? false,
    mode: policy?.mode ?? 'quick',
    interval_minutes: policy?.interval_minutes ?? 0,
    confirm_rounds: policy?.confirm_rounds ?? 2,
    auto_pause: policy?.auto_pause ?? false,
    verify_answer: policy?.mode !== 'answer' && !!policy?.verify_answer
  }
}
const draft = ref(editablePolicy())
function selectMode(mode: Draft['mode']) {
  draft.value.mode = mode
  if (mode === 'answer') draft.value.verify_answer = false
}
const last = computed(() => state.value?.status.last_run)
const validInterval = computed(() => {
  const n = draft.value.interval_minutes
  return Number.isInteger(n) && n >= 0 && n <= 1440
})
const validRounds = computed(() => {
  const n = draft.value.confirm_rounds
  return Number.isInteger(n) && n >= 1 && n <= 10
})
const dirty = computed(() => {
  if (!state.value) return false
  const policy = editablePolicy(state.value.policy)
  return (Object.keys(policy) as (keyof Draft)[]).some(key => policy[key] !== draft.value[key])
})
const writing = computed(() => pending.value === 'save' || pending.value === 'run')
const running = computed(() => state.value?.status.running || pending.value === 'run')
const locked = computed(() => !!pending.value || !!error.value || running.value)
const canSave = computed(() => !locked.value && dirty.value && validInterval.value && validRounds.value)
const canRun = computed(() => !locked.value && state.value?.policy.enabled && !dirty.value)
let generation = 0
let timer: ReturnType<typeof setTimeout> | undefined

function close() {
  if (!writing.value) emit('close')
}

async function request(operation: Operation) {
  if (pending.value || (operation === 'save' && !canSave.value) || (operation === 'run' && !canRun.value)) return
  const id = props.group.id
  const current = generation
  const revision = state.value?.policy.revision
  const wasRunning = !!state.value?.status.running
  pending.value = operation
  error.value = ''
  saved.value = false
  try {
    const api = adminAPI.groups
    let value: GroupDegradeCheckState
    if (operation === 'save' && revision !== undefined) {
      value = await api.setGroupDegradeCheck(id, { ...draft.value, revision })
    } else if (operation === 'run' && revision !== undefined) {
      value = await api.runGroupDegradeCheck(id, { include_paused: includePaused.value, revision })
    } else {
      value = await api.getGroupDegradeCheck(id)
    }
    if (current !== generation) return
    state.value = value
    draft.value = editablePolicy(value.policy)
    saved.value = operation === 'save'
    if (value.status.running) {
      timer = setTimeout(() => { void request('poll') }, 2500)
    } else if (wasRunning || operation === 'run') {
      emit('completed')
    }
  } catch (cause) {
    if (current !== generation) return
    // A failed POST may have reached the server. Require a read before another write.
    error.value = (cause as { status?: number })?.status === 409
      ? t('admin.groups.degradeCheck.conflict')
      : t('admin.groups.degradeCheck.requestFailed')
  } finally {
    if (current === generation) pending.value = undefined
  }
}

watch(() => props.group.id, (_, __, cleanup) => {
  state.value = undefined
  includePaused.value = false
  pending.value = undefined
  void request('load')
  cleanup(() => {
    generation++
    clearTimeout(timer)
  })
}, { immediate: true })
</script>
