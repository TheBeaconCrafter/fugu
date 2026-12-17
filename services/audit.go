package services

import (
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/audit"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Audit queries and prunes the audit log. Recording lives in the audit package.
type Audit struct {
	DB *gorm.DB
}

// AuditFilter selects audit log entries. Empty fields do not filter.
type AuditFilter struct {
	ActorId *uint
	// ActorType is user, client, system or anonymous; ActorClient an OAuth2 client ID.
	ActorType   string
	ActorClient string
	// Query matches any part of the action, actor, target, IP or details, ignoring case.
	Query      string
	Action     string // exact, or a prefix when it ends with "*" (e.g. "user.*")
	TargetType string
	TargetId   string
	Ip         string
	Success    *bool
	Since      *time.Time
	Until      *time.Time
	Desc       bool
	Page       uint
	PageSize   uint
}

func (as *Audit) Search(f AuditFilter) ([]*models.AuditLogView, int64, error) {
	if f.Page == 0 {
		f.Page = 1
	}
	query := as.DB.Model(&models.AuditLog{})
	if f.ActorId != nil {
		query = query.Where("actor_id = ?", *f.ActorId)
	}
	if f.ActorType != "" {
		query = query.Where("actor_type = ?", f.ActorType)
	}
	if f.ActorClient != "" {
		query = query.Where("actor_client_id = ?", f.ActorClient)
	}
	if q := strings.ToLower(strings.TrimSpace(f.Query)); q != "" {
		like := "%" + likeEscape(q) + "%"
		where := make([]string, len(auditSearchColumns))
		args := make([]interface{}, len(auditSearchColumns))
		for i, col := range auditSearchColumns {
			where[i] = "LOWER(" + col + ") LIKE ? ESCAPE '!'"
			args[i] = like
		}
		query = query.Where("("+strings.Join(where, " OR ")+")", args...)
	}
	if f.Action != "" {
		if len(f.Action) > 1 && f.Action[len(f.Action)-1] == '*' {
			query = query.Where("action LIKE ? ESCAPE '!'", likeEscape(f.Action[:len(f.Action)-1])+"%")
		} else {
			query = query.Where("action = ?", f.Action)
		}
	}
	if f.TargetType != "" {
		query = query.Where("target_type = ?", f.TargetType)
	}
	if f.TargetId != "" {
		query = query.Where("target_id = ?", f.TargetId)
	}
	if f.Ip != "" {
		query = query.Where("ip = ?", f.Ip)
	}
	if f.Success != nil {
		query = query.Where("success = ?", *f.Success)
	}
	if f.Since != nil {
		query = query.Where("created_at >= ?", *f.Since)
	}
	if f.Until != nil {
		query = query.Where("created_at <= ?", *f.Until)
	}

	var total int64
	if err := query.Session(&gorm.Session{}).Count(&total).Error; err != nil {
		return nil, 0, err
	}

	order := "id DESC"
	if !f.Desc {
		order = "id ASC"
	}
	var rows []*models.AuditLog
	err := query.Order(order).Offset(int((f.Page - 1) * f.PageSize)).Limit(int(f.PageSize)).Find(&rows).Error
	if err != nil {
		return nil, 0, err
	}
	result := make([]*models.AuditLogView, len(rows))
	actorIds := map[uint]bool{}
	for k, v := range rows {
		result[k] = models.FromAuditLog(v)
		if v.ActorId != nil && *v.ActorId != 0 && v.ActorType == models.AuditActorUser {
			actorIds[*v.ActorId] = true
		}
	}
	if err = as.actorAvatars(result, actorIds); err != nil {
		return nil, 0, err
	}
	as.fillTargetNames(result)
	return result, total, nil
}

// auditSearchColumns are the columns AuditFilter.Query looks in.
var auditSearchColumns = []string{"action", "actor_name", "actor_client_id", "target_type", "target_id", "target_name", "ip", "details"}

// fillTargetNames names targets of older entries that were recorded with only an ID, from the current tables.
func (as *Audit) fillTargetNames(entries []*models.AuditLogView) {
	names := map[[2]string]string{}
	for _, e := range entries {
		if e.TargetName != "" || e.TargetId == "" {
			continue
		}
		key := [2]string{e.TargetType, e.TargetId}
		name, ok := names[key]
		if !ok {
			name = audit.TargetName(as.DB, e.TargetType, e.TargetId)
			names[key] = name
		}
		e.TargetName = name
	}
}

// maxAuditFacets caps the actors and targets offered as filters.
const maxAuditFacets = 300

// Actors lists who appears in the log, most recently active first, for the "who" filter. Users carry their
// current name when they still exist.
func (as *Audit) Actors() ([]*models.AuditActorView, error) {
	type group struct {
		ActorType     string
		ActorId       *uint
		ActorClientId string
		Last          uint
	}
	var groups []group
	err := as.DB.Model(&models.AuditLog{}).
		Select("actor_type, actor_id, actor_client_id, MAX(id) AS last").
		Group("actor_type, actor_id, actor_client_id").
		Order("last DESC").Limit(maxAuditFacets).Scan(&groups).Error
	if err != nil {
		return nil, err
	}
	lastIds := make([]uint, 0, len(groups))
	for _, g := range groups {
		lastIds = append(lastIds, g.Last)
	}
	names := map[uint]string{}
	if len(lastIds) > 0 {
		var rows []*models.AuditLog
		if err = as.DB.Select("id", "actor_name").Where("id IN ?", lastIds).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			names[r.ID] = r.ActorName
		}
	}

	result := make([]*models.AuditActorView, 0, len(groups))
	seen := map[string]bool{}
	for _, g := range groups {
		v := &models.AuditActorView{Type: g.ActorType, Id: g.ActorId, ClientId: g.ActorClientId, Name: names[g.Last]}
		if g.ActorType == models.AuditActorUser && g.ActorId != nil {
			if current := audit.TargetName(as.DB, audit.TargetUser, strconv.FormatUint(uint64(*g.ActorId), 10)); current != "" {
				v.Name = current
			}
		}
		key := v.Type + "|" + v.ClientId + "|"
		if v.Id != nil {
			key += strconv.FormatUint(uint64(*v.Id), 10)
		}
		// an OAuth2 client acting for a user appears once per client
		if seen[key] {
			continue
		}
		seen[key] = true
		result = append(result, v)
	}
	return result, nil
}

