<script setup>
import { ref, reactive, computed, inject, onMounted, nextTick, watch } from 'vue'
import { useRouter } from 'vue-router'
import { useI18n } from 'vue-i18n'
import Multiselect from '@vueform/multiselect'
import Btn from '@/components/ui/Btn.vue'
import Collapse from '@/components/ui/Collapse.vue'
import EnvironmentConfig from '@/components/ui/EnvironmentConfig.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import PortMappingInput from '@/components/ui/PortMappingInput.vue'
import Suggestion from '@/components/ui/Suggestion.vue'
import TextField from '@/components/ui/TextField.vue'
import Variables from '@/components/ui/Variables.vue'
import GameBanner from '@/components/server/GameBanner.vue'
import TemplateStep from '@/components/ui/serverCreateSteps/TemplateStep.vue'
import NodeStep from '@/components/ui/serverCreateSteps/NodeStep.vue'
import markdown from '@/utils/markdownLazy.js'
import { nodeDisplayName, normalizeSlug, slugError, suggestSlug } from '@/utils/identity'
import {
  CREATE_STEPS,
  buildCreateRequest,
  getDockerLimits,
  incompatibility,
  missingRequired,
  normalizeEnvType,
  setDockerLimits,
  sharedEnvironments,
  splitVariables,
  stepState,
  subsetVariables,
  summarizePorts,
  templateEnvironment,
  validServerName
} from '@/utils/serverCreate'

// Create a server in six steps: game (template), node, resources, ports,
// variables, review. The template comes first so the node step can say
// which machines run it. Variables are spread over the resources, ports and
// variables steps by name (utils/serverCreate.js).

const router = useRouter()
const { t } = useI18n()
const api = inject('api')

const canCreate = api.auth.hasScope('nodes.view') && api.auth.hasScope('templates.view')
const canSearchUsers = api.auth.hasScope('users.info.search')

const step = ref('template')
const repos = ref([])
const reposLoaded = ref(false)
const nodes = ref([])
// node id -> features; undefined while loading, null when unreachable
const features = reactive({})

const picked = ref(null) // { repo, name }
const template = ref(null)
const readmeOpen = ref(false)
const pending = ref(null)

const node = ref(null)
const env = ref(null)
const settings = ref({})
const environment = ref(null)
const creating = ref(false)

const name = ref('')
const nameTouched = ref(false)
const slug = ref('')
const users = ref([])
const msUsers = ref(null)
const selfName = ref('')

const stepLabels = {
  template: 'servers.create.StepGame',
  node: 'servers.create.StepNode',
  resources: 'servers.create.StepResources',
  ports: 'servers.create.StepPorts',
  variables: 'servers.create.StepVariables',
  review: 'servers.create.StepReview'
}

onMounted(async () => {
  if (!canCreate) return
  api.self.get().then(self => {
    selfName.value = self.username
    if (users.value.length === 0) users.value = [self.username]
  })
  // each repository shows up as soon as it answered; a slow remote one
  // doesn't hold back the local templates
  api.template.listRepos().then(list => {
    const pendingRepos = list.map(async repo => {
      try {
        const templates = await api.template.listRepoTemplates(repo.id)
        if (Array.isArray(templates) && templates.length > 0) {
          repos.value = [...repos.value, { ...repo, templates }].sort((a, b) => a.id - b.id)
          reposLoaded.value = true
        }
      } catch {
        // an unreachable repository is left out
      }
    })
    Promise.all(pendingRepos).then(() => { reposLoaded.value = true })
  })
  nodes.value = (await api.node.list()) || []
  for (const n of nodes.value) features[n.id] = undefined
  nodes.value.forEach(async n => {
    try {
      features[n.id] = await api.node.features(n.id)
    } catch {
      features[n.id] = null
    }
  })
})

// --- template -------------------------------------------------------------

async function pickTemplate(repo, tplName) {
  const full = await api.template.get(repo, tplName)
  if (full.readme) {
    pending.value = { repo, name: tplName, template: full }
    readmeOpen.value = true
  } else {
    useTemplate({ repo, name: tplName, template: full })
  }
}

