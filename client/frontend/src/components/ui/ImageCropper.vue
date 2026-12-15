<script setup>
import { ref, computed, onMounted, onUnmounted, watch } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import { IMAGE_RULES, canCrop, cropImageStyle, cropOutputSize, cropRect, panCrop } from '@/utils/identity'

// Crops a picked image to the frame of a server banner (3:1) or icon (1:1)
// before upload: drag (or arrow keys) to move, the slider to zoom. PNG and
// JPEG are cropped on a canvas; GIF and WebP would lose their animation, so
// they are shown as they will be cropped by the card and uploaded unchanged.
const props = defineProps({
  file: { type: Object, required: true },
  kind: { type: String, required: true }
})

const emit = defineEmits(['cancel', 'confirm'])
const { t } = useI18n()

const rules = computed(() => IMAGE_RULES[props.kind])
const croppable = computed(() => canCrop(props.file))
const url = ref('')
const image = ref(null)
const natural = ref({ width: 0, height: 0 })
const view = ref({ zoom: 1, x: 0.5, y: 0.5 })
const frame = ref(null)
const frameWidth = ref(0)
const busy = ref(false)
let observer = null
let drag = null

const rect = computed(() => natural.value.width ? cropRect(natural.value.width, natural.value.height, rules.value.aspect, view.value) : null)
const imgStyle = computed(() => {
  if (!rect.value || !frameWidth.value) return { visibility: 'hidden' }
  const s = cropImageStyle(natural.value.width, natural.value.height, rect.value, frameWidth.value)
  return { width: s.width + 'px', height: s.height + 'px', transform: `translate(${s.left}px, ${s.top}px)` }
})
const tooSmall = computed(() => rect.value && rect.value.sw < rules.value.output.width / 2)

watch(() => props.file, load)

function load() {
  if (url.value) URL.revokeObjectURL(url.value)
  url.value = URL.createObjectURL(props.file)
  view.value = { zoom: 1, x: 0.5, y: 0.5 }
  natural.value = { width: 0, height: 0 }
}

function onImageLoad(e) {
  natural.value = { width: e.target.naturalWidth, height: e.target.naturalHeight }
}

function measure() {
  if (frame.value) frameWidth.value = frame.value.clientWidth
}

onMounted(() => {
  load()
  measure()
  if ('ResizeObserver' in window) {
    observer = new ResizeObserver(measure)
    observer.observe(frame.value)
  }
})

onUnmounted(() => {
  if (observer) observer.disconnect()
  if (url.value) URL.revokeObjectURL(url.value)
})

function pan(dx, dy) {
  if (!natural.value.width) return
  view.value = panCrop(view.value, dx, dy, natural.value.width, natural.value.height, rules.value.aspect, frameWidth.value)
}

function onPointerDown(e) {
  if (!croppable.value) return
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

function onKeydown(e) {
  if (!croppable.value) return
  const step = e.shiftKey ? 40 : 10
  const moves = { ArrowLeft: [step, 0], ArrowRight: [-step, 0], ArrowUp: [0, step], ArrowDown: [0, -step] }
  if (moves[e.key]) {
    e.preventDefault()
    pan(...moves[e.key])
  } else if (e.key === '+' || e.key === '=') {
    view.value = { ...view.value, zoom: Math.min(4, view.value.zoom + 0.1) }
  } else if (e.key === '-') {
    view.value = { ...view.value, zoom: Math.max(1, view.value.zoom - 0.1) }
  }
}

function toBlob(canvas, type, quality) {
  return new Promise(resolve => canvas.toBlob(resolve, type, quality))
}

async function confirm() {
  if (!croppable.value) {
    emit('confirm', props.file)
    return
  }
  if (!rect.value || !image.value) return
  busy.value = true
  try {
    const r = rect.value
    const size = cropOutputSize(r, props.kind)
    const canvas = document.createElement('canvas')
    canvas.width = size.width
    canvas.height = size.height
    const ctx = canvas.getContext('2d')
    ctx.imageSmoothingQuality = 'high'
    ctx.drawImage(image.value, r.sx, r.sy, r.sw, r.sh, 0, 0, size.width, size.height)
    // photos stay JPEG; PNG keeps transparency (icons)
    const type = props.file.type === 'image/jpeg' ? 'image/jpeg' : 'image/png'
    let blob = await toBlob(canvas, type, 0.9)
    if (blob && blob.size > rules.value.maxBytes) blob = await toBlob(canvas, 'image/jpeg', 0.85)
    if (!blob) return
    const ext = blob.type === 'image/jpeg' ? 'jpg' : 'png'
    emit('confirm', new File([blob], `${props.kind}.${ext}`, { type: blob.type }))
  } finally {
    busy.value = false
  }
}
</script>

<template>
  <div :class="['image-cropper', 'is-' + kind]">
    <div
      ref="frame"
      :class="['cropper-frame', croppable ? 'is-croppable' : '']"
      :style="{ aspectRatio: rules.aspect }"
      :tabindex="croppable ? 0 : -1"
      role="img"
      :aria-label="croppable ? t('servers.identity.CropFrameLabel') : t('servers.identity.Preview')"
      @pointerdown="onPointerDown"
      @pointermove="onPointerMove"
      @pointerup="onPointerUp"
      @pointercancel="onPointerUp"
      @keydown="onKeydown"
    >
      <img v-if="croppable" ref="image" class="cropper-image" :src="url" :style="imgStyle" alt="" draggable="false" @load="onImageLoad" />
      <img v-else class="cropper-image is-cover" :src="url" alt="" />
    </div>
    <div v-if="croppable" class="cropper-controls">
      <icon name="zoom-out" />
      <input
        v-model.number="view.zoom"
        class="cropper-zoom"
        type="range"
        min="1"
        max="4"
        step="0.01"
        :aria-label="t('servers.identity.Zoom')"
      />
      <icon name="zoom-in" />
    </div>
    <p class="cropper-hint">
      <template v-if="!croppable">{{ t('servers.identity.AnimatedHint') }}</template>
      <template v-else-if="tooSmall">{{ t('servers.identity.LowResolution') }}</template>
      <template v-else>{{ t('servers.identity.CropHint') }}</template>
    </p>
    <div class="form-actions">
      <btn color="neutral" @click="emit('cancel')">{{ t('common.Cancel') }}</btn>
      <btn color="primary" :disabled="busy || (croppable && !rect)" @click="confirm()"><icon name="upload" />{{ t('servers.identity.Upload') }}</btn>
    </div>
  </div>
</template>
