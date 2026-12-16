<script setup>
// Job dialog: one row per server with its status, a collapsible log, and
// roll back (all or chosen servers) once the job has finished.
import { computed, inject, onMounted, onUnmounted, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { active, poll } from '@/utils/network'
import { jobCounts, statusTone, undoable } from '@/utils/networkJobs'

const props = defineProps({ id: { type: Number, required: true } })
const emit = defineEmits(['close'])
const { net, edit, l, refresh, preview, fail } = inject('network')
const { t } = useI18n()
const job = ref(),
  dialog = ref(),
  selected = ref([]),
  choosing = ref(false),
  failed = ref(false)
onMounted(() => dialog.value.showModal())
const stop = poll(
  () => net.getJob(props.id),
  (j) => {
    job.value = j
    if (!active(j)) refresh()
    return active(j)
  },
  (e) => {
    failed.value = true
    fail(e)
  }
)
onUnmounted(stop)

const running = computed(() => job.value && active(job.value))
const canUndo = computed(() => !running.value && job.value?.steps?.some((s) => s.canUndo))
const counts = computed(() => jobCounts(job.value?.steps))
// POST /api/network/jobs/:id/finalize is not in the API yet; the button
// shows once the client has it
const canFinalize = computed(() => canUndo.value && typeof net.finalizeJob === 'function')

function change(kind) {
  const ids = choosing.value ? selected.value : []
  const title = l(kind === 'cancel' ? 'cancelJob' : kind === 'finalize' ? 'finalize' : 'rollback')
  const steps = kind === 'rollback' ? undoable(job.value.steps, ids).map((s) => s.name) : []
  preview(title, { job: props.id, steps }, async () => {
    const result =
      kind === 'cancel'
        ? await net.cancelJob(props.id)
        : kind === 'finalize'
          ? await net.finalizeJob(props.id)
          : await net.rollbackJob(props.id, ids)
    emit('close')
    return result
  })
}
</script>
<template>
  <dialog ref="dialog" class="nw-sheet nw-job" data-shot="job-dialog" @cancel="$emit('close')">
    <header>
      <div class="nw-job-title">
        <h2>{{ job?.summary || job?.action || '#' + id }}</h2>
        <p v-if="job" class="nw-meta">
          <span class="nw-badge" :class="statusTone(job.status)">{{ job.status }}</span>
          #{{ id }} · {{ job.done }} / {{ job.total }}
          <template v-if="counts.error"> · {{ t('network.failedCount', counts.error) }}</template>
        </p>
      </div>
      <button type="button" class="nw-close" :aria-label="l('close')" @click="$emit('close')"><Icon name="close" /></button>
    </header>
    <div class="nw-sheet-body">
      <p v-if="failed" class="nw-meta">{{ l('unavailable') }}</p>
      <progress v-if="running" class="nw-job-progress" :max="job.total || 1" :value="job.done" />
      <ul v-if="job" class="nw-job-steps">
        <li v-for="s in job.steps" :key="s.id">
          <div class="nw-job-step">
            <input
              v-if="choosing && s.canUndo"
              v-model="selected"
              type="checkbox"
              :value="s.id"
              :aria-label="t('network.rollbackStep', { name: s.name })"
            />
            <span class="nw-job-name nw-ellipsis">{{ s.name }}</span>
            <span class="nw-badge" :class="statusTone(s.status)">{{ s.status }}</span>
          </div>
          <p v-if="s.message" class="nw-job-message">{{ s.message }}</p>
          <details v-if="s.log" class="nw-disclosure nw-job-log">
            <summary>{{ l('logs') }}</summary>
            <pre>{{ s.log }}</pre>
          </details>
        </li>
      </ul>
    </div>
    <footer v-if="edit && job">
      <template v-if="running">
        <Btn @click="change('cancel')">{{ l('cancelJob') }}</Btn>
      </template>
      <template v-else-if="canUndo">
        <label class="nw-job-choose">
          <input v-model="choosing" type="checkbox" />
          {{ l('chooseServers') }}
        </label>
        <span class="nw-spacer" />
        <Btn :disabled="choosing && !selected.length" @click="change('rollback')">
          {{ choosing ? t('network.rollbackN', selected.length) : l('rollbackAll') }}
        </Btn>
        <Btn v-if="canFinalize" color="primary" @click="change('finalize')">{{ l('finalize') }}</Btn>
      </template>
      <template v-else>
        <span class="nw-spacer" />
        <Btn @click="$emit('close')">{{ l('close') }}</Btn>
      </template>
    </footer>
  </dialog>
</template>
<style scoped lang="scss">
.nw-job {
  width: min(640px, calc(100vw - 32px));
}
.nw-job-title {
  min-width: 0;
  flex: 1;
}
.nw-job-title h2 {
  margin: 0;
}
.nw-job-title p {
  display: flex;
  align-items: center;
  gap: 8px;
  margin: 4px 0 0;
}
.nw-job-progress {
  width: 100%;
  margin-bottom: 8px;
}
.nw-job-steps {
  list-style: none;
  margin: 0;
  padding: 0;
}
.nw-job-steps > li {
  padding: 10px 0;
}
.nw-job-steps > li + li {
  border-top: 1px solid var(--border);
}
.nw-job-step {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}
.nw-job-name {
  flex: 1;
  min-width: 0;
  color: var(--fg);
  font-weight: var(--weight-medium);
}
.nw-job-message {
  margin: 4px 0 0;
  font-size: var(--text-sm);
  color: var(--fg-muted);
  overflow-wrap: anywhere;
}
.nw-job-log {
  margin: 4px 0 0;
}
.nw-job-log > summary {
  padding: 2px 0 !important;
  font-size: var(--text-xs);
}
.nw-job-log pre {
  max-height: 240px;
  overflow: auto;
  margin: 6px 0 0;
  padding: 10px 12px;
  background: var(--surface-inset);
  border-radius: var(--radius-sm);
  font-size: var(--text-xs);
  white-space: pre-wrap;
  overflow-wrap: anywhere;
}
.nw-job-choose {
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: var(--text-sm);
  color: var(--fg-muted);
}
</style>
