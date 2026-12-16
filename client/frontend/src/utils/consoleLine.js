// Runs inside the console web worker: keep this file free of imports (markdownLazy pulls in vue).
function escapeHtml(text) {
  return String(text ?? '')
    .replace(/&/g, '&amp;')
    .replace(/</g, '&lt;')
    .replace(/>/g, '&gt;')
    .replace(/"/g, '&quot;')
    .replace(/'/g, '&#39;')
}

export function handleCarriageReturn(line) {
  if (line.indexOf('\r') !== -1) {
    const parts = line.split('\r')
    let result = parts.shift()
    parts.forEach(part => {
      result = part + result.substring(part.length)
    })
    return result
  }

  return line
}

export function markDaemon(htmlLine, panelName) {
  const trimmed = htmlLine.trimStart()
  if (trimmed.startsWith('[DAEMON]')) {
    return `<span class="daemon-marker" data-name="${escapeHtml(panelName)}"></span>` + trimmed.slice(8)
  }

  return htmlLine
}

// Resolve carriage returns on raw terminal text BEFORE ANSI-to-HTML conversion so `\r`
// cannot splice generated HTML tags, and HTML-escape panelName in the daemon marker.
export function formatConsoleLine(ansiup, rawLine, panelName) {
  const resolved = handleCarriageReturn(rawLine)
  const html = ansiup.ansi_to_html(resolved)
  return markDaemon(html, panelName)
}
