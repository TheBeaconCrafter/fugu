<script setup>
import { computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Icon from '@/components/ui/Icon.vue'
import { nodeDisplayName } from '@/utils/identity'
import { incompatibility, sharedEnvironments } from '@/utils/serverCreate'

// Step 2: the machine the server runs on and, when the template and the
// node share more than one, the environment (host or Docker).
const props = defineProps({
  nodes: { type: Array, default: () => [] },
  features: { type: Object, default: () => ({}) },
  template: { type: Object, required: true },
  node: { type: Number, default: null },
  env: { type: String, default: null }
})

const emit = defineEmits(['update:node', 'update:env'])
const { t } = useI18n()

function state(node) {
  const f = props.features[node.id]
  if (f === undefined) return 'loading'
  if (f === null) return 'offline'
  return 'online'
}

function reason(node) {
  const f = props.features[node.id]
  if (f === undefined) return null
  if (f === null) return t('servers.create.NodeOffline')
  const r = incompatibility(props.template, f)
  if (r === 'os') return t('servers.IncompatibleOs', { os: t('nodes.features.os.' + f.os) })
  if (r === 'arch') return t('servers.IncompatibleArch', { arch: t('nodes.features.arch.' + f.arch) })
  if (r === 'env') return t('servers.create.NoSharedEnvironment')
  return null
}

function systemLine(node) {
  const f = props.features[node.id]
  const parts = [node.publicHost + ':' + node.publicPort]
  if (f) {
    parts.push(t('nodes.features.os.' + f.os), t('nodes.features.arch.' + f.arch))
  }
  return parts.join(' · ')
}

const envs = computed(() => {
  const f = props.features[props.node]
  return f ? sharedEnvironments(props.template, f) : []
})

function choose(node) {
  if (state(node) !== 'online' || reason(node)) return
  emit('update:node', node.id)
  const shared = sharedEnvironments(props.template, props.features[node.id])
  if (shared.indexOf(props.env) === -1) emit('update:env', shared.indexOf('docker') !== -1 ? 'docker' : shared[0])
}
</script>

<template>
  <div class="create-step-body node-step">
    <div class="create-step-head">
      <div class="create-step-heading">
        <h2 class="create-step-title" v-text="t('servers.create.PickNode')" />
        <p class="create-step-desc" v-text="t('servers.create.PickNodeHint')" />
      </div>
    </div>

    <div class="node-choices" role="radiogroup" :aria-label="t('nodes.Node')">
      <button
        v-for="n in nodes"
        :key="n.id"
        type="button"
        role="radio"
        :aria-checked="node === n.id"
        :aria-disabled="state(n) !== 'online' || !!reason(n)"
        :class="['node-choice', node === n.id ? 'is-selected' : '', state(n) !== 'online' || reason(n) ? 'is-disabled' : '']"
        @click="choose(n)"
      >
        <span :class="['radio-mark', node === n.id ? 'is-on' : '']" aria-hidden="true" />
        <span class="node-choice-text">
          <span class="node-choice-name truncate" v-text="nodeDisplayName(n)" />
          <span class="node-choice-meta truncate" v-text="reason(n) || systemLine(n)" />
        </span>
        <span v-if="state(n) === 'loading'" class="badge badge-dot status-pill is-loading badge-unknown" v-text="t('nodes.Checking')" />
        <span v-else-if="state(n) === 'online'" class="badge badge-dot badge-success" v-text="t('common.Online')" />
        <span v-else class="badge badge-dot badge-error" v-text="t('common.Offline')" />
      </button>
      <p v-if="nodes.length === 0" class="create-empty"><icon name="node" />{{ t('nodes.NoNodes') }}</p>
    </div>

    <div v-if="envs.length > 1" class="create-field">
      <span id="env-label" class="create-field-label" v-text="t('servers.Environment')" />
      <div class="segmented" role="radiogroup" aria-labelledby="env-label">
        <button
          v-for="e in envs"
          :key="e"
          type="button"
          role="radio"
          :aria-checked="env === e"
          :class="['segment', env === e ? 'active' : '']"
          @click="emit('update:env', e)"
        >
          <span v-text="t('env.' + e + '.name')" />
        </button>
      </div>
      <p class="create-field-hint" v-text="env === 'docker' ? t('servers.create.DockerHint') : t('servers.create.HostHint')" />
    </div>
  </div>
</template>
