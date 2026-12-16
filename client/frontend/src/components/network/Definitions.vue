<script setup>
import Dropdown from '@/components/ui/Dropdown.vue'
import SoftwareIcon from './SoftwareIcon.vue'
import { inject, onMounted, ref } from 'vue'
import { useRoute } from 'vue-router'
import { diff, split, appendPatch } from '@/utils/network'
import Btn from '@/components/ui/Btn.vue'
import Ace from '@/components/ui/Ace.vue'
import SelectorPicker from './SelectorPicker.vue'
import MemberDrawer from './MemberDrawer.vue'
import ResticProfiles from './ResticProfiles.vue'
import AutoUpdateEditor from './AutoUpdateEditor.vue'
import AutoUpdateStatus from './AutoUpdateStatus.vue'
import BlueprintTemplates from './BlueprintTemplates.vue'
const { page } = defineProps({ page: { type: String, required: true } })
const { rows, net, l, edit, has, plan, run, preview, name, api } = inject('network')
const ids = ref(split(useRoute().query.servers || '')),
  items = ref([]),
  yaml = ref(''),
  draft = ref(),
  text = ref(''),
  files = ref([]),
  plugins = ref([]),
  copy = ref({}),
  dialog = ref(),
  rendered = ref([]),
  member = ref(),
  history = ref([]),
  status = ref()
const blueprint = page === 'blueprints'
const variable = '{{ .Server.Name }}',
  secret = '{{ secret "name" }}'
function load() {
  return run(async () => {
    items.value = blueprint ? await net.getBlueprints() : await net.getConfigSets()
  })
}
onMounted(() => {
  if (page === 'declarative')
    run(async () => {
      yaml.value = await net.exportDeclarative()
    })
  else if (page === 'backups') {
    if (has('backups.panel'))
      run(async () => {
        history.value = (await api.backup.getJobs({ kind: 'server-backup', limit: 100 })).jobs
      })
  } else load()
})
function lastBackup(r) {
  const date =
    r.lastBackup || history.value?.find((j) => j.serverId === r.serverId && j.status === 'success')?.finishedAt
  return date ? new Date(date).toLocaleString(undefined, { dateStyle: 'short', timeStyle: 'short' }) : '—'
}
function download() {
  const a = document.createElement('a')
  a.download = 'fugu-network.yaml'
  a.href = URL.createObjectURL(new Blob([yaml.value], { type: 'application/yaml' }))
  a.click()
  URL.revokeObjectURL(a.href)
}
function open(item) {
  run(async () => {
    const data = item
      ? blueprint
        ? await net.getBlueprint(item.id)
        : await net.getConfigSet(item.id)
      : {
          name: '',
          // the new draft uses the BlueprintSpec / ConfigSetSpec fields (docs/features/network.md)
          ...(blueprint
            ? {
                software: { type: 'paper', version: '' },
                plugins: [],
                config: [],
                proxy: { register: [] },
                access: { mode: 'open', groups: [] },
                groups: [],
                temporary: { enabled: false }
              }
            : { selector: { servers: ids.value }, files: [], vars: {}, serverVars: {} })
        }
    draft.value = data
    text.value = JSON.stringify(
      data.spec ||
        Object.fromEntries(
          Object.entries(data).filter(
            ([k]) => !['id', 'name', 'description', 'createdAt', 'updatedAt'].includes(k)
          )
        ),
      null,
      2
    )
    rendered.value = []
  })
}
function save() {
  run(async () => {
    const { id, name, description } = draft.value
    const spec = JSON.parse(text.value)
    const data = blueprint ? { name, description, spec } : { ...spec, name, description }
    preview(name, data, async () => {
      if (blueprint) await (id ? net.updateBlueprint(id, data) : net.createBlueprint(data))
      else await (id ? net.updateConfigSet(id, data) : net.createConfigSet(data))
      draft.value = null
      load()
    })
  })
}
function patch(path, key, value) {
  run(async () => {
    const spec = JSON.parse(text.value)
    if (!appendPatch(spec, blueprint, path, key, value)) throw new Error(l('patchConflict'))
    text.value = JSON.stringify(spec, null, 2)
  })
}
const path = ref('server.properties'),
  key = ref('motd'),
  value = ref(variable)
