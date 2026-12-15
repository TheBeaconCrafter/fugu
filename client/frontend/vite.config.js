import path from 'path'
import { fileURLToPath } from 'url'
import { defineConfig } from "vite"
import vue from "@vitejs/plugin-vue"
import eslint from "vite-plugin-eslint"
import vueI18n from '@intlify/unplugin-vue-i18n/vite'
import fs from 'fs'

const __filename = fileURLToPath(import.meta.url)
const __dirname = path.dirname(__filename)

// `vite` dev server only (ignored by `vite build`): forward backend routes to a
// running panel, e.g. the demo container from `make demo-dev`.
const devBackend = process.env.FUGU_DEV_BACKEND || 'http://localhost:8080'
const devProxy = (ws = false) => ({
  target: devBackend,
  ws,
  // let vite serve SPA pages that share a prefix with backend routes (e.g. /auth/login)
  bypass: (req) => req.method === 'GET' && (req.headers.accept || '').includes('text/html') ? req.url : undefined
})

export default defineConfig({
  server: {
    proxy: {
      '/api': devProxy(true),
      '/auth': devProxy(),
      '/oauth2': devProxy(),
      '/daemon': devProxy(true),
      '/theme': devProxy(),
      '/swagger': devProxy(),
      '/manifest.json': devProxy()
    }
  },
  build: {
    sourcemap: true,
    chunkSizeWarningLimit: 550,
    rollupOptions: {
      output: {
        entryFileNames: 'js/[name]-[hash].js',
        chunkFileNames: 'js/[name]-[hash].js',
        assetFileNames: '[ext]/[name]-[hash][extname]'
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
