import { describe, expect, it } from 'vitest'
import { baseName, breadcrumbs, canDropInto, collectListings, fileIcon, filesFromDataTransfer, findUploadConflicts, foldersFor, INTERNAL_DRAG_TYPE, isArchive, isInternalDrag, isOsFileDrag, joinPath, moveTargets, parentPath, resolveMovePath, resolveUploadConflicts, sortFiles } from './files'

describe('isArchive', () => {
  it.each([
    [{ name: 'world.zip', isFile: true }, true],
    [{ name: 'BACKUP.TAR.GZ', isFile: true }, true],
    [{ name: 'server.jar', isFile: true }, false],
    [{ name: 'dir.zip', isFile: false }, false],
    [null, false]
  ])('%o -> %s', (file, expected) => {
    expect(isArchive(file)).toBe(expected)
  })
})

describe('sortFiles', () => {
  it('puts .. first, folders before files, then by name', () => {
    const files = [
      { name: 'b.txt', isFile: true },
      { name: 'World', isFile: false },
      { name: 'A.txt', isFile: true },
      { name: '..', isFile: false },
      { name: 'config', isFile: false }
    ]
    expect(files.sort(sortFiles).map(f => f.name)).toEqual(['..', 'config', 'World', 'A.txt', 'b.txt'])
  })
})

describe('fileIcon', () => {
  it.each([
    [{ name: '..', isFile: false }, 'folder-parent'],
    [{ name: 'logs', isFile: false }, 'folder'],
    [{ name: 'README', isFile: true }, 'file'],
    [{ name: 'a.JSON', isFile: true, extension: '.JSON' }, 'file-json']
  ])('%o -> %s', (file, expected) => {
    expect(fileIcon(file)).toBe(expected)
  })
})

describe('joinPath', () => {
  it.each([
    [[], undefined, ''],
    [[], 'a.txt', 'a.txt'],
    [[{ name: 'a' }, { name: 'b' }], 'c', 'a/b/c'],
    [['a', ''], '', 'a']
  ])('%o + %s', (segments, name, expected) => {
    expect(joinPath(segments, name)).toBe(expected)
  })
})

describe('breadcrumbs', () => {
  it('maps segments to depths', () => {
    expect(breadcrumbs([{ name: 'a' }, 'b'])).toEqual([{ name: 'a', depth: 1 }, { name: 'b', depth: 2 }])
  })
})

describe('foldersFor', () => {
  it('lists parent folders shallow first without duplicates', () => {
    expect(foldersFor(['a/b/c.txt', 'a/d.txt', 'x.txt', 'a/b/e/f.txt'])).toEqual(['a', 'a/b', 'a/b/e'])
    expect(foldersFor(['file.txt'])).toEqual([])
  })
})

describe('filesFromDataTransfer', () => {
  const file = (name) => ({ name })

  it('falls back to the plain file list', async () => {
    const res = await filesFromDataTransfer({ files: [file('a.txt')] })
    expect(res).toEqual([{ file: { name: 'a.txt' }, path: 'a.txt' }])
  })

  it('walks dropped folders via the entries api', async () => {
    const fileEntry = (name) => ({ isFile: true, name, file: (ok) => ok(file(name)) })
    const dirEntry = (name, children) => {
      let done = false
      return {
        isDirectory: true,
        name,
        createReader: () => ({ readEntries: (ok) => { ok(done ? [] : children); done = true } })
      }
    }
    const tree = dirEntry('world', [fileEntry('level.dat'), dirEntry('region', [fileEntry('r.0.0.mca')])])
    const dt = {
      items: [
        { kind: 'file', webkitGetAsEntry: () => tree },
        { kind: 'file', webkitGetAsEntry: () => fileEntry('server.properties') }
      ],
      files: []
    }
    const res = await filesFromDataTransfer(dt)
    expect(res.map(r => r.path)).toEqual(['world/level.dat', 'world/region/r.0.0.mca', 'server.properties'])
  })

  it('handles a missing data transfer', async () => {
    expect(await filesFromDataTransfer(null)).toEqual([])
  })
})

