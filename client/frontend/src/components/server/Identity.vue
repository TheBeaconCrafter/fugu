<script setup>
import { ref, computed, inject, onUnmounted } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import ImageCropper from '@/components/ui/ImageCropper.vue'
import Overlay from '@/components/ui/Overlay.vue'
import GameBanner from './GameBanner.vue'
import { formatBytes } from '@/utils/format'
import { IMAGE_RULES, IMAGE_TYPES, identityErrorKey, imageFileError, normalizeSlug, slugError, suggestSlug } from '@/utils/identity'

// Server identity (Fugu): slug, custom banner and icon. Only mounted when
// the user may edit them (server.identity.edit or server.name.edit).
const props = defineProps({
  server: { type: Object, required: true }
})

const { t, locale } = useI18n()
const toast = inject('toast')

const snapshot = () => ({
  slug: props.server.slug || '',
  bannerUrl: props.server.bannerUrl,
  iconUrl: props.server.iconUrl,
  type: props.server.type,
  icon: props.server.icon,
  name: props.server.name
})
const current = ref(snapshot())
const offIdentity = props.server.on('identity', () => { current.value = snapshot() })
onUnmounted(() => offIdentity())

// slug
const slug = ref(current.value.slug)
const slugSaving = ref(false)
const slugServerError = ref('')
const slugLocalError = computed(() => {
  const e = slugError(slug.value)
  return e ? t('servers.identity.Slug_' + e) : ''
})
const slugChanged = computed(() => normalizeSlug(slug.value) !== current.value.slug)
const slugPreview = computed(() => `${location.host}/servers/view/${normalizeSlug(slug.value) || props.server.id}`)
const suggestion = computed(() => current.value.slug || slug.value ? '' : suggestSlug(props.server.name))

async function saveSlug() {
  if (slugLocalError.value || !slugChanged.value) return
  slugSaving.value = true
  slugServerError.value = ''
  try {
    await props.server.setSlug(normalizeSlug(slug.value))
    slug.value = props.server.slug || ''
    toast.success(normalizeSlug(slug.value) ? t('servers.identity.SlugSaved') : t('servers.identity.SlugRemoved'))
  } catch (e) {
    slugServerError.value = t(identityErrorKey(e))
  } finally {
    slugSaving.value = false
  }
}

async function removeSlug() {
  slug.value = ''
  slugServerError.value = ''
  slugSaving.value = true
  try {
    await props.server.removeSlug()
    toast.success(t('servers.identity.SlugRemoved'))
  } catch (e) {
    slugServerError.value = t(identityErrorKey(e))
  } finally {
    slugSaving.value = false
  }
}

// images
const cropKind = ref(null)
const cropFile = ref(null)
const cropOpen = ref(false)
const uploading = ref({ banner: false, icon: false })
const progress = ref({ banner: 0, icon: 0 })
const imageError = ref({ banner: '', icon: '' })
const dragOver = ref('')
const inputs = { banner: ref(null), icon: ref(null) }
const bannerInput = inputs.banner
const iconInput = inputs.icon

const accept = IMAGE_TYPES.join(',')
const limits = computed(() => ({
  banner: t('servers.identity.BannerHint', { size: formatBytes(IMAGE_RULES.banner.maxBytes, locale.value, 0) }),
  icon: t('servers.identity.IconHint', { size: formatBytes(IMAGE_RULES.icon.maxBytes, locale.value, 0) })
}))

function pick(kind) {
  const el = inputs[kind].value
  if (el) el.click()
}

function openFile(kind, file) {
  imageError.value[kind] = ''
  if (!file) return
  const err = imageFileError(file, kind)
  if (err === 'type') {
    imageError.value[kind] = t('errors.ErrImageType')
    return
  }
  if (err === 'size') {
    imageError.value[kind] = t('servers.identity.FileTooLarge', { size: formatBytes(IMAGE_RULES[kind].maxBytes, locale.value, 0) })
    return
  }
  cropKind.value = kind
  cropFile.value = file
  cropOpen.value = true
}

function onFileInput(kind, e) {
  const file = e.target.files && e.target.files[0]
  e.target.value = ''
  openFile(kind, file)
}

function onDrop(kind, e) {
  dragOver.value = ''
  const file = e.dataTransfer && e.dataTransfer.files && e.dataTransfer.files[0]
  openFile(kind, file)
}

function closeCrop() {
  cropOpen.value = false
  cropFile.value = null
}

async function upload(file) {
  const kind = cropKind.value
  closeCrop()
  uploading.value[kind] = true
  progress.value[kind] = 0
  try {
    await props.server.uploadImage(kind, file, e => {
      if (e && e.total) progress.value[kind] = Math.round((e.loaded / e.total) * 100)
    })
    toast.success(kind === 'banner' ? t('servers.identity.BannerSaved') : t('servers.identity.IconSaved'))
  } catch (e) {
    imageError.value[kind] = t(identityErrorKey(e))
  } finally {
    uploading.value[kind] = false
  }
}

async function reset(kind) {
  imageError.value[kind] = ''
  uploading.value[kind] = true
  try {
    await props.server.resetImage(kind)
    toast.success(kind === 'banner' ? t('servers.identity.BannerReset') : t('servers.identity.IconReset'))
  } catch (e) {
    imageError.value[kind] = t(identityErrorKey(e))
  } finally {
    uploading.value[kind] = false
  }
}
</script>

