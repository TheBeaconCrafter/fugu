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
// returns [{ file: File, path: 'dir/file.txt' }]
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
    do {
      batch = await new Promise((resolve, reject) => reader.readEntries(resolve, reject))
      for (const child of batch) await walkEntry(child, prefix + entry.name + '/', out)
    } while (batch.length > 0)
  }
}

// parent folders (relative, deepest last) that need to exist for the given
// relative file paths, e.g. ['a/b/c.txt'] -> ['a', 'a/b']
export function foldersFor(paths) {
  const set = new Set()
  for (const p of paths) {
    const parts = p.split('/')
    parts.pop()
    for (let i = 1; i <= parts.length; i++) set.add(parts.slice(0, i).join('/'))
  }
  return [...set].sort((a, b) => a.split('/').length - b.split('/').length || a.localeCompare(b))
}
