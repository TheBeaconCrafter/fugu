import path from 'path'
import { fileURLToPath } from 'url'
import { defineConfig } from "vite"
import vue from "@vitejs/plugin-vue"
import eslint from "vite-plugin-eslint"
import vueI18n from '@intlify/unplugin-vue-i18n/vite'
import fs from 'fs'

const __filename = fileURLToPath(import.meta.url)
const __dirname = path.dirname(__filename)

// Long lived vendor code goes into its own chunks so it stays cached across
// releases of the app code. Only modules every page needs belong here, heavy
// optional libraries (chart.js, marked, dompurify, ace) are left to the
// dynamic imports that use them so they load on demand.
const vendorChunks = {
  'vendor-vue': ['vue', '@vue', 'vue-router'],
  'vendor-i18n': ['vue-i18n', '@intlify'],
  'vendor-http': ['axios', 'js-cookie']
}

function manualChunks(id) {
  const m = id.match(/node_modules\/((?:@[^/]+\/)?[^/]+)/)
  if (!m) return undefined
  const pkg = m[1]
  for (const [chunk, pkgs] of Object.entries(vendorChunks)) {
    if (pkgs.some(p => pkg === p || pkg.startsWith(p + '/'))) return chunk
  }
  return undefined
}

export default defineConfig({
  build: {
    sourcemap: true,
    chunkSizeWarningLimit: 550,
    rollupOptions: {
      output: {
        entryFileNames: 'js/[name]-[hash].js',
        chunkFileNames: 'js/[name]-[hash].js',
        assetFileNames: '[ext]/[name]-[hash][extname]',
        manualChunks
      }
    }
  },
  resolve: {
    alias: [
      {find: "@", replacement: path.resolve(__dirname, 'src')}
    ]
  },
  define: {
    localeList: fs.readdirSync('src/lang')
  },
  plugins: [
    vue(),
    vueI18n({
      runtimeOnly: false,
      include: path.resolve(__dirname, '@/lang/**')
    }),
    eslint()
  ]
})
