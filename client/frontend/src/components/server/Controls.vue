<script setup>
import { ref, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'

const { t } = useI18n()

const props = defineProps({
  server: { type: Object, required: true },
  // current run state, used to emphasise the relevant action
  status: { type: String, default: () => null }
})

const menuOpen = ref(false)
const restartDisabled = ref(false)
const busy = ref('')

const can = computed(() => ({
  start: props.server.hasScope('server.start'),
  stop: props.server.hasScope('server.stop'),
  restart: props.server.hasScope('server.start') && props.server.hasScope('server.stop'),
  kill: props.server.hasScope('server.kill'),
  install: props.server.hasScope('server.install')
}))

const hasMenu = computed(() => can.value.kill || can.value.install)

async function run(name, fn) {
  busy.value = name
  menuOpen.value = false
  try {
    await fn()
  } finally {
    busy.value = ''
  }
}

function start() { if (can.value.start) run('start', () => props.server.start()) }
function stop() { if (can.value.stop) run('stop', () => props.server.stop()) }
function kill() { if (can.value.kill) run('kill', () => props.server.kill()) }
function install() { if (can.value.install) run('install', () => props.server.install()) }

function restart() {
  if (!can.value.restart || restartDisabled.value) return
  run('restart', () => props.server.restart())
  restartDisabled.value = true
  setTimeout(() => restartDisabled.value = false, 3000)
}

const hotkeys = {
  'r r': restart,
  'r s': stop,
  'r k': kill,
  'r i': install
}

function onHotkey(keys) {
  if (hotkeys[keys]) hotkeys[keys]()
}

function hideMenu() {
  menuOpen.value = false
}
</script>

<template>
  <div v-hotkey="Object.keys(hotkeys)" class="server-controls power-controls" role="group" :aria-label="t('servers.PowerControls')" @hotkey="onHotkey">
    <btn v-if="can.start" class="start" :color="status === 'offline' ? 'primary' : 'neutral'" :disabled="status === 'online' || status === 'installing' || busy === 'start'" @click="start()">
      <icon :name="busy === 'start' ? 'loading' : 'play'" :spin="busy === 'start'" />
      <span class="text">{{ t('servers.Start') }}</span>
    </btn>
    <btn v-if="can.restart" class="restart" :disabled="restartDisabled || status === 'installing'" @click="restart()">
      <icon name="restart" />
      <span class="text">{{ t('servers.Restart') }}</span>
    </btn>
    <btn v-if="can.stop" class="stop" color="error" :disabled="status === 'offline' || busy === 'stop'" @click="stop()">
      <icon :name="busy === 'stop' ? 'loading' : 'stop'" :spin="busy === 'stop'" />
      <span class="text">{{ t('servers.Stop') }}</span>
    </btn>
    <div v-if="hasMenu" v-click-outside="hideMenu" class="power-menu">
      <btn variant="icon" class="menu" :aria-expanded="menuOpen" :aria-label="t('servers.MoreActions')" :tooltip="t('servers.MoreActions')" @click="menuOpen = !menuOpen">
        <icon name="menu" />
      </btn>
      <div v-if="menuOpen" class="power-menu-list" role="menu">
        <button v-if="can.kill" type="button" role="menuitem" class="power-menu-item kill" @click="kill()">
          <icon name="kill" /><span>{{ t('servers.Kill') }}</span>
        </button>
        <button v-if="can.install" type="button" role="menuitem" class="power-menu-item install" @click="install()">
          <icon name="install" /><span>{{ t('servers.Install') }}</span>
        </button>
      </div>
    </div>
  </div>
</template>
