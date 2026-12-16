<script setup>
import { computed, ref, onMounted, onUnmounted, inject } from 'vue'
import { useI18n } from 'vue-i18n'
import Btn from '@/components/ui/Btn.vue'
import ContextMenu from '@/components/ui/ContextMenu.vue'
import Icon from '@/components/ui/Icon.vue'
import Loader from '@/components/ui/Loader.vue'
import Overlay from '@/components/ui/Overlay.vue'
import Editor, { skipDownload } from './files/Editor.vue'
import Upload from './files/Upload.vue'
import TextField from '@/components/ui/TextField.vue'
import { baseName, breadcrumbs, canDropInto, fileIcon, filesFromDataTransfer, INTERNAL_DRAG_TYPE, isArchive, isInternalDrag, isOsFileDrag, joinPath, moveTargets, resolveMovePath, sortFiles } from '@/utils/files'
import { formatBytes, formatDateTime, formatRelativeTime } from '@/utils/format'

const { t, locale } = useI18n()
const events = inject('events')
const toast = inject('toast')

const props = defineProps({
  server: { type: Object, required: true }
})

const allowDirectoryUpload = 'webkitdirectory' in document.createElement('input')
const canEdit = props.server.hasScope('server.files.edit')

const fileEls = ref([])
const files = ref(null)
const openedFile = ref(null)
const fileSizeWarn = ref(false)
const fileSizeWarnSubject = ref(null)
const currentPath = ref([])
const editorOpen = ref(false)
const loading = ref(false)
const createFileOpen = ref(false)
const createFolderOpen = ref(false)
const archiveSelectedOpen = ref(false)
const newItemName = ref('')
const dragging = ref(false)
const uploader = ref(null)
// internal drag & drop move: paths being dragged and the hovered target key
const dragSources = ref(null)
const dropTarget = ref(null)
const moveOpen = ref(false)
const moveSubject = ref(null) // { sources: [paths], folder: bool }
const moveInput = ref('')
const moveError = ref('')
let dragDepth = 0
let requestId = 0

const selection = computed(() => (files.value || []).filter(f => f.isSelected))
const crumbs = computed(() => breadcrumbs(currentPath.value))
const selectable = computed(() => (files.value || []).filter(f => f.name !== '..'))
const allSelected = computed(() => selectable.value.length > 0 && selection.value.length === selectable.value.length)

let task
let unbindEvent
onMounted(() => {
  // the first listing comes from startTask, which runs the task once right
  // away (Fugu: an explicit refresh() here listed the folder twice)
  unbindEvent = props.server.on('status', () => {
    if (selection.value.length === 0) refresh()
  })

  task = props.server.startTask(() => {
    if (selection.value.length === 0) refresh()
  }, 5 * 60 * 1000)
})

onUnmounted(() => {
  if (unbindEvent) unbindEvent()
  if (task) props.server.stopTask(task)
})

function getCurrentPath() {
  return joinPath(currentPath.value)
}

async function refresh(manual = false) {
  if (manual) files.value = null // visual feedback on manual refresh
  const id = ++requestId
  const res = await props.server.getFile(getCurrentPath())
  // ignore responses of folders the user already navigated away from
  if (id !== requestId) return
  files.value = (res || []).sort(sortFiles)
}

function navigate(segments) {
  currentPath.value = segments
  files.value = null
  fileEls.value = []
  refresh()
}

function goToDepth(depth) {
  navigate(currentPath.value.slice(0, depth))
}

async function openFile(f, overrideWarn = false) {
  if (f.isFile) {
    if (!skipDownload(f) && !overrideWarn && f.size > 30 * Math.pow(2, 20)) {
      fileSizeWarnSubject.value = f
      fileSizeWarn.value = true
      return
    }

    fileSizeWarn.value = false
    loading.value = true
    try {
      const path = joinPath(currentPath.value, f.name)
      const content = skipDownload(f) ? null : await props.server.getFile(path, true)
      openedFile.value = { ...f, content, url: props.server.getFileUrl(path) }
      editorOpen.value = true
    } finally {
      loading.value = false
    }
  } else if (f.name === '..') {
    navigate(currentPath.value.slice(0, -1))
  } else {
    navigate([...currentPath.value, { name: f.name }])
  }
}

