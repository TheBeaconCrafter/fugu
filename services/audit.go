package services

import (
	"time"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Audit queries and prunes the audit log. Recording lives in the audit package.
type Audit struct {
	DB *gorm.DB
}

// AuditFilter selects audit log entries. Empty fields do not filter.
type AuditFilter struct {
	ActorId    *uint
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
	if f.Action != "" {
		if len(f.Action) > 1 && f.Action[len(f.Action)-1] == '*' {
			query = query.Where("action LIKE ? ESCAPE '\\'", likeEscape(f.Action[:len(f.Action)-1])+"%")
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
	for k, v := range rows {
		result[k] = models.FromAuditLog(v)
	}
	return result, total, nil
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
