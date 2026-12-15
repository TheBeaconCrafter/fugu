// Config and commands for setting up a remote node (views/NodeView.vue).
//
// The generated config.json turns the machine into a daemon that trusts this
// panel. Paths stay the upstream defaults so the same file works for a Fugu
// and an upstream PufferPanel daemon; Fugu also reads /etc/fugu/config.json.

export function deployConfig({ origin, privatePort, sftpPort, auth = {} }) {
  return {
    logs: '/var/log/pufferpanel',
    web: {
      host: `0.0.0.0:${privatePort}`
    },
    token: {
      public: origin + '/auth/publickey'
    },
    panel: {
      enable: false
    },
    daemon: {
      auth: {
        url: origin + '/oauth2/token',
        ...auth
      },
      data: {
        root: '/var/lib/pufferpanel'
      },
      sftp: {
        host: `0.0.0.0:${sftpPort}`
      }
    }
  }
}

export function deployConfigJson(options) {
  return JSON.stringify(deployConfig(options), undefined, 2)
}

// shell commands per setup step for the chosen daemon flavour
export const DEPLOY_FLAVOURS = {
  fugu: {
    service: 'fugu',
    configPath: '/etc/fugu/config.json'
  },
  pufferpanel: {
    service: 'pufferpanel',
    configPath: '/etc/pufferpanel/config.json'
  }
}

export function deployCommands(flavour = 'fugu') {
  const f = DEPLOY_FLAVOURS[flavour] || DEPLOY_FLAVOURS.fugu
  return {
    configPath: f.configPath,
    stop: `sudo systemctl stop ${f.service}`,
    write: `sudo mkdir -p ${f.configPath.replace(/\/[^/]+$/, '')} && sudo nano ${f.configPath}`,
    start: `sudo systemctl enable --now ${f.service}`
  }
}
