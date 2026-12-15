import { reactive } from 'vue'
import { BL_BASE } from '@/utils/beaconlabs'

// Optional Fugu pages that an admin switches on in the panel settings. Routes
// with `meta.feature: '<name>'` are only listed in the sidebar while the flag
// is on (utils/beaconlabs.js isFeatureVisible).
export const featureFlags = reactive({
  beaconlabs: false
})

// GET /api/beaconlabs/status works while the page is disabled. Errors (no
// scope, a backend without the integration) just leave the flag off, so they
// are handled here instead of the global error toast.
export async function refreshFeatureFlags(api) {
  if (!api.auth.isLoggedIn() || !api.auth.hasScope('beaconlabs.view')) {
    featureFlags.beaconlabs = false
    return
  }
  const res = await api.get(`${BL_BASE}/status`, {}, {}, { onError: () => ({ data: {} }) })
  featureFlags.beaconlabs = !!(res && res.data && res.data.enabled)
}
