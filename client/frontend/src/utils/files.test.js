import { describe, expect, it } from 'vitest'
import { breadcrumbs, fileIcon, filesFromDataTransfer, foldersFor, isArchive, joinPath, sortFiles } from './files'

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
