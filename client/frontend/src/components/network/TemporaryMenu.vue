<script setup>
// The countdown of a temporary server ("goes in 8 min", "when empty for
// 10 min") as a small button with its actions: extend, change, pause or
// re-arm, share access, make permanent and tear down now (the last two are
// confirmed).
import { computed, inject, nextTick, ref } from 'vue'
import { useI18n } from 'vue-i18n'
import ContextMenu from '@/components/ui/ContextMenu.vue'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import TextField from '@/components/ui/TextField.vue'
import LifetimeField from './LifetimeField.vue'
import { EXTEND, changeRequest, choiceFromState, countdown, durationText, temporaryActions, temporaryValid } from '@/utils/networkTemporary'
import { SHARE_DURATIONS, SHARE_ROLES, shareRequest } from '@/utils/networkShare'

const props = defineProps({
  member: { type: Object, required: true },
  // re-rendered by the parent's clock so the countdown moves
  now: { type: Number, default: () => Date.now() }
})
const { api, net, l, edit, has, refresh, openJob } = inject('network')
const { t, locale } = useI18n()
const toast = inject('toast', null)
const can = edit && has('network.servers.create')
// sharing goes through the server user API, which checks the server's own permissions
const canShare = edit || has('server.users.edit')

const state = computed(() => props.member.temporary)
const left = computed(() => countdown(props.member, props.now))
const text = computed(() => {
  const c = left.value
  if (!c) return ''
  if (c.kind === 'tearing') return l('tearingDown')
  if (c.kind === 'paused') return l('teardownPaused')
  if (c.kind === 'empty') return t('network.whenEmptyFor', { time: durationText(c.minutes, locale.value) })
  return c.minutes < 1 ? l('goesNow') : t('network.goesIn', { time: durationText(c.minutes, locale.value) })
})
const title = computed(() => {
  const s = state.value || {}
  const parts = []
  if (s.expiresAt) parts.push(t('network.lifetimeEnds', { when: new Date(s.expiresAt).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }) }))
  if (s.emptyMinutes) parts.push(t('network.whenEmptyFor', { time: durationText(s.emptyMinutes, locale.value) }))
  return parts.join(' · ')
})

const dialog = ref(),
  mode = ref(''),
  extend = ref(60),
  choice = ref({ preset: '', minutes: '', emptyMinutes: '' }),
  share = ref({ email: '', role: 'play', duration: 'teardown' }),
  busy = ref(false),
  error = ref('')
