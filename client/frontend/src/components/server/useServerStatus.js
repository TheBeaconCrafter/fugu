import { ref, onMounted, onUnmounted } from 'vue'

// Tracks the run state of a server ('online' | 'offline' | 'installing' |
// null while unknown). Uses websocket status events and falls back to polling
// the status endpoint while the socket is down.
export function statusFromEvent(e) {
  if (!e) return null
  if (e.installing) return 'installing'
  return e.running ? 'online' : 'offline'
}

export default function useServerStatus(server, interval = 5000) {
  const status = ref(null)
  let unbind = null
  let task = null

  onMounted(async () => {
    if (!server.hasScope('server.status')) return
    unbind = server.on('status', e => { status.value = statusFromEvent(e) })
    task = server.startTask(async () => {
      if (server.needsPolling()) status.value = await server.getStatus()
    }, interval)
    status.value = await server.getStatus()
  })

  onUnmounted(() => {
    if (unbind) unbind()
    if (task) server.stopTask(task)
  })

  return status
}
