<template>
  <BaseDialog :show="true" :title="t('admin.groups.degradeCheck.title')" @close="close">
    <div class="space-y-4 text-sm text-gray-700 dark:text-gray-200">
      <div class="flex items-center justify-between gap-3">
        <strong class="break-all text-base text-gray-900 dark:text-white">{{ group.name }}</strong>
        <span class="badge badge-primary shrink-0">OpenAI OAuth</span>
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
            <div class="grid gap-2 sm:grid-cols-2">
              <label v-for="mode in checkOrder" :key="mode"
                class="flex min-w-0 items-start gap-2 rounded-lg border p-2.5"
                :class="draft.checks.includes(mode) ? 'border-primary-500 bg-primary-50 dark:bg-primary-900/30' : 'border-gray-200 dark:border-dark-600'">
                <input v-model="draft.checks" type="checkbox" name="degrade-mode" :value="mode"
                  class="mt-0.5 h-4 w-4 shrink-0 rounded text-primary-600" />
                <span class="flex min-w-0 flex-col gap-0.5">
                  <span>{{ t(`admin.groups.degradeCheck.${mode}`) }}</span>
                  <span class="break-all text-xs text-gray-500 dark:text-gray-400">{{ profileText(mode) }}</span>
                </span>
              </label>
            </div>
            <p v-if="!validMode" role="alert" class="text-xs text-red-600 dark:text-red-400">
              {{ t('admin.groups.degradeCheck.selectMethod') }}
            </p>
            <p v-else-if="draft.checks.length > 1" class="text-xs leading-relaxed text-primary-700 dark:text-primary-300">
              {{ t('admin.groups.degradeCheck.bothHint') }}
            </p>
            <p v-else-if="quickOnly || hasAnswer" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
              {{ t(quickOnly ? 'admin.groups.degradeCheck.quickHint' : 'admin.groups.degradeCheck.answerHint') }}
            </p>
            <label v-if="quickOnly" class="flex items-center gap-2">
              <input v-model="draft.verify_answer" type="checkbox" data-testid="degrade-verify-answer"
                class="h-4 w-4 shrink-0 rounded text-primary-600" />
              <span class="[overflow-wrap:anywhere]">
                {{ t('admin.groups.degradeCheck.verifyAnswer', { model: profileText('answer') }) }}
              </span>
            </label>
            <div v-if="activeProfiles.length" data-testid="degrade-check-profiles"
              class="space-y-3 rounded-lg border border-gray-200 p-3 dark:border-dark-600">
              <datalist id="degrade-model-options" hidden>
                <option v-for="model in suggestedModels" :key="model" :value="model" />
              </datalist>
              <fieldset v-for="method in activeProfiles" :key="method" class="min-w-0 space-y-1.5"
                :aria-labelledby="`degrade-profile-${method}`">
                <div class="flex items-center justify-between gap-2">
                  <span :id="`degrade-profile-${method}`" class="font-medium">
                    {{ quickOnly ? t('admin.groups.degradeCheck.profileVerify') : t(`admin.groups.degradeCheck.${method}`) }}
                  </span>
                  <button type="button" :data-testid="`degrade-reset-${method}`"
                    class="text-xs text-primary-700 hover:underline disabled:cursor-not-allowed disabled:opacity-50 dark:text-primary-300"
                    :disabled="isDefaultProfile(method)" @click="draft.check_profiles[method] = { ...defaultProfiles[method] }">
                    {{ t('admin.groups.degradeCheck.profileReset') }}
                  </button>
                </div>
                <div class="grid gap-2 min-[360px]:grid-cols-[minmax(0,1fr)_7rem]">
                  <label class="min-w-0 text-xs">
                    {{ t('admin.groups.degradeCheck.profileModel') }}
                    <input v-model.trim="draft.check_profiles[method].model" type="search" list="degrade-model-options"
                      :data-testid="`degrade-model-${method}`" autocomplete="off" spellcheck="false" required
                      :aria-invalid="!validModel(method)" :aria-describedby="validModel(method) ? 'degrade-profile-hint' : `degrade-model-error-${method}`"
                      class="input mt-1 px-2.5 py-1.5" />
                  </label>
                  <label class="text-xs">
                    {{ t('admin.groups.degradeCheck.profileEffort') }}
                    <select v-model="draft.check_profiles[method].effort" :data-testid="`degrade-effort-${method}`"
                      class="input mt-1 px-2.5 py-1.5">
                      <option v-for="effort in efforts" :key="effort" :value="effort">{{ effort }}</option>
                    </select>
                  </label>
                </div>
                <p v-if="!validModel(method)" :id="`degrade-model-error-${method}`" role="alert" class="text-xs text-red-600 dark:text-red-400">
                  {{ t('admin.groups.degradeCheck.profileInvalidModel') }}
                </p>
              </fieldset>
              <p id="degrade-profile-hint" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                {{ t('admin.groups.degradeCheck.profileHint') }}
              </p>
            </div>
            <div v-if="hasAnswer" class="flex flex-wrap items-center justify-between gap-2">
              <label for="degrade-answer-question" class="font-medium">{{ t('admin.groups.degradeCheck.answerQuestion') }}</label>
              <select id="degrade-answer-question" v-model="draft.answer_question" class="input max-w-xs" aria-describedby="degrade-answer-rules">
                <option value="random">{{ t('admin.groups.degradeCheck.questionRandom') }}</option>
                <option value="arithmetic">{{ t('admin.groups.degradeCheck.questionArithmetic') }}</option>
                <option value="bag">{{ t('admin.groups.degradeCheck.questionBag') }}</option>
              </select>
            </div>
            <div v-if="validMode && (!quickOnly || draft.verify_answer)" class="space-y-1.5 rounded-lg bg-gray-50 p-3 text-xs leading-relaxed text-gray-600 dark:bg-dark-900 dark:text-gray-300">
              <p v-if="hasAnswer || quickOnly" id="degrade-answer-rules">
                {{ t(hasAnswer && draft.answer_question !== 'random' ? 'admin.groups.degradeCheck.fixedQuestionRules' : 'admin.groups.degradeCheck.questionRules') }}
              </p>
              <p v-if="draft.checks.includes('knowledge_date')">{{ t('admin.groups.degradeCheck.knowledgeDateHint') }}</p>
              <p v-if="draft.checks.includes('dingdong')">{{ t('admin.groups.degradeCheck.dingdongHint') }}</p>
              <p class="text-gray-500 dark:text-gray-400">{{ t('admin.groups.degradeCheck.usageHint') }}</p>
            </div>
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
            <div class="grid gap-2 sm:grid-cols-3">
              <label v-for="action in actions" :key="action"
                class="flex items-start gap-2 rounded-lg border p-2.5"
                :class="draft.action !== action ? 'border-gray-200 dark:border-dark-600' :
                  action === 'pause' ? 'border-amber-500 bg-amber-50 dark:bg-amber-950/30' : 'border-primary-500 bg-primary-50 dark:bg-primary-900/30'">
                <input v-model="draft.action" name="degrade-action" type="radio" :value="action" class="mt-0.5" />
                <span>
                  {{ t(`admin.groups.degradeCheck.${action}`) }}
                  <span class="mt-1 block text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                    {{ t(`admin.groups.degradeCheck.${action}Hint`) }}
                  </span>
                </span>
              </label>
            </div>
            <div v-if="draft.action === 'pause'" class="mt-3 space-y-2 rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
              <label class="flex items-center gap-2 font-medium">
                <input v-model="recheckEnabled" type="checkbox" data-testid="degrade-recheck"
                  class="h-4 w-4 rounded text-primary-600" aria-describedby="degrade-recheck-hint" />
                {{ t('admin.groups.degradeCheck.recheck') }}
              </label>
              <div v-if="recheckEnabled" class="flex items-center justify-between gap-3">
                <label for="degrade-recheck-minutes">{{ t('admin.groups.degradeCheck.recheckInterval') }}</label>
                <input id="degrade-recheck-minutes" v-model.number="recheckMinutes" type="number"
                  min="1" max="1440" step="1" required class="input max-w-24"
                  :aria-invalid="!validRecheck" aria-describedby="degrade-recheck-hint" />
              </div>
              <p v-if="!validRecheck" role="alert" class="text-xs text-red-600 dark:text-red-400">
                {{ t('admin.groups.degradeCheck.invalidRecheck') }}
              </p>
              <p id="degrade-recheck-hint" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                {{ t('admin.groups.degradeCheck.recheckHint') }}
              </p>
            </div>
            <div v-if="draft.action === 'reassign'" class="mt-3 space-y-2" data-testid="degrade-targets">
              <div class="flex items-center justify-between gap-2">
                <label for="degrade-target-search" class="text-sm font-medium">
                  {{ t('admin.groups.degradeCheck.targets') }}
                  <span class="text-xs font-normal text-gray-500 dark:text-gray-400">{{ targetIDs.length }} / {{ maxTargets }}</span>
                </label>
                <button type="button" class="btn btn-secondary btn-sm" :disabled="loadingTargets" @click="loadTargets">
                  {{ t(loadingTargets ? 'common.loading' : 'common.refresh') }}
                </button>
              </div>
              <p class="rounded-md bg-amber-50 px-2.5 py-2 text-xs leading-relaxed text-amber-800 dark:bg-amber-950/30 dark:text-amber-300">
                {{ t('admin.groups.degradeCheck.targetHint') }}
              </p>
              <p v-if="targetLoadFailed" role="alert" class="text-xs text-red-600 dark:text-red-400">
                {{ t('admin.groups.degradeCheck.targetsFailed') }}
              </p>
              <p v-if="targetError" role="alert" class="text-xs text-red-600 dark:text-red-400">{{ targetError }}</p>
              <template v-if="targets">
                <input id="degrade-target-search" v-model.trim="targetSearch" type="search" class="input"
                  :placeholder="t('admin.groups.degradeCheck.targetSearch')" />
                <div class="max-h-36 overflow-y-auto rounded-lg border border-gray-200 p-1 dark:border-dark-600">
                  <label v-for="item in filteredTargets" :key="item.id"
                    class="flex items-center gap-2 rounded-md px-2 py-1.5 hover:bg-gray-50 dark:hover:bg-dark-800">
                    <input v-model="targetIDs" type="checkbox" :value="item.id"
                      :disabled="targetIDs.length >= maxTargets && !targetIDs.includes(item.id)"
                      class="h-4 w-4 rounded text-primary-600" />
                    <span class="text-xs text-gray-500 dark:text-gray-400">#{{ item.id }}</span>
                    <span class="truncate" :title="item.name">{{ item.name }}</span>
                  </label>
                  <p v-if="!filteredTargets.length" class="p-2 text-xs text-gray-500 dark:text-gray-400">
                    {{ t(targets.size ? 'admin.groups.degradeCheck.noMatches' : 'admin.groups.degradeCheck.noTargets') }}
                  </p>
                </div>
                <div v-if="invalidTargetIDs.length" role="alert" class="flex flex-wrap items-center gap-1.5 text-xs text-red-600 dark:text-red-400">
                  {{ t('admin.groups.degradeCheck.invalidTargets') }}
                  <button v-for="id in invalidTargetIDs" :key="id" type="button"
                    class="rounded-md border border-red-200 px-2 py-1 dark:border-red-900"
                    :aria-label="t('admin.groups.degradeCheck.removeTarget', { id })"
                    @click="targetIDs = targetIDs.filter(value => value !== id)">
                    #{{ id }} ×
                  </button>
                </div>
                <p v-else-if="!validTargets && targets.size" role="alert" class="text-xs text-amber-700 dark:text-amber-400">
                  {{ t('admin.groups.degradeCheck.targetRange') }}
                </p>
              </template>
            </div>
            <div v-if="draft.action === 'reassign'" class="mt-3 space-y-1 rounded-lg bg-gray-50 p-3 dark:bg-dark-800">
              <label class="flex items-center gap-2 font-medium">
                <input v-model="draft.enable_sync_on_reassign" type="checkbox" data-testid="degrade-enable-sync-on-reassign"
                  class="h-4 w-4 rounded text-primary-600" aria-describedby="degrade-enable-sync-hint" />
                {{ t('admin.groups.degradeCheck.enableSyncOnReassign') }}
              </label>
              <p id="degrade-enable-sync-hint" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
                {{ t('admin.groups.degradeCheck.enableSyncOnReassignHint') }}
              </p>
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
            <p v-if="last.reassigned || last.reassign_group_ids?.length" class="break-words tabular-nums">
              {{ t('admin.groups.degradeCheck.reassignedCount', { count: last.reassigned ?? 0 }) }}
              <span v-if="last.reassign_group_ids?.length">
                · {{ t('admin.groups.degradeCheck.targets') }} #{{ last.reassign_group_ids.join(', #') }}
                <span v-if="last.enable_sync_on_reassign"> · {{ t('admin.groups.degradeCheck.enableSyncOnReassign') }}</span>
              </span>
            </p>
            <p v-if="last.reassign_failed" role="alert" class="text-amber-700 dark:text-amber-300">
              {{ t('admin.groups.degradeCheck.reassignFailed', { count: last.reassign_failed }) }}
            </p>
            <ul v-if="last.degraded_accounts?.length" class="max-h-32 space-y-1 overflow-y-auto rounded-lg bg-amber-50 p-2 text-amber-800 dark:bg-amber-950/40 dark:text-amber-200">
              <li v-for="item in last.degraded_accounts" :key="item.account_id" class="break-words">
                <strong>#{{ item.account_id }} {{ item.account_name }}</strong>
                <span v-if="item.paused"> · {{ t('admin.groups.degradeCheck.paused') }}</span>
                <span v-if="item.reassigned"> · {{ t('admin.groups.degradeCheck.reassigned') }}</span>
                <span v-else-if="item.reassign_failed"> · {{ t('admin.groups.degradeCheck.moveFailed') }}</span>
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
          <div v-if="lastRecheck || state.status.next_recheck_at || (state.policy.enabled && state.policy.recheck_minutes)"
            data-testid="degrade-recheck-status" class="space-y-1.5 border-t border-gray-200 pt-3 dark:border-dark-600">
            <div class="flex flex-wrap items-center justify-between gap-2">
              <h4 class="text-sm font-medium">{{ t('admin.groups.degradeCheck.recheck') }}</h4>
              <span v-if="state.status.next_recheck_at">
                {{ t('admin.groups.degradeCheck.nextRecheck', { time: formatDateTime(state.status.next_recheck_at) }) }}
              </span>
              <span v-else>{{ t('admin.groups.degradeCheck.noRecheck') }}</span>
            </div>
            <template v-if="lastRecheck">
              <p>{{ t('admin.groups.degradeCheck.lastRecheck', { time: formatDateTime(lastRecheck.finished_at) }) }}</p>
              <div class="flex flex-wrap gap-x-4 gap-y-1 tabular-nums">
                <span>{{ t('admin.groups.degradeCheck.rechecked', { count: lastRecheck.total }) }}</span>
                <span class="text-emerald-700 dark:text-emerald-400">
                  {{ t('admin.groups.degradeCheck.resumed', { count: lastRecheck.resumed ?? 0 }) }}
                </span>
                <span>{{ t('admin.groups.degradeCheck.waiting', { count: lastRecheck.waiting ?? 0 }) }}</span>
              </div>
            </template>
            <p v-else>{{ t('admin.groups.degradeCheck.neverRechecked') }}</p>
          </div>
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
import type {
  GroupDegradeCheckMethod, GroupDegradeCheckPolicy, GroupDegradeCheckProfile,
  GroupDegradeCheckState, GroupDegradeProfileMethod
} from '@/api/admin/groups'
import BaseDialog from '@/components/common/BaseDialog.vue'
import Icon from '@/components/icons/Icon.vue'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'
import type { AdminGroup } from '@/types'
import { formatDateTime } from '@/utils/format'

