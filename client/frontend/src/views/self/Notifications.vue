<script setup>
import { ref, computed, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Toggle from '@/components/ui/Toggle.vue'

// Browser notifications about the server that is open in this tab. They are
// shown while the tab is in the background, so nothing is sent anywhere.
const { t } = useI18n()
const preferences = inject('preferences')
const supported = typeof window !== 'undefined' && 'Notification' in window
const permission = ref(supported ? Notification.permission : 'unsupported')
const saved = ref('')
let savedTimer = null

const prefs = computed(() => preferences.state.notifications)
const anyOn = computed(() => prefs.value.serverStopped || prefs.value.installFinished)

async function ensurePermission() {
  if (!supported) return false
  if (Notification.permission === 'default') {
    permission.value = await Notification.requestPermission()
  } else {
    permission.value = Notification.permission
  }
  return permission.value === 'granted'
}

async function set(key, value) {
  if (value) await ensurePermission()
  saved.value = await preferences.set('notifications', { ...prefs.value, [key]: value })
  clearTimeout(savedTimer)
  savedTimer = setTimeout(() => { saved.value = '' }, 4000)
}

function test() {
  if (permission.value !== 'granted') return
  new Notification(t('users.profile.NotifyTestTitle'), { body: t('users.profile.NotifyTestBody') })
}
</script>

<template>
  <section class="card self-section notification-prefs">
    <header class="self-section-header self-section-header-row">
      <div>
        <h2 class="self-section-title" v-text="t('users.profile.Notifications')" />
        <p class="self-section-description" v-text="t('users.profile.NotificationsDescription')" />
      </div>
      <span v-if="saved" class="self-saved" role="status" v-text="saved === 'remote' ? t('users.profile.Saved') : t('users.profile.SavedDevice')" />
    </header>
    <toggle :model-value="prefs.serverStopped" :disabled="!supported" :label="t('users.profile.NotifyStopped')" :hint="t('users.profile.NotifyStoppedHint')" @update:modelValue="set('serverStopped', $event)" />
    <toggle :model-value="prefs.installFinished" :disabled="!supported" :label="t('users.profile.NotifyInstalled')" :hint="t('users.profile.NotifyInstalledHint')" @update:modelValue="set('installFinished', $event)" />
    <p v-if="!supported" class="self-note" v-text="t('users.profile.NotifyUnsupported')" />
    <p v-else-if="anyOn && permission === 'denied'" class="self-note is-warning" role="alert" v-text="t('users.profile.NotifyDenied')" />
    <footer v-else-if="anyOn" class="self-section-actions">
      <btn :disabled="permission !== 'granted'" @click="test()" v-text="t('users.profile.NotifyTest')" />
    </footer>
  </section>
</template>
