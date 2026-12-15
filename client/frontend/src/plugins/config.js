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

      document.title = config.branding.name
    }
  }
}
