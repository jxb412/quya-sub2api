<template>
  <div class="card">
    <div class="border-b border-gray-100 px-4 py-4 dark:border-dark-700 sm:px-6">
      <div class="flex flex-wrap items-baseline justify-between gap-2">
        <h2 class="text-lg font-medium text-gray-900 dark:text-white">
          {{ t('profile.balanceNotify.title') }}
        </h2>
        <span class="text-sm text-gray-600 dark:text-gray-300">
          {{ t('profile.accountBalance') }} <strong class="tabular-nums">${{ (balance ?? 0).toFixed(2) }}</strong>
        </span>
      </div>
      <p class="mt-1 text-sm text-gray-500 dark:text-gray-400">
        {{ t('profile.balanceNotify.description') }}
      </p>
    </div>
    <div class="space-y-5 px-4 py-5 sm:px-6">
      <div class="flex items-center justify-between gap-2">
        <label for="balance-notify-switch" class="input-label mb-0">
          {{ t('profile.balanceNotify.enabled') }}
          <span v-if="notifyEnabled && !subscribed" class="ml-1 text-xs text-yellow-700 dark:text-yellow-300">
            {{ t('profile.balanceNotify.pending') }}
          </span>
        </label>
        <label class="relative inline-flex shrink-0 items-center cursor-pointer">
          <input
            id="balance-notify-switch"
            type="checkbox"
            :checked="notifyEnabled"
            :disabled="busy || (!notifyEnabled && !sender)"
            @change="handleToggle"
            class="sr-only peer"
          />
          <div class="w-11 h-6 bg-gray-200 peer-focus:outline-none peer-focus:ring-4 peer-focus:ring-primary-300 dark:peer-focus:ring-primary-800 rounded-full peer dark:bg-gray-700 peer-checked:after:translate-x-full peer-checked:after:border-white after:content-[''] after:absolute after:top-[2px] after:left-[2px] after:bg-white after:border-gray-300 after:border after:rounded-full after:h-5 after:w-5 after:transition-all dark:after:border-gray-600 peer-checked:bg-primary-600"></div>
        </label>
      </div>
      <p v-if="sender" data-testid="balance-notify-allowlist" class="rounded-lg bg-primary-50 p-3 text-sm text-primary-800 dark:bg-primary-900/20 dark:text-primary-200">
        {{ t('profile.balanceNotify.allowlist') }}
        <strong class="break-all">{{ sender }}</strong>
      </p>
      <p v-else role="status" class="text-sm text-yellow-700 dark:text-yellow-300">
        {{ t('profile.balanceNotify.unavailable') }}
      </p>

      <template v-if="notifyEnabled">
        <div>
          <label for="balance-notify-threshold" class="input-label">
            {{ t('profile.balanceNotify.threshold') }}
            <span v-if="threshold == null && systemDefaultThreshold > 0 && thresholdDraft === null" class="ml-1 text-xs text-gray-500 dark:text-gray-400">
              {{ t('profile.balanceNotify.systemDefault') }}
            </span>
          </label>
          <div class="flex max-w-sm items-center gap-2">
            <span class="text-gray-500">$</span>
            <input
              id="balance-notify-threshold"
              v-model="customThreshold"
              type="text"
              inputmode="decimal"
              required
              class="input min-w-0 flex-1"
              :disabled="saving"
              :aria-invalid="!validThreshold"
              aria-describedby="balance-notify-threshold-hint"
              :placeholder="t('profile.balanceNotify.thresholdPlaceholder')"
            />
          </div>
          <p id="balance-notify-threshold-hint" class="mt-2 text-xs"
            :class="validThreshold ? 'text-gray-500 dark:text-gray-400' : 'text-red-600 dark:text-red-400'">
            {{ t('profile.balanceNotify.thresholdHint') }}
          </p>
          <p v-if="validThreshold && balance < Number(customThreshold)" role="status" class="mt-2 text-sm text-yellow-700 dark:text-yellow-300">
            {{ t('profile.balanceNotify.alreadyLow') }}
          </p>
        </div>

        <!-- Email list with toggles -->
        <div>
          <h3 class="input-label">{{ t('profile.balanceNotify.extraEmails') }}</h3>
          <label v-if="showPrimary" class="mb-3 flex flex-wrap items-center gap-2 rounded-lg bg-gray-50 px-3 py-2 text-sm dark:bg-dark-700">
            <input id="balance-notify-primary" v-model="usePrimary" :disabled="saving || primaryUnsubscribed" type="checkbox" class="shrink-0 rounded" />
            <span class="min-w-0 flex-1 break-all">{{ primaryEmail }}</span>
            <span class="text-xs text-gray-500 dark:text-gray-400">{{ t('profile.balanceNotify.primaryEmail') }}</span>
            <span v-if="primaryUnsubscribed" class="text-xs text-yellow-700 dark:text-yellow-300">{{ t('profile.balanceNotify.unsubscribed') }}</span>
          </label>
          <p v-if="!hasRecipient" role="status" class="mb-2 text-sm text-yellow-700 dark:text-yellow-300">
            {{ t('profile.balanceNotify.recipientRequired') }}
          </p>
          <p class="mb-2 text-xs text-gray-500 dark:text-gray-400">
            {{ t('profile.balanceNotify.extraEmailsHint') }} {{ t('profile.balanceNotify.unsubscribedHint') }}
          </p>

          <!-- Saved email entries -->
          <div v-if="emailEntries.length > 0" class="space-y-2 mb-3">
            <div v-for="entry in emailEntries" :key="entry.email"
              class="flex flex-wrap items-center justify-between gap-2 px-3 py-2 bg-gray-50 dark:bg-dark-700 rounded-lg">
              <label class="flex min-w-0 items-center gap-2 text-sm text-gray-700 dark:text-gray-300">
                <input type="checkbox"
                  :checked="!entry.disabled && !isUnsubscribed(entry.email)"
                  :disabled="busy || isUnsubscribed(entry.email)"
                  @change="handleEmailToggle(entry, $event)"
                  class="shrink-0 rounded"
                />
                <span v-if="showPrimary && isPrimary(entry.email)">{{ t('profile.balanceNotify.sameAsPrimary') }}</span>
                <span v-else class="break-all">{{ entry.email }}</span>
              </label>
              <div class="flex flex-wrap items-center gap-2">
                <template v-if="!entry.verified">
                  <!-- Inline verify flow for saved unverified emails -->
                  <template v-if="verifyingEmail === entry.email">
                    <input
                      v-model="verifyCode"
                      :aria-label="t('profile.balanceNotify.enterCode')"
                      @keydown.enter.prevent="verifySavedEmail(entry.email)"
                      type="text"
                      maxlength="6"
                      class="w-20 rounded border border-gray-300 px-2 py-1 text-xs dark:border-dark-500 dark:bg-dark-700"
                      :placeholder="t('profile.balanceNotify.codePlaceholder')"
                    />
                    <button @click="verifySavedEmail(entry.email)" :disabled="verifyCode.length !== 6 || busy || sendingSavedCode" class="text-xs text-primary-600 hover:text-primary-700">
                      {{ t('profile.balanceNotify.verify') }}
                    </button>
                    <span v-if="verifyCountdown > 0" class="text-xs text-gray-400">{{ verifyCountdown }}s</span>
                    <button v-else @click="sendCodeForSaved(entry.email)" :disabled="!sender || busy || sendingSavedCode" class="text-xs text-gray-500 hover:text-gray-700">
                      {{ t('profile.balanceNotify.resend') }}
                    </button>
                    <button @click="verifyingEmail = ''" :disabled="verifyingSaved || sendingSavedCode" class="text-xs text-gray-400 hover:text-gray-600">
                      {{ t('common.cancel') }}
                    </button>
                  </template>
                  <template v-else>
                    <button @click="sendCodeForSaved(entry.email)" :disabled="!sender || busy || sendingSavedCode" class="text-xs text-primary-600 hover:text-primary-700">
                      {{ t('profile.balanceNotify.verify') }}
                    </button>
                    <span class="text-xs text-yellow-500">{{ t('profile.balanceNotify.unverified') }}</span>
                  </template>
                </template>
                <span v-else-if="isUnsubscribed(entry.email)" class="text-xs text-yellow-700 dark:text-yellow-300">{{ t('profile.balanceNotify.unsubscribed') }}</span>
                <span v-else class="text-xs text-green-500">{{ t('profile.balanceNotify.verified') }}</span>
                <button @click="handleRemoveEmail(entry.email)" :disabled="busy || sendingSavedCode" class="text-red-500 hover:text-red-700 text-xs">
                  {{ t('profile.balanceNotify.removeEmail') }}
                </button>
              </div>
            </div>
          </div>

          <!-- Pending (unverified) emails in verification flow -->
          <div v-if="pendingEmails.length > 0" class="space-y-2 mb-3">
            <div v-for="(pe, idx) in pendingEmails" :key="pe.email"
              class="flex flex-wrap items-center gap-2 px-3 py-2 bg-yellow-50 dark:bg-yellow-900/10 rounded-lg border border-yellow-200 dark:border-yellow-800">
              <span class="break-all text-sm text-gray-700 dark:text-gray-300">{{ pe.email }}</span>
              <div v-if="!pe.codeSent" class="flex items-center gap-1">
                <button @click="sendCodeFor(idx)" :disabled="!sender || pe.sending || pe.verifying" class="text-xs text-primary-600 hover:text-primary-700">
                  {{ t('profile.balanceNotify.sendCode') }}
                </button>
                <button @click="removePending(idx)" class="text-xs text-red-500 hover:text-red-700 ml-1">
                  {{ t('profile.balanceNotify.removeEmail') }}
                </button>
              </div>
              <div v-else class="flex flex-wrap items-center gap-1">
                <input
                  v-model="pe.code"
                  :aria-label="t('profile.balanceNotify.enterCode')"
                  @keydown.enter.prevent="verifyPending(idx)"
                  type="text"
                  maxlength="6"
                  class="w-20 rounded border border-gray-300 px-2 py-1 text-xs dark:border-dark-500 dark:bg-dark-700"
                  :placeholder="t('profile.balanceNotify.codePlaceholder')"
                />
                <button @click="verifyPending(idx)" :disabled="pe.code.length !== 6 || pe.verifying || pe.sending || recipientLocked" class="text-xs text-primary-600 hover:text-primary-700">
                  {{ t('profile.balanceNotify.verify') }}
                </button>
                <span v-if="pe.countdown > 0" class="text-xs text-gray-400">{{ pe.countdown }}s</span>
                <button v-else @click="sendCodeFor(idx)" :disabled="!sender || pe.sending || pe.verifying" class="text-xs text-gray-500 hover:text-gray-700">
                  {{ t('profile.balanceNotify.resend') }}
                </button>
                <button @click="removePending(idx)" :disabled="pe.verifying" class="ml-1 text-xs text-red-500 hover:text-red-700">
                  {{ t('profile.balanceNotify.removeEmail') }}
                </button>
              </div>
            </div>
          </div>

          <!-- Add new email input (hidden when at limit) -->
          <div v-if="canAddMore" class="flex gap-2">
            <input
              v-model="newEmail"
              type="email"
              class="input min-w-0 flex-1"
              :aria-label="t('profile.balanceNotify.enterEmail')"
              :placeholder="t('profile.balanceNotify.emailPlaceholder')"
              @keyup.enter="addPendingEmail"
            />
            <button
              @click="addPendingEmail"
              :disabled="!newEmail.trim() || !sender"
              class="btn btn-secondary whitespace-nowrap"
            >
              {{ t('common.add') }}
            </button>
          </div>
          <p v-else class="text-xs text-gray-400">
            {{ t('profile.balanceNotify.maxEmailsReached') }}
          </p>
        </div>
        <div class="flex flex-wrap items-center justify-between gap-3 border-t border-gray-100 pt-4 dark:border-dark-700">
          <p class="text-xs text-gray-500 dark:text-gray-400">
            {{ subscribed ? t('profile.balanceNotify.saveChanges') : t('profile.balanceNotify.saveToEnable') }}
          </p>
          <button type="button" @click="saveSettings(true)" :disabled="!canSave" class="btn btn-primary w-full sm:w-auto">
            {{ saving ? t('common.saving') : t('common.save') }}
          </button>
        </div>
      </template>
    </div>
  </div>
