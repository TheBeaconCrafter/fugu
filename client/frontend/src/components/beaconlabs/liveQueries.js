import { ref } from 'vue'

// Read-only live queries of the BeaconLabs overview ("who is online", "proxies",
// ...). Each one sends a console command to the proxy, so they only run when the
// user asks for them: `load()` only lists the queries (no console command), and
// `run(name)` is called from a button. Never call `run` when a view opens.
export function useLiveQueries(bl) {
  const queries = ref([])
  const query = ref('players')
  const live = ref(null)
  const liveError = ref(null)
  const liveRunning = ref(false)

  // lists the queries (GET /live answers from the panel, nothing is sent to the proxy)
  async function load() {
    try {
      queries.value = (await bl.fetch('/live')) || []
    } catch {
      queries.value = []
    }
    if (queries.value.length && !queries.value.some(q => q.name === query.value)) query.value = queries.value[0].name
    return queries.value
  }

  // runs a query on the proxy console (GET /live/:name)
  async function run(name = query.value) {
    query.value = name
    liveRunning.value = true
    liveError.value = null
    try {
      live.value = await bl.fetch('/live/' + encodeURIComponent(name), { waitMs: 1000 }, { proxy: true })
    } catch (e) {
      live.value = null
      liveError.value = e
    } finally {
      liveRunning.value = false
    }
  }

  return { queries, query, live, liveError, liveRunning, load, run }
}
