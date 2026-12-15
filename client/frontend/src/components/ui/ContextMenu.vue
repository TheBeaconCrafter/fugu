<script setup>
import { getCurrentInstance, onMounted, onUnmounted, ref, nextTick } from 'vue'
import Icon from '@/components/ui/Icon.vue'
import { menuPosition, pointRect } from '@/utils/contextMenu'

const props = defineProps({
  actions: { type: Array, required: true },
  title: { type: String, required: true },
  // extra class for the menu; it is teleported to #root, so styles
  // scoped under the page's markup no longer reach it
  menuClass: { type: String, default: () => '' },
  // css selector of the ancestor that opens the menu on right click
  // (default: the component's parent element)
  contextTarget: { type: String, default: () => '' }
})

const source = ref(null)
const style = ref({})
const placement = ref('bottom')
const menu = ref(null)
let contextEl = null

function canOpen() {
  return Array.isArray(props.actions) && props.actions.length !== 0
}

// what the menu is attached to: an element and, for right clicks, the
// pointer position relative to it, so the menu follows when the page scrolls
let anchorEl = null
let anchorPoint = null
let align = 'start'

function onClick(event) {
  if (!canOpen()) return
  if (source.value !== null) {
    close()
    return
  }
  anchorEl = event.currentTarget || event.target
  anchorPoint = null
  align = 'end'
  open('activator')
}

function onContext(event) {
  if (!canOpen()) return
  event.preventDefault()
  anchorEl = event.currentTarget
  const r = anchorEl.getBoundingClientRect()
  anchorPoint = { x: event.clientX - r.left, y: event.clientY - r.top }
  align = 'start'
  open(event.pointerType || 'mouse')
}

function anchorRect() {
  if (!anchorEl || !anchorEl.isConnected) return null
  const r = anchorEl.getBoundingClientRect()
  return anchorPoint ? pointRect(r.left + anchorPoint.x, r.top + anchorPoint.y) : r
}

function place() {
  const anchor = anchorRect()
  if (!menu.value || !anchor) {
    close()
    return
  }
  const pos = menuPosition(
    anchor,
    { width: menu.value.offsetWidth, height: menu.value.offsetHeight },
    { width: document.documentElement.clientWidth, height: window.innerHeight },
    { align }
  )
  placement.value = pos.placement
  style.value = { '--menu-x': `${pos.left}px`, '--menu-y': `${pos.top}px` }
}

function open(src) {
  source.value = src
  // render hidden first so the menu can be measured
  style.value = { visibility: 'hidden', '--menu-x': '0px', '--menu-y': '0px' }
  nextTick(() => {
    place()
    if (!menu.value) return
    const first = menu.value.querySelector('.context-action a')
    if (first && src === 'activator') first.focus({ preventScroll: true })
  })
}

function click(action) {
  action.action()
  close()
}

function close() {
  source.value = null
  anchorEl = null
}

function onScroll(event) {
  if (source.value === null) return
  if (event && event.target instanceof Node && menu.value && menu.value.contains(event.target)) return
  place()
}

onMounted(() => {
  const el = getCurrentInstance().vnode.el
  contextEl = (props.contextTarget && el.parentElement && el.parentElement.closest(props.contextTarget)) || el.parentNode
  contextEl.addEventListener('contextmenu', onContext)
  window.addEventListener('scroll', onScroll, true)
  window.addEventListener('resize', onScroll)
})

onUnmounted(() => {
  if (contextEl) contextEl.removeEventListener('contextmenu', onContext)
  window.removeEventListener('scroll', onScroll, true)
  window.removeEventListener('resize', onScroll)
})

defineExpose({ close })
</script>

<template>
  <slot name="activator" :can-open="canOpen()" :on-click="onClick" :is-open="source !== null" />
  <teleport to="#root">
    <div v-if="source !== null" class="context-menu-wrapper">
      <ul ref="menu" v-click-outside.stop="close" v-hotkey="'Escape'" role="menu" :class="['context-menu', `source-${source}`, menuClass]" :style="style" :data-placement="placement" @hotkey="close()" @click.stop @contextmenu.stop.prevent>
        <slot name="title">
          <li class="context-title" v-text="title" />
        </slot>
        <slot v-for="action, index in actions" :key="index" name="action" :action="{...action, action: () => click(action)}">
          <li :class="['context-action', action.class || '']" role="none">
            <a v-hotkey="action.hotkey" role="menuitem" tabindex="0" @click.stop="click(action)" @keydown.enter.stop="click(action)">
              <icon v-if="action.icon" :name="action.icon" />
              <span class="label" v-text="action.label" />
            </a>
          </li>
        </slot>
      </ul>
    </div>
  </teleport>
</template>
