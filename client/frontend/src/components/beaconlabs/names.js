import { reactive } from 'vue'
import { namesToFetch } from '@/utils/beaconlabsInsights'

// Shared UUID -> name cache of the BeaconLabs page. Names come from the plugin
// database first; with remote=true the panel asks Mojang (cached server side)
// for online mode UUIDs nobody on the network has a name for. Unknown UUIDs
// are stored as '' so they are not asked for again; the UI falls back to the
// UUID itself.
const known = reactive({})
const pending = new Set()

export function cachedName(uuid) {
  if (typeof uuid !== 'string') return ''
  return known[uuid.toLowerCase()] || ''
}

// fetch: the context's bl.fetch. Errors are swallowed, the UUID stays shown.
export async function resolveNames(fetch, uuids) {
  const chunks = namesToFetch(uuids, known, pending)
  await Promise.all(chunks.map(async chunk => {
    chunk.forEach(u => pending.add(u))
    try {
      const res = (await fetch('/names', { uuid: chunk.join(','), remote: 'true' })) || {}
      chunk.forEach(u => { known[u] = typeof res[u] === 'string' ? res[u] : '' })
    } catch {
      // try again on the next render that needs it
    } finally {
      chunk.forEach(u => pending.delete(u))
    }
  }))
}
