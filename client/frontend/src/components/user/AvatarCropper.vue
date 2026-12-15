<script setup>
import { ref, computed, watch, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { centeredOffset, clampOffset, coverScale, encodeWithinLimit, sourceRect, zoomOffset } from '@/utils/avatar'

// Square crop of a picture for the profile: drag (or arrow keys) to move,
// slider / wheel / +- to zoom. Emits `done` with a small data URL.
const props = defineProps({
  modelValue: { type: Boolean, required: true },
  file: { type: Object, default: () => null }
})
const emit = defineEmits(['update:modelValue', 'done'])

const { t } = useI18n()
const VIEW = 240
const MAX_ZOOM = 4

const url = ref('')
const img = ref(null)
const natural = ref({ w: 0, h: 0 })
const zoom = ref(1)
const offset = ref({ x: 0, y: 0 })
const failed = ref(false)
const busy = ref(false)
let drag = null

const base = computed(() => coverScale(natural.value.w, natural.value.h, VIEW))
const scale = computed(() => base.value * zoom.value)
const imgStyle = computed(() => ({
  width: natural.value.w * scale.value + 'px',
  height: natural.value.h * scale.value + 'px',
  transform: `translate(${offset.value.x}px, ${offset.value.y}px)`
}))

watch(() => props.file, file => {
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = file ? URL.createObjectURL(file) : ''
  failed.value = false
  natural.value = { w: 0, h: 0 }
}, { immediate: true })

onUnmounted(() => {
  if (url.value) URL.revokeObjectURL(url.value)
})

function onLoad(e) {
  natural.value = { w: e.target.naturalWidth, h: e.target.naturalHeight }
  zoom.value = 1
  offset.value = centeredOffset(natural.value.w, natural.value.h, VIEW, base.value)
}

function setZoom(z) {
  const next = Math.min(MAX_ZOOM, Math.max(1, Number(z) || 1))
  const old = scale.value
  zoom.value = next
  const moved = zoomOffset(offset.value, old, scale.value, VIEW)
  offset.value = clampOffset(moved, natural.value.w, natural.value.h, VIEW, scale.value)
}

function pan(dx, dy) {
  offset.value = clampOffset({ x: offset.value.x + dx, y: offset.value.y + dy }, natural.value.w, natural.value.h, VIEW, scale.value)
}

function onPointerDown(e) {
  drag = { x: e.clientX, y: e.clientY }
  e.currentTarget.setPointerCapture(e.pointerId)
}

function onPointerMove(e) {
  if (!drag) return
  pan(e.clientX - drag.x, e.clientY - drag.y)
  drag = { x: e.clientX, y: e.clientY }
}

function onPointerUp() {
  drag = null
}

function onWheel(e) {
  setZoom(zoom.value * (e.deltaY < 0 ? 1.08 : 1 / 1.08))
}

function onKey(e) {
  const step = e.shiftKey ? 32 : 8
  switch (e.key) {
    case 'ArrowLeft': pan(step, 0); break
    case 'ArrowRight': pan(-step, 0); break
    case 'ArrowUp': pan(0, step); break
    case 'ArrowDown': pan(0, -step); break
    case '+': case '=': setZoom(zoom.value + 0.1); break
    case '-': setZoom(zoom.value - 0.1); break
    default: return
  }
  e.preventDefault()
}

function close() {
  emit('update:modelValue', false)
}

function apply() {
  if (!img.value || !natural.value.w) return
  busy.value = true
  const rect = sourceRect(natural.value.w, natural.value.h, VIEW, scale.value, offset.value)
  const canvas = document.createElement('canvas')
  const ctx = canvas.getContext('2d')
  const encode = (size, quality) => {
    canvas.width = size
    canvas.height = size
    ctx.imageSmoothingQuality = 'high'
    ctx.clearRect(0, 0, size, size)
    ctx.drawImage(img.value, rect.sx, rect.sy, rect.size, rect.size, 0, 0, size, size)
    // browsers without webp encoding hand back a png; use jpeg then
    const webp = canvas.toDataURL('image/webp', quality)
    if (webp.startsWith('data:image/webp')) return webp
    ctx.globalCompositeOperation = 'destination-over'
    ctx.fillStyle = '#ffffff'
    ctx.fillRect(0, 0, size, size)
    ctx.globalCompositeOperation = 'source-over'
    return canvas.toDataURL('image/jpeg', quality)
  }
  const res = encodeWithinLimit(encode)
  busy.value = false
  if (!res) {
    failed.value = true
    return
  }
  emit('done', res.url)
  close()
}
</script>

<template>
  <overlay :model-value="modelValue" :title="t('users.profile.CropTitle')" closable class="avatar-cropper" @update:modelValue="emit('update:modelValue', $event)">
    <div class="avatar-crop">
      <div
        class="avatar-crop-view"
        :style="{ width: VIEW + 'px', height: VIEW + 'px' }"
        tabindex="0"
        role="img"
        :aria-label="t('users.profile.CropArea')"
        @pointerdown="onPointerDown"
        @pointermove="onPointerMove"
        @pointerup="onPointerUp"
        @pointercancel="onPointerUp"
        @wheel.prevent="onWheel"
        @keydown="onKey"
      >
        <img v-if="url" ref="img" :src="url" alt="" draggable="false" :style="imgStyle" @load="onLoad" @error="failed = true" />
      </div>
      <label class="avatar-crop-zoom">
        <icon name="minus" aria-hidden="true" />
        <span class="sr-only" v-text="t('users.profile.Zoom')" />
        <input type="range" min="1" :max="MAX_ZOOM" step="0.01" :value="zoom" @input="setZoom($event.target.value)" />
        <icon name="plus" aria-hidden="true" />
      </label>
      <p class="avatar-crop-hint" v-text="t('users.profile.CropHint')" />
      <p v-if="failed" class="avatar-crop-error" role="alert" v-text="t('users.profile.CropFailed')" />
    </div>
    <div class="overlay-actions">
      <btn @click="close()" v-text="t('common.Cancel')" />
      <btn color="primary" :disabled="busy || !natural.w" @click="apply()"><icon name="check" />{{ t('common.Apply') }}</btn>
    </div>
  </overlay>
</template>
