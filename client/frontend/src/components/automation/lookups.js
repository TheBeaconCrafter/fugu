// Data the automation pages share: the step schema, every server and node the
// user can see (for target pickers) and the automation list (for "Run
// automation" steps). Loaded on demand, cached for the page session.

let schemaPromise = null

export function loadSchema(api) {
  if (!schemaPromise) {
    schemaPromise = api.automation.getSchema().catch(e => {
      schemaPromise = null
      throw e
    })
  }
  return schemaPromise
}

// all pages of /api/servers
export async function loadAllServers(api) {
  const out = []
  for (let page = 1; page < 50; page++) {
    const res = await api.server.list(page, 100)
    const servers = (res && res.servers) || []
    out.push(...servers)
    const paging = (res && res.paging) || {}
    if (servers.length === 0 || !paging.total || out.length >= paging.total) break
  }
  return out
}

export async function loadNodes(api) {
  if (!api.auth.hasScope('nodes.view')) return []
  try {
    return (await api.node.list()) || []
  } catch {
    return []
  }
}
