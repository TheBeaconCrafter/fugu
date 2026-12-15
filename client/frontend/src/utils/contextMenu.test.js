import { describe, expect, it } from 'vitest'
import { menuPosition, pointRect } from './contextMenu'

const viewport = { width: 1000, height: 800 }
const menu = { width: 200, height: 150 }

describe('menuPosition', () => {
  it('opens below a button, right aligned', () => {
    const anchor = { left: 900, right: 932, top: 100, bottom: 132 }
    expect(menuPosition(anchor, menu, viewport, { align: 'end' })).toEqual({ left: 732, top: 136, placement: 'bottom' })
  })

  it('flips above the button near the bottom edge', () => {
    const anchor = { left: 900, right: 932, top: 700, bottom: 732 }
    expect(menuPosition(anchor, menu, viewport, { align: 'end' })).toEqual({ left: 732, top: 546, placement: 'top' })
  })

  it('opens at the pointer and flips left near the right edge', () => {
    expect(menuPosition(pointRect(100, 100), menu, viewport)).toEqual({ left: 100, top: 104, placement: 'bottom' })
    expect(menuPosition(pointRect(950, 100), menu, viewport)).toEqual({ left: 750, top: 104, placement: 'bottom' })
  })

  it('uses the left edge of a button that sits at the far left', () => {
    const anchor = { left: 10, right: 42, top: 100, bottom: 132 }
    expect(menuPosition(anchor, menu, viewport, { align: 'end' }).left).toBe(10)
  })

  it('clamps into a viewport that is too small either way', () => {
    const pos = menuPosition(pointRect(50, 60), { width: 200, height: 900 }, viewport)
    expect(pos.top).toBe(8)
    expect(pos.left).toBe(50)
    const tiny = menuPosition(pointRect(5, 5), menu, { width: 100, height: 100 })
    expect(tiny).toEqual({ left: 8, top: 8, placement: 'bottom' })
  })
})