function show(m) {
  mode.value = m
  error.value = ''
  if (m === 'change' || m === 'rearm-values') choice.value = choiceFromState(state.value)
  if (m === 'share') share.value = { email: '', role: 'play', duration: 'teardown' }
  nextTick(() => dialog.value?.showModal())
}
async function call(fn, close = true) {
  busy.value = true
  error.value = ''
  try {
    const res = await fn()
    if (close) dialog.value?.close()
    refresh()
    return res
  } catch (e) {
    error.value = e.msg || e.message || l('failed')
    throw e
  } finally {
    busy.value = false
  }
}
const id = () => props.member.serverId
async function rearm() {
  try {
    await call(() => net.resumeTemporary(id()), false)
  } catch (e) {
    // a server made permanent, or whose lifetime ended while paused, needs values
    if (e.status === 400 || e.code === 'ErrInvalidRequest') show('rearm-values')
  }
}
const actions = computed(() => {
  const list = can ? temporaryActions(state.value) : []
  if (canShare && !state.value?.tearingDown) list.splice(Math.max(0, list.indexOf('permanent')), 0, 'share')
  return list.map((a) => ({
    label: l('temporaryAction.' + a),
    icon: { extend: 'plus', change: 'edit', pause: 'cancel', rearm: 'play', share: 'user-add', permanent: 'lock', teardown: 'remove' }[a],
    class: a === 'teardown' ? 'danger' : '',
    action: () => (a === 'pause' ? call(() => net.cancelTemporary(id(), false)).catch(() => {}) : a === 'rearm' ? rearm() : show(a))
  }))
})
const shareBody = computed(() => shareRequest(share.value, { expiresAt: state.value?.expiresAt }))
async function submitShare() {
  const body = shareBody.value
  if (!body) return
  await call(() => api.server.updateUser(id(), body)).then(
    () => toast?.success(t('network.shared', { email: body.email, name: props.member.name })),
    () => {}
  )
}
async function submit() {
  const m = mode.value
  if (m === 'share') return submitShare()
  const run =
    m === 'extend'
      ? () => net.updateTemporary(id(), { extendMinutes: extend.value })
      : m === 'change'
        ? () => net.updateTemporary(id(), changeRequest(choice.value))
        : m === 'rearm-values'
          ? () => net.resumeTemporary(id(), changeRequest(choice.value))
          : m === 'permanent'
            ? () => net.cancelTemporary(id(), true)
            : () => net.teardownTemporary(id())
  const res = await call(run).catch(() => null)
  if (m === 'teardown' && res?.id) openJob(res.id)
}
const ready = computed(
  () =>
    !busy.value &&
    (['change', 'rearm-values'].includes(mode.value) ? temporaryValid(choice.value) : mode.value === 'share' ? !!shareBody.value : true)
)
</script>
<template>
  <span class="nw-temp" @click.stop>
    <ContextMenu v-if="actions.length" :title="member.name" :actions="actions" menu-class="nw-temp-menu">
      <template #activator="menu">
        <button
          type="button"
          class="nw-badge nw-temp-btn"
          :class="{ warn: left?.kind === 'at' && left.minutes <= 10, muted: left?.kind === 'paused' }"
          :title="title"
          :aria-label="member.name + ': ' + text"
          data-shot="temporary-menu"
          @click.stop="menu.onClick"
        >
          <Icon name="step-wait" />{{ text }}
        </button>
      </template>
    </ContextMenu>
    <span v-else class="nw-badge" :title="title"><Icon name="step-wait" />{{ text }}</span>

    <dialog v-if="mode" ref="dialog" class="nw-sheet nw-temp-dialog" data-shot="temporary-dialog" @close="mode = ''">
      <header>
        <div>
          <h2>{{ t('network.temporaryTitle.' + mode, { name: member.name }) }}</h2>
          <p class="nw-meta">{{ text }}<template v-if="title"> · {{ title }}</template></p>
        </div>
        <button type="button" class="nw-close" :aria-label="l('close')" @click="dialog.close()"><Icon name="close" /></button>
      </header>
      <div class="nw-sheet-body">
        <div v-if="mode === 'extend'" class="nw-temp-extend" role="radiogroup" :aria-label="l('temporaryAction.extend')">
          <button v-for="m in EXTEND" :key="m" type="button" class="nw-toggle-chip" role="radio" :aria-checked="extend === m" :aria-pressed="extend === m" @click="extend = m">
            + {{ durationText(m, locale) }}
          </button>
        </div>
        <p v-if="mode === 'extend' && !state?.expiresAt" class="nw-meta">{{ l('extendStartsNow') }}</p>
        <LifetimeField v-if="mode === 'change' || mode === 'rearm-values'" v-model="choice" />
        <form v-if="mode === 'share'" class="nw-share" @submit.prevent="submit">
          <text-field v-model="share.email" type="email" icon="email" :label="l('shareEmail')" autofocus />
          <div class="nw-share-group" role="radiogroup" :aria-label="l('shareRole')">
            <span class="nw-share-label">{{ l('shareRole') }}</span>
            <button v-for="r in Object.keys(SHARE_ROLES)" :key="r" type="button" class="nw-toggle-chip" role="radio" :aria-checked="share.role === r" :aria-pressed="share.role === r" @click="share.role = r">
              {{ l('shareRoles.' + r) }}
            </button>
          </div>
          <p class="nw-meta nw-share-hint">{{ l('shareRoleHint.' + share.role) }}</p>
          <div class="nw-share-group" role="radiogroup" :aria-label="l('shareFor')">
            <span class="nw-share-label">{{ l('shareFor') }}</span>
            <button v-for="d in SHARE_DURATIONS" :key="d" type="button" class="nw-toggle-chip" role="radio" :aria-checked="share.duration === d" :aria-pressed="share.duration === d" @click="share.duration = d">
              {{ l('shareDurations.' + d) }}
            </button>
          </div>
          <p class="nw-meta nw-share-hint">{{ l('shareHint') }}</p>
        </form>
        <p v-if="mode === 'permanent'">{{ l('permanentBody') }}</p>
        <p v-if="mode === 'teardown'">{{ t('network.teardownBody', { name: member.name }) }}</p>
        <p v-if="error" class="nw-temp-error" role="alert">{{ error }}</p>
      </div>
      <footer>
        <span class="nw-spacer" />
        <Btn @click="dialog.close()">{{ l('cancel') }}</Btn>
        <Btn :color="mode === 'teardown' ? 'error' : 'primary'" :disabled="!ready" @click="submit">{{ l('temporaryConfirm.' + mode) }}</Btn>
      </footer>
    </dialog>
  </span>
</template>
<style scoped lang="scss">
.nw-temp {
  display: inline-flex;
  min-width: 0;
}
.nw-temp-btn {
  cursor: pointer;
}
.nw-temp :deep(.icon) {
  font-size: 13px;
}
.nw-badge.muted {
  color: var(--fg-subtle);
}
.nw-temp-dialog {
  width: min(520px, 96vw) !important;
}
.nw-temp-extend {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.nw-share {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.nw-share-group {
  display: flex;
  flex-wrap: wrap;
  align-items: center;
  gap: 8px;
}
.nw-share-label {
  min-width: 5.5rem;
  color: var(--fg-muted);
  font-size: var(--text-sm);
}
.nw-share-hint {
  margin: -4px 0 0;
}
.nw-temp-error {
  color: var(--error);
  margin: 0;
}
</style>
