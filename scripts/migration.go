// Package scripts bundles the same systemd handoff used by the Linux packages.
package scripts

import _ "embed"

// Migration is migrate-from-pufferpanel.sh, run by "fugu migrate".
//
//go:embed migrate-from-pufferpanel.sh
var Migration string

// Rollback is rollback-to-pufferpanel.sh, run by "fugu rollback".
//
//go:embed rollback-to-pufferpanel.sh
var Rollback string
