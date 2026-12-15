import { describe, expect, it } from 'vitest'
import { deployCommands, deployConfig, deployConfigJson } from './nodeDeploy'

describe('deployConfig', () => {
  const options = { origin: 'https://panel.example', privatePort: 8443, sftpPort: 5700, auth: { clientId: '.node_1', clientSecret: 's3cret' } }

  it('points the daemon at this panel', () => {
    const c = deployConfig(options)
    expect(c.token.public).toBe('https://panel.example/auth/publickey')
    expect(c.daemon.auth).toEqual({ url: 'https://panel.example/oauth2/token', clientId: '.node_1', clientSecret: 's3cret' })
    expect(c.panel.enable).toBe(false)
  })

  it('binds the private and sftp ports', () => {
    const c = deployConfig(options)
    expect(c.web.host).toBe('0.0.0.0:8443')
    expect(c.daemon.sftp.host).toBe('0.0.0.0:5700')
  })

  it('keeps the upstream data and log paths', () => {
    const c = deployConfig(options)
    expect(c.daemon.data.root).toBe('/var/lib/pufferpanel')
    expect(c.logs).toBe('/var/log/pufferpanel')
  })

  it('serializes as indented json', () => {
    const json = deployConfigJson(options)
    expect(JSON.parse(json)).toEqual(deployConfig(options))
    expect(json).toContain('\n  "web"')
  })

  it('works without auth data', () => {
    expect(deployConfig({ origin: 'http://x', privatePort: 1, sftpPort: 2 }).daemon.auth).toEqual({ url: 'http://x/oauth2/token' })
  })
})

describe('deployCommands', () => {
  it.each([
    ['fugu', '/etc/fugu/config.json', 'sudo systemctl enable --now fugu'],
    ['pufferpanel', '/etc/pufferpanel/config.json', 'sudo systemctl enable --now pufferpanel'],
    ['unknown', '/etc/fugu/config.json', 'sudo systemctl enable --now fugu']
  ])('%s', (flavour, path, start) => {
    const c = deployCommands(flavour)
    expect(c.configPath).toBe(path)
    expect(c.start).toBe(start)
    expect(c.write).toContain(path)
    expect(c.write.startsWith('sudo mkdir -p ' + path.replace('/config.json', ''))).toBe(true)
  })
})
