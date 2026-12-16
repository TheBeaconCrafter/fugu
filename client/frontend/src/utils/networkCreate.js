// Create server: "Create another like this" from a member spun up from a
// blueprint. The member's spinUp holds the inputs and variables it was
// created with; the form reads them back through the route.

// canSpinAgain: the member came from a blueprint and the user may spin up
export const canSpinAgain = (member, has = () => true) =>
  !!member?.blueprintId && has('network.servers.create') && has('server.create') && has('network.edit')

// spinAgainRoute opens Create server prefilled from the member
export const spinAgainRoute = (member) => ({ path: '/network/spinup', query: { like: member.serverId } })

// prefillFrom is the part of the Create server form a member fills in:
// blueprint, node, groups, inputs and variables (never the name or port)
export function prefillFrom(member) {
  if (!member?.blueprintId) return null
  return {
    blueprintId: member.blueprintId,
    nodeId: member.nodeId ?? '',
    groups: [...(member.groups || [])],
    inputs: { ...(member.spinUp?.inputs || {}) },
    variables: Object.entries(member.spinUp?.variables || {}).map(([name, value]) => ({ name, value })),
    // a numbered name suggests the next one: bedwars-2 → bedwars-3
    name: nextName(member.proxyName || member.name)
  }
}

// nextName counts up a trailing number, or appends -2
export function nextName(name = '') {
  const base = String(name).toLowerCase().replace(/[^a-z0-9_-]/g, '-')
  if (!base) return ''
  const m = base.match(/^(.*?)(\d+)$/)
  if (!m) return base + '-2'
  return m[1] + String(Number(m[2]) + 1).padStart(m[2].length, '0')
}
