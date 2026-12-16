import { reactive } from 'vue'
import { BL_BASE } from '@/utils/beaconlabs'

// Optional Fugu pages that an admin switches on in the panel settings. Routes
// with `meta.feature: '<name>'` are only listed in the sidebar while the flag
// is on (utils/beaconlabs.js isFeatureVisible).
export const featureFlags = reactive({
  beaconlabs: false,
  network: false
})

// The status endpoints work while a page is disabled. Errors (no scope, a
// backend without the feature) just leave the flag off, so they are handled
// here instead of the global error toast.
const FEATURES = [
  { flag: 'beaconlabs', scope: 'beaconlabs.view', url: `${BL_BASE}/status` },
  { flag: 'network', scope: 'network.view', url: '/api/network/status' }
]

export async function refreshFeatureFlags(api) {
  await Promise.all(FEATURES.map(async f => {
    if (!api.auth.isLoggedIn() || !api.auth.hasScope(f.scope)) {
      featureFlags[f.flag] = false
      return
    }
    const res = await api.get(f.url, {}, {}, { onError: () => ({ data: {} }) })
    featureFlags[f.flag] = !!(res && res.data && res.data.enabled)
  }))
}