async function saveFile({ close }) {
  await props.server.uploadFile(joinPath(currentPath.value, openedFile.value.name), openedFile.value.content)
  toast.success(t('files.Saved'))
  if (close) {
    editorOpen.value = false
    openedFile.value = null
  }
  refresh()
}

function deleteFile(f) {
  events.emit(
    'confirm',
    t('files.ConfirmDelete', { name: f.name }),
    {
      text: t('files.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        await props.server.deleteFile(joinPath(currentPath.value, f.name))
        await refresh()
      }
    },
    {
      color: 'primary'
    }
  )
}

function startCreateFile() {
  newItemName.value = ''
  createFileOpen.value = true
}

function startCreateFolder() {
  newItemName.value = ''
  createFolderOpen.value = true
}

async function createFile() {
  if (!newItemName.value || newItemName.value.trim() === '') return
  const name = newItemName.value
  await props.server.uploadFile(joinPath(currentPath.value, name), '')
  createFileOpen.value = false
  newItemName.value = ''
  await openFile({ name, size: 0, isFile: true })
  await refresh()
}

async function createFolder() {
  if (!newItemName.value || newItemName.value.trim() === '') return
  const name = newItemName.value
  await props.server.createFolder(joinPath(currentPath.value, name))
  createFolderOpen.value = false
  newItemName.value = ''
  await openFile({ name, isFile: false })
}

async function extract(f) {
  loading.value = true
  try {
    let dest = getCurrentPath()
    if (!dest.startsWith('/')) dest = '/' + dest
    await props.server.extractFile(joinPath(currentPath.value, f.name), dest)
    refresh()
  } finally {
    loading.value = false
  }
}

async function makeArchiveName(fileName) {
  let destination = joinPath(currentPath.value, `${fileName}.zip`)
  for (let i = 2; await props.server.fileExists(destination); i++) {
    destination = joinPath(currentPath.value, `${fileName} (${i}).zip`)
  }
  return destination
}

async function runArchive(name, sources) {
  loading.value = true
  try {
    await props.server.archiveFile(await makeArchiveName(name), sources)
  } finally {
    setTimeout(async () => {
      await refresh()
      loading.value = false
    }, 500)
  }
}

function archiveCurrentDirectory() {
  const last = currentPath.value[currentPath.value.length - 1]
  return runArchive(last ? last.name : props.server.id, getCurrentPath())
}

function archive(f) {
  return runArchive(f.name, joinPath(currentPath.value, f.name))
}

async function archiveSelected() {
  const name = newItemName.value
  newItemName.value = ''
  archiveSelectedOpen.value = false
  await runArchive(name, selection.value.map(f => joinPath(currentPath.value, f.name)))
}

function download(f) {
  const a = document.createElement('a')
  a.href = props.server.getFileUrl(joinPath(currentPath.value, f.name))
  a.download = a.href.split('/').pop()
  document.body.appendChild(a)
  a.click()
  document.body.removeChild(a)
}

function fileListHotkey() {
  if (fileEls.value[0]) fileEls.value[0].focus()
}

function trackFileEl(index) {
  return (el) => { fileEls.value[index] = el }
}

