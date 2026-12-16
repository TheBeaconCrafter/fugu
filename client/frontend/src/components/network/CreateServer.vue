<script setup>
// Create server: blueprint, name and node up front; proxies and a temporary
// lifetime next; port, groups, access and custom software under Advanced.
import { computed, inject, onMounted, ref, watch } from 'vue'
import Btn from '@/components/ui/Btn.vue'
import Toggle from '@/components/ui/Toggle.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { defaultProxies, split, spinRequest, valid } from '@/utils/network'
import { useI18n } from 'vue-i18n'
import { LIFETIMES, lifetimeUnit } from '@/utils/networkCreate'

const { rows, overview, l, edit, net, run, plan } = inject('network')
const { t } = useI18n()
const lifetimeLabel = (m) => {
  const [key, n] = lifetimeUnit(m)
  return t('network.' + key, n)
}
const SOFTWARE = ['paper', 'purpur', 'folia', 'spigot', 'vanilla', 'fabric', 'forge', 'neoforge', 'velocity', 'bungeecord', 'waterfall', 'nanolimbo']

const form = ref({
  blueprintId: '',
  name: '',
  nodeId: '',
  port: undefined,
  software: 'paper',
  version: '',
  build: '',
  proxies: [],
  groups: [],
  access: { mode: 'default', groups: [] },
  durationMinutes: 240,
  teardownWhenEmptyMinutes: undefined
})
const temporary = ref(false),
  lifetime = ref('240'),
  blueprints = ref([]),
  versions = ref([]),
  builds = ref([]),
  luck = ref('')
const nodes = computed(() => [...new Map(rows.value.map((r) => [r.nodeId, r.nodeName]))].filter(([id]) => id != null))
const blueprint = computed(() => blueprints.value.find((b) => b.id === form.value.blueprintId))
const custom = computed(() => !form.value.blueprintId)

onMounted(() =>
  run(async () => {
    blueprints.value = (await net.getBlueprints()) || []
    if (blueprints.value.length && !form.value.blueprintId) form.value.blueprintId = blueprints.value[0].id
  })
)
watch(
  () => [form.value.software, custom.value],
  ([type, isCustom]) => {
    form.value.version = ''
    versions.value = []
    if (!isCustom || !edit) return
    run(async () => {
      const v = await net.getSoftwareVersions(type)
      if (type === form.value.software) {
        versions.value = v?.versions || v || []
        form.value.version = versionId(versions.value[0])
      }
    })
  },
  { immediate: true }
)
watch(
  () => form.value.version,
  (v) => {
    builds.value = []
    form.value.build = ''
    if (!v) return
    run(async () => {
      const b = await net.getSoftwareBuilds(form.value.software, v)
      if (v === form.value.version) builds.value = b?.builds || b || []
    })
  }
)
watch(lifetime, (v) => {
  if (v !== 'custom') form.value.durationMinutes = Number(v)
})
watch(luck, (v) => (form.value.access.groups = split(v)))

