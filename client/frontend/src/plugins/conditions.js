import { ref } from 'vue'

// Fugu: the condition evaluator is a 1.6 MB wasm module that only the
// variable forms with conditional groups need, so it is loaded on first use
// instead of on every page load. Until it is ready, conditions evaluate to
// false (the group stays hidden, as before evaluation) and callers that
// render reactively update once it has loaded.
export function createConditions(load = () => import('pufferpanel-conditions/conditions.js')) {
  const ready = ref(false)
  let impl = null
  let loading = null

  function ensureLoaded() {
    if (!loading) {
      loading = load()
        .then(async mod => {
          await mod.default()
          impl = mod.resolve_if
          ready.value = true
          return impl
        })
        .catch(e => {
          loading = null
          console.error('loading the condition evaluator failed', e)
          throw e
        })
    }
    return loading
  }

  function resolveIf(condition, data) {
    // read the ref so render functions and computeds re-run when it loads
    if (!ready.value) {
      ensureLoaded().catch(() => {})
      return false
    }
    return impl(condition, data)
  }

  return { resolveIf, ensureLoaded, ready }
}

export default {
  install: (app) => {
    const { resolveIf } = createConditions()
    app.config.globalProperties.$conditions = resolveIf
    app.provide('conditions', resolveIf)
    window.pufferpanel.conditions = resolveIf
  }
}