function contextActionsForFile(f) {
  const actions = []
  if (f.name !== '..') {
    actions.push({
      icon: f.isSelected ? 'deselect' : 'select',
      label: t(f.isSelected ? 'files.Deselect' : 'files.Select'),
      hotkey: 's',
      action: () => { f.isSelected = !f.isSelected }
    })
  }
  if (canEdit && f.name !== '..' && !f.isFile) {
    actions.push({ icon: 'archive', label: t('files.Archive'), hotkey: 'a', action: () => archive(f) })
  }
  if (canEdit && isArchive(f)) {
    actions.push({ icon: 'extract', label: t('files.Extract'), hotkey: 'e', action: () => extract(f) })
  }
  if (f.isFile) {
    actions.push({ icon: 'download', label: t('files.Download'), hotkey: 'd', action: () => download(f) })
  }
  if (canEdit && f.name !== '..') {
    actions.push({ icon: 'file-move-to', label: t('files.Move'), hotkey: 'm', action: () => startMove(f) })
    actions.push({ icon: 'remove', label: t('files.Delete'), hotkey: 'Delete', class: 'action-delete', action: () => deleteFile(f) })
  }
  return actions
}

function deleteSelected() {
  events.emit(
    'confirm',
    t('files.ConfirmDeleteSelected', undefined, selection.value.length),
    {
      text: t('files.Delete'),
      icon: 'remove',
      color: 'error',
      action: async () => {
        loading.value = true
        try {
          await Promise.all(selection.value.map(f => props.server.deleteFile(joinPath(currentPath.value, f.name))))
        } finally {
          await refresh()
          loading.value = false
        }
      }
    },
    {
      color: 'primary'
    }
  )
}

function deselectAll() {
  (files.value || []).forEach(f => { f.isSelected = false })
}

function selectAll() {
  (files.value || []).forEach(f => { f.isSelected = f.name !== '..' })
}

function toggleAll() {
  if (allSelected.value) {
    deselectAll()
  } else {
    selectAll()
  }
}

// --- drag & drop upload ------------------------------------------------------
// only files dragged in from the OS; row drags carry INTERNAL_DRAG_TYPE
function hasFiles(e) {
  return e.dataTransfer && isOsFileDrag(e.dataTransfer.types)
}

function onDragEnter(e) {
  if (!canEdit || !hasFiles(e)) return
  e.preventDefault()
  dragDepth++
  dragging.value = true
}

function onDragOver(e) {
  if (!canEdit || !hasFiles(e)) return
  e.preventDefault()
  e.dataTransfer.dropEffect = 'copy'
}

function onDragLeave(e) {
  if (!canEdit || !hasFiles(e)) return
  dragDepth = Math.max(0, dragDepth - 1)
  if (dragDepth === 0) dragging.value = false
}

async function onDrop(e) {
  if (!canEdit || !hasFiles(e)) return
  e.preventDefault()
  dragDepth = 0
  dragging.value = false
  const entries = await filesFromDataTransfer(e.dataTransfer)
  if (uploader.value) await uploader.value.uploadEntries(entries)
}

// --- drag & drop move ----------------------------------------------------------
function canDrag(f) {
  return canEdit && f.name !== '..'
}

function onRowDragStart(e, f) {
  if (!canDrag(f)) {
    e.preventDefault()
    return
  }
  const names = f.isSelected && selection.value.length > 0 ? selection.value.map(s => s.name) : [f.name]
  dragSources.value = names.map(n => joinPath(currentPath.value, n))
  e.dataTransfer.effectAllowed = 'move'
  e.dataTransfer.setData(INTERNAL_DRAG_TYPE, JSON.stringify(dragSources.value))
  e.dataTransfer.setData('text/plain', dragSources.value.join('\n'))
  if (names.length > 1 && typeof e.dataTransfer.setDragImage === 'function') {
    const ghost = document.createElement('div')
    ghost.className = 'file-drag-ghost'
    ghost.textContent = t('files.MoveItems', { n: names.length }, names.length)
    document.getElementById('root').appendChild(ghost)
    e.dataTransfer.setDragImage(ghost, -8, -8)
    setTimeout(() => ghost.remove(), 0)
  }
}

function onRowDragEnd() {
  dragSources.value = null
  dropTarget.value = null
}

// target folder (relative to the server root) of a row, or null for files
function rowTargetPath(f) {
  if (f.isFile) return null
  if (f.name === '..') return joinPath(currentPath.value.slice(0, -1))
  return joinPath(currentPath.value, f.name)
}

