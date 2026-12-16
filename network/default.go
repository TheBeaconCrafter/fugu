package network

import (
	"sync"

	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"gorm.io/gorm"
)

var (
	defaultMu     sync.Mutex
	defaultRunner *Runner
)

// SetDefault sets the runner the API uses (startup and tests).
func SetDefault(r *Runner) {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	defaultRunner = r
}

// Default returns the runner the API uses, creating one over the node adapters if needed.
func Default(db *gorm.DB) *Runner {
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultRunner == nil {
		defaultRunner = NewRunner(NewNodeEnv(db, logging.Info.Printf), func() int { return config.NetworkJobConcurrency.Value() })
	}
	return defaultRunner
}

// StopDefault cancels the default runner's jobs and waits for them (shutdown).
func StopDefault() {
	defaultMu.Lock()
	r := defaultRunner
	defaultMu.Unlock()
	if r != nil {
		r.Stop()
	}
}