// Targets lists what the log has entries about, most recent first, for the "on what" filter. targetType and
// query narrow the list (query matches the name or ID, ignoring case).
func (as *Audit) Targets(targetType, query string) ([]*models.AuditTargetView, error) {
	type group struct {
		TargetType string
		TargetId   string
		Last       uint
	}
	q := as.DB.Model(&models.AuditLog{}).
		Select("target_type, target_id, MAX(id) AS last").
		Where("target_id <> ''")
	if targetType != "" {
		q = q.Where("target_type = ?", targetType)
	}
	if s := strings.ToLower(strings.TrimSpace(query)); s != "" {
		like := "%" + likeEscape(s) + "%"
		q = q.Where("(LOWER(target_id) LIKE ? ESCAPE '!' OR LOWER(target_name) LIKE ? ESCAPE '!')", like, like)
	}
	var groups []group
	if err := q.Group("target_type, target_id").Order("last DESC").Limit(maxAuditFacets).Scan(&groups).Error; err != nil {
		return nil, err
	}
	lastIds := make([]uint, 0, len(groups))
	for _, g := range groups {
		lastIds = append(lastIds, g.Last)
	}
	names := map[uint]string{}
	if len(lastIds) > 0 {
		var rows []*models.AuditLog
		if err := as.DB.Select("id", "target_name").Where("id IN ?", lastIds).Find(&rows).Error; err != nil {
			return nil, err
		}
		for _, r := range rows {
			names[r.ID] = r.TargetName
		}
	}
	result := make([]*models.AuditTargetView, 0, len(groups))
	for _, g := range groups {
		name := audit.TargetName(as.DB, g.TargetType, g.TargetId)
		if name == "" {
			name = names[g.Last]
		}
		result = append(result, &models.AuditTargetView{Type: g.TargetType, Id: g.TargetId, Name: name})
	}
	// group by type for the dropdown, keeping the most recent first inside a type
	sort.SliceStable(result, func(i, j int) bool { return result[i].Type < result[j].Type })
	return result, nil
}

// Actions returns the distinct recorded action names, for filter dropdowns.
func (as *Audit) Actions() ([]string, error) {
	result := make([]string, 0)
	err := as.DB.Model(&models.AuditLog{}).Distinct("action").Order("action").Pluck("action", &result).Error
	return result, err
}

// Prune deletes entries older than retentionDays. retentionDays <= 0 keeps everything.
func (as *Audit) Prune(retentionDays int) (int64, error) {
	if retentionDays <= 0 {
		return 0, nil
	}
	cutoff := now().Add(-time.Duration(retentionDays) * 24 * time.Hour)
	res := as.DB.Where("created_at < ?", cutoff).Delete(&models.AuditLog{})
	return res.RowsAffected, res.Error
}

// actorAvatars fills in the picture of every user actor that still exists, with three queries per page.
func (as *Audit) actorAvatars(entries []*models.AuditLogView, actorIds map[uint]bool) error {
	if len(actorIds) == 0 {
		return nil
	}
	ids := make([]uint, 0, len(actorIds))
	for id := range actorIds {
		ids = append(ids, id)
	}
	var users []*models.User
	if err := as.DB.Select("id", "email").Where("id IN ?", ids).Find(&users).Error; err != nil {
		return err
	}
	emails := make(map[uint]string, len(users))
	for _, u := range users {
		emails[u.ID] = u.Email
	}
	avatars, err := AvatarRefs(as.DB, emails)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.ActorType == models.AuditActorUser && e.ActorId != nil {
			e.ActorAvatar = avatars[*e.ActorId]
		}
	}
	return nil
}
