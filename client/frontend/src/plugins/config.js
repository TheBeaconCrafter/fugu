import { ref, watch } from 'vue'
import { readPanelIcon } from '@/utils/panelAppearance'
import { displayBrandName, isDefaultBrandName } from '@/utils/branding'

export default (config) => {
  return {
    install: (app) => {
      if (!config.branding) config.branding = {}
      // keep the configured value around, but show "Fugu" for the stock name
      config.branding.configuredName = config.branding.name
      config.branding.isDefault = isDefaultBrandName(config.branding.name)
      config.branding.name = displayBrandName(config.branding.name)

      app.config.globalProperties.$config = config
      app.provide('config', config)

      const panelIcon = ref(readPanelIcon(config.themes?.settings))
      app.provide('panelIcon', panelIcon)
      const favicon = document.querySelector('link[rel="icon"]')
      const alternate = document.querySelector('link[rel="alternate icon"]')
      watch(panelIcon, icon => {
        if (favicon) {
          favicon.href = icon || '/favicon.png'
          favicon.sizes.value = icon ? '96x96' : '512x512'
        }
        if (alternate) alternate.rel = icon ? 'alternate' : 'alternate icon'
      }, { immediate: true })
      document.title = config.branding.name
    }
  }
}