function source(server) {
  copy.value = { server, files: [], plugins: [] }
  files.value = []
  plugins.value = []
  if (!server) return
  run(async () => {
    const [f, m] = await Promise.all([net.getKeyFiles(server), net.getMember(server)])
    if (copy.value.server === server) {
      files.value = f
      plugins.value = m.detection?.plugins || m.plugins || []
    }
  })
}
function importFiles() {
  dialog.value.close()
  const id = draft.value.id,
    data = copy.value
  preview(l('import'), data, async () => {
    await net.importBlueprint(id, data)
    open({ id })
  })
}
function render(id) {
  run(async () => {
    rendered.value = (await net.previewConfigSet(id, ids.value)).servers
  })
}
</script>
<template>
  <template v-if="page === 'declarative'">
    <div class="bar">
      <Btn @click="download">{{ l('download') }}</Btn>
      <label v-if="edit"
        >{{ l('yaml')
        }}<input
          type="file"
          accept=".yaml,.yml"
          @change="
            async (e) => {
              if (e.target.files[0]) yaml = await e.target.files[0].text()
            }
          "
      /></label>
      <Btn v-if="edit" color="primary" :disabled="!yaml" @click="plan('declarative', { yaml })">{{
        l('review')
      }}</Btn>
    </div>
    <Ace v-model="yaml" class="editor" file="fugu-network.yaml" :read-only="!edit" />
  </template>
  <template v-else-if="page === 'backups'">
    <SelectorPicker v-if="edit" v-model="ids" />
    <Btn v-if="edit" color="primary" :disabled="!ids.length" @click="plan('backup', { selector: { servers: ids } })"
      >{{ l('backup') }} · {{ ids.length }}</Btn
    >
    <ResticProfiles v-if="has('backups.restic')" />
    <div class="box scroll">
      <table>
        <thead>
          <tr>
            <th>{{ l('servers') }}</th>
            <th>{{ l('last') }}</th>
            <th />
          </tr>
        </thead>
        <tbody>
          <tr v-for="r in rows" :key="r.serverId">
            <td>{{ r.name }}</td>
            <td>
              {{ lastBackup(r) }}
            </td>
            <td>
              <button v-if="edit" class="link" @click="plan('backup', { selector: { servers: [r.serverId] } })">
                {{ l('backup') }}
              </button>
            </td>
          </tr>
        </tbody>
      </table>
    </div>
  </template>
  <template v-else>
    <SelectorPicker v-if="!blueprint" v-model="ids" />
    <div class="bar">
      <Btn v-if="edit && !draft" color="primary" @click="open()">{{ l(blueprint ? 'newBlueprint' : 'newConfig') }}</Btn>
      <BlueprintTemplates
        v-if="blueprint && edit && !draft"
        @created="
          (b) => {
            load()
            status?.load()
            open(b)
          }
        "
      />
      <label v-if="!blueprint"
        >{{ l('keyFiles')
        }}<Dropdown
          :model-value="member?.serverId"
          :options="[{ value: '', label: '—' }, ...rows.map((r) => ({ value: r.serverId, label: r.name }))]"
          @change="member = rows.find((r) => r.serverId === $event)"
      /></label>
    </div>
    <MemberDrawer v-if="member" :member="member" @close="member = null" />
    <AutoUpdateStatus v-if="blueprint && !draft" ref="status" />
    <div class="grid proxies">
      <article v-for="b in items" :key="b.id" class="box">
        <button class="link" @click="open(b)">
          <SoftwareIcon v-if="blueprint" :software="b.spec?.software?.type" :version="b.spec?.software?.version" />
          {{ b.display || b.name }}
        </button>
        <p>{{ b.description }}</p>
        <div v-if="!blueprint" class="bar">
          <Btn @click="render(b.id)">{{ l('preview') }}</Btn
          ><Btn
            v-if="edit"
            @click="
              plan('config-apply', {
                configSet: String(b.id),
                selector: ids.length ? { servers: ids } : undefined
              })
            "
            >{{ l('review') }}</Btn
          >
        </div>
      </article>
    </div>
    <p v-if="!items.length && !draft">{{ l(blueprint ? 'noBlueprints' : 'noConfigs') }}</p>
    <section v-for="s in rendered" :key="s.serverId" class="box">
      <h3>{{ name(s.serverId) }}</h3>
      <div v-for="f in s.files" :key="f.path">
        <p v-if="f.error">{{ f.error }}</p>
        <small v-if="f.truncated">{{ l('truncated') }}</small>
        {{ f.path }}
        <pre>{{ diff(f) }}</pre>
      </div>
    </section>
    <div v-if="draft" class="box">
      <div class="bar">
        <label>{{ l('name') }}<input v-model="draft.name" :disabled="!edit" /></label
        ><label>{{ l('description') }}<input v-model="draft.description" :disabled="!edit" /></label>
        <Btn
          v-if="edit && blueprint && draft.id"
          @click="
            () => {
              source('')
              dialog.showModal()
            }
          "
          >{{ l('import') }}</Btn
        >
        <Btn @click="draft = null">{{ l(edit ? 'cancel' : 'close') }}</Btn>
        <Btn v-if="edit" color="primary" :disabled="!/^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$/.test(draft.name)" @click="save">{{
          l('review')
        }}</Btn>
      </div>
      <p>
        {{ l('variables') }} <code>{{ variable }}</code> · <code>{{ secret }}</code>
      </p>
      <div v-if="edit" class="bar">
        <label>{{ l('path') }}<input v-model="path" /></label><label>{{ l('key') }}<input v-model="key" /></label
        ><label>{{ l('value') }}<input v-model="value" /></label
        ><Btn @click="patch(path, key, value)">{{ l('patch') }}</Btn>
      </div>
      <AutoUpdateEditor v-if="blueprint" v-model="text" />
      <Ace v-model="text" file="spec.json" class="editor" :read-only="!edit" />
    </div>
    <dialog ref="dialog" class="box">
      <h2>{{ l('import') }}</h2>
      <Dropdown
        :aria-label="l('servers')"
        :model-value="copy.server"
        :options="[{ value: '', label: '—' }, ...rows.map((r) => ({ value: r.serverId, label: r.name }))]"
        @change="source"
      />
      <h3>{{ l('files') }}</h3>
      <details
        v-for="(entries, folder) in Object.groupBy(
          files,
          (f) => f.path.slice(0, f.path.lastIndexOf('/') + 1) || '/'
        )"
        :key="folder"
        open
      >
        <summary>{{ folder }}</summary>
        <label v-for="f in entries" :key="f.path"
          ><input v-model="copy.files" type="checkbox" :value="f.path" />{{ f.path.split('/').pop() }}</label
        >
      </details>
      <h3>{{ l('plugins') }}</h3>
      <label v-for="p in plugins" :key="p.id"
        ><input v-model="copy.plugins" type="checkbox" :value="p.id" />{{ p.name }}</label
      >
      <div class="bar">
        <Btn @click="dialog.close()">{{ l('close') }}</Btn
        ><Btn :disabled="!copy.server" @click="importFiles">{{ l('review') }}</Btn>
      </div>
    </dialog>
  </template>
</template>