const { t } = useI18n()
const props = defineProps<{ group: AdminGroup }>()
const emit = defineEmits<{ close: []; completed: [] }>()
const counters = ['total', 'normal', 'pending', 'degraded', 'paused', 'inconclusive'] as const
const defaultProfiles: Record<GroupDegradeProfileMethod, GroupDegradeCheckProfile> = {
  answer: { model: 'gpt-6.3-astra', effort: 'low' },
  knowledge_date: { model: 'gpt-6.3-astra', effort: 'xhigh' },
  dingdong: { model: 'gpt-6.3-astra', effort: 'low' }
}
const profileMethods = Object.keys(defaultProfiles) as GroupDegradeProfileMethod[]
const checkOrder: GroupDegradeCheckMethod[] = ['quick', ...profileMethods]
const efforts: GroupDegradeCheckProfile['effort'][] = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']
const suggestedModels = getModelsByPlatform('openai').filter(model => /^gpt-[56]/.test(model))
const actions = ['mark', 'pause', 'reassign'] as const
type Operation = 'load' | 'save' | 'run' | 'poll'
const pending = ref<Operation>()
const saved = ref(false)
const error = ref('')
const includePaused = ref(false)
const state = ref<GroupDegradeCheckState>()
type Draft = Omit<GroupDegradeCheckPolicy, 'mode' | 'checks' | 'check_profiles' | 'answer_question' | 'revision' | 'auto_pause' | 'reassign_group_ids' | 'recheck_minutes'> & {
  checks: GroupDegradeCheckMethod[]
  check_profiles: typeof defaultProfiles
  answer_question: NonNullable<GroupDegradeCheckPolicy['answer_question']> | 'random'
  action: typeof actions[number]
}
function editablePolicy(policy?: GroupDegradeCheckPolicy): Draft {
  const mode = policy?.mode ?? 'quick'
  const checks: GroupDegradeCheckMethod[] = mode === 'custom' || mode === 'profiled'
    ? [...(policy?.checks ?? [])] : mode === 'both' ? ['quick', 'answer'] : [mode]
  const profiles = mode === 'profiled' ? policy?.check_profiles : undefined
  return {
    enabled: policy?.enabled ?? false,
    checks,
    check_profiles: {
      answer: { ...defaultProfiles.answer, ...profiles?.answer },
      knowledge_date: { ...defaultProfiles.knowledge_date, ...profiles?.knowledge_date },
      dingdong: { ...defaultProfiles.dingdong, ...profiles?.dingdong }
    },
    answer_question: checks.includes('answer') ? policy?.answer_question ?? 'random' : 'random',
    interval_minutes: policy?.interval_minutes ?? 0,
    confirm_rounds: policy?.confirm_rounds ?? 2,
    action: policy?.reassign_group_ids?.length ? 'reassign' : policy?.auto_pause ? 'pause' : 'mark',
    enable_sync_on_reassign: !!policy?.reassign_group_ids?.length && policy.enable_sync_on_reassign === true,
    verify_answer: checks.length === 1 && checks[0] === 'quick' && !!policy?.verify_answer
  }
}
const draft = ref(editablePolicy())
const defaultRecheckMinutes = 30
const recheckEnabled = ref(false)
const recheckMinutes = ref(defaultRecheckMinutes)
const hasRecheck = computed(() => draft.value.action === 'pause' && recheckEnabled.value)
const validRecheck = computed(() => !hasRecheck.value ||
  (Number.isInteger(recheckMinutes.value) && recheckMinutes.value >= 1 && recheckMinutes.value <= 1440))
