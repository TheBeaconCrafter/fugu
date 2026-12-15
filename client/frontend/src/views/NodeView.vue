<script setup>
import { ref, inject, onMounted } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import markdown from '@/utils/markdownLazy.js'
import Btn from '@/components/ui/Btn.vue'
import CopyButton from '@/components/server/CopyButton.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import TextField from '@/components/ui/TextField.vue'
import Toggle from '@/components/ui/Toggle.vue'

const api = inject('api')
const pageTitle = inject('pageTitle', null)
const toast = inject('toast')
const events = inject('events')
const { t } = useI18n()
const route = useRoute()
const router = useRouter()

const deploymentOpen = ref(false)
let deploymentData = {}
const withPrivateHost = ref(false)
const name = ref('')
const publicHost = ref('')
const publicPort = ref('8080')
const privateHost = ref('')
const privatePort = ref('8080')
const sftpPort = ref('5657')
const currentStep = ref(1)
const featuresFetched = ref(null)
const features = ref({})

onMounted(async () => {
  const node = await api.node.get(route.params.id)
  name.value = node.name
  if (pageTitle) pageTitle.value = node.name
  publicHost.value = node.publicHost
  publicPort.value = node.publicPort
  privateHost.value = node.privateHost
  privatePort.value = node.privatePort
  sftpPort.value = node.sftpPort
  withPrivateHost.value = !(node.publicHost === node.privateHost && node.publicPort === node.privatePort)
  deploymentData = await api.node.deployment(route.params.id)
  if (route.query.created) {
    deploymentOpen.value = true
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

function canSubmit() {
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
  const node = {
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
  await api.node.update(route.params.id, node)
  toast.success(t('nodes.Updated'))
}

async function deleteNode() {
  events.emit(
    'confirm',
    t('nodes.ConfirmDelete', { name: name.value }),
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

function getDeployConfig() {
  const config = {
    logs: '/var/log/pufferpanel',
    web: {
      host: `0.0.0.0:${privatePort.value}`
    },
    token: {
      public: location.origin + '/auth/publickey'
    },
    panel: {
      enable: false
    },
    daemon: {
      auth: {
        url: location.origin + '/oauth2/token',
        ...deploymentData
      },
      data: {
        root: '/var/lib/pufferpanel'
      },
      sftp: {
        host: `0.0.0.0:${sftpPort.value}`
      }
    }
  }
  return JSON.stringify(config, undefined, 2)
}

function closeDeploy() {
  deploymentOpen.value = false
  currentStep.value = 1
  fetchFeatures()
}
</script>

<template>
  <div class="page nodeview node-page">
    <router-link class="page-back" :to="{ name: 'NodeList' }"><icon name="back" />{{ t('nodes.Nodes') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title">
          <span v-if="name" v-text="name" />
          <span v-else class="skeleton" style="width: 12rem; height: 1.5rem; display: inline-block" />
        </h1>
        <div class="node-meta">
          <span v-if="featuresFetched === null" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('nodes.Checking')" />
          <span v-else-if="featuresFetched" class="badge badge-dot badge-success reachable" :title="t('nodes.Reachable')" v-text="t('common.Online')" />
          <span v-else class="badge badge-dot badge-error unreachable" :title="t('nodes.Unreachable')" v-text="t('common.Offline')" />
          <span v-if="publicHost" class="address"><span class="truncate">{{ publicHost }}:{{ publicPort }}</span><copy-button :text="publicHost + ':' + publicPort" /></span>
        </div>
      </div>
      <div v-if="route.params.id > 0" class="page-actions">
        <btn color="neutral" @click="deploymentOpen = true"><icon name="install" />{{ t('nodes.Deploy') }}</btn>
      </div>
    </div>

    <div class="node-columns">
      <section class="card features">
        <div class="card-header">
          <h2 class="card-title" v-text="t('nodes.SystemInfo')" />
        </div>
        <div v-if="featuresFetched === null" class="node-facts" aria-busy="true">
          <div v-for="i in 4" :key="i" class="kv"><span class="skeleton" style="width: 40%" /><span class="skeleton" style="width: 25%" /></div>
        </div>
        <div v-else-if="featuresFetched === false" class="node-unreachable">
          <icon name="offline-alert" />
          <p v-text="t('nodes.Unreachable')" />
          <btn variant="text" @click="fetchFeatures()"><icon name="reload" />{{ t('files.Refresh') }}</btn>
        </div>
        <dl v-else class="node-facts">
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
            <dd>
              <span v-for="env in features.envs" :key="env" class="badge" v-text="env" />
            </dd>
          </div>
          <div class="kv docker">
            <dt v-text="t('env.docker.name')" />
            <dd>
              <span :class="['badge', 'badge-dot', features.docker ? 'badge-success' : '']" v-text="t('nodes.features.docker.' + features.docker)" />
            </dd>
          </div>
          <div class="kv sftp">
            <dt v-text="t('nodes.SftpPort')" />
            <dd v-text="sftpPort" />
          </div>
        </dl>
      </section>

      <section class="card edit-card">
        <div class="card-header">
          <h2 class="card-title" v-text="t('nodes.Edit')" />
        </div>
        <form v-if="route.params.id > 0" class="edit node-form" @submit.prevent="submit()">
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
            <btn :disabled="!canSubmit()" color="primary" @click="submit()"><icon name="save" />{{ t('nodes.Update') }}</btn>
            <span class="spacer" />
            <btn color="error" @click="deleteNode()"><icon name="remove" />{{ t('nodes.Delete') }}</btn>
          </div>
        </form>
        <!-- eslint-disable-next-line vue/no-v-html -->
        <div v-else class="edit markdown" v-html="markdown(t('nodes.LocalNodeEdit'))" />
      </section>
    </div>

    <overlay v-model="deploymentOpen" closable :title="t('nodes.Deploy')" class="deploy-overlay" @close="closeDeploy()">
      <ol class="steps" :aria-label="t('nodes.Deploy')">
        <li v-for="i in 5" :key="i" :class="['step-dot', i === currentStep ? 'active' : '', i < currentStep ? 'done' : '']" />
      </ol>
      <!-- eslint-disable-next-line vue/no-v-html -->
      <div class="markdown" v-html="markdown(t(`nodes.deploy.Step${currentStep}`, { config: getDeployConfig() }))" />
      <div class="form-actions">
        <btn v-if="currentStep > 1" variant="text" @click="currentStep -= 1"><icon name="back" />{{ t('common.Back') }}</btn>
        <span class="spacer" />
        <btn v-if="currentStep < 5" color="primary" @click="currentStep += 1" v-text="t('common.Next')" />
        <btn v-else color="primary" @click="closeDeploy()" v-text="t('common.Close')" />
      </div>
    </overlay>
  </div>
</template>