describe('filesFromDataTransfer empty folders', () => {
  it('returns empty dropped folders as directory entries', async () => {
    const dirEntry = (name, children) => {
      let done = false
      return { isDirectory: true, name, createReader: () => ({ readEntries: (ok) => { ok(done ? [] : children); done = true } }) }
    }
    const res = await filesFromDataTransfer({ items: [{ kind: 'file', webkitGetAsEntry: () => dirEntry('logs', [dirEntry('old', [])]) }], files: [] })
    expect(res).toEqual([{ path: 'logs/old', directory: true }])
  })

  it('creates empty folders and their parents', () => {
    expect(foldersFor(['a/x.txt'], ['b/c', 'a'])).toEqual(['a', 'b', 'b/c'])
  })
})

describe('drag types', () => {
  it('tells internal row drags from OS file drags', () => {
    expect(isOsFileDrag(['Files'])).toBe(true)
    expect(isOsFileDrag(['Files', INTERNAL_DRAG_TYPE])).toBe(false)
    expect(isOsFileDrag(['text/plain'])).toBe(false)
    expect(isOsFileDrag(undefined)).toBe(false)
    expect(isInternalDrag([INTERNAL_DRAG_TYPE, 'text/plain'])).toBe(true)
    expect(isInternalDrag(['Files'])).toBe(false)
  })
})

describe('parentPath / baseName', () => {
  it.each([
    ['a.txt', '', 'a.txt'],
    ['dir/sub/a.txt', 'dir/sub', 'a.txt'],
    ['dir', '', 'dir']
  ])('%s', (path, parent, base) => {
    expect(parentPath(path)).toBe(parent)
    expect(baseName(path)).toBe(base)
  })
})

describe('canDropInto', () => {
  it.each([
    [['a.txt'], 'dir', true],
    [['dir/a.txt'], '', true],
    [['dir/a.txt'], 'dir', false], // already there
    [['a.txt'], '', false], // already in root
    [['dir'], 'dir', false], // onto itself
    [['dir'], 'dir/sub', false], // into its own descendant
    [['dir'], 'dir2', true], // a sibling sharing the prefix
    [['a.txt', 'dir'], 'dir', false], // one source is the target
    [['a.txt', 'b.txt'], 'other', true],
    [[], 'dir', false],
    [undefined, 'dir', false]
  ])('%o -> %s', (sources, target, expected) => {
    expect(canDropInto(sources, target)).toBe(expected)
  })
})

describe('moveTargets', () => {
  it('keeps the names and joins them onto the target folder', () => {
    expect(moveTargets(['dir/a.txt', 'b'], 'other/x')).toEqual([
      { from: 'dir/a.txt', to: 'other/x/a.txt' },
      { from: 'b', to: 'other/x/b' }
    ])
    expect(moveTargets(['dir/a.txt'], '')).toEqual([{ from: 'dir/a.txt', to: 'a.txt' }])
  })
})

describe('resolveMovePath', () => {
  it.each([
    ['dir', 'new.txt', 'dir/new.txt'],
    ['dir', '/new.txt', 'new.txt'],
    ['dir/sub', '../x/a.txt', 'dir/x/a.txt'],
    ['', './a//b/', 'a/b'],
    ['dir', '..', null],
    ['', '../a', null],
    ['dir', '   ', null],
    ['dir', '/', null],
    ['dir', undefined, null]
  ])('%s + %s', (dir, input, expected) => {
    expect(resolveMovePath(dir, input)).toBe(expected)
  })
})