const maxTargets = 50
const targets = ref<Map<number, AdminGroup>>()
const targetIDs = ref<number[]>([])
const targetSearch = ref('')
const targetLoadFailed = ref(false)
const targetError = ref('')
const loadingTargets = ref(false)
const filteredTargets = computed(() => {
  const search = targetSearch.value.toLowerCase()
  return [...(targets.value?.values() ?? [])].filter(item =>
    item.name.toLowerCase().includes(search) || ('#' + item.id).includes(search))
})
const invalidTargetIDs = computed(() => targetIDs.value.filter(id => !targets.value?.has(id)))
const validTargets = computed(() => draft.value.action !== 'reassign' ||
  (!!targets.value && targetIDs.value.length > 0 && targetIDs.value.length <= maxTargets &&
    new Set(targetIDs.value).size === targetIDs.value.length && !invalidTargetIDs.value.length))

watch([targetIDs, () => draft.value.action, () => draft.value.enabled], () => { targetError.value = '' })
watch(() => draft.value.action, action => {
  if (action !== 'reassign') draft.value.enable_sync_on_reassign = false
})

let targetRequest = 0
async function loadTargets() {
  const token = ++targetRequest
  loadingTargets.value = true
  targetLoadFailed.value = false
  targets.value = undefined
  try {
    const groups = await adminAPI.groups.getAll('openai')
    if (token !== targetRequest) return
    const eligible = groups.filter(item => item.platform === 'openai' && item.status === 'active' &&
      Number.isSafeInteger(item.id) && item.id > 0 && item.id !== props.group.id)
    targets.value = new Map(eligible.map(item => [item.id, item]))
  } catch {
    if (token === targetRequest) targetLoadFailed.value = true
  } finally {
    if (token === targetRequest) loadingTargets.value = false
  }
}

