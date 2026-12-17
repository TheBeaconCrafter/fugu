package network

import (
	"github.com/pufferpanel/pufferpanel/v3/audit"
)

// Audit log actions of the network screen (docs/features/network.md, Audit log). Requests record them in the
// API handlers (web/api/network*.go) with the user as actor; automatic actions (the ticker's teardowns, plugin
// auto-updates) are recorded here as system actions. Secrets never go into the details, only their names.
const (
	AuditJobStart    = "network.job.start"
	AuditJobCancel   = "network.job.cancel"
	AuditJobRollback = "network.job.rollback"
	AuditJobFinalize = "network.job.finalize"

	AuditServerSpinUp   = "network.server.spinup"
	AuditServerTeardown = "network.server.teardown"
	AuditAccessChange   = "network.access.change"

	AuditTemporaryUpdate   = "network.temporary.update"
	AuditTemporaryCancel   = "network.temporary.cancel"
	AuditTemporaryResume   = "network.temporary.resume"
	AuditTemporaryTeardown = "network.temporary.teardown"

	AuditMemberUpdate   = "network.member.update"
	AuditMembersRefresh = "network.members.refresh"
	AuditExclude        = "network.exclude.add"
	AuditInclude        = "network.exclude.remove"

	AuditGroupCreate = "network.group.create"
	AuditGroupUpdate = "network.group.update"
	AuditGroupDelete = "network.group.delete"

	AuditBlueprintCreate = "network.blueprint.create"
	AuditBlueprintUpdate = "network.blueprint.update"
	AuditBlueprintDelete = "network.blueprint.delete"
	AuditBlueprintImport = "network.blueprint.import"

	AuditConfigSetCreate = "network.configset.create"
	AuditConfigSetUpdate = "network.configset.update"
	AuditConfigSetDelete = "network.configset.delete"

	AuditFileUpdate = "network.file.update"

	AuditSecretSet    = "network.secret.set"
	AuditSecretDelete = "network.secret.delete"

	AuditArtifactUpload = "network.artifact.upload"
	AuditArtifactDelete = "network.artifact.delete"

	AuditNodeAddresses = "network.node.addresses"

	AuditPluginMappingSet    = "network.pluginmapping.set"
	AuditPluginMappingDelete = "network.pluginmapping.delete"

	AuditDeclarativeApply = "network.declarative.apply"

	AuditAutoUpdateRun = "network.autoupdate.run"

	// the server Software tab (server_software.go); the target is the server
	AuditSoftwareApply    = "server.software.apply"
	AuditSoftwareRollback = "server.software.rollback"
	AuditSoftwareFinalize = "server.software.finalize"
)

// Audit target types of the network screen (servers use audit.TargetServer).
const (
	AuditTargetServer    = audit.TargetServer
	AuditTargetNode      = audit.TargetNode
	AuditTargetJob       = "network.job"
	AuditTargetGroup     = audit.TargetNetworkGroup
	AuditTargetBlueprint = audit.TargetNetworkBlueprint
	AuditTargetConfigSet = audit.TargetNetworkConfigSet
	AuditTargetSecret    = audit.TargetNetworkSecret
	AuditTargetArtifact  = audit.TargetNetworkArtifact
	AuditTargetPlugin    = audit.TargetNetworkPlugin
	AuditTargetNetwork   = "network"
)

// AuditEntry is a system action of the network.
type AuditEntry struct {
	Action     string
	TargetType string
	TargetID   string
	TargetName string
	Failed     bool
	Details    map[string]any
}

// RecordAudit writes a system entry (no request, actor "system") with the network's database. Tests replace it.
var RecordAudit = func(env *Env, e AuditEntry) {
	if env == nil || env.DB == nil {
		return
	}
	audit.RecordWith(env.DB, nil, audit.Entry{Action: e.Action, TargetType: e.TargetType, TargetId: e.TargetID,
		TargetName: e.TargetName, Failed: e.Failed, Details: e.Details})
}

// JobAuditAction is the audit action of starting a job of an action: spin-up, teardown and access changes have
// their own, every other action is network.job.start.
func JobAuditAction(action string) string {
	switch action {
	case "spinup":
		return AuditServerSpinUp
	case "teardown":
		return AuditServerTeardown
	case "access-apply":
		return AuditAccessChange
	}
	return AuditJobStart
}
