<script setup>
import { ref, computed, inject } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { nicknameError } from '@/utils/identity'

const api = inject('api')
const toast = inject('toast')
const { t } = useI18n()
const router = useRouter()

const withPrivateHost = ref(false)
const nickname = ref('')
const nicknameProblem = computed(() => {
  const e = nicknameError(nickname.value)
  return e ? t('nodes.NicknameInvalid_' + e) : undefined
})
const name = ref('')
const publicHost = ref('')
const publicPort = ref('8080')
const privateHost = ref('')
const privatePort = ref('8080')
const sftpPort = ref('5657')

function canCreate() {
  if (nicknameProblem.value) return false
  if (!name.value) return false
  if (!publicHost.value) return false
  if (!publicPort.value) return false
  if (!sftpPort.value) return false
  if (withPrivateHost.value) {
    if (!privateHost.value) return false
    if (!privatePort.value) return false
  }
  return true
}

async function create() {
  if (!canCreate()) return
  const node = {
    nickname: nickname.value.trim(),
    name: name.value,
    publicHost: publicHost.value,
    publicPort: publicPort.value,
    sftpPort: sftpPort.value
  }
  if (withPrivateHost.value) {
    node.privateHost = privateHost.value
    node.privatePort = privatePort.value
  } else {
    node.privateHost = publicHost.value
    node.privatePort = publicPort.value
  }
  const id = await api.node.create(node)
  toast.success(t('nodes.Created'))
  router.push({ name: 'NodeView', params: { id }, query: { created: true } })
}
</script>

<template>
  <div class="page nodecreate node-create">
    <router-link class="page-back" :to="{ name: 'NodeList' }"><icon name="back" />{{ t('nodes.Nodes') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('nodes.Create')" />
        <p class="page-description" v-text="t('nodes.CreateDescription')" />
      </div>
    </div>
    <form class="card form-card" @submit.prevent="create()">
      <text-field v-model="name" autofocus class="name" :label="t('common.Name')" :hint="t('nodes.NameHint')" />
      <text-field v-model="nickname" class="nickname" :label="t('nodes.Nickname')" :hint="t('nodes.NicknameHint')" :error="nicknameProblem" />
      <div class="field-row">
        <text-field v-model="publicHost" class="public-host" :label="t('nodes.PublicHost')" />
        <text-field v-model="publicPort" class="public-port" :label="t('nodes.PublicPort')" type="number" />
      </div>
      <toggle v-model="withPrivateHost" class="private-toggle" :label="t('nodes.WithPrivateAddress')" :hint="t('nodes.WithPrivateAddressHint')" />
      <div v-if="withPrivateHost" class="field-row">
        <text-field v-model="privateHost" class="private-host" :label="t('nodes.PrivateHost')" />
        <text-field v-model="privatePort" class="private-port" :label="t('nodes.PrivatePort')" type="number" />
      </div>
      <text-field v-model="sftpPort" class="sftp-port" :label="t('nodes.SftpPort')" type="number" />
      <div class="form-actions">
        <btn :disabled="!canCreate()" color="primary" @click="create()"><icon name="save" />{{ t('nodes.Create') }}</btn>
      </div>
    </form>
  </div>
</template>
