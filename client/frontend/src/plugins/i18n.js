import { ref } from 'vue'
import { createI18n } from 'vue-i18n'

let i18n = null
const ltr = ref(true)
const fallback = 'en_US'

const getLocale = () => {
  const stored = localStorage.getItem('locale')
  if (stored && localeList.indexOf(stored) !== -1) return stored
  const userLang = (navigator.language || navigator.userLanguage).replace('-', '_').toLowerCase()
  const test = lang => elem => elem.toLowerCase().indexOf(lang) !== -1
  const fromBrowser =
    localeList.filter(test(userLang))[0] ||
    localeList.filter(test(userLang.split('_')[0]))[0]
  if (fromBrowser) return fromBrowser
  return fallback
}

export default async () => {
  const locale = getLocale()
  i18n = createI18n({
    legacy: false,
    locale,
    fallbackLocale: fallback
  })
  await updateLocale(locale, false)

  const i18nInstall = i18n.install
  i18n.install = (app) => {
    app.provide('ltr', ltr)
    i18nInstall(app)
  }
  return i18n
}

const rtl = ['ar_SA', 'he_IL']
const files = ['common', 'env', 'errors', 'files', 'hotkeys', 'nodes', 'oauth', 'operators', 'scopes', 'servers', 'settings', 'templates', 'users','backup','automations','backups', 'beaconlabs', 'status', 'network', 'software']
// Fugu: the files are fetched in parallel (they were awaited one after the
// other, one round trip each before the first page could render)
export async function loadMessages(locale, load = (l, f) => import(`../lang/${l}/${f}.json`)) {
  const loaded = await Promise.all(files.map(async file => {
    try {
      return (await load(locale, file)).default
    } catch (_) {
      return (await load(fallback, file)).default
    }
  }))
  const messages = {}
  files.forEach((file, i) => { messages[file] = loaded[i] })
  return messages
}

export async function updateLocale(locale, save = true) {
  if (save) localStorage.setItem('locale', locale)
  const messages = await loadMessages(locale)

  i18n.global.setLocaleMessage(locale, messages)
  i18n.global.locale.value = locale

  document.querySelector('html').setAttribute('lang', locale)
  document.querySelector('html').setAttribute('dir', rtl.indexOf(locale) === -1 ? 'ltr' : 'rtl')
  ltr.value = rtl.indexOf(locale) === -1 ? true : false
}

export const locales = localeList.map(locale => {
  let [lang, region] = locale.split('_')

  if (locale === 'sr_SP') {
    // crodwin uses the wrong country code for serbia, so we need to manually fix it
    region = 'RS'
  }

  const f = new Intl.DisplayNames(lang, { type: 'language', languageDisplay: 'standard' })
  return { value: locale, label: f.of(`${lang}-${region}`) }
})
