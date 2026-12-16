import { AnsiUp } from 'ansi_up'
import { formatConsoleLine } from './consoleLine'

const decoder = new TextDecoder('utf-8')

const ansiup = new AnsiUp()
ansiup.ansi_to_html('\u001b[m')

function decode(lastIncomplete, b64) {
  const bin = atob(b64)
  const bytes = new Uint8Array(bin.length + lastIncomplete.length)
  for (let i = 0; i < bytes.length; i++) {
    if (i < lastIncomplete.length) {
      bytes[i] = lastIncomplete[i]
    } else {
      bytes[i] = bin.charCodeAt(i - lastIncomplete.length)
    }
  }
  let decoded = decoder.decode(bytes)
  let incomplete = new Uint8Array(0)
  if (decoded.slice(-1) === '�') {
    for (let i = 0; i < 3; i++) {
      if (decoder.decode(bytes.slice(i-3)) === '�') {
        decoded = decoded.slice(0, -1)
        incomplete = bytes.slice(i-3)
        break
      }
    }
  }
  return { decoded, incomplete }
}

let lastIncompleteLine = null
let lastIncompleteChar = new Uint8Array(0)

onmessage = function (e) {
  if (e.data.logs.length === 0) return
  const { decoded, incomplete } = decode(lastIncompleteChar, Array.isArray(e.data.logs) ? e.data.logs.join('') : e.data.logs)
  lastIncompleteChar = incomplete
  let newLines = decoded.replaceAll('\r\n', '\n')
  const endOnNewline = newLines.endsWith('\n')
  newLines = newLines.split('\n')
  if (endOnNewline) newLines.pop()

  const updates = []

  newLines.map((raw, i) => {
    const isUpdate = lastIncompleteLine !== null
    const combinedRaw = isUpdate ? lastIncompleteLine.raw + raw : raw
    const content = formatConsoleLine(ansiup, combinedRaw, e.data.panelName)

    updates.push({ op: isUpdate ? 'update' : 'append', content })
    if ((newLines.length - 1) === i && !endOnNewline) {
      // this is the last line and it's not complete
      lastIncompleteLine = { raw: combinedRaw }
    } else {
      // not the last line, must be complete
      lastIncompleteLine = null
    }
  })

  postMessage(updates)
}
