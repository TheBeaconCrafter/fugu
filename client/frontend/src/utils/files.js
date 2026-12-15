// Pure helpers for the server file manager.

export const ARCHIVE_EXTENSIONS = [
  '.7z', '.bz2', '.gz', '.lz', '.lzma', '.rar', '.tar', '.tgz', '.xz', '.zip', '.zipx'
]

export function isArchive(file) {
  if (!file || !file.isFile || typeof file.name !== 'string') return false
  const name = file.name.toLowerCase()
  return ARCHIVE_EXTENSIONS.some(ext => name.endsWith(ext))
}

// folders first, then case insensitive by name; ".." always on top
export function sortFiles(a, b) {
  if (a.name === '..') return -1
  if (b.name === '..') return 1
  if (a.isFile && !b.isFile) return 1
  if (!a.isFile && b.isFile) return -1
  const an = a.name.toLowerCase()
  const bn = b.name.toLowerCase()
  if (an < bn) return -1
  if (an > bn) return 1
  return 0
}

// icon name for the Icon component (semantic names map to mdi in _icons.scss)
export function fileIcon(file) {
  if (!file.isFile) return file.name === '..' ? 'folder-parent' : 'folder'
  if (!file.extension) return 'file'
  return 'file-' + file.extension.substring(1).toLowerCase()
}

// joins path segments ([{ name }] or strings) into "a/b/c"
export function joinPath(segments, name) {
  const parts = segments.map(s => (typeof s === 'string' ? s : s.name)).filter(p => p !== '' && p !== undefined)
  if (name !== undefined && name !== '') parts.push(name)
  return parts.join('/')
}

// breadcrumb entries for a path, index = number of segments to keep
export function breadcrumbs(segments) {
  return segments.map((s, i) => ({ name: typeof s === 'string' ? s : s.name, depth: i + 1 }))
}

// Collects files from a drop event. Uses the entries API when available so
// dropped folders are walked recursively; every result has a relative path.
// Empty folders come back as { path, directory: true } so they are created too.
// returns [{ file: File, path: 'dir/file.txt' } | { path: 'dir/empty', directory: true }]
export async function filesFromDataTransfer(dataTransfer) {
  if (!dataTransfer) return []
  const items = dataTransfer.items ? [...dataTransfer.items] : []
  const entries = items
    .filter(i => i.kind === 'file')
    .map(i => (typeof i.webkitGetAsEntry === 'function' ? i.webkitGetAsEntry() : null))
  if (entries.length > 0 && entries.every(e => e)) {
    const out = []
    for (const entry of entries) await walkEntry(entry, '', out)
    return out
  }
  return [...(dataTransfer.files || [])].map(file => ({ file, path: file.name }))
}

async function walkEntry(entry, prefix, out) {
  if (entry.isFile) {
    const file = await new Promise((resolve, reject) => entry.file(resolve, reject))
    out.push({ file, path: prefix + entry.name })
  } else if (entry.isDirectory) {
    const reader = entry.createReader()
    let batch
    let empty = true
    do {
      batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject))
      if (batch.length > 0) empty = false
      for (const child of batch) await walkEntry(child, prefix + entry.name + '/', out)
    } while (batch.length > 0)
    if (empty) out.push({ path: prefix + entry.name, directory: true })
  }
}

// parent folders (relative, deepest last) that need to exist for the given
// relative file paths, e.g. ['a/b/c.txt'] -> ['a', 'a/b']; extra folders
// (empty dropped folders) are created including themselves
export function foldersFor(paths, folders = []) {
  const set = new Set()
  const add = (parts) => {
    for (let i = 1; i <= parts.length; i++) set.add(parts.slice(0, i).join('/'))
  }
  for (const p of paths) {
    const parts = p.split('/')
    parts.pop()
    add(parts)
  }
  for (const f of folders) add(f.split('/').filter(Boolean))
  return [...set].sort((a, b) => a.split('/').length - b.split('/').length || a.localeCompare(b))
}

// --- moving files -------------------------------------------------------------

// dataTransfer type that marks drags of rows inside the file manager, so they
// are never mistaken for files dragged in from the OS
export const INTERNAL_DRAG_TYPE = 'application/x-fugu-files'

export function isInternalDrag(types) {
  return [...(types || [])].indexOf(INTERNAL_DRAG_TYPE) !== -1
}

export function isOsFileDrag(types) {
  const list = [...(types || [])]
  return list.indexOf('Files') !== -1 && list.indexOf(INTERNAL_DRAG_TYPE) === -1
}

export function parentPath(path) {
  const i = path.lastIndexOf('/')
  return i === -1 ? '' : path.substring(0, i)
}

export function baseName(path) {
  return path.substring(path.lastIndexOf('/') + 1)
}

// true when every source path (relative to the server root) can be moved
// into the folder `target` ('' is the root): not onto itself, not into its
// own descendant and not where it already is
export function canDropInto(sources, target) {
  if (!Array.isArray(sources) || sources.length === 0) return false
  return sources.every(src => {
    if (!src) return false
    if (src === target) return false
    if (target.startsWith(src + '/')) return false
    return parentPath(src) !== target
  })
}

// [{ from, to }] for moving the sources into the folder `target`
export function moveTargets(sources, target) {
  return sources.map(from => ({ from, to: joinPath([target], baseName(from)) }))
}

// Resolves what the user typed in the move dialog: absolute ("/a/b") from the
// server root, otherwise relative to `currentDir`. "." and ".." are resolved;
// returns null for an empty result or one that leaves the server root.
export function resolveMovePath(currentDir, input) {
  if (typeof input !== 'string') return null
  const value = input.trim()
  if (value === '') return null
  const parts = value.startsWith('/') ? [] : (currentDir || '').split('/').filter(Boolean)
  for (const seg of value.split('/')) {
    if (seg === '' || seg === '.') continue
    if (seg === '..') {
      if (parts.length === 0) return null
      parts.pop()
    } else {
      parts.push(seg)
    }
  }
  return parts.length === 0 ? null : parts.join('/')
}
