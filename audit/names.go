package audit

import (
	"strconv"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Further target types recorded by Fugu features.
const (
	TargetBackupTarget  = "backup.target"
	TargetResticProfile = "restic.profile"
	TargetNetwork       = "network"

	TargetNetworkBlueprint = "network.blueprint"
	TargetNetworkConfigSet = "network.configset"
	TargetNetworkArtifact  = "network.artifact"
	TargetNetworkGroup     = "network.group"
	TargetNetworkSecret    = "network.secret"
	TargetNetworkPlugin    = "network.plugin"
)

// TargetName looks up the current display name of a target, so an entry still says which server, node or user it
// was about after that thing is renamed or deleted. It returns "" for unknown types, unknown IDs and errors.
func TargetName(db *gorm.DB, targetType, targetId string) string {
	if db == nil || targetId == "" {
		return ""
	}
	var names []string
	pluck := func(model interface{}, keyColumn string, key interface{}, nameColumn string) {
		_ = db.Model(model).Where(keyColumn+" = ?", key).Limit(1).Pluck(nameColumn, &names).Error
	}
	numeric := func() (uint64, bool) {
		id, err := strconv.ParseUint(targetId, 10, 64)
		return id, err == nil && id > 0
	}

	switch targetType {
	case TargetServer:
		pluck(&models.Server{}, "identifier", targetId, "name")
	case TargetNode:
		if id, ok := numeric(); ok {
			node := &models.Node{}
			if db.Select("name", "nickname").Where("id = ?", id).Limit(1).Find(node).RowsAffected == 1 {
				return truncate(node.DisplayName(), 255)
			}
		}
	case TargetUser:
		if id, ok := numeric(); ok {
			pluck(&models.User{}, "id", id, "username")
		}
	case TargetRole:
		if id, ok := numeric(); ok {
			pluck(&models.Role{}, "id", id, "name")
		}
	case TargetClient:
		pluck(&models.Client{}, "client_id", targetId, "name")
	case TargetAutomation:
		if id, ok := numeric(); ok {
			pluck(&models.Automation{}, "id", id, "name")
		}
	case TargetBackupTarget:
		if id, ok := numeric(); ok {
			pluck(&models.BackupTarget{}, "id", id, "name")
		}
	case TargetResticProfile:
		if id, ok := numeric(); ok {
			pluck(&models.ResticProfile{}, "id", id, "name")
		}
	case TargetNetworkBlueprint:
		if id, ok := numeric(); ok {
			pluck(&models.NetworkBlueprint{}, "id", id, "name")
		}
	case TargetNetworkConfigSet:
		if id, ok := numeric(); ok {
			pluck(&models.NetworkConfigSet{}, "id", id, "name")
		}
	case TargetNetworkArtifact:
		pluck(&models.NetworkArtifact{}, "sha256", targetId, "name")
	case TargetNetworkGroup, TargetNetworkSecret, TargetNetworkPlugin:
		// these are addressed by their name
		return truncate(targetId, 255)
	}
	if len(names) == 0 {
		return ""
	}
	return truncate(names[0], 255)
}
