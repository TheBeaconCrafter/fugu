// Rebuilds the icon font subset after icons were added to or removed from the
// default theme: `yarn subset-icons` (needs pyftsubset: pip install fonttools brotli).
// The subset is named after a hash of its content (see iconFont.mjs).
import { execFileSync } from 'child_process'
import fs from 'fs'
import path from 'path'
import { fileURLToPath } from 'url'
import { compileTheme, iconCodepoints, fontFaceScss, FULL_FONT, SUBSET_PREFIX, subsetName } from './iconFont.mjs'

const frontend = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..')
const fonts = path.join(frontend, 'public/fonts')
const scssFile = path.join(frontend, 'src/themes/default/_icon-font.scss')

// the generated rules hold code points only as escapes, so they don't count themselves
const codepoints = iconCodepoints(compileTheme())
const temp = path.join(fonts, 'subset.tmp.woff2')
execFileSync(process.env.PYFTSUBSET || 'pyftsubset', [
  path.join(frontend, 'public', FULL_FONT),
  `--unicodes=${codepoints.map(c => 'U+' + c.toString(16)).join(',')}`,
  '--flavor=woff2',
  '--layout-features=*',
  `--output-file=${temp}`
], { stdio: 'inherit' })
const subset = subsetName(fs.readFileSync(temp))
const base = path.basename(SUBSET_PREFIX)
for (const old of fs.readdirSync(fonts).filter(f => f.startsWith(base))) fs.rmSync(path.join(fonts, old))
fs.renameSync(temp, path.join(frontend, 'public', subset))
fs.writeFileSync(scssFile, fontFaceScss(codepoints, subset))
console.log(`${codepoints.length} icons, ${fs.statSync(path.join(frontend, 'public', subset)).size} bytes, ${subset}`)