</template>

<script setup lang="ts">
import { ref, computed, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import { useAuthStore } from '@/stores/auth'
import { useAppStore } from '@/stores/app'
import { userAPI } from '@/api'
import type { NotifyEmailEntry, User } from '@/types'

const maxTotalEmails = 3

interface PendingEmail {
  email: string
  codeSent: boolean
  code: string
  sending: boolean
  verifying: boolean
  countdown: number
  timer: ReturnType<typeof setInterval> | null
}

const props = defineProps<{
  enabled: boolean
  threshold: number | null
  extraEmails: NotifyEmailEntry[]
  systemDefaultThreshold: number
  balance: number
  sender?: string
  primaryEmail?: string
  primary?: boolean
  unsubscribed?: string[]
}>()

const { t } = useI18n()
const authStore = useAuthStore()
const appStore = useAppStore()

// Expanding the form starts a draft. Only Save can subscribe a user.
const subscribed = ref(props.enabled)
const notifyEnabled = ref(props.enabled)
const saving = ref(false)
const changingEmail = ref(false)
const thresholdDraft = ref<string | null>(null)
const primaryDraft = ref<boolean | null>(null)
const extraEmails = ref(props.extraEmails)
const emailEntries = computed(() => extraEmails.value.filter(entry => entry.email.trim()))
const pendingEmails = ref<PendingEmail[]>([])
const newEmail = ref('')

const verifyingEmail = ref('')
const verifyCode = ref('')
const verifyingSaved = ref(false)
const sendingSavedCode = ref(false)
const verifyCountdown = ref(0)
let verifyTimer: ReturnType<typeof setInterval> | null = null
let disposed = false
let latestEmailRead = 0

const canAddMore = computed(() => emailEntries.value.length + pendingEmails.value.length < maxTotalEmails)
const customThreshold = computed({
  get: () => {
    const amount = props.threshold ?? props.systemDefaultThreshold
    return thresholdDraft.value ?? (amount > 0 ? String(amount) : '')
  },
  set: (value: string) => { thresholdDraft.value = value }
})
const validThreshold = computed(() =>
  /^\d{1,12}(?:\.\d{1,2})?$/.test(customThreshold.value) && Number(customThreshold.value) >= 0.01
)
function isPrimary(email: string) {
  return email.trim().toLowerCase() === props.primaryEmail?.trim().toLowerCase()
}

const unsubscribedEmails = computed(() => new Set((props.unsubscribed ?? []).map(email => email.trim().toLowerCase())))
function isUnsubscribed(email: string) {
  return unsubscribedEmails.value.has(email.trim().toLowerCase())
}
const primaryUnsubscribed = computed(() => isUnsubscribed(props.primaryEmail ?? ''))
const selectedExtras = computed(() => emailEntries.value.filter(e => e.verified && !e.disabled))
const hasExtraRecipient = computed(() => selectedExtras.value.some(e => !isUnsubscribed(e.email)))
// A verified legacy entry for the current address still has its own toggle.
const showPrimary = computed(() => !!props.primaryEmail && (
  props.primary || primaryUnsubscribed.value || !selectedExtras.value.some(e => isPrimary(e.email))
))
const usePrimary = computed({
  get: () => showPrimary.value && !primaryUnsubscribed.value && (primaryDraft.value ?? (props.primary === true || selectedExtras.value.length === 0)),
  set: (value: boolean) => { primaryDraft.value = value }
})
const hasRecipient = computed(() => usePrimary.value || hasExtraRecipient.value)
const recipientLocked = computed(() => saving.value || changingEmail.value || verifyingSaved.value)
const busy = computed(() => recipientLocked.value || pendingEmails.value.some(pe => pe.verifying))
const canSave = computed(() => notifyEnabled.value && !!props.sender && hasRecipient.value && validThreshold.value && !busy.value)

watch(() => props.enabled, (enabled) => {
  subscribed.value = enabled
  if (enabled || (thresholdDraft.value === null && primaryDraft.value === null)) {
    notifyEnabled.value = enabled
  }
})
watch(() => props.primaryEmail, () => { primaryDraft.value = null })
watch(() => props.extraEmails, (entries) => { extraEmails.value = entries })

onUnmounted(() => {
  disposed = true
  for (const pe of pendingEmails.value) {
    if (pe.timer) clearInterval(pe.timer)
  }
  if (verifyTimer) clearInterval(verifyTimer)
})

function applyProfile(updated: User) {
  if (disposed || authStore.user?.id !== updated.id) return false
  authStore.user = updated
  extraEmails.value = updated.balance_notify_extra_emails ?? []
  subscribed.value = updated.balance_notify_enabled === true
  return true
}

async function refreshRecipients() {
  // Verification of different addresses can finish out of order.
  const read = ++latestEmailRead
  try {
    const updated = await userAPI.getProfile()
    if (read === latestEmailRead) applyProfile(updated)
  } catch {
    if (!disposed && read === latestEmailRead) appStore.showError(t('profile.balanceNotify.refreshFailed'))
  }
}

function handleToggle(event: Event) {
  const input = event.target as HTMLInputElement
  if (!notifyEnabled.value) {
    if (!props.sender || busy.value) return
    primaryDraft.value = usePrimary.value
    notifyEnabled.value = true
    return
  }
  if (!subscribed.value) {
    notifyEnabled.value = false
    thresholdDraft.value = null
    primaryDraft.value = null
    return
  }
  // Leave the checkbox on until the server confirms the change.
  input.checked = true
  void saveSettings(false)
}

async function saveSettings(enable: boolean) {
  if (busy.value || (enable ? !canSave.value : !subscribed.value)) return
  saving.value = true
  try {
    const updated = await userAPI.updateProfile(enable ? {
      balance_notify_enabled: true,
      balance_notify_threshold: Number(customThreshold.value),
      balance_notify_primary: usePrimary.value
    } : { balance_notify_enabled: false })
    if (!applyProfile(updated)) return
    notifyEnabled.value = subscribed.value
    thresholdDraft.value = null
    primaryDraft.value = null
    appStore.showSuccess(t('common.saved'))
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.saveFailed'))
  } finally {
    saving.value = false
  }
}

async function handleEmailToggle(entry: NotifyEmailEntry, event: Event) {
  const input = event.target as HTMLInputElement
  input.checked = !entry.disabled
  if (busy.value) return
  changingEmail.value = true
  primaryDraft.value = usePrimary.value
  try {
    applyProfile(await userAPI.toggleNotifyEmail(entry.email, !entry.disabled))
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.saveFailed'))
  } finally {
    changingEmail.value = false
  }
}

function addPendingEmail() {
  const email = newEmail.value.trim()
  if (!email || !canAddMore.value || !props.sender) return
  // Check duplicates
  const isDuplicate = isPrimary(email) || emailEntries.value.some(e => e.email.toLowerCase() === email.toLowerCase())
    || pendingEmails.value.some(p => p.email.toLowerCase() === email.toLowerCase())
  if (isDuplicate) {
    appStore.showError(t('profile.balanceNotify.emailDuplicate'))
    return
  }
  pendingEmails.value.push({ email, codeSent: false, code: '', sending: false, verifying: false, countdown: 0, timer: null })
  newEmail.value = ''
}

function removePending(idx: number) {
  const pe = pendingEmails.value[idx]
  if (!pe || pe.verifying) return
  if (pe.timer) clearInterval(pe.timer)
  pendingEmails.value.splice(idx, 1)
}

async function sendCodeFor(idx: number) {
  const pe = pendingEmails.value[idx]
  if (!pe || pe.sending || pe.verifying || pe.countdown || !props.sender) return
  pe.sending = true
  try {
    await userAPI.sendNotifyEmailCode(pe.email)
    if (disposed || !pendingEmails.value.includes(pe)) return
    pe.codeSent = true
    pe.countdown = 60
    pe.timer = setInterval(() => {
      pe.countdown--
      if (pe.countdown <= 0 && pe.timer) {
        clearInterval(pe.timer)
        pe.timer = null
      }
    }, 1000)
    appStore.showSuccess(t('profile.balanceNotify.codeSent'))
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.emailFailed'))
  } finally {
    pe.sending = false
  }
}

async function verifyPending(idx: number) {
  const pe = pendingEmails.value[idx]
  if (!pe || pe.code.length !== 6 || pe.sending || pe.verifying || recipientLocked.value) return
  pe.verifying = true
  try {
    await userAPI.verifyNotifyEmail(pe.email, pe.code)
    if (disposed) return
    if (pe.timer) clearInterval(pe.timer)
    appStore.showSuccess(t('profile.balanceNotify.verifySuccess'))
    await refreshRecipients()
    pendingEmails.value = pendingEmails.value.filter(entry => entry !== pe)
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.emailFailed'))
  } finally {
    pe.verifying = false
  }
}

const handleRemoveEmail = async (email: string) => {
  if (busy.value || sendingSavedCode.value) return
  changingEmail.value = true
  primaryDraft.value = usePrimary.value
  try {
    await userAPI.removeNotifyEmail(email)
    if (disposed) return
    if (verifyingEmail.value === email) verifyingEmail.value = ''
    appStore.showSuccess(t('profile.balanceNotify.removeSuccess'))
    await refreshRecipients()
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.emailFailed'))
  } finally {
    changingEmail.value = false
  }
}

// Verify saved unverified emails
async function sendCodeForSaved(email: string) {
  if (busy.value || sendingSavedCode.value || !props.sender) return
  sendingSavedCode.value = true
  try {
    await userAPI.sendNotifyEmailCode(email)
    if (disposed) return
    verifyingEmail.value = email
    verifyCode.value = ''
    verifyCountdown.value = 60
    if (verifyTimer) clearInterval(verifyTimer)
    verifyTimer = setInterval(() => {
      verifyCountdown.value--
      if (verifyCountdown.value <= 0 && verifyTimer) {
        clearInterval(verifyTimer)
        verifyTimer = null
      }
    }, 1000)
    appStore.showSuccess(t('profile.balanceNotify.codeSent'))
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.emailFailed'))
  } finally {
    sendingSavedCode.value = false
  }
}

async function verifySavedEmail(email: string) {
  if (verifyCode.value.length !== 6 || sendingSavedCode.value || busy.value) return
  verifyingSaved.value = true
  try {
    await userAPI.verifyNotifyEmail(email, verifyCode.value)
    if (disposed) return
    verifyingEmail.value = ''
    verifyCode.value = ''
    if (verifyTimer) { clearInterval(verifyTimer); verifyTimer = null }
    appStore.showSuccess(t('profile.balanceNotify.verifySuccess'))
    await refreshRecipients()
  } catch {
    if (!disposed) appStore.showError(t('profile.balanceNotify.emailFailed'))
  } finally {
    verifyingSaved.value = false
  }
}
</script>
