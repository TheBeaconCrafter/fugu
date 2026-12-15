// Fugu: adds one or more comma separated values to a tag list (TagsField).
// Returns the same array when nothing new was added.
export function addTag(list, text) {
  const parts = String(text || '').split(',').map(e => e.trim()).filter(Boolean)
  const next = [...list]
  for (const p of parts) {
    if (!next.includes(p)) next.push(p)
  }
  return next.length === list.length ? list : next
}
