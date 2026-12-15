// Fugu installation status page (see docs/features/status.md)
export class StatusApi {
  _api = null

  constructor(api) {
    this._api = api
  }

  // every node and server with state, usage and players, plus totals; needs the status.view scope.
  // Errors are thrown to the caller instead of raising the global error toast: the page polls and
  // shows a failed refresh inline.
  async get() {
    const res = await this._api.get('/api/status', {}, {}, { onError: e => { throw e } })
    return res.data
  }
}
