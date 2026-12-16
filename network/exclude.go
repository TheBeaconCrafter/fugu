package network

import (
	"context"
	"errors"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Excluded servers (models.NetworkMember.Excluded) are left out of the network screen entirely: the inventory
// does not detect them, so they are no member, proxy, group member or selector match, raise no warning, are not
// in the plugin matrix or the declarative file, and no action or ticker touches them. Their ports still count
// as taken for spin-up (usedPorts reads every server of the node). An excluded proxy's server list is not read.

// ExcludedServer is a server excluded from the network screen (GET /api/network/excluded).
type ExcludedServer struct {
	ServerID string `json:"serverId"`
	Name     string `json:"name"`
	NodeID   uint   `json:"nodeId"`
	NodeName string `json:"nodeName"`
	Type     string `json:"type"`
	// Notes are the member's notes, kept while it is excluded.
	Notes string `json:"notes,omitempty"`
	// Missing is set when the server no longer exists (its row is kept until the server is deleted).
	Missing bool `json:"missing,omitempty"`
}

// ExcludedIDs returns the ids of the excluded servers.
func ExcludedIDs(db *gorm.DB) (map[string]bool, error) {
	var ids []string
	if err := db.Model(&models.NetworkMember{}).Where("excluded = ?", true).Pluck("server_id", &ids).Error; err != nil {
		return nil, err
	}
	out := make(map[string]bool, len(ids))
	for _, id := range ids {
		out[id] = true
	}
	return out, nil
}

// ListExcluded returns the excluded servers, by name.
func ListExcluded(ctx context.Context, env *Env) ([]ExcludedServer, error) {
	var rows []models.NetworkMember
	if err := env.DB.Where("excluded = ?", true).Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]ExcludedServer, 0, len(rows))
	for _, r := range rows {
		e := ExcludedServer{ServerID: r.ServerID, Name: r.ServerID, Notes: r.Notes}
		s, err := env.Servers.Get(ctx, r.ServerID)
		switch {
		case err == nil && s != nil:
			e.Name, e.NodeID, e.NodeName, e.Type = s.Name, NodeIDOf(s), nodeName(s), s.Type
		case err != nil && !errors.Is(err, pufferpanel.ErrServerNotFound):
			return nil, err
		default:
			e.Missing = true
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool { return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name) })
	return out, nil
}

// SetExcluded excludes a server from the network screen or includes it again. The server must exist. Member
// settings (role, proxy name, notes, blueprint, group lists) are kept either way.
func SetExcluded(ctx context.Context, env *Env, serverID string, excluded bool) error {
	s, err := env.Servers.Get(ctx, serverID)
	if err != nil {
		return err
	}
	id := s.Identifier
	err = env.DB.Transaction(func(tx *gorm.DB) error {
		var row models.NetworkMember
		if err := tx.Where("server_id = ?", id).Limit(1).Find(&row).Error; err != nil {
			return err
		}
		if row.ServerID == "" {
			if !excluded {
				return nil
			}
			return tx.Create(&models.NetworkMember{ServerID: id, Excluded: true}).Error
		}
		return tx.Model(&models.NetworkMember{}).Where("server_id = ?", id).Update("excluded", excluded).Error
	})
	if err != nil {
		return err
	}
	InvalidateDetection(id)
	InvalidateInventory()
	return nil
}
