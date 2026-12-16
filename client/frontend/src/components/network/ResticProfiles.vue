<script setup>
import Dropdown from '@/components/ui/Dropdown.vue'
import { inject, ref, onMounted, onUnmounted } from 'vue'
import { poll, active, split } from '@/utils/network'
import Btn from '@/components/ui/Btn.vue'
const {
  api: { restic },
  preview,
  rows,
  l,
  run,
  fail
} = inject('network')
const profiles = ref([]),
  runs = ref([]),
  draft = ref(),
  dialog = ref(),
  script = ref(''),
  notes = ref([]),
  caps = ref(),
  current = ref()
function load() {
  run(async () => {
    profiles.value = await restic.getProfiles()
  })
  run(async () => {
    runs.value = await restic.getRuns({ limit: 20 })
  })
}
onMounted(load)
let stop
onUnmounted(() => stop?.())
function show(id) {
  stop?.()
  stop = poll(
    () => restic.getRun(id),
    (r) => {
      current.value = r
      if (!active(r)) load()
      return active(r)
    },
    fail
  )
}
function capabilities() {
  caps.value = null
  if (draft.value.nodeId != null)
    run(async () => {
      caps.value = await restic.getCapabilities(draft.value.nodeId)
    })
}
function open(p) {
  run(async () => {
    notes.value = []
    draft.value = p ? await restic.getProfile(p.id) : {}
    capabilities()
  })
}
function parse() {
  run(async () => {
    const result = await restic.importScript(script.value)
    draft.value = result.profile
    notes.value = result.notes
    script.value = ''
    dialog.value.close()
    capabilities()
  })
}
function save() {
  const { id, password, rcloneConfig, environment, ...fields } = draft.value
  const data = { ...fields, password: password || undefined, rcloneConfig: rcloneConfig || undefined, environment }
  preview(l('profiles'), fields, async () => {
    if (id) await restic.updateProfile(id, data)
    else await restic.createProfile(data)
    draft.value = null
    load()
  })
}
function start(p) {
  preview(l('run'), { name: p.name, repository: p.repository }, async () => {
    show((await restic.runProfile(p.id)).id)
  })
}
</script>
<template>
  <section class="box">
    <div class="bar">
      <h2>{{ l('profiles') }}</h2>
      <Btn @click="open()">{{ l('newProfile') }}</Btn
      ><Btn @click="dialog.showModal()">{{ l('script') }}</Btn>
    </div>
    <p>{{ l('requires') }}</p>
    <div v-for="p in profiles" :key="p.id" class="step bar">
      <button class="link" @click="open(p)">{{ p.name }}</button>{{ p.repository
      }}<Btn @click="start(p)">{{ l('run') }}</Btn>
    </div>
    <div v-if="draft">
      <p v-for="n in notes" :key="n">{{ n }}</p>
      <div class="bar">
        <label
          >{{ l('node')
          }}<Dropdown
            v-model="draft.nodeId"
            :options="[
              ...[...new Map(rows.map((r) => [r.nodeId, r.nodeName]))].map(([id, node]) => ({
                value: id,
                label: node
              }))
            ]"
            @change="capabilities"
        /></label>
        <span v-if="caps"
          >restic {{ caps.restic ? caps.version : '×' }} · rclone {{ caps.rclone ? '✓' : '×' }}</span
        >
        <label v-for="k in ['name', 'repository', 'host', 'password']" :key="k"
          >{{ l(k) }}<input v-model="draft[k]" :type="k === 'password' ? 'password' : 'text'" autocomplete="off"
        /></label>
        <label v-for="k in ['paths', 'excludes', 'tags']" :key="k"
          >{{ l(k) }}<input :value="draft[k]?.join(', ')" @change="draft[k] = split($event.target.value)"
        /></label>
        <label>{{ l('rclone') }}<textarea v-model="draft.rcloneConfig" autocomplete="off" /></label>
        <Btn :disabled="!draft.name || !draft.repository || draft.nodeId == null" @click="save">{{
          l('review')
        }}</Btn>
      </div>
    </div>
    <details>
      <summary>{{ l('history') }}</summary>
      <button v-for="r in runs" :key="r.id" class="link" @click="show(r.id)">
        #{{ r.id }} {{ r.status }} · {{ r.startedAt }}
      </button>
    </details>
    <pre v-if="current">
#{{ current.id }} {{ current.status }}
{{ current.log || current.error }}</pre
    >
    <dialog ref="dialog" class="box" @close="script = ''">
      <label>{{ l('script') }}<textarea v-model="script" rows="12" /></label>
      <div class="bar">
        <Btn @click="dialog.close()">{{ l('close') }}</Btn
        ><Btn @click="parse">{{ l('preview') }}</Btn>
      </div>
    </dialog>
  </section>
</template>
