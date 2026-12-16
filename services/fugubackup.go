package services

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/backup/target"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/robfig/cron/v3"
	"gorm.io/gorm"
)

// Fugu: storage of backup targets, backup policies and the backup job history. The jobs
// themselves run in backup/jobs.

// BackupTargets manages backup targets.
type BackupTargets struct {
	DB *gorm.DB
}

func (bt *BackupTargets) List() ([]*models.BackupTarget, error) {
	var list []*models.BackupTarget
	err := bt.DB.Order("name, id").Find(&list).Error
	return list, err
}

func (bt *BackupTargets) Get(id uint) (*models.BackupTarget, error) {
	t := &models.BackupTarget{}
	err := bt.DB.Where("id = ?", id).First(t).Error
	return t, err
}

// Apply validates req and copies it onto t. For new targets (ID 0) name, type and config are
// required; for existing targets omitted fields keep their value. The password is encrypted.
func (bt *BackupTargets) Apply(t *models.BackupTarget, req *models.BackupTargetRequest) error {
	isNew := t.ID == 0
	if isNew || req.Name != "" {
		name := strings.TrimSpace(req.Name)
		if name == "" {
			return pufferpanel.ErrFieldRequired("name")
		}
		if len(name) > 100 || !isPrintable(name) {
			return pufferpanel.ErrFieldNotValid("name")
		}
		t.Name = name
	}
	if isNew {
		if req.Type == "" {
			return pufferpanel.ErrFieldRequired("type")
		}
		if _, ok := target.Types[req.Type]; !ok {
			return pufferpanel.ErrFieldNotValid("type")
		}
		t.Type = req.Type
	} else if req.Type != "" && req.Type != t.Type {
		// changing the type would orphan the stored archives and the secret
		return pufferpanel.ErrFieldNotValid("type")
	}
	prevConfig := t.Config
	prevSecret := t.Secret
	if isNew || len(req.Config) > 0 {
		cfg, err := target.Normalize(t.Type, req.Config)
		if err != nil {
			return pufferpanel.CreateError(err.Error(), "ErrFieldNotValid").Metadata(map[string]interface{}{"field": "config"})
		}
		if !isNew && t.Type == target.TypeWebDAV && prevSecret != "" && req.Password == nil {
			if webdavEndpointChanged(prevConfig, string(cfg)) {
				return pufferpanel.CreateError("changing the WebDAV URL or TLS verification requires supplying the password again", "ErrFieldRequired").Metadata(map[string]interface{}{"field": "password"})
			}
		}
		t.Config = string(cfg)
	}
	if req.Password != nil {
		if !target.Types[t.Type].UsesSecret && *req.Password != "" {
			return pufferpanel.ErrFieldNotValid("password")
		}
		enc, err := EncryptBackupSecret(*req.Password)
		if err != nil {
			return err
		}
		t.Secret = enc
	}
	if req.VerifyChecksum != nil {
		t.VerifyChecksum = *req.VerifyChecksum
	}
	return nil
}

// webdavEndpointChanged reports whether a WebDAV config change redirects the target to a
// different scheme/host or disables TLS verification, which would allow exfiltrating the
// stored write-only password.
func webdavEndpointChanged(oldRaw, newRaw string) bool {
	var prev, next target.WebDAVConfig
	if json.Unmarshal([]byte(oldRaw), &prev) != nil || json.Unmarshal([]byte(newRaw), &next) != nil {
		return true
	}
	if next.InsecureSkipVerify && !prev.InsecureSkipVerify {
		return true
	}
	prevU, err1 := url.Parse(prev.URL)
	nextU, err2 := url.Parse(next.URL)
	if err1 != nil || err2 != nil {
		return true
	}
	return !strings.EqualFold(prevU.Scheme, nextU.Scheme) || !strings.EqualFold(prevU.Host, nextU.Host)
}

func (bt *BackupTargets) Save(t *models.BackupTarget) error {
	return bt.DB.Save(t).Error
}

// Delete removes a target that no policy uses anymore.
func (bt *BackupTargets) Delete(id uint) error {
	var count int64
	if err := bt.DB.Model(&models.BackupPolicy{}).Where("target_id = ?", id).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return pufferpanel.ErrBackupTargetInUse
	}
	return bt.DB.Delete(&models.BackupTarget{}, id).Error
}

// Open creates the target implementation with the decrypted secret.
func (bt *BackupTargets) Open(t *models.BackupTarget) (target.Target, error) {
	secret, err := DecryptBackupSecret(t.Secret)
	if err != nil {
		return nil, err
	}
	return target.New(t.Type, json.RawMessage(t.Config), secret)
}

// DefaultPanelTarget is used for panel backups without a configured target: the folder
// panel.backups.folder on the panel host.
func DefaultPanelTarget() *models.BackupTarget {
	cfg, _ := json.Marshal(target.LocalConfig{Path: config.PanelBackupsFolder.Value()})
	return &models.BackupTarget{Name: "panel-backups", Type: target.TypeLocal, Config: string(cfg)}
}

// BackupPolicies manages backup policies.
type BackupPolicies struct {
	DB *gorm.DB
}