function crumbTargetPath(depth) {
  return joinPath(currentPath.value.slice(0, depth))
}

function onTargetDragOver(e, key, target) {
  if (!e.dataTransfer || !isInternalDrag(e.dataTransfer.types) || !dragSources.value) return
  if (target === null || !canDropInto(dragSources.value, target)) {
    e.dataTransfer.dropEffect = 'none'
    if (dropTarget.value === key) dropTarget.value = null
    return
  }
  e.preventDefault()
  e.dataTransfer.dropEffect = 'move'
  dropTarget.value = key
}

function onTargetDragLeave(e, key) {
  if (dropTarget.value !== key) return
  if (e.relatedTarget && e.currentTarget.contains(e.relatedTarget)) return
  dropTarget.value = null
}

async function onTargetDrop(e, target) {
  if (!e.dataTransfer || !isInternalDrag(e.dataTransfer.types)) return
  e.preventDefault()
  e.stopPropagation()
  const sources = dragSources.value
  onRowDragEnd()
  if (!sources || target === null || !canDropInto(sources, target)) return
  await runMoves(moveTargets(sources, target))
}

// moves one by one; returns the number of moved items
async function runMoves(moves, { overwrite = false, confirmOverwrite = false } = {}) {
  let moved = 0
  loading.value = true
  try {
    for (const m of moves) {
      try {
        await props.server.moveFile(m.from, m.to, overwrite)
        moved++
      } catch (e) {
        const status = e && e.status
        if (status === 501) {
          toast.error(t('files.MoveNotSupported'))
          break
        } else if (status === 409 && confirmOverwrite) {
          askOverwrite(m)
        } else if (status === 409) {
          toast.error(t('files.MoveTargetExists', { name: '/' + m.to }))
        } else if (status === 400 || status === 404) {
          toast.error(t('files.MoveFailed', { name: baseName(m.from) }))
        } else {
          // other errors were already reported by the api client
          break
        }
      }
    }
  } finally {
    loading.value = false
    if (moved > 0) {
      toast.success(t('files.Moved', { n: moved }, moved))
      deselectAll()
      await refresh()
    }
  }
  return moved
}

function askOverwrite(move) {
  events.emit(
    'confirm',
    t('files.MoveConfirmOverwrite', { name: '/' + move.to }),
    {
      text: t('files.MoveOverwrite'),
      icon: 'check',
      color: 'error',
      action: () => runMoves([move], { overwrite: true })
    },
    {
      color: 'primary'
    }
  )
}

// keyboard alternative: "Move or rename" in the row menu (full new path) and
// "Move selected" in the selection toolbar (target folder)
function startMove(f) {
  const from = joinPath(currentPath.value, f.name)
  moveSubject.value = { sources: [from], folder: false, name: f.name }
  moveInput.value = '/' + from
  moveError.value = ''
  moveOpen.value = true
}

function startMoveSelected() {
  moveSubject.value = { sources: selection.value.map(f => joinPath(currentPath.value, f.name)), folder: true }
  moveInput.value = '/' + getCurrentPath()
  moveError.value = ''
  moveOpen.value = true
}

async function submitMove() {
  const subject = moveSubject.value
  if (!subject) return
  const input = moveInput.value.trim()
  let moves
  if (subject.folder) {
    const isRoot = /^\/+$/.test(input)
    const target = isRoot ? '' : resolveMovePath(getCurrentPath(), input)
    if (target === null) {
      moveError.value = t('files.MoveInvalidPath')
      return
    }
    if (!canDropInto(subject.sources, target)) {
      moveError.value = t('files.MoveInvalidTarget')
      return
    }
    moves = moveTargets(subject.sources, target)
  } else {
    const from = subject.sources[0]
    const to = resolveMovePath(getCurrentPath(), input)
    if (to === from) {
      // unchanged: nothing to do
      moveOpen.value = false
      return
    }
    if (to === null || to.startsWith(from + '/')) {
      moveError.value = t('files.MoveInvalidPath')
      return
    }
    moves = [{ from, to }]
  }
  moveOpen.value = false
  await runMoves(moves, { confirmOverwrite: !subject.folder })
}
</script>

