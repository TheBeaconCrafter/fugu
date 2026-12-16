import { ref } from 'vue'
import { deriveColor } from '@/utils/theme'
import { extract } from '@/utils/tar'
import { themeOptions } from '@/utils/branding'
import { resolveTheme, personalThemeSettings, hasPersonalTheme } from '@/utils/panelAppearance'

import defaultStyles from '@/themes/default/theme.scss?inline'
import defaultManifest from '@/themes/default/manifest.json'

let api = null
let config = null
let userSettings = null

const generatedStyles = document.createElement('style')
generatedStyles.id = 'generated-styles'
document.head.append(generatedStyles)

const styles = document.createElement('style')
styles.id = 'styles'
document.head.append(styles)

const activeTheme = ref('')
const themeSettings = ref({})
const rootClasses = ref([])
const sidebarClosedBelow = ref(1200)
const availableThemes = ['PufferPanel']

function appendStyle(style) {
  generatedStyles.textContent = generatedStyles.textContent + '\n' + style
}

function getDefaultValue(name, definition) {
  switch (definition.type) {
    case 'snippet':
    case 'class': {
      const defaults = definition.options.filter(e => e.default)
      if (defaults.length < 1) {
        if (!definition.options[0].value) console.error(`no default found for setting '${name}'`)
        return definition.options[0].value
      }
      return defaults[0].value
    }
    case 'color':
      return definition.default
    default:
      return null
  }
}

function handleSetting(name, definition, value, extra = {}) {
  if (value == undefined) value = getDefaultValue(name, definition)
  switch (definition.type) {
    case 'class':
      rootClasses.value.push(value)
      break
    case 'color':
      try {
        const derive = Array.isArray(definition.derive) ? definition.derive : []
        const derived = derive.map(d => deriveColor(value, d)).join('\n')
        appendStyle(`#app {\n${definition.var}: ${value};\n${derived}}`)
      } catch (e) {
        if (!extra.isRetry) {
          console.warn('Applying requested color setting failed', e)
          handleSetting(name, definition, undefined, { isRetry: true })
        } else {
          console.error('Applying color setting failed', e)
        }
      }
      break
    case 'snippet':
      appendStyle(value)
      break
    default:
      throw new Error(`type '${definition.type}' for setting ${name} is not a valid setting type`)
  }
  themeSettings.value[name] = value
}

let blobs = []

