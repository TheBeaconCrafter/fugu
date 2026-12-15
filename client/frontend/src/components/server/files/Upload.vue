<script>
// one overwrite question at a time across all upload buttons and drop zones
let questionOpen = false
</script>

<script setup>
import { ref, inject, computed } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import Icon from '@/components/ui/Icon.vue'
import Overlay from '@/components/ui/Overlay.vue'
import { collectListings, findUploadConflicts, foldersFor, resolveUploadConflicts } from '@/utils/files'
import { formatBytes } from '@/utils/format'

const { t, locale } = useI18n()
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true },
  folder: { type: Boolean, default: () => false },
  hotkey: { type: String, default: () => undefined },
  path: { type: String, required: true },
  // render without the trigger button (drag & drop only)
  headless: { type: Boolean, default: () => false },
  // listing of `path` as shown in the file manager; fallback for the check
  // for existing files when the folder can't be read again
  listing: { type: Array, default: () => null }
})

const emit = defineEmits(['uploaded'])

const input = ref(null)
const uploading = ref(false)
const uploadState = ref(null)
// pending overwrite question: { conflicts, overwrite: Set, resolve }
const conflictState = ref(null)
const conflictOpen = computed({
  get: () => conflictState.value !== null,
  set: (open) => { if (!open) answerConflicts(null) }
})
const overwritable = computed(() => conflictState.value ? conflictState.value.conflicts.filter(c => c.kind === 'file') : [])
const overwriteCount = computed(() => conflictState.value ? conflictState.value.overwrite.size : 0)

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

function askConflicts(conflicts) {
  return new Promise(resolve => {
    const overwrite = new Set(conflicts.filter(c => c.kind === 'file').map(c => c.path))
    questionOpen = true
    conflictState.value = { conflicts, overwrite, resolve }
  })
}

// null cancels the upload, otherwise the set of paths to overwrite
function answerConflicts(overwrite) {
  const state = conflictState.value
  if (!state) return
  questionOpen = false
  conflictState.value = null
  state.resolve(overwrite)
}

function toggleOverwrite(path) {
  const set = new Set(conflictState.value.overwrite)
  if (set.has(path)) set.delete(path)
  else set.add(path)
  conflictState.value = { ...conflictState.value, overwrite: set }
}

// asks before files that already exist are replaced; returns the entries to
// upload, or null when the user cancelled
async function checkConflicts(entries) {
  let listings
  try {
    // the shown listing may be minutes old, the upload folder is read again
    const current = await props.server.getFile(props.path).catch(() => props.listing || [])
    listings = await collectListings(entries, current, rel => props.server.getFile(base(rel)))
  } catch {
    return entries
  }
  const conflicts = findUploadConflicts(entries, listings)
  if (conflicts.length === 0) return entries
  const overwrite = await askConflicts(conflicts)
  if (overwrite === null) return null
  return resolveUploadConflicts(entries, conflicts, overwrite)
}

// entries: [{ file: File, path: 'relative/path/name.ext' }], plus
// { path, directory: true } for empty folders that should be created
async function uploadEntries(requested) {
  if (!requested || requested.length === 0 || questionOpen) return
  const all = await checkConflicts(requested)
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
    <overlay v-model="conflictOpen" closable class="file-upload-conflicts" :title="t('files.UploadConflictTitle', undefined, conflictState ? conflictState.conflicts.length : 0)">
      <div v-if="conflictState" class="stack">
        <p class="text-subtle">
          {{ t('files.UploadConflictBody', { path: '/' + path }, conflictState.conflicts.length) }}
          <template v-if="overwritable.length > 1">{{ t('files.UploadConflictPick') }}</template>
        </p>
        <ul class="upload-conflict-list">
          <li v-for="c in conflictState.conflicts" :key="c.path">
            <label v-if="c.kind === 'file' && overwritable.length > 1" class="upload-conflict">
              <input type="checkbox" :checked="conflictState.overwrite.has(c.path)" @change="toggleOverwrite(c.path)" />
              <span class="text-mono truncate" :title="c.path" v-text="c.path" />
              <span class="upload-conflict-note" v-text="conflictState.overwrite.has(c.path) ? t('files.UploadConflictReplace') : t('files.UploadConflictKeep')" />
            </label>
            <div v-else-if="c.kind === 'file'" class="upload-conflict">
              <span class="text-mono truncate" :title="c.path" v-text="c.path" />
            </div>
            <div v-else class="upload-conflict is-blocked">
              <span class="text-mono truncate" :title="c.path" v-text="c.path" />
              <span class="upload-conflict-note" v-text="c.kind === 'folder' ? t('files.UploadConflictIsFolder') : t('files.UploadConflictIsFile')" />
            </div>
          </li>
        </ul>
        <div class="form-actions">
          <btn @click="answerConflicts(null)"><icon name="close" />{{ t('common.Cancel') }}</btn>
          <btn @click="answerConflicts(new Set())"><icon name="upload-skip" />{{ t('files.UploadConflictSkip') }}</btn>
          <btn v-if="overwritable.length > 0" color="primary" :disabled="overwriteCount === 0" @click="answerConflicts(conflictState.overwrite)">
            <icon name="check" />{{ overwritable.length === 1 ? t('files.UploadConflictOverwrite') : overwriteCount === overwritable.length ? t('files.UploadConflictOverwriteAll') : t('files.UploadConflictOverwriteSelected', { n: overwriteCount }, overwriteCount) }}
          </btn>
        </div>
      </div>
    </overlay>
  </div>
</template>
