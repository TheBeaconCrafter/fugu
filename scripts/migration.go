// Package scripts bundles the same systemd handoff used by the Linux packages.
package scripts

import _ "embed"

//go:embed migrate-from-pufferpanel.sh
var Migration string
