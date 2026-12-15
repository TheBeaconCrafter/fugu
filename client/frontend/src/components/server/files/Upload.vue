<script setup>
import { ref, inject, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { foldersFor } from '@/utils/files'
import { formatBytes } from '@/utils/format'

const { t, locale } = useI18n()
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true },
  folder: { type: Boolean, default: () => false },
  hotkey: { type: String, default: () => undefined },
  path: { type: String, required: true },
  // render without the trigger button (drag & drop only)
  headless: { type: Boolean, default: () => false }
})

const emit = defineEmits(['uploaded'])

const input = ref(null)
const uploading = ref(false)
const uploadState = ref(null)

const currentFile = computed(() => uploadState.value && uploadState.value.files ? uploadState.value.files[uploadState.value.current] : null)
const totals = computed(() => {
  if (!uploadState.value || !uploadState.value.files) return { size: 0, progress: 0 }
  return uploadState.value.files.reduce((a, f) => ({ size: a.size + f.size, progress: a.progress + f.progress }), { size: 0, progress: 0 })
})

function trigger() {
  input.value.click()
}

function base(rel) {
  return [props.path, rel].filter(p => p !== '').join('/')
}

async function prepareFolders(relPaths, extraFolders) {
  uploadState.value = { state: 'create folders' }
  for (const folder of foldersFor(relPaths, extraFolders)) {
    const full = base(folder)
    const type = await props.server.fileExists(full)
    if (type === 'file') throw `${full} exists as file`
    if (!type) await props.server.createFolder(full)
  }
}

function onUploadProgress(event) {
  const file = currentFile.value
  if (file) file.progress = Math.min(event.loaded, file.size)
}

// entries: [{ file: File, path: 'relative/path/name.ext' }], plus
// { path, directory: true } for empty folders that should be created
async function uploadEntries(all) {
  if (!all || all.length === 0) return
  const entries = all.filter(e => !e.directory)
  const emptyFolders = all.filter(e => e.directory).map(e => e.path)
  uploadState.value = { state: 'preparing' }
  uploading.value = true
  let failed = false
  try {
    if (emptyFolders.length > 0 || entries.some(e => e.path.indexOf('/') !== -1)) await prepareFolders(entries.map(e => e.path), emptyFolders)
    uploadState.value = {
      state: 'upload files',
      current: 0,
      total: entries.length,
      files: entries.map(e => ({ name: e.path, size: e.file.size, progress: 0 }))
    }
    for (let i = 0; i < entries.length; i++) {
      uploadState.value.current = i
      await props.server.uploadFile(base(entries[i].path), entries[i].file, onUploadProgress)
      uploadState.value.files[i].progress = entries[i].file.size
    }
  } catch (e) {
    failed = true
    console.error('file upload failed', e)
    toast.error(t('files.UploadFailed'))
  } finally {
    if (!failed) toast.success(t('files.UploadSuccess'))
    emit('uploaded')
    uploading.value = false
    uploadState.value = null
  }
}

async function onInputChange(event) {
  const files = [...event.target.files]
  const entries = files.map(file => ({ file, path: file.webkitRelativePath || file.name }))
  // allow selecting the same file again
  event.target.value = ''
  await uploadEntries(entries)
}

defineExpose({ uploadEntries, trigger })
</script>

<template>
  <div class="file-upload">
    <btn v-if="!headless" v-hotkey="hotkey" variant="icon" :tooltip="t(folder ? 'files.UploadFolder' : 'files.UploadFile')" :aria-label="t(folder ? 'files.UploadFolder' : 'files.UploadFile')" @click="trigger()">
      <icon :name="folder ? 'folder-upload' : 'file-upload'" />
    </btn>
    <input ref="input" type="file" multiple hidden :webkitdirectory="folder" @change="onInputChange" />
    <overlay v-model="uploading" class="file-upload-progress" :title="t('files.UploadProgress')">
      <div v-if="uploadState && uploadState.state === 'preparing'" class="progress">
        <span v-text="t('files.PreparingUpload')" />
        <progress />
      </div>
      <div v-if="uploadState && uploadState.state === 'create folders'" class="progress">
        <span v-text="t('files.CreatingFolders')" />
        <progress />
      </div>
      <div v-if="uploadState && uploadState.state === 'upload files' && currentFile" class="stack">
        <div class="upload-file-count" v-text="t('files.CurrentlyUploading', { current: uploadState.current + 1, total: uploadState.total })" />
        <div class="upload-file-name text-mono truncate" v-text="currentFile.name" />
        <div class="progress">
          <span v-text="t('files.Current')" />
          <progress :max="currentFile.size || 1" :value="currentFile.progress" />
        </div>
        <div class="progress">
          <span v-text="t('files.Total')" />
          <progress :max="totals.size || 1" :value="totals.progress" />
        </div>
        <div class="text-subtle upload-bytes">{{ formatBytes(totals.progress, locale, 1) }} / {{ formatBytes(totals.size, locale, 1) }}</div>
      </div>
    </overlay>
  </div>
</template>
