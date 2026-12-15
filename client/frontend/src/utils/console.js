// Console helpers: a capped line buffer that turns the worker's
// append/update operations into a minimal DOM patch, and command history.

export const DEFAULT_MAX_LINES = 2000

// Keeps at most `maxLines` rendered lines (html strings). apply() takes the
// updates produced by utils/consoleWorker.js ({ op: 'append'|'update', content })
// and returns a patch describing what changed so the renderer only touches
// the affected DOM nodes:
//   removed:     number of lines dropped from the top
//   updateLast:  html for the line that was the last one before this batch
//                (null if unchanged or if that line was dropped)
//   appended:    html strings to add at the bottom
//   reset:       true if every previously rendered line was dropped
export class ConsoleBuffer {
  constructor(maxLines = DEFAULT_MAX_LINES) {
    this.maxLines = Math.max(1, maxLines)
    this.lines = []
  }

  get length() {
    return this.lines.length
  }

  apply(updates) {
    const before = this.lines.length
    let updateLast = null
    const appended = []
    for (const u of updates) {
      if (u.op === 'update' && (appended.length > 0 || before > 0)) {
        if (appended.length > 0) {
          appended[appended.length - 1] = u.content
        } else {
          updateLast = u.content
        }
      } else {
        appended.push(u.content)
      }
    }

    if (updateLast !== null) this.lines[before - 1] = updateLast
    for (const line of appended) this.lines.push(line)

    let removed = 0
    if (this.lines.length > this.maxLines) {
      removed = this.lines.length - this.maxLines
      this.lines.splice(0, removed)
    }

    const reset = removed >= before && before > 0
    // lines dropped from the newly appended ones never reach the DOM
    const droppedAppended = Math.max(0, removed - before)
    return {
      removed: Math.min(removed, before),
      updateLast: reset ? null : updateLast,
      appended: droppedAppended > 0 ? appended.slice(droppedAppended) : appended,
      reset
    }
  }

  clear() {
    this.lines = []
  }
}

// Shell like history: up/down walk through earlier commands, the text typed
// before starting to browse is restored when walking past the newest entry.
export class CommandHistory {
  constructor(max = 100) {
    this.max = max
    this.entries = []
    this.index = -1
    this.draft = ''
  }

  push(command) {
    if (typeof command !== 'string' || command.trim() === '') return
    if (this.entries[this.entries.length - 1] !== command) this.entries.push(command)
    if (this.entries.length > this.max) this.entries.splice(0, this.entries.length - this.max)
    this.index = -1
    this.draft = ''
  }

  // returns the command to show, or null if nothing changes
  previous(current = '') {
    if (this.entries.length === 0) return null
    if (this.index === -1) {
      this.draft = current
      this.index = this.entries.length - 1
    } else if (this.index > 0) {
      this.index--
    } else {
      return null
    }
    return this.entries[this.index]
  }

  next() {
    if (this.index === -1) return null
    this.index++
    if (this.index >= this.entries.length) {
      this.index = -1
      return this.draft
    }
    return this.entries[this.index]
  }
}

// true if a scroll container is (close to) scrolled to the bottom
export function isScrolledToBottom(el, threshold = 24) {
  if (!el) return true
  return el.scrollHeight - el.scrollTop - el.clientHeight <= threshold
}
