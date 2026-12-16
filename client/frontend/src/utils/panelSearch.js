// Keep partial results local until all permitted sources have settled. A
// previous query must never replace one group in the current keyboard order.
export async function searchPanel(api, query) {
  const q = query.trim().toLowerCase()
  const [servers, users, nodes, templates] = await Promise.all([
    api.server.list(1, 5, q).then(result => result.servers),
    api.auth.hasScope('users.info.search') ? findUsers(api, q) : [],
    api.auth.hasScope('nodes.view') ? findNodes(api, q) : [],
    api.auth.hasScope('templates.view') ? findTemplates(api, q) : []
  ])
  return { servers, users, nodes, templates }
}

async function findUsers(api, query) {
  const [names, emails] = await Promise.all([api.user.search(query, 5), api.user.searchEmail(query, 5)])
  return names.concat(emails.filter(user => !names.some(match => match.id === user.id))).slice(0, 5)
}

async function findNodes(api, query) {
  return (await api.node.list()).filter(node =>
    [node.name, node.nickname].join(' ').toLowerCase().includes(query)
  ).slice(0, 5)
}

async function findTemplates(api, query) {
  return (await api.template.listAllTemplates()).map(repo => ({
    ...repo,
    // a repo that failed to load has no templates, an empty one has null; neither may break the search
    templates: (repo.templates || []).filter(template =>
      [template.name, template.display].some(text => (text || '').toLowerCase().includes(query))
    ).slice(0, 5)
  })).filter(repo => repo.templates.length)
}

export function nextResult(index, delta, count) {
  return count ? (index + delta + count) % count : 0
}
