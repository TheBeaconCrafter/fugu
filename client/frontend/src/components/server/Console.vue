<script setup>
import { ref, computed, inject, onMounted, onUnmounted, nextTick } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { CommandHistory, ConsoleBuffer, isScrolledToBottom } from '@/utils/console'
import { createFrameBatcher } from '@/utils/timing'

import ConsoleWorker from '@/utils/consoleWorker.js?worker&inline'

const props = defineProps({
  server: { type: Object, required: true }
})

const { t } = useI18n()
const config = inject('config')
const panelName = config.branding.name
// font size, line wrapping and scrollback from the account preferences
const preferences = inject('preferences', null)
const consolePrefs = computed(() => preferences ? preferences.state.console : { fontSize: 'md', wrap: true, scrollback: 2000 })

const canRead = props.server.hasScope('server.console')
const canSend = props.server.hasScope('server.console.send')

// The output is rendered straight into the DOM instead of through Vue
// reactivity: a busy server prints thousands of lines and diffing them as
// vnodes would be far slower. Lines are capped (ConsoleBuffer) and worker
// results are applied at most once per animation frame (createFrameBatcher).
const output = ref(null)
const input = ref(null)
const command = ref('')
const following = ref(true)
const unseen = ref(0)
const empty = ref(true)
const buffer = new ConsoleBuffer(consolePrefs.value.scrollback)
const historyKey = `fugu.console.history.${props.server.id}`
const history = new CommandHistory(100)
try {
  const saved = JSON.parse(sessionStorage.getItem(historyKey) || '[]')
  if (Array.isArray(saved)) saved.forEach(c => history.push(c))
} catch {
  // ignore broken session storage
}

let worker = null
let lastMessageTime = 0
let unbindEvent = null
let task = null

const batcher = createFrameBatcher(render)

function render(batches) {
  const el = output.value
  if (!el) return
  const patch = buffer.apply(batches.flat())
  if (patch.reset) {
    el.replaceChildren()
  } else {
    for (let i = 0; i < patch.removed && el.firstElementChild; i++) el.firstElementChild.remove()
    if (patch.updateLast !== null && el.lastElementChild) el.lastElementChild.innerHTML = patch.updateLast
  }
  if (patch.appended.length > 0) {
    const fragment = document.createDocumentFragment()
    for (const html of patch.appended) {
      const line = document.createElement('div')
      line.className = 'console-line'
      line.innerHTML = html
      fragment.appendChild(line)
    }
    el.appendChild(fragment)
  }
  empty.value = buffer.length === 0
  if (following.value) {
    el.scrollTop = el.scrollHeight
  } else {
    unseen.value += patch.appended.length
  }
}

// Only an upward scroll by the reader pauses following. Lines that get laid
// out late (content-visibility) grow scrollHeight without moving scrollTop,
// which must not count as "the reader scrolled away".
let lastScrollTop = 0
function onScroll() {
  const el = output.value
  if (!el) return
  const atBottom = isScrolledToBottom(el)
  if (atBottom) {
    following.value = true
    unseen.value = 0
  } else if (el.scrollTop < lastScrollTop) {
    following.value = false
  } else if (following.value) {
    el.scrollTop = el.scrollHeight
  }
  lastScrollTop = el.scrollTop
}

function scrollToBottom() {
  following.value = true
  unseen.value = 0
  if (output.value) output.value.scrollTop = output.value.scrollHeight
}

function onMessage(e) {
  if (!e) return
  lastMessageTime = 'epoch' in e ? e.epoch : Date.now()
  worker.postMessage({ ...e, panelName })
}

function clearConsole() {
  batcher.cancel()
  buffer.clear()
  if (output.value) output.value.replaceChildren()
  empty.value = true
  unseen.value = 0
}

function sendCommand() {
  if (!canSend || command.value === '') return
  history.push(command.value)
  try {
    sessionStorage.setItem(historyKey, JSON.stringify(history.entries))
  } catch {
    // storage full or disabled, history just won't survive reloads
  }
  props.server.sendCommand(command.value)
  command.value = ''
  scrollToBottom()
}

function previousCommand() {
  const c = history.previous(command.value)
  if (c !== null) command.value = c
}

function nextCommand() {
  const c = history.next()
  if (c !== null) command.value = c
}

function focusInput() {
  if (input.value) input.value.focus()
}

onMounted(async () => {
  if (!canRead) return
  worker = new ConsoleWorker()
  worker.addEventListener('message', e => batcher.push(e.data))
  unbindEvent = props.server.on('console', onMessage)
  onMessage(await props.server.getConsole())
  task = props.server.startTask(async () => {
    if (props.server.needsPolling()) onMessage(await props.server.getConsole(lastMessageTime))
  }, 5000)
  nextTick(scrollToBottom)
})

onUnmounted(() => {
  if (unbindEvent) unbindEvent()
  if (task) props.server.stopTask(task)
  batcher.cancel()
  if (worker) worker.terminate()
})
</script>

<template>
  <section :class="['console-card', 'console-size-' + consolePrefs.fontSize, consolePrefs.wrap ? '' : 'console-nowrap']">
    <div class="console-toolbar">
      <h2 class="sr-only" v-text="t('servers.Console')" />
      <span :class="['console-follow', following ? 'is-following' : '']" v-text="following ? t('servers.ConsoleLive') : t('servers.ConsolePaused')" />
      <span class="console-spacer" />
      <btn v-if="canRead" v-hotkey="'c x'" variant="icon" class="clear-console" :tooltip="t('servers.ClearConsole')" :aria-label="t('servers.ClearConsole')" @click="clearConsole()"><icon name="clear-console" /></btn>
    </div>
    <div v-if="canRead" class="console-viewport" dir="ltr">
      <div ref="output" class="console console-output" role="log" :aria-label="t('servers.Console')" tabindex="0" @scroll.passive="onScroll" />
      <div v-if="empty" class="console-empty" v-text="t('servers.ConsoleEmpty')" />
      <button v-if="!following" type="button" class="console-jump" @click="scrollToBottom()">
        <icon name="scroll-bottom" />
        <span v-text="unseen > 0 ? t('servers.NewLines', { n: unseen }, unseen) : t('servers.ScrollToBottom')" />
      </button>
    </div>
    <form v-if="canSend" class="console-command" dir="ltr" @submit.prevent="sendCommand()">
      <span class="console-prompt" aria-hidden="true">&gt;</span>
      <label class="sr-only" for="console-command-input" v-text="t('servers.Command')" />
      <input
        id="console-command-input"
        ref="input"
        v-model="command"
        v-hotkey="'c c'"
        class="console-input"
        type="text"
        autocomplete="off"
        autocapitalize="off"
        spellcheck="false"
        :placeholder="t('servers.CommandPlaceholder')"
        @hotkey="focusInput()"
        @keydown.up.prevent="previousCommand()"
        @keydown.down.prevent="nextCommand()"
      />
      <btn variant="icon" class="send" :disabled="command === ''" :tooltip="t('servers.Send')" :aria-label="t('servers.Send')" @click="sendCommand()"><icon name="send" /></btn>
    </form>
  </section>
</template>
