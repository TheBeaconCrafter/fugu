// Helpers for the automations Export and Import buttons.

// The largest YAML file the import accepts (the server limit, automations.MaxImportSize).
export const MAX_IMPORT_BYTES = 2 << 20

// exportFileName names an export: every automation or a single one by name.
export function exportFileName(automations, date = new Date()) {
  const day = date.toISOString().slice(0, 10)
  if (automations && automations.length === 1) {
    const slug = String(automations[0].name || '')
      .toLowerCase()
      .replace(/[^a-z0-9]+/g, '-')
      .replace(/^-+|-+$/g, '')
      .slice(0, 60)
    if (slug) return `automation-${slug}-${day}.yaml`
  }
  return `fugu-automations-${day}.yaml`
}

// summarizeImport counts the actions of an import result and tells whether applying would change anything.
export function summarizeImport(result) {
  const counts = { create: 0, update: 0, unchanged: 0 }
  const items = (result && result.items) || []
  for (const item of items) {
    if (Object.prototype.hasOwnProperty.call(counts, item.action)) counts[item.action]++
  }
  const notes = []
  for (const item of items) {
    for (const note of item.notes || []) notes.push(`${item.name}: ${note}`)
  }
  return { ...counts, total: items.length, changes: counts.create + counts.update, notes }
}

// checkImportText returns an i18n key for an obviously unusable file or text, or null.
export function checkImportText(text) {
  if (!text || !String(text).trim()) return 'automations.ImportEmpty'
  if (new Blob([text]).size > MAX_IMPORT_BYTES) return 'automations.ImportTooLarge'
  if (!/^\s*kind:\s*AutomationList\s*$/m.test(text)) return 'automations.ImportNotAutomations'
  return null
}

// importErrorText turns a failed import request into a message, keeping the field the server named.
export function importErrorText(err) {
  // a raw axios error carries response.data, the api client's own error object carries the body as response
  const res = err && err.response
  const data = res && (res.data !== undefined ? res.data : res)
  const e = data && data.error ? data.error : data
  if (e && e.metadata && e.metadata.field) return `${e.metadata.field}: ${e.metadata.reason || e.msg || ''}`.trim()
  if (e && e.msg) return e.msg
  return (err && err.message) || ''
}

// downloadText saves text as a file through a temporary link.
export function downloadText(text, name, type = 'application/yaml') {
  const url = URL.createObjectURL(new Blob([text], { type }))
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.appendChild(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 1000)
}
