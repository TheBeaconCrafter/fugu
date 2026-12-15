// debounce: run fn once calls stopped for `wait` ms. The returned function has
// cancel() and flush().
export function debounce(fn, wait = 250, timers = globalThis) {
  let handle = null
  let lastArgs = null
  function debounced(...args) {
    lastArgs = args
    if (handle !== null) timers.clearTimeout(handle)
    handle = timers.setTimeout(() => {
      handle = null
      fn(...lastArgs)
    }, wait)
  }
  debounced.cancel = () => {
    if (handle !== null) timers.clearTimeout(handle)
    handle = null
  }
  debounced.flush = () => {
    if (handle === null) return
    timers.clearTimeout(handle)
    handle = null
    fn(...lastArgs)
  }
  return debounced
}

const defaultScheduler = {
  request: (cb) => (typeof requestAnimationFrame === 'function' ? requestAnimationFrame(cb) : setTimeout(cb, 16)),
  cancel: (h) => (typeof cancelAnimationFrame === 'function' ? cancelAnimationFrame(h) : clearTimeout(h))
}

// collects items pushed between two animation frames and hands them to
// `flush` as one array, so bursts of websocket messages cause one DOM update
// per frame instead of one per message
export function createFrameBatcher(flush, scheduler = defaultScheduler) {
  let queue = []
  let handle = null
  function run() {
    handle = null
    const items = queue
    queue = []
    if (items.length > 0) flush(items)
  }
  return {
    push(item) {
      queue.push(item)
      if (handle === null) handle = scheduler.request(run)
    },
    flushNow() {
      if (handle !== null) scheduler.cancel(handle)
      run()
    },
    cancel() {
      if (handle !== null) scheduler.cancel(handle)
      handle = null
      queue = []
    },
    get pending() {
      return queue.length
    }
  }
}