<template>
  <section class="card server-identity">
    <div class="card-header">
      <div class="card-heading">
        <h2 class="card-title" v-text="t('servers.identity.Title')" />
        <p class="card-subtitle" v-text="t('servers.identity.Description')" />
      </div>
    </div>

    <div class="identity-layout">
      <div
        :class="['identity-preview', dragOver === 'banner' ? 'is-drop' : '']"
        @dragover.prevent="dragOver = 'banner'"
        @dragleave="dragOver = ''"
        @drop.prevent="onDrop('banner', $event)"
      >
        <game-banner :server="current" class="identity-preview-banner">
          <div class="server-tile-title">
            <span class="server-tile-name" v-text="current.name" />
            <span class="server-tile-type" v-text="current.type" />
          </div>
        </game-banner>
        <div class="identity-preview-foot">
          <span class="truncate" v-text="slugPreview" />
        </div>
      </div>

      <div class="identity-rows">
        <div
          :class="['identity-row', dragOver === 'banner' ? 'is-drop' : '']"
          @dragover.prevent="dragOver = 'banner'"
          @dragleave="dragOver = ''"
          @drop.prevent="onDrop('banner', $event)"
        >
          <div class="identity-row-text">
            <h3 class="identity-row-title" v-text="t('servers.identity.Banner')" />
            <p class="identity-row-hint" :class="imageError.banner ? 'is-error' : ''" v-text="imageError.banner || limits.banner" />
          </div>
          <div class="identity-row-actions">
            <span v-if="uploading.banner" class="identity-progress" v-text="progress.banner ? progress.banner + '%' : t('common.Loading')" />
            <btn v-if="current.bannerUrl" variant="text" :disabled="uploading.banner" @click="reset('banner')">{{ t('servers.identity.Reset') }}</btn>
            <btn color="neutral" :disabled="uploading.banner" @click="pick('banner')"><icon name="upload" />{{ current.bannerUrl ? t('servers.identity.Replace') : t('servers.identity.Upload') }}</btn>
            <input ref="bannerInput" class="sr-only" type="file" tabindex="-1" :accept="accept" aria-hidden="true" @change="onFileInput('banner', $event)" />
          </div>
        </div>

        <div
          :class="['identity-row', dragOver === 'icon' ? 'is-drop' : '']"
          @dragover.prevent="dragOver = 'icon'"
          @dragleave="dragOver = ''"
          @drop.prevent="onDrop('icon', $event)"
        >
          <span :class="['identity-icon-thumb', current.iconUrl ? '' : 'is-empty']">
            <img v-if="current.iconUrl" :src="current.iconUrl" alt="" />
            <icon v-else name="image" />
          </span>
          <div class="identity-row-text">
            <h3 class="identity-row-title" v-text="t('servers.identity.Icon')" />
            <p class="identity-row-hint" :class="imageError.icon ? 'is-error' : ''" v-text="imageError.icon || limits.icon" />
          </div>
          <div class="identity-row-actions">
            <span v-if="uploading.icon" class="identity-progress" v-text="progress.icon ? progress.icon + '%' : t('common.Loading')" />
            <btn v-if="current.iconUrl" variant="text" :disabled="uploading.icon" @click="reset('icon')">{{ t('servers.identity.Reset') }}</btn>
            <btn color="neutral" :disabled="uploading.icon" @click="pick('icon')"><icon name="upload" />{{ current.iconUrl ? t('servers.identity.Replace') : t('servers.identity.Upload') }}</btn>
            <input ref="iconInput" class="sr-only" type="file" tabindex="-1" :accept="accept" aria-hidden="true" @change="onFileInput('icon', $event)" />
          </div>
        </div>

        <form class="identity-row identity-slug" @submit.prevent="saveSlug()">
          <div class="identity-row-text">
            <label class="identity-row-title" for="server-slug" v-text="t('servers.identity.Slug')" />
            <p v-if="slugLocalError || slugServerError" id="server-slug-hint" class="identity-row-hint is-error" v-text="slugLocalError || slugServerError" />
            <p v-else id="server-slug-hint" class="identity-row-hint" v-text="t('servers.identity.SlugHint')" />
          </div>
          <div class="identity-slug-controls">
            <div :class="['slug-input', slugLocalError || slugServerError ? 'has-error' : '']">
              <input
                id="server-slug"
                v-model="slug"
                type="text"
                inputmode="url"
                autocomplete="off"
                autocapitalize="off"
                spellcheck="false"
                maxlength="48"
                :placeholder="suggestion || 'survival-smp'"
                aria-describedby="server-slug-hint"
                @input="slugServerError = ''"
              />
            </div>
            <btn v-if="suggestion && !slug" variant="text" @click="slug = suggestion">{{ t('servers.identity.UseSuggestion') }}</btn>
            <btn v-if="current.slug && !slugChanged" variant="text" :disabled="slugSaving" @click="removeSlug()">{{ t('servers.identity.Remove') }}</btn>
            <btn v-if="slugChanged || !current.slug" color="neutral" :disabled="slugSaving || !slugChanged || !!slugLocalError" @click="saveSlug()">{{ t('common.Save') }}</btn>
          </div>
        </form>
      </div>
    </div>

    <overlay v-model="cropOpen" closable :title="cropKind === 'icon' ? t('servers.identity.CropIcon') : t('servers.identity.CropBanner')" class="crop-overlay" @close="closeCrop()">
      <image-cropper v-if="cropFile" :file="cropFile" :kind="cropKind" @cancel="closeCrop()" @confirm="upload" />
    </overlay>
  </section>
</template>