function confirmReadme(ok) {
  readmeOpen.value = false
  if (ok && pending.value) useTemplate(pending.value)
  pending.value = null
}

function useTemplate({ repo, name: tplName, template: full }) {
  picked.value = { repo, name: tplName }
  template.value = full
  if (!nameTouched.value) name.value = full.display || full.name || ''
  // a node that can't run the new template is dropped
  if (node.value !== null) {
    const f = features[node.value]
    if (!f || incompatibility(full, f) !== null || !templateEnvironment(full, env.value)) {
      node.value = null
      env.value = null
    }
  }
  if (node.value === null) autoPickNode(full)
  resetConfig()
  go('node')
}

// when exactly one node can run the template, choose it
function autoPickNode(full) {
  const ok = nodes.value.filter(n => features[n.id] && incompatibility(full, features[n.id]) === null)
  if (ok.length === 1) {
    node.value = ok[0].id
    const shared = sharedEnvironments(full, features[ok[0].id])
    env.value = shared.indexOf('docker') !== -1 ? 'docker' : shared[0]
  }
}

function resetConfig() {
  if (!template.value) return
  const data = template.value.data || {}
  const copy = {}
  for (const key of Object.keys(data)) {
    const v = { ...data[key] }
    if (v.type === 'boolean') v.value = v.value !== 'false' && v.value !== false
    copy[key] = v
  }
  settings.value = copy
  const base = env.value ? templateEnvironment(template.value, env.value) : null
  if (base) {
    const e = JSON.parse(JSON.stringify(base))
    e.type = normalizeEnvType(e.type)
    if (e.type === 'docker' && !e.image) e.image = 'pufferpanel/generic'
    environment.value = e
  } else {
    environment.value = null
  }
}

watch(env, () => resetConfig())

// --- derived ----------------------------------------------------------------

const groups = computed(() => {
  const g = template.value && template.value.groups
  return Array.isArray(g) ? g : undefined
})
const split = computed(() => splitVariables(settings.value))
const view = (names) => subsetVariables(settings.value, groups.value, names)
const isDocker = computed(() => environment.value && environment.value.type === 'docker')
const limits = computed(() => getDockerLimits(environment.value))
const ports = computed(() => summarizePorts(settings.value, split.value.ports, isDocker.value ? environment.value : null))
const selectedNode = computed(() => nodes.value.find(n => n.id === node.value) || null)
const slugProblem = computed(() => {
  const e = slugError(slug.value)
  return e ? t('servers.identity.Slug_' + e) : undefined
})
const slugSuggestion = computed(() => slug.value ? '' : suggestSlug(name.value))
const summaryServer = computed(() => template.value ? { icon: template.value.name, type: template.value.type } : {})

function setLimit(key, value) {
  environment.value = setDockerLimits(environment.value, { ...limits.value, [key]: value })
}

function setEnv(key, value) {
  environment.value = { ...environment.value, [key]: value }
}

function onVariables(e) {
  // Variables emits the subset; its objects are shared with settings
  settings.value = { ...settings.value, ...e.data }
}

// --- steps ----------------------------------------------------------------

const missing = computed(() => ({
  resources: missingRequired(view(split.value.resources).data),
  ports: missingRequired(view(split.value.ports).data),
  variables: missingRequired(view(split.value.variables).data)
}))

function stepValid(s) {
  switch (s) {
    case 'template': return !!template.value
    case 'node': return node.value !== null && !!env.value && !!environment.value
    case 'resources':
    case 'ports':
    case 'variables': return missing.value[s].length === 0
    case 'review': return validServerName(name.value) && !slugProblem.value && users.value.length > 0
  }
  return false
}

const reachable = computed(() => {
  // a step can be opened when every step before it is valid
  const out = {}
  let ok = true
  for (const s of CREATE_STEPS) {
    out[s] = ok
    ok = ok && stepValid(s)
  }
  return out
})

function go(s) {
  if (!reachable.value[s]) return
  step.value = s
  nextTick(() => {
    const el = document.querySelector('.create-main')
    if (el && el.getBoundingClientRect().top < 0) el.scrollIntoView({ block: 'start' })
  })
}

