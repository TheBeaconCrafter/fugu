// Game banner and icon lookup for servers.
//
// public/img/heros/<key>.jpg holds a banner and public/img/icons/<key>.png a
// small icon for each known game. A server names its game through `icon`
// (copied from the template when the server is created); older servers and
// some templates only carry a `type`, so that is mapped as well.

export const GAME_KEYS = [
  '7days2die',
  'ark',
  'arma3',
  'csgo',
  'css',
  'dontstarvetogether',
  'eco',
  'factorio',
  'gmod',
  'hytale',
  'minecraft-bedrock',
  'minecraft-java',
  'rust',
  'satisfactory',
  'squad',
  'starbound',
  'terraria',
  'tf2',
  'valheim',
  'vintage-story',
  'zomboid'
]

const KNOWN = new Set(GAME_KEYS)

// template / type names that are not a game key themselves
const ALIASES = {
  minecraft: 'minecraft-java',
  java: 'minecraft-java',
  paper: 'minecraft-java',
  papermc: 'minecraft-java',
  spigot: 'minecraft-java',
  bukkit: 'minecraft-java',
  purpur: 'minecraft-java',
  forge: 'minecraft-java',
  neoforge: 'minecraft-java',
  fabric: 'minecraft-java',
  quilt: 'minecraft-java',
  sponge: 'minecraft-java',
  bungeecord: 'minecraft-java',
  waterfall: 'minecraft-java',
  velocity: 'minecraft-java',
  curseforge: 'minecraft-java',
  bedrock: 'minecraft-bedrock',
  pocketmine: 'minecraft-bedrock',
  nukkit: 'minecraft-bedrock',
  cs2: 'csgo',
  counterstrike2: 'csgo',
  garrysmod: 'gmod',
  '7daystodie': '7days2die',
  '7dtd': '7days2die',
  projectzomboid: 'zomboid',
  dst: 'dontstarvetogether',
  teamfortress2: 'tf2',
  tshock: 'terraria',
  arkse: 'ark',
  vintagestory: 'vintage-story'
}

function normalize(value) {
  return typeof value === 'string' ? value.trim().toLowerCase() : ''
}

function lookup(value) {
  const v = normalize(value)
  if (!v) return null
  if (KNOWN.has(v)) return v
  const compact = v.replace(/[\s_.]+/g, '-')
  if (KNOWN.has(compact)) return compact
  const bare = v.replace(/[^a-z0-9]/g, '')
  if (ALIASES[bare]) return ALIASES[bare]
  // "minecraft-paper", "paper-1.21", "valheim-plus": first known segment wins
  for (const part of compact.split('-')) {
    if (KNOWN.has(part)) return part
    if (ALIASES[part]) return ALIASES[part]
  }
  return null
}

// game key for a server ({ icon, type }), or null when unknown
export function gameKey(server) {
  if (!server) return null
  return lookup(server.icon) || lookup(server.type)
}

export function bannerUrl(key) {
  return key ? `/img/heros/${key}.jpg` : null
}

export function iconUrl(key) {
  return key ? `/img/icons/${key}.png` : null
}

// The banner picture of a server: an explicit override (e.g. an upload
// preview; '' means none), else its custom banner, else the bundled art of
// its game, else null.
export function bannerSource(server, override) {
  if (typeof override === 'string') return override || null
  if (server && server.bannerUrl) return server.bannerUrl
  return bannerUrl(gameKey(server))
}