describe('upload conflicts', () => {
  const file = (path) => ({ path, file: { size: 1 } })
  const root = [
    { name: '..', isFile: false },
    { name: 'server.properties', isFile: true },
    { name: 'world', isFile: false },
    { name: 'plugins', isFile: false },
    { name: 'logs', isFile: true },
    { name: 'eula.txt', isFile: true }
  ]

  it('finds files that exist at the top level', () => {
    const entries = [file('server.properties'), file('new.txt'), file('eula.txt')]
    const listings = new Map([['', root]])
    expect(findUploadConflicts(entries, listings)).toEqual([
      { path: 'eula.txt', kind: 'file' },
      { path: 'server.properties', kind: 'file' }
    ])
  })

  it('reports a folder in the way of a file, and a file in the way of a folder once', () => {
    const entries = [file('world'), file('logs/latest.log'), file('logs/old/1.log'), { path: 'logs/empty', directory: true }]
    expect(findUploadConflicts(entries, new Map([['', root]]))).toEqual([
      { path: 'logs', kind: 'blocked' },
      { path: 'world', kind: 'folder' }
    ])
  })

  it('ignores the .. entry and empty listings', () => {
    expect(findUploadConflicts([file('..')], new Map([['', root]]))).toEqual([])
    expect(findUploadConflicts([file('a.txt')], new Map([['', []]]))).toEqual([])
    expect(findUploadConflicts([], new Map())).toEqual([])
  })

  it('checks nested files only where a listing was loaded', () => {
    const entries = [file('world/level.dat'), file('world/region/r.0.0.mca'), file('plugins/a.jar')]
    const listings = new Map([
      ['', root],
      ['world', [{ name: 'level.dat', isFile: true }, { name: 'region', isFile: false }]]
    ])
    expect(findUploadConflicts(entries, listings)).toEqual([{ path: 'world/level.dat', kind: 'file' }])
  })

  it('fetches only folders that exist, parents first, within the limit', async () => {
    const fetched = []
    const tree = {
      world: [{ name: 'level.dat', isFile: true }, { name: 'region', isFile: false }],
      'world/region': [{ name: 'r.0.0.mca', isFile: true }],
      plugins: [{ name: 'a.jar', isFile: true }]
    }
    const fetchDir = async (dir) => { fetched.push(dir); return tree[dir] }
    const entries = [
      file('world/level.dat'),
      file('world/region/r.0.0.mca'),
      file('world/new/x.txt'),
      file('logs/latest.log'),
      file('plugins/a.jar'),
      file('fresh/a.txt')
    ]
    const listings = await collectListings(entries, root, fetchDir)
    expect(fetched).toEqual(['plugins', 'world', 'world/region'])
    expect(findUploadConflicts(entries, listings)).toEqual([
      { path: 'logs', kind: 'blocked' },
      { path: 'plugins/a.jar', kind: 'file' },
      { path: 'world/level.dat', kind: 'file' },
      { path: 'world/region/r.0.0.mca', kind: 'file' }
    ])

    fetched.length = 0
    await collectListings(entries, root, fetchDir, 1)
    expect(fetched).toEqual(['plugins'])
  })

  it('leaves a folder unchecked when fetching it fails', async () => {
    const listings = await collectListings([file('world/level.dat')], root, async () => { throw new Error('nope') })
    expect(listings.has('world')).toBe(false)
    expect(findUploadConflicts([file('world/level.dat')], listings)).toEqual([])
  })

  it('applies the decision: overwrite chosen files, skip the rest', () => {
    const entries = [file('a.txt'), file('b.txt'), file('c.txt'), file('world'), file('logs/latest.log'), { path: 'logs/empty', directory: true }, { path: 'keep', directory: true }]
    const conflicts = [
      { path: 'a.txt', kind: 'file' },
      { path: 'b.txt', kind: 'file' },
      { path: 'world', kind: 'folder' },
      { path: 'logs', kind: 'blocked' }
    ]
    const paths = (list) => list.map(e => e.path)
    expect(paths(resolveUploadConflicts(entries, conflicts, new Set(['a.txt', 'world'])))).toEqual(['a.txt', 'c.txt', 'keep'])
    expect(paths(resolveUploadConflicts(entries, conflicts))).toEqual(['c.txt', 'keep'])
    expect(paths(resolveUploadConflicts(entries, []))).toEqual(paths(entries))
  })
})
