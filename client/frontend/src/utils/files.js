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

// --- upload conflicts -----------------------------------------------------------
// Upload entries use paths relative to the upload folder ('a.txt',
// 'world/level.dat'); listings map such a relative folder ('' is the upload
// folder itself) to the daemon's listing of it ([{ name, isFile }]).

function findInListing(listing, name) {
  if (!Array.isArray(listing)) return undefined
  return listing.find(f => f && f.name === name && name !== '..')
}

// folders (relative, parents before children) that an upload writes into
function uploadDirs(entries) {
  const files = entries.filter(e => !e.directory).map(e => e.path)
  const folders = entries.filter(e => e.directory).map(e => e.path)
  return ['', ...foldersFor(files, folders)]
}

// Loads the listings that are needed to find conflicts. The upload folder's
// listing is passed in (it is already shown), nested folders are only
// fetched when their parent listing says they exist as a folder, so no
// request ever hits a missing path. At most `maxFetches` folders are fetched;
// folders past that limit are left unchecked.
export async function collectListings(entries, rootListing, fetchDir, maxFetches = 25) {
  const listings = new Map([['', Array.isArray(rootListing) ? rootListing : []]])
  let fetches = 0
  for (const dir of uploadDirs(entries || [])) {
    if (dir === '' || listings.has(dir)) continue
    const existing = findInListing(listings.get(parentPath(dir)), baseName(dir))
    if (!existing || existing.isFile) continue
    if (fetches >= maxFetches) break
    fetches++
    try {
      const res = await fetchDir(dir)
      if (Array.isArray(res)) listings.set(dir, res)
    } catch {
      // unchecked folder: its files upload as before
    }
  }
  return listings
}

// Conflicts of an upload with what is already there:
//   { path, kind: 'file' }    a file of that name exists and would be overwritten
//   { path, kind: 'folder' }  a folder exists where a file goes (never uploaded)
//   { path, kind: 'blocked' } a file exists where a folder of the upload goes;
//                             everything below that path is skipped
// Sorted by path; a blocked folder is reported once, not per file below it.
export function findUploadConflicts(entries, listings) {
  const out = new Map()
  const blocked = []
  for (const dir of uploadDirs(entries || [])) {
    if (dir === '' || blocked.some(b => dir.startsWith(b + '/'))) continue
    const existing = findInListing(listings.get(parentPath(dir)), baseName(dir))
    if (existing && existing.isFile) {
      blocked.push(dir)
      out.set(dir, { path: dir, kind: 'blocked' })
    }
  }
  for (const e of entries || []) {
    if (e.directory || blocked.some(b => e.path.startsWith(b + '/'))) continue
    const existing = findInListing(listings.get(parentPath(e.path)), baseName(e.path))
    if (existing) out.set(e.path, { path: e.path, kind: existing.isFile ? 'file' : 'folder' })
  }
  return [...out.values()].sort((a, b) => a.path.localeCompare(b.path))
}

// The entries to upload after the user decided: `overwrite` holds the paths
// of 'file' conflicts to replace, all other conflicts are skipped.
export function resolveUploadConflicts(entries, conflicts, overwrite = new Set()) {
  const skip = new Set()
  const blocked = []
  for (const c of conflicts || []) {
    if (c.kind === 'blocked') blocked.push(c.path)
    else if (c.kind === 'folder' || !overwrite.has(c.path)) skip.add(c.path)
  }
  return (entries || []).filter(e => {
    if (blocked.some(b => e.path === b || e.path.startsWith(b + '/'))) return false
    return e.directory || !skip.has(e.path)
  })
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
