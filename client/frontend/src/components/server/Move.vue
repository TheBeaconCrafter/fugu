<script setup>
// Fugu: move the server to another node (docs/features/server-move.md).
// Panel admins only: Admin.vue shows this card only with the global admin
// scope, and every /api/moves route checks it again.
import { computed, inject, onMounted, onUnmounted, ref, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Dropdown from '@/components/ui/Dropdown.vue'
import Icon from '@/components/ui/Icon.vue'
import Segmented from '@/components/ui/Segmented.vue'
import { formatDateTime, formatRelativeTime } from '@/utils/format'
import {
  MOVE_POLL_MS,
  activeMove,
  canForceRollback,
  copyPercent,
  formatBytes,
  formatDuration,
  moveActions,
  moveTargets,
  sourceStateKey,
  startValue
} from '@/utils/serverMove'

const props = defineProps({
  server: { type: Object, required: true }
})

const { t, locale } = useI18n()
const api = inject('api')
const toast = inject('toast')
const events = inject('events')

const nodes = ref([])
const nodeId = ref('')
const start = ref('auto')
const check = ref(null)
const checking = ref(false)
const moves = ref(null)
const busy = ref(false)
let timer = null

const currentNode = computed(() => props.server.node?.id ?? 0)
const targets = computed(() => moveTargets(nodes.value, currentNode.value).map((n) => ({ value: n.id, label: n.name })))
const active = computed(() => activeMove(moves.value))
const startOptions = computed(() => ['auto', 'yes', 'no'].map((value) => ({ value, label: t('servers.move.start.' + value) })))
const canMove = computed(() => !!check.value?.ready && check.value.target?.id === nodeId.value && !active.value && !busy.value)

async function load() {
  moves.value = await api.move.list({ serverId: props.server.id, limit: 20 })
  schedule()
}

function schedule() {
  clearTimeout(timer)
  if (active.value) timer = setTimeout(load, MOVE_POLL_MS)
}

watch(nodeId, () => {
  check.value = null
})

async function runCheck() {
  if (nodeId.value === '' || nodeId.value === null) return
  checking.value = true
  try {
    check.value = await api.move.check(props.server.id, nodeId.value)
  } finally {
    checking.value = false
  }
}

function confirmMove() {
  const target = targets.value.find((n) => n.value === nodeId.value)
  events.emit(
    'confirm',
    t('servers.move.Confirm', { name: props.server.name, node: target?.label || nodeId.value }),
    {
      text: t('servers.move.Move'),
      icon: 'node',
      color: 'primary',
      action: async () => {
        busy.value = true
        try {
          await api.move.start(props.server.id, nodeId.value, startValue(start.value))
          toast.success(t('servers.move.Started'))
          check.value = null
          await load()
        } finally {
          busy.value = false
        }
      }
    },
    { color: 'secondary' }
  )
}

function rollback(move, force = false) {
  events.emit(
    'confirm',
    t(force ? 'servers.move.ConfirmForce' : 'servers.move.ConfirmRollback', { from: move.targetNodeName, to: move.sourceNodeName }),
    {
      text: t(force ? 'servers.move.ForceRollback' : 'servers.move.Rollback'),
      icon: 'restore',
      color: force ? 'error' : 'primary',
      action: async () => {
        busy.value = true
        try {
          await api.move.rollback(move.id, { force })
          toast.success(t('servers.move.RollbackStarted'))
          await load()
        } catch (e) {
          if (!force && canForceRollback(e)) rollback(move, true)
        } finally {
          busy.value = false
        }
      }
    },
    { color: 'secondary' }
  )
}

function cleanup(move) {
  events.emit(
    'confirm',
    t('servers.move.ConfirmCleanup', { node: move.sourceNodeName }),
    {
      text: t('servers.move.Cleanup'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        busy.value = true
        try {
          await api.move.cleanup(move.id)
          toast.success(t('servers.move.CleanedUp'))
          await load()
        } finally {
          busy.value = false
        }
      }
    },
    { color: 'secondary' }
  )
}

const percent = (m) => copyPercent(m)
const relative = (d) => formatRelativeTime(d, locale.value)
const stateLabel = (m) => {
  const k = sourceStateKey(m)
  return k ? t('servers.move.state.' + k, { node: m.sourceNodeName }) : ''
}

onMounted(async () => {
  nodes.value = (await api.node.list()) || []
  await load()
})
onUnmounted(() => clearTimeout(timer))
</script>

<template>
  <section class="card server-move" data-shot="server-move">
    <div class="card-header">
      <div class="card-heading">
        <h2 class="card-title" v-text="t('servers.move.Title')" />
        <p class="card-subtitle" v-text="t('servers.move.Description')" />
      </div>
    </div>

    <div v-if="active" class="move-active" role="status">
      <icon name="loading" spin />
      <div class="move-active-text">
        <strong v-text="t(active.kind === 'rollback' ? 'servers.move.RollingBack' : 'servers.move.Moving', { from: active.sourceNodeName, to: active.targetNodeName })" />
        <span class="text-subtle">
          {{ active.step }}
          <template v-if="percent(active) !== null"> · {{ percent(active) }} % {{ t('servers.move.OfSize', { size: formatBytes(active.archiveSize) }) }}</template>
          <template v-if="active.backupsTotal"> · {{ t('servers.move.BackupsCopied', { n: active.backupsCopied, total: active.backupsTotal }) }}</template>
        </span>
        <progress v-if="percent(active) !== null" :value="percent(active)" max="100" />
      </div>
    </div>

    <form v-else class="move-form" @submit.prevent="runCheck">
      <dropdown v-model="nodeId" :options="targets" label-prop="label" :label="t('servers.move.TargetNode')" :disabled="!targets.length" />
      <div class="move-start">
        <span class="move-label" v-text="t('servers.move.StartAfter')" />
        <segmented v-model="start" :options="startOptions" />
      </div>
      <div class="move-buttons">
        <btn :disabled="nodeId === '' || checking" @click="runCheck"><icon :name="checking ? 'loading' : 'check'" :spin="checking" />{{ t('servers.move.Check') }}</btn>
        <btn color="primary" :disabled="!canMove" @click="confirmMove"><icon name="node" />{{ t('servers.move.Move') }}</btn>
      </div>
      <p v-if="!targets.length && nodes.length" class="text-subtle" v-text="t('servers.move.NoOtherNode')" />
    </form>

    <div v-if="check && !active" class="move-check" :class="{ ready: check.ready }">
      <p class="move-check-head">
        <icon :name="check.ready ? 'check' : 'close'" />
        {{ check.ready ? t('servers.move.Ready', { node: check.target.name }) : t('servers.move.NotReady') }}
      </p>
      <ul>
        <li v-for="p in check.problems" :key="'p' + p" class="problem" v-text="p" />
        <li v-for="w in check.warnings" :key="'w' + w" class="warning" v-text="w" />
        <li v-if="check.ready" v-text="t('servers.move.Copies', { n: check.backups })" />
        <li v-if="check.ready" v-text="t('servers.move.KeepsOld', { node: check.source.name })" />
      </ul>
    </div>

    <template v-if="moves && moves.length">
      <h3 class="move-history-title" v-text="t('servers.move.History')" />
      <ul class="item-list move-history">
        <li v-for="m in moves" :key="m.id" class="item-row">
          <div class="item-text">
            <span class="item-title">
              <span class="move-status" :class="m.status" v-text="t('servers.move.status.' + m.status)" />
              {{ t(m.kind === 'rollback' ? 'servers.move.RollbackLine' : 'servers.move.MoveLine', { id: m.id, from: m.sourceNodeName, to: m.targetNodeName }) }}
            </span>
            <span class="item-sub text-subtle">
              <span :title="formatDateTime(m.startedAt, locale)" v-text="relative(m.startedAt)" />
              <template v-if="m.durationMs"> · {{ formatDuration(m.durationMs) }}</template>
              <template v-if="m.archiveSize"> · {{ formatBytes(m.archiveSize) }}</template>
              <template v-if="stateLabel(m)"> · {{ stateLabel(m) }}</template>
            </span>
            <span v-if="m.error" class="item-sub move-error" v-text="m.error" />
            <span v-for="w in m.warnings" :key="w" class="item-sub text-subtle" v-text="w" />
            <details v-if="m.log.length" class="move-log">
              <summary v-text="t('servers.move.Log')" />
              <pre v-text="m.log.join('\n')" />
            </details>
          </div>
          <div class="item-actions">
            <btn v-if="moveActions(m).rollback" :disabled="busy || !!active" @click="rollback(m)"><icon name="restore" />{{ t('servers.move.Rollback') }}</btn>
            <btn v-if="moveActions(m).cleanup" variant="icon" class="danger" :tooltip="t('servers.move.Cleanup')" :aria-label="t('servers.move.Cleanup')" :disabled="busy || !!active" @click="cleanup(m)"><icon name="remove" /></btn>
          </div>
        </li>
      </ul>
    </template>
  </section>
</template>

<style scoped lang="scss">
.server-move {
  .move-form {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: var(--space-3);
    > :first-child {
      flex: 1 1 14rem;
      min-width: 0;
    }
  }
  .move-start {
    display: flex;
    flex-direction: column;
    gap: var(--space-1);
  }
  .move-label {
    font-size: var(--text-sm);
    color: var(--fg-subtle);
  }
  .move-buttons {
    display: flex;
    gap: var(--space-2);
    .button {
      width: auto;
      margin: 0;
    }
  }
  .move-active {
    display: flex;
    gap: var(--space-3);
    align-items: flex-start;
    .move-active-text {
      display: flex;
      flex-direction: column;
      gap: var(--space-1);
      flex: 1;
      min-width: 0;
    }
    progress {
      width: 100%;
    }
  }
  .move-check {
    margin-top: var(--space-3);
    padding: var(--space-3);
    border: 1px solid var(--border);
    border-radius: var(--radius);
    .move-check-head {
      margin: 0 0 var(--space-2);
      font-weight: 600;
    }
    ul {
      margin: 0;
      padding-left: var(--space-4);
    }
    .problem {
      color: var(--error);
    }
    .warning {
      color: var(--warning);
    }
  }
  .move-history-title {
    margin: var(--space-4) 0 var(--space-2);
    font-size: var(--text-sm);
    color: var(--fg-subtle);
  }
  .move-status {
    font-size: var(--text-xs);
    margin-right: var(--space-2);
    padding: 0 var(--space-2);
    border-radius: var(--radius);
    border: 1px solid var(--border);
    &.success {
      color: var(--success);
    }
    &.failed {
      color: var(--error);
    }
  }
  .move-error {
    color: var(--error);
  }
  .move-log pre {
    max-height: 16rem;
    overflow: auto;
    font-size: var(--text-xs);
    white-space: pre-wrap;
  }
}
</style>