const versionId = (v) => (v == null ? '' : String(v.id || v.version || v))
const buildId = (b) => String(b.build || b.id || b)
// the proxy chips start with the blueprint's proxies (or all) until the user changes them
const proxiesTouched = ref(false)
watch(
  () => [overview.value?.proxies, blueprint.value],
  ([proxies, bp]) => {
    if (!proxiesTouched.value) form.value.proxies = defaultProxies(proxies, bp)
  },
  { immediate: true }
)
function toggle(list, value) {
  if (list === form.value.proxies) proxiesTouched.value = true
  const i = list.indexOf(value)
  i < 0 ? list.push(value) : list.splice(i, 1)
}
const nameOk = computed(() => !form.value.name || /^[a-z0-9_-]+$/.test(form.value.name))
const ready = computed(
  () =>
    valid(form.value.name, form.value.port) &&
    (!custom.value || form.value.version) &&
    (!temporary.value || form.value.durationMinutes > 0)
)
const advancedCount = computed(
  () =>
    (form.value.port ? 1 : 0) +
    form.value.groups.length +
    (form.value.access.mode !== 'default' ? 1 : 0) +
    form.value.access.groups.length
)
const submit = () => plan('spinup', spinRequest(form.value, temporary.value))
</script>
<template>
  <form class="nw-create" @submit.prevent="ready && submit()">
    <section class="nw-panel">
      <div class="nw-panel-body nw-create-body">
        <label class="nw-field">
          <span>{{ l('blueprint') }}</span>
          <select v-model="form.blueprintId" :disabled="!edit">
            <option v-for="b in blueprints" :key="b.id" :value="b.id">{{ b.display || b.name }}</option>
            <option value="">{{ l('customSoftware') }}</option>
          </select>
          <small v-if="blueprint?.description" class="nw-meta">{{ blueprint.description }}</small>
        </label>

        <div v-if="custom" class="nw-form-grid nw-create-software">
          <label class="nw-field">
            <span>{{ l('software') }}</span>
            <span class="nw-with-icon">
              <SoftwareIcon :software="form.software" :size="18" />
              <select v-model="form.software" :disabled="!edit">
                <option v-for="s in SOFTWARE" :key="s" :value="s">{{ s }}</option>
              </select>
            </span>
          </label>
          <label class="nw-field">
            <span>{{ l('version') }}</span>
            <select v-model="form.version" :disabled="!versions.length || !edit">
              <option v-if="!versions.length" value="">{{ l('loading') }}</option>
              <option v-for="v in versions" :key="versionId(v)" :value="versionId(v)">{{ v.version || v.name || v }}</option>
            </select>
          </label>
          <label class="nw-field">
            <span>{{ l('build') }}</span>
            <select v-model="form.build" :disabled="!edit">
              <option value="">{{ l('newestBuild') }}</option>
              <option v-for="b in builds" :key="buildId(b)" :value="buildId(b)">{{ buildId(b) }}</option>
            </select>
          </label>
        </div>

        <!-- Blueprint inputs go here once blueprints can declare them. -->
        <div v-if="blueprint?.inputs?.length" class="nw-create-inputs" data-slot="blueprint-inputs" />

        <div class="nw-form-grid">
          <label class="nw-field">
            <span>{{ l('name') }}</span>
            <input
              v-model.trim="form.name"
              placeholder="survival-2"
              autocomplete="off"
              spellcheck="false"
              :aria-invalid="!nameOk"
              aria-describedby="nw-name-rule"
              :disabled="!edit"
            />
            <small id="nw-name-rule" class="nw-meta" :class="{ 'nw-invalid': !nameOk }">{{ l('nameRule') }}</small>
          </label>
          <label class="nw-field">
            <span>{{ l('node') }}</span>
            <select v-model="form.nodeId" :disabled="!edit">
              <option value="">{{ l('auto') }}</option>
              <option v-for="[id, node] in nodes" :key="id" :value="id">{{ node }}</option>
            </select>
          </label>
        </div>

        <fieldset v-if="overview.proxies?.length" class="nw-field nw-create-proxies">
          <legend>{{ l('proxies') }}</legend>
          <div class="nw-chips">
            <button
              v-for="p in overview.proxies"
              :key="p.serverId"
              type="button"
              class="nw-toggle-chip"
              :aria-pressed="form.proxies.includes(p.serverId)"
              :disabled="!edit"
              @click="toggle(form.proxies, p.serverId)"
            >
              <SoftwareIcon :software="p.software" :size="14" />{{ p.name }}
            </button>
          </div>
          <small class="nw-meta">{{ form.proxies.length ? l('proxiesChosen') : l('noProxyChosen') }}</small>
        </fieldset>

        <div class="nw-create-temp">
          <Toggle v-model="temporary" :label="l('temporary')" :disabled="!edit" data-shot="temporary" />
          <div v-if="temporary" class="nw-form-grid">
            <label class="nw-field">
              <span>{{ l('lifetime') }}</span>
              <select v-model="lifetime" :disabled="!edit">
                <option v-for="m in LIFETIMES" :key="m" :value="String(m)">{{ lifetimeLabel(m) }}</option>
                <option value="custom">{{ l('customLifetime') }}</option>
              </select>
            </label>
            <label v-if="lifetime === 'custom'" class="nw-field">
              <span>{{ l('durationMinutes') }}</span>
              <input v-model.number="form.durationMinutes" type="number" min="1" :disabled="!edit" />
            </label>
            <label class="nw-field">
              <span>{{ l('teardownWhenEmptyMinutes') }}</span>
              <input v-model.number="form.teardownWhenEmptyMinutes" type="number" min="1" :placeholder="l('never')" :disabled="!edit" />
            </label>
          </div>
        </div>

        <details class="nw-disclosure nw-create-advanced" data-shot="advanced">
          <summary>
            {{ l('advanced') }}<span v-if="advancedCount" class="nw-count">{{ advancedCount }}</span>
          </summary>
          <div class="nw-create-advanced-body">
            <label class="nw-field nw-port">
              <span>{{ l('port') }}</span>
              <input v-model.number="form.port" type="number" min="1" max="65535" :placeholder="l('auto')" :disabled="!edit" />
            </label>
            <fieldset v-if="overview.groups?.length" class="nw-field">
              <legend>{{ l('groups') }}</legend>
              <div class="nw-chips">
                <button
                  v-for="g in overview.groups"
                  :key="g.name"
                  type="button"
                  class="nw-toggle-chip"
                  :aria-pressed="form.groups.includes(g.name)"
                  :disabled="!edit"
                  @click="toggle(form.groups, g.name)"
                >
                  {{ g.display || g.name }}
                </button>
              </div>
            </fieldset>
            <div class="nw-form-grid">
              <label class="nw-field">
                <span>{{ l('access') }}</span>
                <select v-model="form.access.mode" :disabled="!edit">
                  <option v-for="m in ['default', 'open', 'permission']" :key="m" :value="m">{{ l(m) }}</option>
                </select>
              </label>
              <label class="nw-field">
                <span>{{ l('luck') }}</span>
                <input v-model="luck" placeholder="vip, staff" :disabled="!edit" />
              </label>
            </div>
          </div>
        </details>
      </div>
      <footer v-if="edit" class="nw-create-foot">
        <span class="nw-meta nw-ellipsis">{{ form.name ? l('join') + ' · ' + form.name : '' }}</span>
        <Btn color="primary" type="submit" :disabled="!ready">{{ l('review') }}</Btn>
      </footer>
    </section>
  </form>