<template>
  <section
    v-hotkey="'Control+a'"
    :class="['card', 'file-manager', dragging ? 'is-dragging' : '', dragSources ? 'is-moving' : '']"
    @hotkey="selectAll()"
    @dragenter="onDragEnter"
    @dragover="onDragOver"
    @dragleave="onDragLeave"
    @drop="onDrop"
  >
    <div class="file-toolbar">
      <nav class="file-breadcrumbs" :aria-label="t('files.Path')">
        <ol>
          <li>
            <button
              type="button"
              :class="['crumb', 'crumb-root', dropTarget === 'crumb:0' ? 'is-drop-target' : '']"
              :aria-label="t('files.Root')"
              :data-tooltip="dragSources ? null : t('files.Root')"
              @click="goToDepth(0)"
              @dragover="onTargetDragOver($event, 'crumb:0', crumbTargetPath(0))"
              @dragleave="onTargetDragLeave($event, 'crumb:0')"
              @drop="onTargetDrop($event, crumbTargetPath(0))"
            ><icon name="server-root" /></button>
          </li>
          <li v-for="crumb in crumbs" :key="crumb.depth">
            <icon name="path-separator" class="crumb-separator" />
            <button
              v-if="crumb.depth < crumbs.length"
              type="button"
              :class="['crumb', dropTarget === 'crumb:' + crumb.depth ? 'is-drop-target' : '']"
              @click="goToDepth(crumb.depth)"
              @dragover="onTargetDragOver($event, 'crumb:' + crumb.depth, crumbTargetPath(crumb.depth))"
              @dragleave="onTargetDragLeave($event, 'crumb:' + crumb.depth)"
              @drop="onTargetDrop($event, crumbTargetPath(crumb.depth))"
              v-text="crumb.name"
            />
            <span v-else class="crumb crumb-current" aria-current="page" v-text="crumb.name" />
          </li>
        </ol>
      </nav>
      <div v-if="selection.length === 0" class="file-actions">
        <btn v-if="canEdit" v-hotkey="'f a'" variant="icon" :tooltip="t('files.ArchiveCurrent')" :aria-label="t('files.ArchiveCurrent')" @click="archiveCurrentDirectory()"><icon name="archive" /></btn>
        <upload v-if="canEdit" :path="getCurrentPath()" :server="server" :listing="files" hotkey="f u" @uploaded="refresh()" />
        <upload v-if="canEdit && allowDirectoryUpload" :path="getCurrentPath()" :server="server" :listing="files" folder hotkey="f d" @uploaded="refresh()" />
        <btn v-if="canEdit" v-hotkey="'f c f'" variant="icon" :tooltip="t('files.CreateFile')" :aria-label="t('files.CreateFile')" @click="startCreateFile()"><icon name="file-create" /></btn>
        <btn v-if="canEdit" v-hotkey="'f c d'" variant="icon" :tooltip="t('files.CreateFolder')" :aria-label="t('files.CreateFolder')" @click="startCreateFolder()"><icon name="folder-create" /></btn>
        <btn v-hotkey="'f r'" variant="icon" :tooltip="t('files.Refresh')" :aria-label="t('files.Refresh')" @click="refresh(true)"><icon name="reload" /></btn>
      </div>
      <div v-else class="file-actions file-selection-actions">
        <span class="selection-count" v-text="t('files.Selected', undefined, selection.length)" />
        <btn v-if="canEdit" v-hotkey="'f s m'" variant="icon" :tooltip="t('files.MoveSelected', undefined, selection.length)" :aria-label="t('files.MoveSelected', undefined, selection.length)" @click="startMoveSelected()"><icon name="file-move-to" /></btn>
        <btn v-if="canEdit" v-hotkey="'f s a'" variant="icon" :tooltip="t('files.ArchiveSelected')" :aria-label="t('files.ArchiveSelected')" @click="newItemName = ''; archiveSelectedOpen = true"><icon name="archive" /></btn>
        <btn v-if="canEdit" v-hotkey="'f s d'" variant="icon" :tooltip="t('files.DeleteSelected', undefined, selection.length)" :aria-label="t('files.DeleteSelected', undefined, selection.length)" @click="deleteSelected()"><icon name="remove" /></btn>
        <btn v-hotkey="'Escape'" variant="icon" :tooltip="t('files.DeselectAll')" :aria-label="t('files.DeselectAll')" @click="deselectAll()"><icon name="close" /></btn>
      </div>
    </div>

    <div class="file-table" role="table" :aria-label="t('servers.Files')">
      <div class="file-row file-head" role="row">
        <span class="file-check" role="columnheader">
          <input type="checkbox" :checked="allSelected" :indeterminate="selection.length > 0 && !allSelected" :disabled="selectable.length === 0" :aria-label="t('files.SelectAll')" @change="toggleAll()" />
        </span>
        <span class="file-name" role="columnheader" v-text="t('common.Name')" />
        <span class="file-size" role="columnheader" v-text="t('files.Size')" />
        <span class="file-modified" role="columnheader" v-text="t('files.Modified')" />
        <span class="file-menu" role="columnheader"><span class="sr-only" v-text="t('servers.Actions')" /></span>
      </div>
      <div v-if="!Array.isArray(files)" class="file-skeleton" aria-busy="true">
        <div v-for="i in 6" :key="i" class="file-row"><span class="skeleton" :style="{ width: (30 + (i * 37) % 50) + '%' }" /></div>
      </div>
      <div v-else v-hotkey="'f l'" class="file-body" role="rowgroup" @hotkey="fileListHotkey">
        <div
          v-for="(file, index) in files"
          :key="file.name"
          :ref="trackFileEl(index)"
          role="row"
          tabindex="0"
          :class="['file-row', 'file', file.isFile ? 'is-file' : 'is-folder', file.isSelected ? 'selected' : '', dropTarget === 'row:' + file.name ? 'is-drop-target' : '', dragSources && dragSources.indexOf(joinPath(currentPath, file.name)) !== -1 ? 'is-drag-source' : '']"
          :draggable="canDrag(file) ? 'true' : 'false'"
          @click="openFile(file)"
          @dragstart="onRowDragStart($event, file)"
          @dragend="onRowDragEnd"
          @dragover="onTargetDragOver($event, 'row:' + file.name, rowTargetPath(file))"
          @dragleave="onTargetDragLeave($event, 'row:' + file.name)"
          @drop="onTargetDrop($event, rowTargetPath(file))"
          @keydown.enter="openFile(file)"
          @keydown.space.prevent="file.name !== '..' && (file.isSelected = !file.isSelected)"
        >
          <span class="file-check" role="cell" @click.stop @keydown.stop>
            <input v-if="file.name !== '..'" v-model="file.isSelected" type="checkbox" tabindex="-1" :aria-label="t(file.isSelected ? 'files.Deselect' : 'files.Select')" />
          </span>
          <span class="file-name" role="cell">
            <icon :class="['file-icon', file.isFile ? '' : 'folder-icon']" :name="fileIcon(file)" />
            <span class="truncate" :title="file.name" v-text="file.name" />
          </span>
          <span class="file-size" role="cell" v-text="file.isFile ? formatBytes(file.size, locale, 1) : ''" />
          <span class="file-modified" role="cell" :title="file.modifyTime ? formatDateTime(file.modifyTime * 1000, locale) : ''" v-text="file.modifyTime ? formatRelativeTime(file.modifyTime * 1000, locale) : ''" />
          <span class="file-menu" role="cell">
            <context-menu :title="file.name" :actions="contextActionsForFile(file)" menu-class="file-context-menu" context-target=".file-row">
              <template #title>
                <li class="context-title">
                  <span class="name" v-text="file.name" />
                  <span v-if="file.isFile" class="size" v-text="formatBytes(file.size, locale, 1)" />
                </li>
              </template>
              <template #activator="contextMenu">
                <btn v-if="contextMenu.canOpen" tabindex="-1" variant="icon" :aria-label="t('servers.Actions')" @click.stop="contextMenu.onClick">
                  <icon name="menu" />
                </btn>
              </template>
            </context-menu>
          </span>
        </div>
        <div v-if="files.filter(f => f.name !== '..').length === 0" class="empty-state file-empty">
          <icon name="folder-open" />
          <p v-text="t('files.EmptyFolder')" />
          <p v-if="canEdit" class="text-subtle" v-text="t('files.DropHint')" />
        </div>
      </div>
    </div>

    <div v-if="dragging" class="file-drop-overlay" aria-hidden="true">
      <icon name="upload-drop" />
      <span v-text="t('files.DropToUpload', { path: '/' + getCurrentPath() })" />
    </div>
    <upload v-if="canEdit" ref="uploader" headless :path="getCurrentPath()" :server="server" :listing="files" @uploaded="refresh()" />

    <overlay v-model="fileSizeWarn" closable :title="t('files.OpenLargeFile')">
      <div class="form-actions">
        <btn @click="fileSizeWarn = false"><icon name="close" />{{ t('common.Cancel') }}</btn>
        <btn color="primary" @click="openFile(fileSizeWarnSubject, true)"><icon name="check" />{{ t('files.OpenAnyways') }}</btn>
      </div>
    </overlay>
    <overlay v-model="createFileOpen" closable :title="t('files.CreateFile')">
      <form @submit.prevent="createFile()">
        <text-field v-model="newItemName" autofocus />
        <div class="form-actions">
          <btn color="primary" :disabled="!newItemName || newItemName.trim() === ''" @click="createFile()"><icon name="check" />{{ t('files.CreateFile') }}</btn>
        </div>
      </form>
    </overlay>
    <overlay v-model="createFolderOpen" closable :title="t('files.CreateFolder')">
      <form @submit.prevent="createFolder()">
        <text-field v-model="newItemName" autofocus />
        <div class="form-actions">
          <btn color="primary" :disabled="!newItemName || newItemName.trim() === ''" @click="createFolder()"><icon name="check" />{{ t('files.CreateFolder') }}</btn>
        </div>
      </form>
    </overlay>
    <overlay v-model="moveOpen" closable :title="moveSubject && moveSubject.folder ? t('files.MoveSelectedTitle', undefined, moveSubject.sources.length) : t('files.MoveTitle', { name: moveSubject ? moveSubject.name : '' })">
      <form class="file-move-form" @submit.prevent="submitMove()">
        <text-field v-model="moveInput" autofocus :error="moveError" :hint="moveSubject && moveSubject.folder ? t('files.MoveFolderHint') : t('files.MovePathHint')" @update:model-value="moveError = ''" />
        <div class="form-actions">
          <btn color="primary" :disabled="!moveInput || moveInput.trim() === ''" @click="submitMove()"><icon name="check" />{{ t('files.MoveSubmit') }}</btn>
        </div>
      </form>
    </overlay>
    <overlay v-model="archiveSelectedOpen" closable :title="t('files.ArchiveSelectedName')">
      <form @submit.prevent="archiveSelected()">
        <text-field v-model="newItemName" autofocus />
        <div class="form-actions">
          <btn color="primary" :disabled="!newItemName || newItemName.trim() === ''" @click="archiveSelected()"><icon name="check" />{{ t('files.ArchiveSelected') }}</btn>
        </div>
      </form>
    </overlay>
    <overlay v-model="loading" class="loader-overlay">
      <loader />
    </overlay>
    <overlay v-model="editorOpen" class="editor">
      <editor v-if="openedFile" v-model="openedFile" :read-only="!canEdit" @save="saveFile($event)" @close="editorOpen = false" />
    </overlay>
  </section>
</template>
