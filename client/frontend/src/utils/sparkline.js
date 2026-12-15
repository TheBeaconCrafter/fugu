// Builds SVG path data for tiny inline charts (stat cards). Rendering a
// polyline is much cheaper than spinning up chart.js for a 40px tall graph.

// values: array of numbers (non finite values count as 0)
// returns { line, area } path strings sized to width x height
export function sparklinePaths(values, width = 100, height = 32, opts = {}) {
  const pad = opts.padding ?? 2
  const points = (Array.isArray(values) ? values : []).map(v => (Number.isFinite(Number(v)) ? Number(v) : 0))
  if (points.length === 0) return { line: '', area: '' }
  const min = opts.min ?? Math.min(0, ...points)
  let max = opts.max ?? Math.max(...points)
  if (opts.suggestedMax !== undefined) max = Math.max(max, opts.suggestedMax)
  const range = max - min || 1
  const innerH = height - pad * 2
  const step = points.length > 1 ? width / (points.length - 1) : 0
  const coords = points.map((v, i) => {
    const x = points.length > 1 ? i * step : width
    const y = pad + innerH - ((Math.min(Math.max(v, min), max) - min) / range) * innerH
    return [round(x), round(y)]
  })
  if (coords.length === 1) coords.unshift([0, coords[0][1]])
  const line = coords.map(([x, y], i) => `${i === 0 ? 'M' : 'L'}${x} ${y}`).join(' ')
  const area = `${line} L${coords[coords.length - 1][0]} ${height} L${coords[0][0]} ${height} Z`
  return { line, area }
}

function round(n) {
  return Math.round(n * 100) / 100
}

// fixed size ring of the latest n samples
export function pushSample(samples, value, max = 30) {
  const next = samples.length >= max ? samples.slice(samples.length - max + 1) : samples.slice()
  next.push(value)
  return next
}
