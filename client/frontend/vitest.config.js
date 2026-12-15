import path from 'path'
import { fileURLToPath } from 'url'
import { defineConfig } from 'vitest/config'

const __dirname = path.dirname(fileURLToPath(import.meta.url))

// kept separate from vite.config.js so unit tests don't pull in the
// eslint/i18n build plugins
export default defineConfig({
  resolve: {
    alias: [
      { find: '@', replacement: path.resolve(__dirname, 'src') }
    ]
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.js']
  }
})
