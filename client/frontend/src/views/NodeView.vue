<script setup>
import { ref, computed, inject, onMounted, nextTick } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'
import { nicknameError, nodeDisplayName } from '@/utils/identity'
import { deployCommands, deployConfigJson } from '@/utils/nodeDeploy'

const api = inject('api')
const pageTitle = inject('pageTitle', null)
const toast = inject('toast')
const events = inject('events')
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const loaded = ref(false)
const node = ref({})
const setupOpen = ref(false)
const setupCard = ref(null)
const flavour = ref('fugu')
const deploymentData = ref({})
const withPrivateHost = ref(false)
const nickname = ref('')
const name = ref('')
const publicHost = ref('')
const publicPort = ref('8080')
const privateHost = ref('')
const privatePort = ref('8080')
const sftpPort = ref('5657')
const featuresFetched = ref(null)
const features = ref({})
const saving = ref(false)

const isRemote = computed(() => Number(route.params.id) > 0)
const title = computed(() => nodeDisplayName(node.value))
const nicknameProblem = computed(() => {
  const e = nicknameError(nickname.value)
  return e ? t('nodes.NicknameInvalid_' + e) : undefined
})
const commands = computed(() => deployCommands(flavour.value))
const config = computed(() => deployConfigJson({
  origin: location.origin,
  privatePort: privatePort.value,
  sftpPort: sftpPort.value,
  auth: deploymentData.value
}))

function apply(n) {
  node.value = n
  nickname.value = n.nickname || ''
  name.value = n.name
  publicHost.value = n.publicHost
  publicPort.value = n.publicPort
  privateHost.value = n.privateHost
  privatePort.value = n.privatePort
  sftpPort.value = n.sftpPort
  withPrivateHost.value = !(n.publicHost === n.privateHost && n.publicPort === n.privatePort)
  if (pageTitle) pageTitle.value = nodeDisplayName(n)
}

onMounted(async () => {
  apply(await api.node.get(route.params.id))
  loaded.value = true
  if (isRemote.value) {
    deploymentData.value = await api.node.deployment(route.params.id)
    if (route.query.created) openSetup()
  }
  fetchFeatures()
})

async function fetchFeatures() {
  featuresFetched.value = null
  features.value = {}
  try {
    const f = await api.node.features(route.params.id)
    features.value.envs = [ ...new Set(f.environments.map(e => e === 'standard' || e === 'tty' ? 'host' : e)) ].map(e => t(`env.${e}.name`))
    features.value.docker = f.features.indexOf('docker') !== -1
    features.value.os = f.os
    features.value.arch = f.arch
    featuresFetched.value = true
  } catch(e) {
    featuresFetched.value = false
  }
}

function openSetup() {
  setupOpen.value = true
  nextTick(() => {
    if (setupCard.value && setupCard.value.scrollIntoView) setupCard.value.scrollIntoView({ behavior: 'smooth', block: 'start' })
  })
}

