<script>
import { ref, onMounted, onUnmounted, onUpdated, provide, nextTick, watch, Fragment } from 'vue'
import { useRoute, useRouter } from 'vue-router'
import Icon from './Icon.vue'

export default {
  components: {
    Icon
  },
  props: {
    anchors: { type: Boolean, default: () => false }
  },
  emits: ['tabChanged'],
  setup(props, { slots, emit }) {
    const tabButtons = ref(null)
    const needsLeftScroller = ref(false)
    const needsRightScroller = ref(false)

    const tabs = ref([])
    const activeKey = ref('')
    provide('activeKey', activeKey)

    // anchored tabs are driven by the route hash, so other parts of the app
    // (the contextual sidebar) can switch them with a plain router link
    const route = props.anchors ? useRoute() : null
    const router = props.anchors ? useRouter() : null
    const ownPath = route ? route.path : null

    // a location hash naming a tab that is not there yet (Fugu: the Software tab appears once the server's
    // status is known); it is opened when it appears unless another tab was picked in the meantime
    let pendingKey = ''

    function setActive(key, fromRoute = false) {
      activeKey.value = key
      if (!fromRoute) pendingKey = ''

      if (props.anchors && !fromRoute && route.hash !== '#' + key) {
        router.replace({ path: route.path, query: route.query, hash: '#' + key })
      }

      // deferring emit to next tick to ensure the tab content has changed
      nextTick(() => {
        emit('tabChanged', key)
        revealActive()
      })
    }

    function onResizeOrScroll() {
      if (!tabButtons.value) return
      if (tabButtons.value.scrollWidth > tabButtons.value.offsetWidth) {
        needsLeftScroller.value = tabButtons.value.scrollLeft > 5
        const leftMax = tabButtons.value.scrollWidth - tabButtons.value.offsetWidth
        needsRightScroller.value = (leftMax - tabButtons.value.scrollLeft) > 5
      }
    }

    // keep the active tab visible when the bar scrolls sideways (phones),
    // e.g. after the section was picked from the navigation drawer
    function revealActive() {
      const bar = tabButtons.value
      if (!bar || bar.scrollWidth <= bar.clientWidth) return
      const el = bar.querySelector('.tab-button.active')
      if (!el) return
      const left = el.offsetLeft - bar.offsetLeft
      if (left < bar.scrollLeft) bar.scrollLeft = left - 16
      else if (left + el.offsetWidth > bar.scrollLeft + bar.clientWidth) bar.scrollLeft = left + el.offsetWidth - bar.clientWidth + 16
    }

    function scroll(dir) {
      const dist = (tabButtons.value.offsetWidth / 2)
      tabButtons.value.scrollTo({
        behavior: 'smooth',
        left: tabButtons.value.scrollLeft + (dir === 'right' ? dist : dist * -1)
      })
    }

    if (route) {
      watch(() => route.hash, hash => {
        if (route.path !== ownPath || !hash) return
        const tab = tabs.value.find(e => e.key === hash.substring(1))
        if (tab && tab.key !== activeKey.value) setActive(tab.key, true)
      })
    }

    // reads the tab list from the slot; tabs behind a v-if that turns true later are picked up in onUpdated
    function scan() {
      // v-for renders the tabs inside a fragment: look into it
      const flatten = nodes => nodes.flatMap(n => (n && n.type === Fragment && Array.isArray(n.children)) ? flatten(n.children) : [n])
      const next = flatten(slots.default ? slots.default() : [])
        .filter(e => e && e.props && e.props.title)
        .map(e => {
          return {
            key: e.props.id || e.props.title.toLowerCase().replace(/ /g, '-'),
            title: e.props.title,
            icon: e.props.icon,
            hotkey: e.props.hotkey
          }
        })
      const same = next.length === tabs.value.length &&
        next.every((tab, i) => tab.key === tabs.value[i].key && tab.title === tabs.value[i].title && tab.icon === tabs.value[i].icon)
      if (!same) tabs.value = next
      return !same
    }

    onUpdated(() => {
      if (!scan()) return
      if (pendingKey && tabs.value.find(e => e.key === pendingKey)) {
        const key = pendingKey
        pendingKey = ''
        setActive(key)
      } else if (activeKey.value && !tabs.value.find(e => e.key === activeKey.value) && tabs.value.length > 0) {
        setActive(tabs.value[0].key)
      }
      nextTick(onResizeOrScroll)
    })

    // the element is kept here because template refs are already cleared
    // when onUnmounted runs
    let buttonsEl = null

    onMounted(() => {
      window.addEventListener('resize', onResizeOrScroll)
      nextTick(() => {
        buttonsEl = tabButtons.value
        if (!buttonsEl) return
        buttonsEl.addEventListener('scroll', onResizeOrScroll)
        onResizeOrScroll()
      })

      scan()

      if (props.anchors && tabs.value.length > 0 && location.hash) {
        const key = location.hash.substring(1)
        if (tabs.value.find(e => e.key === key)) setActive(key)
        else pendingKey = key
      }

      if (tabs.value.length > 0 && !activeKey.value) {
        // keep the hash while a tab it names may still appear
        setActive(tabs.value[0].key, !!pendingKey)
      }
    })

    onUnmounted(() => {
      window.removeEventListener('resize', onResizeOrScroll)
      if (buttonsEl) buttonsEl.removeEventListener('scroll', onResizeOrScroll)
    })

    return { tabButtons, needsLeftScroller, needsRightScroller, tabs, activeKey, setActive, scroll }
  }
}
</script>

<template>
  <div class="tabs">
    <div v-if="needsLeftScroller" class="scroll-left" @click="scroll('left')" />
    <div v-if="needsRightScroller" class="scroll-right" @click="scroll('right')" />
    <div ref="tabButtons" class="tab-buttons">
      <div
        v-for="tab in tabs"
        :key="tab.key"
        v-hotkey="tab.hotkey"
        :class="['tab-button', tab.key === activeKey ? 'active' : 'inactive', tab.icon ? 'has-icon' : '']"
        @click="setActive(tab.key)"
      >
        <icon v-if="tab.icon" :name="tab.icon" />
        <span class="title" v-text="tab.title" />
      </div>
    </div>
    <slot />
  </div>
</template>
