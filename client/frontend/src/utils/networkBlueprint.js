// The blueprint editor: a readable view of the spec JSON the editor keeps.

// blueprintSummary is the one line under a blueprint's name in the list
export function blueprintSummary(b = {}) {
  const spec = b.spec || {}
  return {
    software: spec.software?.type || '',
    version: spec.software?.version || '',
    plugins: (spec.plugins || []).length,
    files: (spec.config || []).length,
    autoUpdate: !!spec.autoUpdate?.enabled,
    temporary: !!spec.temporary?.enabled
  }
}

// configPatches lists the config patches by file: [{ path, patches: [{ index, op, key, value }] }]
export function configPatches(spec) {
  return (spec?.config || [])
    .filter((f) => f && f.path)
    .map((f) => ({
      path: f.path,
      patches: (Array.isArray(f.patches) ? f.patches : []).map((p, index) => ({
        index,
        op: p.op || 'set',
        key: p.path ?? '',
        value: p.value === undefined ? '' : typeof p.value === 'string' ? p.value : JSON.stringify(p.value)
      })),
      other: !Array.isArray(f.patches)
    }))
}

// removePatch drops one patch, and the file entry once it has none left
// and carries nothing else (such as a whole file's content)
export function removePatch(spec, path, index) {
  const list = spec?.config || []
  const i = list.findIndex((f) => f.path === path)
  if (i < 0 || !Array.isArray(list[i].patches)) return false
  list[i].patches.splice(index, 1)
  const rest = Object.keys(list[i]).filter((k) => k !== 'path' && k !== 'patches')
  if (!list[i].patches.length && !rest.length) list.splice(i, 1)
  return true
}
