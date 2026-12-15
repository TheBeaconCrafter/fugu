// Placement of a floating menu in viewport (position: fixed) coordinates.
//
// anchor:   { left, top, right, bottom } of what opened the menu; a pointer
//           position is a zero sized rect (left = right = x, top = bottom = y)
// menu:     { width, height } of the rendered menu
// viewport: { width, height }
//
// The menu opens below the anchor, aligned to its right edge when it was
// opened from a button (align 'end') or starting at the pointer ('start').
// It flips up / to the other side when it would leave the viewport and is
// finally clamped so it always stays fully visible.
export function menuPosition(anchor, menu, viewport, { align = 'start', gap = 4, margin = 8 } = {}) {
  const maxLeft = Math.max(margin, viewport.width - menu.width - margin)
  const maxTop = Math.max(margin, viewport.height - menu.height - margin)

  let left = align === 'end' ? anchor.right - menu.width : anchor.left
  if (align === 'end' && left < margin) left = anchor.left
  if (align !== 'end' && left + menu.width > viewport.width - margin) left = anchor.right - menu.width

  let top = anchor.bottom + gap
  let placement = 'bottom'
  if (top + menu.height > viewport.height - margin) {
    const above = anchor.top - gap - menu.height
    if (above >= margin) {
      top = above
      placement = 'top'
    }
  }

  return {
    left: Math.round(Math.min(Math.max(left, margin), maxLeft)),
    top: Math.round(Math.min(Math.max(top, margin), maxTop)),
    placement
  }
}

export function pointRect(x, y) {
  return { left: x, right: x, top: y, bottom: y }
}