// DefaultBackupPolicy is the (disabled) policy reported for servers without one.
func DefaultBackupPolicy(scope, serverId string) *models.BackupPolicy {
	return &models.BackupPolicy{Scope: scope, ServerID: serverId, KeepLocal: true, CommandDelaySeconds: 10}
}

// Get returns the policy, or the default policy if none was saved.
func (bp *BackupPolicies) Get(scope, serverId string) (*models.BackupPolicy, error) {
	p := &models.BackupPolicy{}
	err := bp.DB.Where("scope = ? AND server_id = ?", scope, serverId).First(p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return DefaultBackupPolicy(scope, serverId), nil
	}
	return p, err
}

func (bp *BackupPolicies) Save(p *models.BackupPolicy) error {
	return bp.DB.Save(p).Error
}

// Due returns the enabled policies whose next run is at or before now.
func (bp *BackupPolicies) Due(now time.Time) ([]*models.BackupPolicy, error) {
	var list []*models.BackupPolicy
	err := bp.DB.Where("enabled = ? AND next_run_at IS NOT NULL AND next_run_at <= ?", true, now).Order("next_run_at").Find(&list).Error
	return list, err
}

// Unscheduled returns enabled policies without a next run (e.g. after an upgrade).
func (bp *BackupPolicies) Unscheduled() ([]*models.BackupPolicy, error) {
	var list []*models.BackupPolicy
	err := bp.DB.Where("enabled = ? AND next_run_at IS NULL", true).Find(&list).Error
	return list, err
}

// Limits for policy values.
const (
	MaxBackupKeepLast      = 1000
	MaxBackupMaxAgeDays    = 3650
	MaxBackupCommandLength = 1024
	MaxBackupCommandDelay  = 600
	MinBackupInterval      = 5
	MaxBackupInterval      = 60 * 24 * 365
)

// BackupFormats are the archive formats a policy may ask for. Upstream daemons always write
// tar.gz, whatever is configured.
var BackupFormats = []string{"tar.gz", "tar.zst", "tar.xz", "tar.bz2", "zip", "tar"}

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow | cron.Descriptor)

// ValidateBackupPolicy checks a policy (scope and server id are set by the caller).
func ValidateBackupPolicy(p *models.BackupPolicy) error {
	p.Schedule = strings.TrimSpace(p.Schedule)
	p.Timezone = strings.TrimSpace(p.Timezone)
	if p.Schedule != "" {
		if strings.Contains(p.Schedule, "TZ=") || len(p.Schedule) > 128 {
			return pufferpanel.ErrFieldNotValid("schedule")
		}
		if _, err := cronParser.Parse(p.Schedule); err != nil {
			return pufferpanel.ErrFieldNotValid("schedule")
		}
	} else if p.IntervalMinutes != 0 {
		if p.IntervalMinutes < MinBackupInterval || p.IntervalMinutes > MaxBackupInterval {
			return pufferpanel.ErrFieldNotBetween("intervalMinutes", MinBackupInterval, MaxBackupInterval)
		}
	} else if p.Enabled {
		return pufferpanel.ErrFieldRequired("schedule")
	}
	if p.Schedule != "" {
		p.IntervalMinutes = 0
	}
	if p.Timezone != "" {
		if len(p.Timezone) > 64 {
			return pufferpanel.ErrFieldNotValid("timezone")
		}
		if _, err := time.LoadLocation(p.Timezone); err != nil {
			return pufferpanel.ErrFieldNotValid("timezone")
		}
	}
	if p.KeepLast < 0 || p.KeepLast > MaxBackupKeepLast {
		return pufferpanel.ErrFieldNotBetween("keepLast", 0, MaxBackupKeepLast)
	}
	if p.MaxAgeDays < 0 || p.MaxAgeDays > MaxBackupMaxAgeDays {
		return pufferpanel.ErrFieldNotBetween("maxAgeDays", 0, MaxBackupMaxAgeDays)
	}
	if p.CommandDelaySeconds < 0 || p.CommandDelaySeconds > MaxBackupCommandDelay {
		return pufferpanel.ErrFieldNotBetween("commandDelaySeconds", 0, MaxBackupCommandDelay)
	}
	for field, cmd := range map[string]string{"preCommand": p.PreCommand, "postCommand": p.PostCommand} {
		if len(cmd) > MaxBackupCommandLength || strings.ContainsAny(cmd, "\r\n\x00") {
			return pufferpanel.ErrFieldNotValid(field)
		}
	}
	if p.Format != "" {
		ok := false
		for _, f := range BackupFormats {
			ok = ok || f == p.Format
		}
		if !ok {
			return pufferpanel.ErrFieldNotValid("format")
		}
	}
	if p.Scope == models.BackupPolicyScopePanel {
		// the panel backup has no server to stop or send commands to
		if p.StopServer || p.PreCommand != "" || p.PostCommand != "" || (p.Format != "" && p.Format != "tar.gz") {
			return pufferpanel.ErrFieldNotValid("scope")
		}
	}
	return nil
}

