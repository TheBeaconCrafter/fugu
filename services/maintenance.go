package services

import (
	"context"
	"time"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"gorm.io/gorm"
)

// RunMaintenance prunes the audit log (per panel.audit.retentionDays), expired sessions and spent user tokens.
func RunMaintenance(db *gorm.DB) {
	if n, err := (&Audit{DB: db}).Prune(config.AuditRetentionDays.Value()); err != nil {
		logging.Error.Printf("pruning audit log: %s", err)
	} else if n > 0 {
		logging.Debug.Printf("pruned %d audit log entries", n)
	}
	if err := (&Session{DB: db}).PruneExpired(); err != nil {
		logging.Error.Printf("pruning sessions: %s", err)
	}
	if err := (&UserToken{DB: db}).PruneExpired(); err != nil {
		logging.Error.Printf("pruning user tokens: %s", err)
	}
}

// StartMaintenance runs RunMaintenance shortly after start and then every 6 hours until ctx is done.
func StartMaintenance(ctx context.Context, db *gorm.DB) {
	go func() {
		timer := time.NewTimer(time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				RunMaintenance(db)
				timer.Reset(6 * time.Hour)
			}
		}
	}()
}
