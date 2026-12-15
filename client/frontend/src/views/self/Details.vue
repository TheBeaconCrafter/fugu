<script setup>
import { ref, inject, onMounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import TextField from '@/components/ui/TextField.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'

const { t } = useI18n()
const api = inject('api')
const toast = inject('toast')

const loading = ref(false)
const username = ref('')
const email = ref('')
const password = ref('')

onMounted(async () => {
  loading.value = true
  const data = await api.self.get()
  username.value = data.username
  email.value = data.email
  loading.value = false
})

function isValidUsername(u) {
  return u.length >= 5
}

function isValidEmail(e) {
  return e.match(/.+@.+\..{2,}/)
}

function isValidPassword(p) {
  return p.length >= 8
}

function canSubmit() {
  return isValidUsername(username.value) && isValidEmail(email.value) && isValidPassword(password.value)
}

async function submit() {
  if (!canSubmit()) return
  await api.self.updateDetails(username.value, email.value, password.value)
  toast.success(t('users.InfoChanged'))
}
</script>

<template>
  <section class="card self-section accountdetails">
    <header class="self-section-header">
      <h2 class="self-section-title" v-text="t('users.profile.AccountDetails')" />
      <p class="self-section-description" v-text="t('users.ProfileDescription')" />
    </header>
    <div v-if="loading" class="self-section-loading"><loader small /></div>
    <form v-else class="self-form-grid" @submit.prevent="submit()">
      <text-field v-model="username" icon="account" name="username" :label="t('users.Username')" :hint="t('users.UsernameRule')" :error="username && !isValidUsername(username) ? t('users.UsernameRule') : undefined" />
      <text-field v-model="email" icon="email" type="email" name="email" :label="t('users.Email')" />
      <text-field v-model="password" icon="lock" type="password" name="password" :label="t('users.CurrentPassword')" />
      <footer class="self-section-actions">
        <btn :disabled="!canSubmit()" color="primary" @click="submit()"><icon name="save" />{{ t('common.Save') }}</btn>
      </footer>
    </form>
  </section>
</template>