// NextBackupRun computes the next run of a policy after the given time. ok is false for
// disabled policies and policies without a schedule.
func NextBackupRun(p *models.BackupPolicy, after time.Time) (time.Time, bool, error) {
	if !p.Enabled {
		return time.Time{}, false, nil
	}
	loc := time.Local
	if p.Timezone != "" {
		l, err := time.LoadLocation(p.Timezone)
		if err != nil {
			return time.Time{}, false, err
		}
		loc = l
	}
	if p.Schedule != "" {
		s, err := cronParser.Parse(p.Schedule)
		if err != nil {
			return time.Time{}, false, err
		}
		next := s.Next(after.In(loc))
		if next.IsZero() {
			return time.Time{}, false, nil
		}
		return next.UTC(), true, nil
	}
	if p.IntervalMinutes > 0 {
		return after.Add(time.Duration(p.IntervalMinutes) * time.Minute).UTC(), true, nil
	}
	return time.Time{}, false, nil
}

// Retention returns the target retention of a policy.
func BackupRetention(p *models.BackupPolicy) target.Retention {
	return target.Retention{KeepLast: p.KeepLast, MaxAge: time.Duration(p.MaxAgeDays) * 24 * time.Hour}
}

// BackupJobs manages the job history.
type BackupJobs struct {
	DB *gorm.DB
}

// BackupJobSearch filters job lists. Empty fields do not filter.
type BackupJobSearch struct {
	Kind     string
	ServerID string
	Status   string
	// ServerOnly restricts to server backup and restore jobs.
	ServerOnly bool
	PageSize   int
	Page       int
}

func (bj *BackupJobs) Create(j *models.BackupJob) error {
	return bj.DB.Create(j).Error
}

func (bj *BackupJobs) Save(j *models.BackupJob) error {
	return bj.DB.Save(j).Error
}

func (bj *BackupJobs) Get(id uint) (*models.BackupJob, error) {
	j := &models.BackupJob{}
	err := bj.DB.Where("id = ?", id).First(j).Error
	return j, err
}

// Search returns a page of jobs, newest first, and the total count.
func (bj *BackupJobs) Search(s BackupJobSearch) ([]*models.BackupJob, int64, error) {
	q := bj.DB.Model(&models.BackupJob{})
	if s.Kind != "" {
		q = q.Where("kind = ?", s.Kind)
	}
	if s.ServerID != "" {
		q = q.Where("server_id = ?", s.ServerID)
	}
	if s.ServerOnly {
		q = q.Where("kind IN ?", []string{models.BackupJobKindServerBackup, models.BackupJobKindServerRestore})
	}
	if s.Status != "" {
		q = q.Where("status = ?", s.Status)
	}
	var total int64
	if err := q.Count(&total).Error; err != nil {
		return nil, 0, err
	}
	if s.PageSize <= 0 {
		s.PageSize = 20
	}
	if s.Page <= 0 {
		s.Page = 1
	}
	var list []*models.BackupJob
	err := q.Order("started_at DESC, id DESC").Offset((s.Page - 1) * s.PageSize).Limit(s.PageSize).Find(&list).Error
	return list, total, err
}

// LocalArtifacts returns the successful server backup jobs that still have a daemon-local
// archive, newest first.
func (bj *BackupJobs) LocalArtifacts(serverId string) ([]*models.BackupJob, error) {
	var list []*models.BackupJob
	err := bj.DB.Where("kind = ? AND server_id = ? AND status = ? AND local_backup_id IS NOT NULL",
		models.BackupJobKindServerBackup, serverId, models.BackupJobStatusSuccess).
		Order("started_at DESC, id DESC").Find(&list).Error
	return list, err
}

// MarkPruned flags the jobs whose remote archive was deleted by retention.
func (bj *BackupJobs) MarkPruned(targetId uint, keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return bj.DB.Model(&models.BackupJob{}).Where("target_id = ? AND remote_key IN ?", targetId, keys).Update("pruned", true).Error
}

// MarkPrunedDefault is MarkPruned for the built-in panel backup target (no target id).
func (bj *BackupJobs) MarkPrunedDefault(keys []string) error {
	if len(keys) == 0 {
		return nil
	}
	return bj.DB.Model(&models.BackupJob{}).Where("target_id IS NULL AND kind = ? AND remote_key IN ?", models.BackupJobKindPanelBackup, keys).Update("pruned", true).Error
}

// ForgetLocalBackup unlinks jobs from an upstream backups row that was deleted.
func (bj *BackupJobs) ForgetLocalBackup(backupId uint) error {
	return bj.DB.Model(&models.BackupJob{}).Where("local_backup_id = ?", backupId).Update("local_backup_id", nil).Error
}

// FailInterrupted marks jobs that were running when the panel stopped as failed.
func (bj *BackupJobs) FailInterrupted(now time.Time) error {
	return bj.DB.Model(&models.BackupJob{}).Where("status = ?", models.BackupJobStatusRunning).
		Updates(map[string]interface{}{"status": models.BackupJobStatusFailed, "error": "interrupted: the panel was restarted while the job was running", "finished_at": now}).Error
}

func isPrintable(s string) bool {
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
