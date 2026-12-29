import { computed, type Ref } from 'vue'
import type {
  GroupDegradeCheckMethod, GroupDegradeCheckPolicy, GroupDegradeCheckProfile, GroupDegradeProfileMethod
} from '@/api/admin/groups'

export const defaultProfiles: Record<GroupDegradeProfileMethod, GroupDegradeCheckProfile> = {
  answer: { model: 'gpt-6.3-astra', effort: 'low' },
  knowledge_date: { model: 'gpt-6.3-astra', effort: 'xhigh' },
  dingdong: { model: 'gpt-6.3-astra', effort: 'low' }
}
const profileMethods = Object.keys(defaultProfiles) as GroupDegradeProfileMethod[]
export const checkOrder: GroupDegradeCheckMethod[] = ['quick', ...profileMethods]
export const accountConcurrencyOptions = [4, 8, 16, 32] as const
export const efforts: GroupDegradeCheckProfile['effort'][] = ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']

export interface MethodDraft {
  checks: GroupDegradeCheckMethod[]
  account_concurrency: number
  parallel_checks: boolean
  check_profiles: typeof defaultProfiles
  answer_question: NonNullable<GroupDegradeCheckPolicy['answer_question']> | 'random'
  answer_retry_once: boolean
  knowledge_date_retries: number
  verify_answer: boolean
}

type MethodOptions = Pick<GroupDegradeCheckPolicy,
  'account_concurrency' | 'parallel_checks' | 'answer_question' | 'answer_retry_once' | 'knowledge_date_retries'>

export function editableMethods(checks: GroupDegradeCheckMethod[], policy?: MethodOptions & Pick<GroupDegradeCheckPolicy, 'check_profiles'>): MethodDraft {
  const profiles = policy?.check_profiles
  return {
    checks: [...checks],
    account_concurrency: policy?.account_concurrency || accountConcurrencyOptions[0],
    parallel_checks: checks.length > 1 && policy?.parallel_checks === true,
    check_profiles: {
      answer: { ...defaultProfiles.answer, ...profiles?.answer },
      knowledge_date: { ...defaultProfiles.knowledge_date, ...profiles?.knowledge_date },
      dingdong: { ...defaultProfiles.dingdong, ...profiles?.dingdong }
    },
    answer_question: checks.includes('answer') && policy?.answer_question || 'random',
    answer_retry_once: checks.includes('answer') && policy?.answer_retry_once === true,
    knowledge_date_retries: checks.includes('knowledge_date') ? policy?.knowledge_date_retries ?? 0 : 0,
    verify_answer: false
  }
}

export function useDegradeMethods(draft: Readonly<Ref<MethodDraft>>) {
  const validMode = computed(() => draft.value.checks.length > 0)
  const multipleChecks = computed(() => draft.value.checks.length > 1)
  const quickOnly = computed(() => draft.value.checks.length === 1 && draft.value.checks[0] === 'quick')
  const hasAnswer = computed(() => draft.value.checks.includes('answer'))
  const hasKnowledgeDate = computed(() => draft.value.checks.includes('knowledge_date'))
  const methodOptions = computed<MethodOptions>(() => {
    const { answer_question, answer_retry_once, knowledge_date_retries } = draft.value
    return {
      account_concurrency: draft.value.account_concurrency,
      parallel_checks: multipleChecks.value && draft.value.parallel_checks,
      ...(hasAnswer.value && answer_question !== 'random' ? { answer_question } : {}),
      ...(hasAnswer.value && answer_retry_once ? { answer_retry_once } : {}),
      ...(hasKnowledgeDate.value && knowledge_date_retries ? { knowledge_date_retries } : {})
    }
  })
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
  return {
    validMode, multipleChecks, quickOnly, hasAnswer, hasKnowledgeDate, methodOptions, activeProfiles,
    profileText, validModel, validProfiles, matchesProfile, isDefaultProfile
  }
}