</template>
<style scoped lang="scss">
.nw-create {
  max-width: 720px;
}
.nw-create-body {
  display: flex;
  flex-direction: column;
  gap: 20px;
}
.nw-create-software {
  grid-template-columns: 1.2fr 1fr 1fr;
}
.nw-with-icon {
  display: flex;
  align-items: center;
  gap: 8px;
}
.nw-with-icon select {
  flex: 1;
  min-width: 0;
}
fieldset.nw-field {
  border: 0;
  margin: 0;
  padding: 0;
  min-width: 0;
}
fieldset.nw-field legend {
  padding: 0;
  margin-bottom: 6px;
  font-size: var(--text-sm);
  color: var(--fg-muted);
}
.nw-chips {
  display: flex;
  flex-wrap: wrap;
  gap: 6px;
  margin-bottom: 6px;
}
.nw-chips .nw-toggle-chip {
  display: inline-flex;
  align-items: center;
  gap: 6px;
}
.nw-invalid {
  color: var(--error);
}
.nw-create-temp {
  display: flex;
  flex-direction: column;
  gap: 12px;
}
.nw-create-temp :deep(.switch-wrapper) {
  margin: 0;
}
.nw-create-advanced {
  border-top: 1px solid var(--border);
  padding-top: 4px;
}
.nw-create-advanced-body {
  display: flex;
  flex-direction: column;
  gap: 16px;
  padding: 8px 0 4px;
}
.nw-port {
  max-width: 180px;
}
.nw-create-foot {
  display: flex;
  align-items: center;
  justify-content: flex-end;
  gap: 16px;
  padding: 12px 16px;
  border-top: 1px solid var(--border);
}
.nw-create-foot .nw-meta {
  margin-right: auto;
  min-width: 0;
}
@media (max-width: 600px) {
  .nw-create-software {
    grid-template-columns: 1fr 1fr;
  }
  .nw-create-software .nw-field:first-child {
    grid-column: 1 / -1;
  }
}
</style>
