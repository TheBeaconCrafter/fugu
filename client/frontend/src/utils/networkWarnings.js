export function warningGroups(warnings = []) {
  const groups = new Map(
    ['errors', 'version-drift', 'temporary', 'plugin-drift', 'not-on-proxy', 'other'].map((key) => [key, []])
  )
  for (const warning of warnings || []) {
    const { kind, severity } = warning
    let key = kind
    if (severity === 'error' || kind?.endsWith('-error')) key = 'errors'
    else if (kind?.startsWith('temporary-')) key = 'temporary'
    groups.get(groups.has(key) ? key : 'other').push(warning)
  }
  const rank = { error: 0, warning: 1, info: 2 }
  const compare = (a, b) => (rank[a.severity] ?? 3) - (rank[b.severity] ?? 3)
  return [...groups]
    .filter(([, items]) => items.length)
    .map(([key, items]) => ({ key, items: items.sort(compare) }))
    .sort((a, b) => compare(a.items[0], b.items[0]))
}

export function warningTitle({ kind, message }) {
  if (kind !== 'plugin-drift' && kind !== 'version-drift') return message
  const versions = message.indexOf(': ')
  return versions < 0 ? message : message.slice(0, versions)
}
