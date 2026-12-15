import { ref } from 'vue'

// Lazy wrapper around utils/markdown.js so marked + dompurify (~30 KB gzip)
// are not part of the initial bundle. Use it like the sync version inside a
// template: the first call starts loading the chunk and returns the escaped
// plain text; because `ready` is reactive, components re-render with the
// rendered html once the chunk arrived.

const ready = ref(false)
let impl = null
let loading = null

export function escapeHtml(text) {
  return String(text ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function loadMarkdown() {
  if (!loading) {
    loading = import('./markdown.js').then(m => {
      impl = m.default
      ready.value = true
      return impl
    })
  }
  return loading
}

export default function markdown(text) {
  // reading ready.value registers the dependency for the render effect
  if (!ready.value || !impl) {
    loadMarkdown()
    return escapeHtml(text)
  }
  return impl(text)
}