watch(() => state.value && draft.value.action === 'reassign' ? props.group.id : null, (id, _, cleanup) => {
  targetSearch.value = ''
  if (id === null) return
  void loadTargets()
  cleanup(() => {
    targetRequest++
    targets.value = undefined
  })
})

const validMode = computed(() => draft.value.checks.length > 0)
const quickOnly = computed(() => draft.value.checks.length === 1 && draft.value.checks[0] === 'quick')
const hasAnswer = computed(() => draft.value.checks.includes('answer'))
const activeProfiles = computed(() => profileMethods.filter(method =>
  draft.value.checks.includes(method) || (method === 'answer' && quickOnly.value && draft.value.verify_answer)))

function profileText(method: GroupDegradeCheckMethod) {
  if (method === 'quick') return 'gpt-6.2-astra · minimal'
  const { model, effort } = draft.value.check_profiles[method]
  return `${model || '—'} · ${effort}`
}
function validModel(method: GroupDegradeProfileMethod) {
  return /^[a-zA-Z0-9][a-zA-Z0-9._:/-]{0,127}$/.test(draft.value.check_profiles[method].model)
}
const validProfiles = computed(() => activeProfiles.value.every(method =>
  validModel(method) && efforts.includes(draft.value.check_profiles[method].effort)))
