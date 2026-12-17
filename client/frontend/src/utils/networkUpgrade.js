// The software upgrade screen: its request and the one line summary of what
// changes ("26.1.2 ×1, 1.21.4 ×2" → "paper 26.3").

// one collator for every comparison: localeCompare with options builds a new one per call, which made sorting
// a large network's lists take milliseconds (same order: localeCompare is defined by Intl.Collator)
const numericCollator = new Intl.Collator('en', { numeric: true })
const numeric = (a, b) => numericCollator.compare(String(a), String(b))

export function upgradeRequest({ servers, target, artifact, backup, restart = 'none' }) {
  const request = { selector: { servers: [...servers] }, restart }
  if (backup) request.backup = true
  request.target = artifact
    ? { artifact }
    : { type: target.software, version: target.version, ...(target.build ? { build: target.build } : {}) }
  return request
}

// upgradeSummary: the versions the selection runs now and what it runs after
export function upgradeSummary(selection = [], target = {}, artifact = '') {
  const counts = new Map()
  for (const r of selection) {
    const v = r.version || '?'
    counts.set(v, (counts.get(v) || 0) + 1)
  }
  const from = [...counts]
    .sort(([a], [b]) => numeric(b, a))
    .map(([v, n]) => (n > 1 ? `${v} ×${n}` : v))
    .join(', ')
  const to = artifact
    ? ''
    : [target.software, target.version, target.build ? `build ${target.build}` : ''].filter(Boolean).join(' ')
  return { from, to: target.version || artifact ? to : '' }
}
