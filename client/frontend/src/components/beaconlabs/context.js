import { reactive, computed, inject, provide } from 'vue'
import { BL_BASE, buildAction, cleanParams, describeError } from '@/utils/beaconlabs'

const KEY = Symbol('beaconlabs')

// Shared state and API helpers of the BeaconLabs page. Created once by
// views/BeaconLabs.vue and injected by the tab components with useBeaconLabs().
//
// Reads go through `fetch`, which throws a described error ({ status, code,
// msg }) instead of raising the global error toast, so tabs can show inline
// states (setup incomplete, table missing, proxy down). Writes use the JS API
// client and keep the toast on failure.
export function provideBeaconLabs(api, events) {
  const ctx = reactive({
    status: null,
    state: null,
    metrics: null,
    server: '',
    // last action result shown in the console output dialog
    lastResult: null
  })

  const readOnly = computed(() => !ctx.status || !!ctx.status.readOnly)
  const canManage = computed(() => api.auth.hasScope('beaconlabs.manage'))
  const canIps = computed(() => api.auth.hasScope('beaconlabs.ips.view'))
  const canSettings = computed(() => api.auth.hasScope('beaconlabs.settings'))
  // actions are possible: scope held and read-only mode off
  const canAct = computed(() => canManage.value && !readOnly.value)
  const proxies = computed(() => (ctx.status && ctx.status.proxyServers) || [])
  const proxyName = computed(() => {
    const p = proxies.value.find(s => s.identifier === ctx.server) || proxies.value[0]
    return p ? p.name || p.identifier : ''
  })
  const predefinedReasons = computed(() => (ctx.state && ctx.state.plugin && ctx.state.plugin.predefinedReasons) || [])

  async function fetch(path, params = {}, { proxy = false } = {}) {
    let failure = null
    const query = cleanParams(proxy ? { ...params, server: ctx.server } : params)
    const res = await api.get(BL_BASE + path, query, {}, {
      onError: e => {
        failure = describeError(e)
        return { data: undefined }
      }
    })
    if (failure) throw failure
    return res ? res.data : undefined
  }

  async function loadStatus() {
    ctx.status = await fetch('/status')
    const ids = (ctx.status.proxyServers || []).map(s => s.identifier)
    if (ids.indexOf(ctx.server) === -1) ctx.server = ids[0] || ''
    return ctx.status
  }

  async function loadState() {
    ctx.state = await fetch('/state', {}, { proxy: true })
    return ctx.state
  }

  async function loadMetrics() {
    try {
      ctx.metrics = await fetch('/metrics')
    } catch (e) {
      ctx.metrics = null
      throw e
    }
    return ctx.metrics
  }

  // Validates and runs a console action. Returns the result
  // ({ server, command, output }) or throws { field } for invalid input.
  async function runAction(action, form = {}) {
    const built = buildAction(action, { ...form, proxyServer: ctx.server })
    if (built.error) throw { field: built.error }
    const result = await api.beaconlabs.runAction({ waitMs: 1200, ...built.payload })
    ctx.lastResult = { action, ...result }
    events.emit('beaconlabs:changed', action)
    return result
  }

  const value = { ctx, api, events, fetch, loadStatus, loadState, loadMetrics, runAction, readOnly, canManage, canIps, canSettings, canAct, proxies, proxyName, predefinedReasons }
  provide(KEY, value)
  return value
}

export function useBeaconLabs() {
  return inject(KEY)
}