function matchesProfile(method: GroupDegradeProfileMethod, profile: GroupDegradeCheckProfile) {
  const { model, effort } = draft.value.check_profiles[method]
  return model === profile.model && effort === profile.effort
}
function isDefaultProfile(method: GroupDegradeProfileMethod) {
  return matchesProfile(method, defaultProfiles[method])
}

// Keep the old wire format whenever it can express the selection.
function methodSettings(): Pick<GroupDegradeCheckPolicy, 'mode' | 'checks' | 'check_profiles' | 'answer_question' | 'verify_answer'> {
  const checks = checkOrder.filter(method => draft.value.checks.includes(method))
  const question = hasAnswer.value ? draft.value.answer_question : 'random'
  const verify_answer = quickOnly.value && draft.value.verify_answer
  const overrides = activeProfiles.value.filter(method => !isDefaultProfile(method))
  if (overrides.length || question !== 'random' || checks.includes('knowledge_date') || checks.includes('dingdong')) {
    const check_profiles = Object.fromEntries(overrides.map(method => [method, { ...draft.value.check_profiles[method] }]))
    return {
      mode: overrides.length ? 'profiled' : 'custom', checks, verify_answer,
      ...(overrides.length ? { check_profiles } : {}),
      ...(question === 'random' ? {} : { answer_question: question })
    }
  }
  return {
    mode: quickOnly.value ? 'quick' : checks.length === 1 ? 'answer' : 'both',
    verify_answer
  }
}
const last = computed(() => state.value?.status.last_run)
const lastRecheck = computed(() => state.value?.status.last_recheck)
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
  if (draft.value.action === 'pause') {
    const savedMinutes = state.value.policy.recheck_minutes ?? 0
    if (recheckEnabled.value !== (savedMinutes > 0) || (hasRecheck.value && recheckMinutes.value !== savedMinutes)) return true
  }
  if (draft.value.action === 'reassign') {
    const savedIDs = state.value.policy.reassign_group_ids ?? []
    if (targetIDs.value.length !== savedIDs.length || targetIDs.value.some(id => !savedIDs.includes(id))) return true
  }
  return (Object.keys(policy) as (keyof Draft)[]).some(key => {
    if (key === 'checks') return policy.checks.length !== draft.value.checks.length || policy.checks.some(check => !draft.value.checks.includes(check))
    if (key === 'check_profiles') return activeProfiles.value.some(method => !matchesProfile(method, policy.check_profiles[method]))
    if (key === 'answer_question' && !hasAnswer.value) return false
    if (key === 'verify_answer' && !quickOnly.value) return false
    return policy[key] !== draft.value[key]
  })
})
const writing = computed(() => pending.value === 'save' || pending.value === 'run')
const running = computed(() => state.value?.status.running || pending.value === 'run')
const locked = computed(() => !!pending.value || !!error.value || running.value)
const ready = computed(() => !locked.value && validMode.value && validProfiles.value && validTargets.value && validRecheck.value)
const canSave = computed(() => ready.value && dirty.value && validInterval.value && validRounds.value)
const canRun = computed(() => ready.value && state.value?.policy.enabled && !dirty.value)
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
      const { action, enabled, interval_minutes, confirm_rounds, enable_sync_on_reassign } = draft.value
      const policy: GroupDegradeCheckPolicy = {
        ...methodSettings(), enabled, interval_minutes, confirm_rounds, enable_sync_on_reassign,
        revision, auto_pause: action === 'pause',
        recheck_minutes: hasRecheck.value ? recheckMinutes.value : 0
      }
      if (action === 'reassign') policy.reassign_group_ids = [...targetIDs.value]
      else if (state.value?.policy.reassign_group_ids?.length) policy.reassign_group_ids = []
      value = await api.setGroupDegradeCheck(id, policy)
    } else if (operation === 'run' && revision !== undefined) {
      value = await api.runGroupDegradeCheck(id, { include_paused: includePaused.value, revision })
    } else {
      value = await api.getGroupDegradeCheck(id)
    }
    if (current !== generation) return
    state.value = value
    draft.value = editablePolicy(value.policy)
    recheckEnabled.value = value.policy.auto_pause && (value.policy.recheck_minutes ?? 0) > 0
    recheckMinutes.value = value.policy.recheck_minutes || defaultRecheckMinutes
    targetIDs.value = [...(value.policy.reassign_group_ids ?? [])]
    saved.value = operation === 'save'
    if (value.status.running) {
      timer = setTimeout(() => { void request('poll') }, 2500)
    } else if (wasRunning || operation === 'run') {
      emit('completed')
    }
  } catch (cause) {
    if (current !== generation) return
    const { status, reason } = (cause ?? {}) as { status?: number; reason?: string }
    // Group availability and reassignment paths can change after the picker was loaded.
    // Keep the draft editable when the server definitively rejects the selection.
    if (status === 400 && draft.value.action === 'reassign' && (operation === 'save' || operation === 'run')) {
      if (reason === 'GROUP_DEGRADE_CYCLE') {
        targetError.value = t('admin.groups.degradeCheck.targetCycle')
        return
      }
      if (reason === 'GROUP_DEGRADE_TARGETS') {
        targetError.value = t('admin.groups.degradeCheck.targetsChanged')
        void loadTargets()
        return
      }
    }
    // A failed POST may have reached the server. Require a read before another write.
    error.value = status === 409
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
