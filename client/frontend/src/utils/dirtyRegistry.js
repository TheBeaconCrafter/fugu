// Fugu: collects the forms of a page that have unsaved changes, so one
// "unsaved changes" bar can save or discard all of them (views/Settings.vue).
//
// An entry is { isDirty(), count?(), validate?(), save(), discard() }.
// `store` may be a Vue reactive Map so the bar updates by itself.

export function createDirtyRegistry(store = new Map()) {
  function register(id, entry) {
    store.set(id, entry)
    return () => unregister(id)
  }

  function unregister(id) {
    store.delete(id)
  }

  function dirtyIds() {
    const ids = []
    for (const [id, entry] of store) {
      if (entry.isDirty()) ids.push(id)
    }
    return ids
  }

  function count() {
    let n = 0
    for (const id of dirtyIds()) {
      const entry = store.get(id)
      n += typeof entry.count === 'function' ? entry.count() : 1
    }
    return n
  }

  // Validates every dirty entry first and saves nothing if one is invalid.
  // Then saves in registration order; a failing save does not stop the
  // others. Returns { ok, invalid: [ids], failed: [{ id, error }] }.
  async function saveAll() {
    const ids = dirtyIds()
    const invalid = ids.filter(id => {
      const entry = store.get(id)
      return typeof entry.validate === 'function' && entry.validate() === false
    })
    if (invalid.length > 0) return { ok: false, invalid, failed: [] }
    const failed = []
    for (const id of ids) {
      try {
        await store.get(id).save()
      } catch (error) {
        failed.push({ id, error })
      }
    }
    return { ok: failed.length === 0, invalid: [], failed }
  }

  function discardAll() {
    for (const id of dirtyIds()) store.get(id).discard()
  }

  return { register, unregister, dirtyIds, count, saveAll, discardAll, isDirty: () => dirtyIds().length > 0 }
}
