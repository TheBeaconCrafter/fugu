import { describe, expect, it } from 'vitest'
import { existsSync } from 'node:fs'
import { fileURLToPath } from 'node:url'
import { GAME_KEYS, bannerSource, bannerUrl, gameKey, iconUrl } from './gameBanner'

const publicDir = fileURLToPath(new URL('../../public', import.meta.url))

describe('gameKey', () => {
  it('prefers the icon over the type', () => {
    expect(gameKey({ icon: 'valheim', type: 'minecraft-java' })).toBe('valheim')
  })

  it('falls back to the type', () => {
    expect(gameKey({ type: 'terraria' })).toBe('terraria')
    expect(gameKey({ icon: '', type: 'minecraft-java' })).toBe('minecraft-java')
  })

  it('maps common template names', () => {
    expect(gameKey({ type: 'paper' })).toBe('minecraft-java')
    expect(gameKey({ type: 'minecraft-paper' })).toBe('minecraft-java')
    expect(gameKey({ type: 'Garrys Mod' })).toBe('gmod')
    expect(gameKey({ type: 'cs2' })).toBe('csgo')
    expect(gameKey({ type: 'pocketmine' })).toBe('minecraft-bedrock')
    expect(gameKey({ type: 'vintage_story' })).toBe('vintage-story')
  })

  it('returns null for unknown games', () => {
    expect(gameKey({ type: 'fugu-demo' })).toBe(null)
    expect(gameKey({})).toBe(null)
    expect(gameKey(null)).toBe(null)
  })
})

describe('asset urls', () => {
  it('builds urls only for a key', () => {
    expect(bannerUrl('rust')).toBe('/img/heros/rust.jpg')
    expect(iconUrl('rust')).toBe('/img/icons/rust.png')
    expect(bannerUrl(null)).toBe(null)
  })

  it('has a banner and an icon for every key', () => {
    for (const key of GAME_KEYS) {
      expect(existsSync(`${publicDir}/img/heros/${key}.jpg`), key).toBe(true)
      expect(existsSync(`${publicDir}/img/icons/${key}.png`), key).toBe(true)
    }
  })
})

describe('bannerSource', () => {
  it('prefers an override, then the custom banner, then the game art', () => {
    const server = { type: 'terraria', bannerUrl: '/api/servers/ab12cd34/banner?v=1' }
    expect(bannerSource(server, 'blob:preview')).toBe('blob:preview')
    expect(bannerSource(server, '')).toBe(null)
    expect(bannerSource(server)).toBe('/api/servers/ab12cd34/banner?v=1')
    expect(bannerSource({ type: 'terraria' })).toBe('/img/heros/terraria.jpg')
    expect(bannerSource({ type: 'something-else' })).toBe(null)
    expect(bannerSource(null)).toBe(null)
  })
})