const themeApi = {
  getThemes: () => availableThemes,
  // [{ value: id, label: displayName }] for theme pickers, the built-in
  // theme keeps its 'PufferPanel' id but is labelled 'Fugu'
  getThemeOptions: () => themeOptions(availableThemes),
  getActiveTheme: () => activeTheme.value,
  // the admin saved new panel defaults: personal settings stay on top of them
  updateDefaults: (name, serialized) => {
    if (name) config.themes.active = name
    if (serialized !== undefined) config.themes.settings = serialized
    initTheme()
  },
  // the admin defaults ({ key: value }) that apply to `theme`, without the panel icon
  getPanelDefaults: (theme = activeTheme.value) => {
    if (theme !== (config.themes.active || 'PufferPanel')) return {}
    return personalThemeSettings(config.themes.settings)
  },
  // applies `settings`; with save, stores `stored` (default: the same settings)
  // as the user's personal theme settings
  setTheme: async (newTheme, settings = {}, save = true, stored = settings) => {
    blobs.map(b => URL.revokeObjectURL(b))
    blobs = []
    if (availableThemes.indexOf(newTheme) === -1) {
      console.error('invalid theme selection, falling back to default')
      newTheme = 'PufferPanel'
      settings = {}
      stored = {}
    }
    activeTheme.value = newTheme
    themeSettings.value = {}
    rootClasses.value = []
    generatedStyles.textContent = ''
    const themeData = { files: [] }
    if (newTheme !== 'PufferPanel') {
      const themeFiles = extract(await api.getTheme(newTheme))
      let manifestSeen = false
      themeFiles.map(file => {
        if (file.name === 'manifest.json') {
          themeData.manifest = JSON.parse(file.content)
          manifestSeen = true
        } else if (file.name === 'theme.css') {
          themeData.css = file.content
        } else {
          themeData.files.push(file)
        }
      })
      if (!manifestSeen) throw 'no theme manifest found'
      if (themeData.css) {
        themeData.files.map(file => {
          const url = URL.createObjectURL(file.blob)
          themeData.css = themeData.css
            .split(`url('${file.name}')`).join(`url('${url}')`)
            .split(`url("${file.name}")`).join(`url("${url}")`)
          blobs.push(url)
        })
      }
    }
    const manifest = newTheme === 'PufferPanel' ? defaultManifest : themeData.manifest
    styles.textContent = newTheme === 'PufferPanel' ? defaultStyles : (manifest.keepDefaultCss ? defaultStyles + '\n' + themeData.css : themeData.css)
    sidebarClosedBelow.value = manifest.sidebarClosedBelow || 1200
    if (manifest.keepDefaultCss && newTheme !== 'PufferPanel') {
      Object.keys(defaultManifest.settings).filter(key => !manifest.settings[key]).map(key => {
        handleSetting(key, defaultManifest.settings[key])
      })
    }
    Object.keys(manifest.settings).map(key => {
      handleSetting(key, manifest.settings[key], settings[key])
    })
    if (save) {
      await userSettings.set('theme', newTheme)
      await userSettings.set('themeSettings', JSON.stringify(personalThemeSettings(stored)))
    }
  },
  // whether the user has a theme or settings of their own
  hasPersonalTheme: () => hasPersonalTheme({
    userTheme: userSettings.get('theme'),
    userSettings: userSettings.get('themeSettings'),
    defaultTheme: config.themes.active
  }),
  // drops the user's own theme and settings: they follow the panel theme
  // again, including later changes an admin makes to it
  resetToPanelTheme: async () => {
    await userSettings.set('theme', '')
    await userSettings.set('themeSettings', '{}')
    await initTheme()
  },
  getThemeSettings: async (theme = activeTheme.value, useCurrent = true) => {
    let definition
    if (theme === 'PufferPanel') {
      definition = structuredClone(defaultManifest.settings)
    } else {
      const themeData = extract(await api.getTheme(theme))
      const manifest = themeData.find(t => t.name === 'manifest.json')
      if (!manifest) throw 'no theme manifest found'
      definition = JSON.parse(manifest.content).settings
    }
    if (useCurrent && theme === activeTheme.value) {
      for (const setting in definition) {
        definition[setting].current = themeSettings.value[setting] || getDefaultValue(setting, definition[setting])
      }
    } else {
      for (const setting in definition) {
        definition[setting].current = getDefaultValue(setting, definition[setting])
      }
    }
    return definition
  },
  setThemeSettings: (settings, save = true) => {
    themeApi.setTheme(activeTheme.value, settings, save)
  },
  serializeThemeSettings: (settings) => {
    const res = {}
    Object.keys(settings).map(key => {
      if (settings[key].current) res[key] = settings[key].current
    })
    return JSON.stringify(res)
  },
  deserializeThemeSettings: (settings, serialized) => {
    try {
      const deser = JSON.parse(serialized)
      const res = {...settings}
      if (deser && typeof deser === 'object' && !Array.isArray(deser)) {
        Object.keys(deser).map(key => {
          if (res[key]) res[key].current = deser[key]
        })
        return res
      } else {
        console.warn('Settings could not be deserialized, invalid value', serialized)
      }
    } catch (e) {
      console.error('Settings could not be deserialized', serialized, e)
    }

    return settings
  },
  // copy to prevent uncontrolled 3rd party mutation
  getThemeClasses: () => [...rootClasses.value]
}

function applyFallbackTheme(e) {
  console.error('Default settings could not be applied', e)
  // the offline fallback config (no /api/config) carries no settings:
  // still load the theme, otherwise the app renders without any css
  return themeApi.setTheme(config.themes.active || 'PufferPanel', {}, false)
    .catch(err => console.error('Falling back to default theme setting failed', err))
}

function initTheme() {
  try {
    const { theme, settings } = resolveTheme({
      userTheme: userSettings.get('theme'),
      userSettings: userSettings.get('themeSettings'),
      defaultTheme: config.themes.active,
      defaultSettings: config.themes.settings
    })
    return themeApi.setTheme(theme, settings, false).catch(applyFallbackTheme)
  } catch (e) {
    return applyFallbackTheme(e)
  }
}

export default (conf) => {
  return {
    install: (app) => {
      config = conf
      app.config.globalProperties.$theme = themeApi
      app.provide('theme', themeApi)
      app.provide('themeClasses', rootClasses)
      app.provide('sidebarClosedBelow', sidebarClosedBelow)
      config.themes.available.filter(e => e !== 'PufferPanel').map(e => availableThemes.push(e))
      availableThemes.sort()
      api = app.config.globalProperties.$api
      userSettings = app.config.globalProperties.$userSettings
      initTheme()

      // unhide app after first theme load to prevent rendering unstyled elements
      document.getElementById('app').style.opacity = 1
      setTimeout(() => {
        document.getElementById('hideApp').remove()
        document.getElementById('app').removeAttribute('style')
      }, 200)

      app.config.globalProperties.$events.on('login', initTheme)
      app.config.globalProperties.$events.on('userSettingsReloaded', initTheme)
      app.config.globalProperties.$events.on('logout', initTheme)
    }
  }
}