function next() {
  const i = CREATE_STEPS.indexOf(step.value)
  if (stepValid(step.value) && i < CREATE_STEPS.length - 1) go(CREATE_STEPS[i + 1])
}

function back() {
  const i = CREATE_STEPS.indexOf(step.value)
  if (i > 0) go(CREATE_STEPS[i - 1])
}

// the multiselect only shows values it was given as options; hand it the
// chosen users whenever it (re)mounts on the review step
watch(msUsers, ms => {
  if (!ms || users.value.length === 0) return
  const chosen = [...users.value]
  users.value = []
  nextTick(() => chosen.forEach(u => ms.select({ value: u, label: u })))
})

async function searchUsers(query) {
  const res = await api.user.search(query)
  return res.map(u => ({ value: u.username, label: u.username }))
}

async function create() {
  if (!CREATE_STEPS.every(stepValid) || creating.value) return
  creating.value = true
  try {
    const request = buildCreateRequest({
      template: template.value,
      name: name.value,
      nodeId: node.value,
      environment: environment.value,
      users: users.value,
      data: settings.value
    })
    const id = await api.server.create(request)
    const wanted = normalizeSlug(slug.value)
    if (wanted) {
      try {
        await api.server.setSlug(id, wanted)
      } catch {
        // the error toast says why; the server exists, so carry on
      }
    }
    router.push({ name: 'ServerView', params: { id }, query: { created: true } })
  } finally {
    creating.value = false
  }
}
</script>

