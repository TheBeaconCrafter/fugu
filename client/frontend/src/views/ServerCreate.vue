<script setup>
import { ref, inject } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import SelectTemplate from '@/components/ui/serverCreateSteps/SelectTemplate.vue'
import Environment from '@/components/ui/serverCreateSteps/Environment.vue'
import Settings from '@/components/ui/serverCreateSteps/Settings.vue'
import Icon from '@/components/ui/Icon.vue'

const router = useRouter()
const { t } = useI18n()
const api = inject('api')
const step = ref('environment')
const environment = ref({})
const users = ref([])
const template = ref({})
const steps = ['environment', 'template', 'settings']
const stepLabels = {
  environment: 'servers.StepServer',
  template: 'servers.StepTemplate',
  settings: 'servers.StepSettings'
}

function stepState(name) {
  const at = steps.indexOf(step.value)
  const i = steps.indexOf(name)
  return i < at ? 'done' : i === at ? 'current' : 'next'
}

function envConfirmed(name, nodeId, nodeOs, nodeArch, env, u) {
  users.value = u
  environment.value = { name, nodeId, nodeOs, nodeArch, env }
  step.value = 'template'
}

function templateBack() {
  environment.value = {}
  users.value = []
  step.value = 'environment'
}

function templateSelected(selected) {
  if (!Array.isArray(selected.supportedEnvironments)) selected.supportedEnvironments = [selected.environment]
  template.value = selected
  step.value = 'settings'
}

function settingsBack() {
  template.value = {}
  step.value = 'template'
}

async function settingsConfirmed(settings, envSettings) {
  // last step confirmed, create server
  const request = template.value
  request.name = environment.value.name
  request.node = environment.value.nodeId
  request.environment = envSettings
  request.users = users.value
  request.data = {}
  for (const setting in settings) {
    request.data[setting] = settings[setting]

    // fix value types
    if (request.data[setting].type === 'boolean') {
      request.data[setting].value =
        request.data[setting].value !== 'false' &&
        request.data[setting].value !== false
    }

    if (request.data[setting].type === 'integer') {
      request.data[setting].value = Number(request.data[setting].value)
    }
  }

  const id = await api.server.create(request)
  router.push({ name: 'ServerView', params: { id }, query: { created: true } })
}
</script>

<template>
  <div class="page server-create-page">
    <router-link class="page-back" :to="{ name: 'ServerList' }"><icon name="back" />{{ t('servers.Servers') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('servers.Create')" />
        <p class="page-description" v-text="t('servers.CreateDescription')" />
      </div>
    </div>
    <template v-if="$api.auth.hasScope('nodes.view') && $api.auth.hasScope('templates.view')">
      <ol class="create-steps" :aria-label="t('servers.Create')">
        <li
          v-for="name in steps"
          :key="name"
          :class="['create-step', 'is-' + stepState(name)]"
          :aria-current="stepState(name) === 'current' ? 'step' : undefined"
        >
          <span class="create-step-bar" />
          <span class="create-step-label">
            <icon v-if="stepState(name) === 'done'" name="check" />
            {{ t(stepLabels[name]) }}
          </span>
        </li>
      </ol>
      <Environment v-if="step === 'environment'" :nouser="!$api.auth.hasScope('users.info.search')" @confirm="envConfirmed" />
      <select-template
        v-if="step === 'template'"
        :env="environment.env"
        :os="environment.nodeOs"
        :arch="environment.nodeArch"
        @back="templateBack()"
        @selected="templateSelected"
      />
      <settings
        v-if="step === 'settings'"
        :data="template.data"
        :groups="template.groups"
        :template-name="template.display"
        :env="template.supportedEnvironments.filter(e => e.type === environment.env)[0]"
        @back="settingsBack()"
        @confirm="settingsConfirmed"
      />
    </template>
    <div v-else class="card empty-state">
      <icon name="lock" />
      <p v-text="t('servers.CreateMissingPermissions')" />
    </div>
  </div>
</template>
