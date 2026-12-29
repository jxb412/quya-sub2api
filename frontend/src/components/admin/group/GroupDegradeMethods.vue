<template>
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
    <label v-if="quickOnly && !recovery" class="flex items-center gap-2">
      <input v-model="draft.verify_answer" type="checkbox" data-testid="degrade-verify-answer"
        class="h-4 w-4 shrink-0 rounded text-primary-600" />
      <span class="[overflow-wrap:anywhere]">
        {{ t('admin.groups.degradeCheck.verifyAnswer', { model: profileText('answer') }) }}
      </span>
    </label>
    <div class="space-y-2 rounded-lg bg-gray-50 p-3 dark:bg-dark-900">
      <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <label class="flex items-center gap-2 font-medium">
          {{ t('admin.groups.degradeCheck.accountConcurrency') }}
          <select v-model.number="draft.account_concurrency" data-testid="degrade-account-concurrency"
            class="input w-20 px-2.5 py-1.5">
            <option v-for="n in accountConcurrencyOptions" :key="n" :value="n">{{ n }}</option>
          </select>
        </label>
        <label class="flex items-center gap-2" :class="{ 'text-gray-500 dark:text-gray-400': !multipleChecks }">
          <input type="checkbox" data-testid="degrade-parallel-checks" class="h-4 w-4 shrink-0 rounded text-primary-600"
            :disabled="!multipleChecks" :checked="multipleChecks && draft.parallel_checks" aria-describedby="degrade-parallel-hint"
            @change="draft.parallel_checks = ($event.target as HTMLInputElement).checked" />
          {{ t('admin.groups.degradeCheck.parallelChecks') }}
        </label>
      </div>
      <p id="degrade-parallel-hint" class="text-xs leading-relaxed text-gray-500 dark:text-gray-400">
        {{ !multipleChecks ? t('admin.groups.degradeCheck.parallelRequiresMultiple')
          : draft.parallel_checks ? t('admin.groups.degradeCheck.parallelHint', { count: draft.checks.length })
          : t('admin.groups.degradeCheck.serialHint') }}
      </p>
    </div>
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
        <div v-if="method === 'knowledge_date'" class="flex flex-wrap items-center justify-between gap-2 pt-1">
          <label class="flex items-center gap-2">
            <input type="checkbox" data-testid="degrade-date-retry" :checked="draft.knowledge_date_retries > 0"
              aria-describedby="degrade-date-rules" class="h-4 w-4 shrink-0 rounded text-primary-600"
              @change="draft.knowledge_date_retries = ($event.target as HTMLInputElement).checked ? 1 : 0" />
            {{ t('admin.groups.degradeCheck.knowledgeDateRetry') }}
          </label>
          <label v-if="draft.knowledge_date_retries > 0" class="flex items-center gap-2 text-xs">
            {{ t('admin.groups.degradeCheck.knowledgeDateRetryCount') }}
            <select v-model.number="draft.knowledge_date_retries" data-testid="degrade-date-retries"
              aria-describedby="degrade-date-rules" class="input w-20 px-2.5 py-1.5">
              <option v-for="n in 3" :key="n" :value="n">{{ n }}</option>
            </select>
          </label>
        </div>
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
    <label v-if="hasAnswer" class="flex items-center gap-2">
      <input v-model="draft.answer_retry_once" type="checkbox" data-testid="degrade-answer-retry-once"
        aria-describedby="degrade-answer-rules" class="h-4 w-4 shrink-0 rounded text-primary-600" />
      {{ t('admin.groups.degradeCheck.answerRetryOnce') }}
    </label>
    <div v-if="validMode && (!quickOnly || draft.verify_answer)" class="space-y-1.5 rounded-lg bg-gray-50 p-3 text-xs leading-relaxed text-gray-600 dark:bg-dark-900 dark:text-gray-300">
      <p v-if="hasAnswer && draft.answer_retry_once" id="degrade-answer-rules">
        {{ t('admin.groups.degradeCheck.answerRetryRules') }}
      </p>
      <p v-else-if="hasAnswer || quickOnly" id="degrade-answer-rules">
        {{ t(hasAnswer && draft.answer_question !== 'random' ? 'admin.groups.degradeCheck.fixedQuestionRules' : 'admin.groups.degradeCheck.questionRules') }}
      </p>
      <p v-if="hasKnowledgeDate" id="degrade-date-rules">
        {{ draft.knowledge_date_retries > 0
          ? t('admin.groups.degradeCheck.knowledgeDateRetryRules', { total: draft.knowledge_date_retries + 1 })
          : t('admin.groups.degradeCheck.knowledgeDateHint') }}
      </p>
      <p v-if="draft.checks.includes('dingdong')">{{ t('admin.groups.degradeCheck.dingdongHint') }}</p>
      <p class="text-gray-500 dark:text-gray-400">{{ t('admin.groups.degradeCheck.usageHint') }}</p>
    </div>
  </fieldset>
</template>

<script setup lang="ts">
import { useI18n } from 'vue-i18n'
import { getModelsByPlatform } from '@/composables/useModelWhitelist'
import { accountConcurrencyOptions, checkOrder, defaultProfiles, efforts, useDegradeMethods, type MethodDraft } from './groupDegradeMethods'

defineProps<{ recovery?: boolean }>()
const draft = defineModel<MethodDraft>({ required: true })
const { t } = useI18n()
const suggestedModels = getModelsByPlatform('openai').filter(model => /^gpt-[56]/.test(model))
const {
  validMode, multipleChecks, quickOnly, hasAnswer, hasKnowledgeDate, activeProfiles, profileText, validModel, isDefaultProfile
} = useDegradeMethods(draft)
</script>
