// Rebuilds the icon font subset after icons were added to or removed from the
// default theme: `yarn subset-icons` (needs pyftsubset: pip install fonttools brotli).
import { execFileSync } from 'child_process'
import fs from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import { compileTheme, iconCodepoints, fontFaceScss, FULL_FONT, SUBSET_FONT } from './iconFont.mjs'

const frontend = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const scssFile = path.join(frontend, 'src/themes/default/_icon-font.scss')

// the generated rules hold code points only as escapes, so they don't count themselves
const codepoints = iconCodepoints(compileTheme())
execFileSync(process.env.PYFTSUBSET || 'pyftsubset', [
  path.join(frontend, 'public', FULL_FONT),
  `--unicodes=${codepoints.map(c => 'U+' + c.toString(16)).join(',')}`,
  '--flavor=woff2',
  '--layout-features=*',
  `--output-file=${path.join(frontend, 'public', SUBSET_FONT)}`
], { stdio: 'inherit' })
fs.writeFileSync(scssFile, fontFaceScss(codepoints))
console.log(`${codepoints.length} icons, ${fs.statSync(path.join(frontend, 'public', SUBSET_FONT)).size} bytes`)