<template>
  <div class="page server-create-page">
    <router-link class="page-back" :to="{ name: 'ServerList' }"><icon name="back" />{{ t('servers.Servers') }}</router-link>
    <div class="page-header">
      <div class="page-heading">
        <h1 class="page-title" v-text="t('servers.Create')" />
        <p class="page-description" v-text="t('servers.create.Description')" />
      </div>
    </div>

    <div v-if="!canCreate" class="card empty-state">
      <icon name="lock" />
      <p v-text="t('servers.CreateMissingPermissions')" />
    </div>

    <template v-else>
      <ol class="create-steps" :aria-label="t('servers.Create')">
        <li
          v-for="s in CREATE_STEPS"
          :key="s"
          :class="['create-step', 'is-' + stepState(CREATE_STEPS, step, s)]"
          :aria-current="step === s ? 'step' : undefined"
        >
          <button type="button" class="create-step-button" :disabled="!reachable[s] || step === s" @click="go(s)">
            <span class="create-step-bar" />
            <span class="create-step-label">
              <icon v-if="stepState(CREATE_STEPS, step, s) === 'done'" name="check" />
              {{ t(stepLabels[s]) }}
            </span>
          </button>
        </li>
      </ol>

      <div :class="['create-layout', step === 'template' || step === 'review' ? 'is-wide' : '']">
        <section class="card create-main">
          <template-step
            v-if="step === 'template'"
            :repos="repos"
            :loaded="reposLoaded"
            :features="features"
            :selected="picked"
            @pick="pickTemplate"
          />

          <node-step
            v-else-if="step === 'node'"
            v-model:node="node"
            v-model:env="env"
            :nodes="nodes"
            :features="features"
            :template="template"
          />

          <div v-else-if="step === 'resources'" class="create-step-body">
            <div class="create-step-head">
              <div class="create-step-heading">
                <h2 class="create-step-title" v-text="t('servers.create.StepResources')" />
                <p class="create-step-desc" v-text="t('servers.create.ResourcesHint')" />
              </div>
            </div>
            <div v-if="isDocker" class="create-fields-2">
              <text-field
                :model-value="limits.memoryMiB || ''"
                type="number"
                :label="t('servers.create.MemoryLimit')"
                :hint="t('servers.create.MemoryLimitHint')"
                @update:modelValue="setLimit('memoryMiB', $event)"
              />
              <text-field
                :model-value="limits.cpus || ''"
                type="number"
                :label="t('servers.create.CpuLimit')"
                :hint="t('servers.create.CpuLimitHint')"
                @update:modelValue="setLimit('cpus', $event)"
              />
              <text-field
                class="span-2"
                :model-value="environment.image"
                :label="t('templates.DockerImage')"
                @update:modelValue="setEnv('image', $event)"
              />
            </div>
            <p v-else class="create-note"><icon name="info" />{{ t('servers.create.HostNoLimits') }}</p>
            <h3 v-if="split.resources.length" class="create-subtitle" v-text="t('servers.create.TemplateSettings')" />
            <variables v-if="split.resources.length" class="create-variables" :model-value="view(split.resources)" @update:modelValue="onVariables" />
          </div>

          <div v-else-if="step === 'ports'" class="create-step-body">
            <div class="create-step-head">
              <div class="create-step-heading">
                <h2 class="create-step-title" v-text="t('servers.create.StepPorts')" />
                <p class="create-step-desc" v-text="t('servers.create.PortsHint')" />
              </div>
            </div>
            <variables v-if="split.ports.length" class="create-variables" :model-value="view(split.ports)" @update:modelValue="onVariables" />
            <p v-else-if="!isDocker" class="create-note"><icon name="info" />{{ t('servers.create.NoPorts') }}</p>
            <template v-if="isDocker">
              <h3 class="create-subtitle" v-text="t('servers.create.DockerNetwork')" />
              <suggestion
                :model-value="environment.networkName || 'host'"
                :label="t('env.docker.networkName')"
                :options="['host', 'bridge']"
                @update:modelValue="setEnv('networkName', $event)"
              />
              <port-mapping-input
                :model-value="environment.portBindings || []"
                :label="t('env.docker.portBindings')"
                :hint="t('env.docker.PortBindingsHint')"
                @update:modelValue="setEnv('portBindings', $event)"
              />
            </template>
          </div>

          <div v-else-if="step === 'variables'" class="create-step-body">
            <div class="create-step-head">
              <div class="create-step-heading">
                <h2 class="create-step-title" v-text="t('servers.create.StepVariables')" />
                <p class="create-step-desc" v-text="t('servers.create.VariablesHint')" />
              </div>
            </div>
            <variables v-if="split.variables.length" class="create-variables" :model-value="view(split.variables)" @update:modelValue="onVariables" />
            <p v-else class="create-note"><icon name="info" />{{ t('servers.NoSettings') }}</p>
            <collapse :title="t('servers.AdvancedSettings')" class="create-advanced">
              <environment-config v-if="environment" v-model="environment" />
            </collapse>
          </div>

          <div v-else-if="step === 'review'" class="create-step-body review-step">
            <div class="create-step-head">
              <div class="create-step-heading">
                <h2 class="create-step-title" v-text="t('servers.create.StepReview')" />
                <p class="create-step-desc" v-text="t('servers.create.ReviewHint')" />
              </div>
            </div>
            <div class="review-layout">
              <div class="review-form">
                <text-field
                  v-model="name"
                  :label="t('servers.Name')"
                  :error="name && !validServerName(name) ? t('servers.NameInvalid') : undefined"
                  @change="nameTouched = true"
                />
                <text-field
                  v-model="slug"
                  :label="t('servers.identity.Slug')"
                  :hint="slugProblem ? undefined : t('servers.create.SlugHint')"
                  :error="slugProblem"
                />
                <btn v-if="slugSuggestion" variant="text" class="slug-suggest" @click="slug = slugSuggestion">
                  {{ t('servers.create.UseSlug', { slug: slugSuggestion }) }}
                </btn>
                <div class="dropdown-wrapper">
                  <div :class="['dropdown', users.length === 0 ? 'error' : '']">
                    <multiselect
                      id="userselect"
                      ref="msUsers"
                      v-model="users"
                      mode="tags"
                      :placeholder="t('servers.SearchUsers')"
                      :close-on-select="false"
                      :can-clear="false"
                      :filter-results="false"
                      :min-chars="1"
                      :resolve-on-load="false"
                      :delay="500"
                      :searchable="true"
                      :options="searchUsers"
                      :disabled="!canSearchUsers"
                    />
                    <label for="userselect" @click="msUsers && msUsers.open()">{{ t('users.Users') }}</label>
                  </div>
                  <span v-if="users.length === 0" class="error" v-text="t('servers.AtLeastOneUserRequired')" />
                </div>
              </div>
              <div class="review-summary">
                <game-banner :server="summaryServer">
                  <span class="template-tile-name" v-text="name || template.display" />
                  <span class="template-tile-type" v-text="name && name !== template.display ? template.display : template.type" />
                </game-banner>
                <dl class="create-summary-facts">
                <div class="kv"><dt v-text="t('servers.create.Game')" /><dd><span class="truncate" v-text="template && (template.display || template.name)" /></dd></div>
                <div class="kv"><dt v-text="t('nodes.Node')" /><dd><span class="truncate" v-text="nodeDisplayName(selectedNode)" /></dd></div>
                <div class="kv"><dt v-text="t('servers.Environment')" /><dd v-text="env ? t('env.' + env + '.name') : '-'" /></div>
                <div v-if="isDocker" class="kv"><dt v-text="t('servers.create.MemoryLimit')" /><dd v-text="limits.memoryMiB ? limits.memoryMiB + ' MiB' : t('servers.create.NoLimit')" /></div>
                <div v-if="isDocker" class="kv"><dt v-text="t('servers.create.CpuLimit')" /><dd v-text="limits.cpus ? limits.cpus : t('servers.create.NoLimit')" /></div>
                <div class="kv"><dt v-text="t('servers.create.StepPorts')" /><dd><span class="truncate" v-text="ports.length ? ports.join(', ') : '-'" /></dd></div>
                </dl>
              </div>
            </div>
          </div>

          <div class="create-actions">
            <btn v-if="step !== 'template'" color="neutral" @click="back()"><icon name="back" />{{ t('common.Back') }}</btn>
            <span v-if="step !== 'template' && step !== 'review' && step !== 'node' && missing[step] && missing[step].length" class="create-actions-note" v-text="t('servers.create.FillRequired')" />
            <btn v-if="step !== 'review'" color="primary" :disabled="!stepValid(step)" @click="next()">{{ t('common.Next') }}<icon name="chevron-right" /></btn>
            <btn v-else color="primary" :disabled="!CREATE_STEPS.every(stepValid) || creating" @click="create()"><icon name="plus" />{{ t('servers.Create') }}</btn>
          </div>
        </section>

        <aside v-if="template && step !== 'template' && step !== 'review'" class="card create-summary" :aria-label="t('servers.create.Summary')">
          <game-banner :server="summaryServer">
            <span class="template-tile-name" v-text="name || template.display" />
            <span class="template-tile-type" v-text="name && name !== template.display ? template.display : template.type" />
          </game-banner>
          <dl class="create-summary-facts">
            <div class="kv"><dt v-text="t('nodes.Node')" /><dd><span class="truncate" v-text="selectedNode ? nodeDisplayName(selectedNode) : '-'" /></dd></div>
            <div class="kv"><dt v-text="t('servers.Environment')" /><dd v-text="env ? t('env.' + env + '.name') : '-'" /></div>
            <div v-if="isDocker" class="kv"><dt v-text="t('servers.create.MemoryLimit')" /><dd v-text="limits.memoryMiB ? limits.memoryMiB + ' MiB' : t('servers.create.NoLimit')" /></div>
            <div class="kv"><dt v-text="t('servers.create.StepPorts')" /><dd><span class="truncate" v-text="ports.length ? ports.join(', ') : '-'" /></dd></div>
          </dl>
        </aside>
      </div>
    </template>

    <overlay v-model="readmeOpen" :title="pending && pending.template.display" closable class="template-readme-overlay" @close="confirmReadme(false)">
      <!-- eslint-disable-next-line vue/no-v-html -->
      <div v-if="pending" dir="ltr" class="readme markdown" v-html="markdown(pending.template.readme)" />
      <div class="form-actions">
        <btn color="neutral" @click="confirmReadme(false)">{{ t('common.Cancel') }}</btn>
        <btn color="primary" @click="confirmReadme(true)"><icon name="check" />{{ t('servers.SelectThisTemplate') }}</btn>
      </div>
    </overlay>
  </div>
</template>