function canSubmit() {
  if (nicknameProblem.value) return false
  // the local node's address comes from the panel settings, only its nickname is editable
  if (!isRemote.value) return true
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

async function submit() {
  if (!canSubmit()) return
  const update = !isRemote.value ? { nickname: nickname.value.trim() } : {
    nickname: nickname.value.trim(),
    name: name.value,
    publicHost: publicHost.value,
    publicPort: publicPort.value,
    sftpPort: sftpPort.value
  }
  if (!isRemote.value) {
    // nothing else to send for the local node
  } else if (withPrivateHost.value) {
    update.privateHost = privateHost.value
    update.privatePort = privatePort.value
  } else {
    update.privateHost = publicHost.value
    update.privatePort = publicPort.value
  }
  saving.value = true
  try {
    await api.node.update(route.params.id, update)
    apply(await api.node.get(route.params.id))
    toast.success(t('nodes.Updated'))
  } finally {
    saving.value = false
  }
}

async function deleteNode() {
  events.emit(
    'confirm',
    t('nodes.ConfirmDelete', { name: title.value }),
    {
      text: t('nodes.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await api.node.delete(route.params.id)
        toast.success(t('nodes.Deleted'))
        router.push({ name: 'NodeList' })
      }
    },
    {
      color: 'primary'
    }
  )
}

function downloadConfig() {
  const url = URL.createObjectURL(new Blob([config.value + '\n'], { type: 'application/json' }))
  const a = document.createElement('a')
  a.href = url
  a.download = 'config.json'
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
</script>

<template>
  <div class="page nodeview node-page">
    <router-link class="page-back" :to="{ name: 'NodeList' }"><icon name="back" />{{ t('nodes.Nodes') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title">
          <span v-if="loaded" v-text="title" />
          <span v-else class="skeleton" style="width: 12rem; height: 1.5rem; display: inline-block" />
        </h1>
        <div class="node-meta">
          <span v-if="featuresFetched === null" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('nodes.Checking')" />
          <span v-else-if="featuresFetched" class="badge badge-dot badge-success reachable" :title="t('nodes.Reachable')" v-text="t('common.Online')" />
          <span v-else class="badge badge-dot badge-error unreachable" :title="t('nodes.Unreachable')" v-text="t('common.Offline')" />
          <span v-if="node.nickname && node.name" class="node-meta-name truncate" :title="node.name" v-text="node.name" />
          <span v-if="publicHost" class="address"><span class="truncate">{{ publicHost }}:{{ publicPort }}</span><copy-button :text="publicHost + ':' + publicPort" /></span>
        </div>
      </div>
      <div v-if="isRemote" class="page-actions">
        <btn color="neutral" :aria-expanded="setupOpen" @click="setupOpen ? (setupOpen = false) : openSetup()"><icon name="install" />{{ t('nodes.setup.Button') }}</btn>
      </div>
    </div>

    <section v-if="isRemote && featuresFetched === false && !setupOpen" class="card node-offline-note">
      <icon name="offline-alert" />
      <p v-text="t('nodes.setup.OfflineNote')" />
      <btn variant="text" @click="openSetup()">{{ t('nodes.setup.Show') }}</btn>
      <btn variant="text" @click="fetchFeatures()"><icon name="reload" />{{ t('nodes.setup.Check') }}</btn>
    </section>

    <section v-if="isRemote && setupOpen" ref="setupCard" class="card node-setup">
      <div class="card-header node-setup-head">
        <div class="card-heading">
          <h2 class="card-title" v-text="t('nodes.setup.Title')" />
          <p class="card-subtitle" v-text="t('nodes.setup.Description')" />
        </div>
        <div class="segmented" role="radiogroup" :aria-label="t('nodes.setup.Flavour')">
          <button v-for="f in ['fugu', 'pufferpanel']" :key="f" type="button" role="radio" :aria-checked="flavour === f" :class="['segment', flavour === f ? 'active' : '']" @click="flavour = f">
            <span v-text="t('nodes.setup.Flavour_' + f)" />
          </button>
        </div>
      </div>
      <ol class="setup-steps">
        <li>
          <h3 class="setup-step-title" v-text="t('nodes.setup.Step1')" />
          <p class="setup-step-text" v-text="flavour === 'fugu' ? t('nodes.setup.Step1Fugu') : t('nodes.setup.Step1Upstream')" />
          <div class="command"><code v-text="commands.stop" /><copy-button :text="commands.stop" /></div>
        </li>
        <li>
          <h3 class="setup-step-title" v-text="t('nodes.setup.Step2')" />
          <p class="setup-step-text">{{ t('nodes.setup.Step2Text') }} <code class="inline-code" v-text="commands.configPath" /></p>
          <div class="config-block">
            <div class="config-block-bar">
              <span class="config-block-name">config.json</span>
              <span class="spacer" />
              <btn variant="text" class="config-download" @click="downloadConfig()"><icon name="download" />{{ t('nodes.setup.Download') }}</btn>
              <copy-button :text="config" :label="t('nodes.setup.CopyConfig')" />
            </div>
            <pre class="config-code"><code v-text="config" /></pre>
          </div>
          <p class="setup-step-note" v-text="t('nodes.setup.SecretNote')" />
        </li>
        <li>
          <h3 class="setup-step-title" v-text="t('nodes.setup.Step3')" />
          <div class="command"><code v-text="commands.start" /><copy-button :text="commands.start" /></div>
        </li>
        <li>
          <h3 class="setup-step-title" v-text="t('nodes.setup.Step4')" />
          <div class="setup-check">
            <span v-if="featuresFetched === null" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('nodes.Checking')" />
            <span v-else-if="featuresFetched" class="badge badge-dot badge-success" v-text="t('common.Online')" />
            <span v-else class="badge badge-dot badge-error" v-text="t('common.Offline')" />
            <span class="setup-step-text" v-text="featuresFetched ? t('nodes.setup.Connected') : t('nodes.setup.NotConnected')" />
            <btn color="neutral" :disabled="featuresFetched === null" @click="fetchFeatures()"><icon name="reload" />{{ t('nodes.setup.Check') }}</btn>
          </div>
        </li>
      </ol>
    </section>

    <div class="node-columns">
      <section class="card features">
        <div class="card-header">
          <h2 class="card-title" v-text="t('nodes.SystemInfo')" />
        </div>
        <dl class="node-facts">
          <div class="kv">
            <dt v-text="t('common.Name')" />
            <dd><span class="truncate" :title="node.name" v-text="node.name || '-'" /></dd>
          </div>
          <div class="kv">
            <dt v-text="t('nodes.Address')" />
            <dd><span class="truncate">{{ publicHost }}:{{ publicPort }}</span></dd>
          </div>
          <div v-if="withPrivateHost" class="kv">
            <dt v-text="t('nodes.PrivateAddress')" />
            <dd><span class="truncate">{{ privateHost }}:{{ privatePort }}</span></dd>
          </div>
          <div class="kv sftp">
            <dt v-text="t('nodes.SftpPort')" />
            <dd v-text="sftpPort" />
          </div>
          <template v-if="featuresFetched === null">
            <div v-for="i in 3" :key="i" class="kv"><span class="skeleton" style="width: 40%" /><span class="skeleton" style="width: 25%" /></div>
          </template>
          <template v-else-if="featuresFetched">
            <div class="kv os">
              <dt v-text="t('nodes.features.os.label')" />
              <dd v-text="t('nodes.features.os.' + features.os)" />
            </div>
            <div class="kv arch">
              <dt v-text="t('nodes.features.arch.label')" />
              <dd v-text="t('nodes.features.arch.' + features.arch)" />
            </div>
            <div class="kv env">
              <dt v-text="t('nodes.features.envs')" />
              <dd><span class="truncate" v-text="features.envs.join(', ')" /></dd>
            </div>
            <div class="kv docker">
              <dt v-text="t('env.docker.name')" />
              <dd>
                <span :class="['badge', 'badge-dot', features.docker ? 'badge-success' : '']" v-text="features.docker ? t('nodes.DockerYes') : t('nodes.DockerNo')" />
              </dd>
            </div>
          </template>
          <div v-else class="kv">
            <dt v-text="t('nodes.SystemInfo')" />
            <dd><span class="text-subtle" v-text="t('nodes.SystemUnknown')" /></dd>
          </div>
        </dl>
      </section>

      <section class="card edit-card">
        <div class="card-header">
          <h2 class="card-title" v-text="t('nodes.Edit')" />
        </div>
        <form v-if="isRemote" class="edit node-form" @submit.prevent="submit()">
          <text-field v-model="nickname" class="nickname" :label="t('nodes.Nickname')" :hint="t('nodes.NicknameHint')" :error="nicknameProblem" />
          <text-field v-model="name" class="name" :label="t('common.Name')" />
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
            <btn :disabled="!canSubmit() || saving" color="primary" @click="submit()"><icon name="save" />{{ t('nodes.Update') }}</btn>
            <span class="spacer" />
            <btn color="error" @click="deleteNode()"><icon name="remove" />{{ t('nodes.Delete') }}</btn>
          </div>
        </form>
        <form v-else class="edit node-form" @submit.prevent="submit()">
          <text-field v-model="nickname" class="nickname" :label="t('nodes.Nickname')" :hint="t('nodes.NicknameHint')" :error="nicknameProblem" />
          <p class="local-node-address text-subtle" v-text="t('nodes.LocalNodeAddress')" />
          <div class="form-actions">
            <btn :disabled="!canSubmit() || saving" color="primary" @click="submit()"><icon name="save" />{{ t('nodes.Update') }}</btn>
          </div>
        </form>
      </section>
    </div>

  </div>
</template>
