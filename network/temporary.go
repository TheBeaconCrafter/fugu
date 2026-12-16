package network

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// Temporary servers (docs/features/network.md, Temporary servers): a server the network created can have a fixed
// lifetime (NetworkMember.TemporaryUntil), an empty timeout (TeardownWhenEmptyMinutes) or both. The ticker
// (ticker.go) tears it down when either is reached, unless its teardown is paused (TeardownPaused).
//
// Cancelling, changing and running teardowns are serialised per server: a teardown step marks the server
// before it deletes anything, and changes to a marked server are refused with ErrTeardownRunning. An automatic
// teardown checks the stored state again right before it starts, so a cancel that wins the race against the
// ticker keeps the server.

var (
	// ErrNotTemporary is returned for changes that need a temporary server (or one the network created).
	ErrNotTemporary = pufferpanel.CreateError("the server is not a temporary server", "ErrNetworkNotTemporary")
	// ErrTeardownRunning is returned when the server is being torn down right now.
	ErrTeardownRunning = pufferpanel.CreateError("the server is being torn down", "ErrNetworkTeardownRunning")
)

// MaxTemporaryMinutes caps lifetimes and empty timeouts (one year).
const MaxTemporaryMinutes = 525600

// TemporaryState is a temporary server's teardown state as the API shows it (MemberView.Temporary).
type TemporaryState struct {
	// ExpiresAt is the end of the fixed lifetime (none: only the empty timeout applies).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// EmptyMinutes tears the server down after it had no players for this long (0: off).
	EmptyMinutes int `json:"emptyMinutes,omitempty"`
	// EmptySince is when the ticker last saw the running server become empty (in memory; a panel restart
	// starts counting again). Unset while players are online, the server is stopped or the teardown is paused.
	EmptySince *time.Time `json:"emptySince,omitempty"`
	// Paused is true while the teardown is cancelled; the server stays until it is re-armed.
	Paused bool `json:"paused,omitempty"`
	// TeardownAt is the earliest time the ticker tears the server down as things stand: ExpiresAt, or
	// EmptySince + EmptyMinutes when earlier. Unset when paused or when neither is known yet.
	TeardownAt *time.Time `json:"teardownAt,omitempty"`
	// TearingDown is true while a teardown job deletes the server.
	TearingDown bool `json:"tearingDown,omitempty"`
}

// TemporaryPreset is a lifetime the UI offers in a dropdown (GET /api/network/temporary/presets).
type TemporaryPreset struct {
	ID              string `json:"id"`
	Label           string `json:"label"`
	DurationMinutes int    `json:"durationMinutes,omitempty"`
	EmptyMinutes    int    `json:"emptyMinutes,omitempty"`
}

// TemporaryPresets are the built-in presets, shortest first.
var TemporaryPresets = []TemporaryPreset{
	{ID: "empty-15m", Label: "When empty for 15 minutes", EmptyMinutes: 15},
	{ID: "empty-1h", Label: "When empty for 1 hour", EmptyMinutes: 60},
	{ID: "1h", Label: "After 1 hour", DurationMinutes: 60},
	{ID: "4h", Label: "After 4 hours", DurationMinutes: 240},
	{ID: "4h-or-empty-30m", Label: "After 4 hours, or when empty for 30 minutes", DurationMinutes: 240, EmptyMinutes: 30},
	{ID: "24h", Label: "After 1 day", DurationMinutes: 1440},
	{ID: "24h-or-empty-1h", Label: "After 1 day, or when empty for 1 hour", DurationMinutes: 1440, EmptyMinutes: 60},
	{ID: "7d", Label: "After 7 days", DurationMinutes: 10080},
}

// FindTemporaryPreset returns a preset by id.
func FindTemporaryPreset(id string) (TemporaryPreset, bool) {
	for _, p := range TemporaryPresets {
		if p.ID == id {
			return p, true
		}
	}
	return TemporaryPreset{}, false
}

// resolve applies a preset to a spin-up request and validates it: at least one of a lifetime and an empty
// timeout.
func (t *SpinUpTemporary) resolve() error {
	if t == nil {
		return nil
	}
	if t.Preset != "" {
		p, ok := FindTemporaryPreset(t.Preset)
		if !ok {
			return Invalid("unknown temporary preset %q", t.Preset)
		}
		if t.Minutes == 0 && t.Until == nil {
			t.Minutes = p.DurationMinutes
		}
		if t.TeardownWhenEmptyMinutes == 0 {
			t.TeardownWhenEmptyMinutes = p.EmptyMinutes
		}
	}
	if t.Minutes < 0 || t.Minutes > MaxTemporaryMinutes || t.TeardownWhenEmptyMinutes < 0 || t.TeardownWhenEmptyMinutes > MaxTemporaryMinutes {
		return Invalid("temporary minutes must be between 0 and %d", MaxTemporaryMinutes)
	}
	if t.Minutes == 0 && t.Until == nil && t.TeardownWhenEmptyMinutes == 0 {
		return Invalid("a temporary server needs a lifetime (minutes or until), an empty timeout (teardownWhenEmptyMinutes) or both")
	}
	return nil
}

// isTemporary reports whether a member row has teardown settings.
func isTemporary(row *models.NetworkMember) bool {
	return row != nil && row.CreatedByNetwork && (row.TemporaryUntil != nil || row.TeardownWhenEmptyMinutes > 0)
}

// TemporaryOf builds the API state of a member row (nil when it is not temporary). emptySince comes from the
// ticker.
func TemporaryOf(row *models.NetworkMember, emptySince *time.Time) *TemporaryState {
	if !isTemporary(row) {
		return nil
	}
	return temporaryOf(row, emptySince, TearingDown(row.ServerID))
}

// temporaryOf is TemporaryOf with the teardown mark given (callers holding tempMu).
func temporaryOf(row *models.NetworkMember, emptySince *time.Time, tearing bool) *TemporaryState {
	if !isTemporary(row) {
		return nil
	}
	s := &TemporaryState{ExpiresAt: row.TemporaryUntil, EmptyMinutes: row.TeardownWhenEmptyMinutes, Paused: row.TeardownPaused,
		TearingDown: tearing}
	if row.TeardownPaused {
		return s
	}
	if row.TeardownWhenEmptyMinutes > 0 && emptySince != nil {
		since := emptySince.UTC()
		s.EmptySince = &since
		at := since.Add(time.Duration(row.TeardownWhenEmptyMinutes) * time.Minute)
		s.TeardownAt = &at
	}
	if row.TemporaryUntil != nil && (s.TeardownAt == nil || row.TemporaryUntil.Before(*s.TeardownAt)) {
		at := row.TemporaryUntil.UTC()
		s.TeardownAt = &at
	}
	return s
}

// --- teardown marks

var (
	tempMu      sync.Mutex
	tearingDown = map[string]int{}
)

// TearingDown reports whether a teardown step works on the server right now.
func TearingDown(serverID string) bool {
	tempMu.Lock()
	defer tempMu.Unlock()
	return tearingDown[serverID] > 0
}

// beginTeardown marks a server as being torn down after check (run under the lock) accepted it. The returned
// function removes the mark.
func beginTeardown(serverID string, check func() error) (func(), error) {
	tempMu.Lock()
	defer tempMu.Unlock()
	if check != nil {
		if err := check(); err != nil {
			return nil, err
		}
	}
	tearingDown[serverID]++
	return func() {
		tempMu.Lock()
		defer tempMu.Unlock()
		if tearingDown[serverID]--; tearingDown[serverID] <= 0 {
			delete(tearingDown, serverID)
		}
	}, nil
}

// SkipStep ends a step without doing anything: the step is recorded as skipped with the message.
type SkipStep struct{ Reason string }

func (s *SkipStep) Error() string { return s.Reason }

// checkAutomaticTeardown decides, right before an automatic teardown deletes a server, whether it is still due.
// It returns a *SkipStep when it is not. players is the current player count (known false when the query failed).
func checkAutomaticTeardown(env *Env, serverID, reason string, players int, known bool) error {
	var row models.NetworkMember
	err := env.DB.Where("server_id = ?", serverID).Limit(1).Find(&row).Error
	if err != nil {
		return err
	}
	switch {
	case row.ServerID == "":
		return &SkipStep{Reason: "not torn down: the server is no longer a network member"}
	case row.TeardownPaused:
		return &SkipStep{Reason: "not torn down: the teardown was cancelled meanwhile"}
	case !isTemporary(&row):
		return &SkipStep{Reason: "not torn down: the server was made permanent meanwhile"}
	}
	switch reason {
	case TeardownReasonExpired:
		if row.TemporaryUntil == nil || env.now().Before(*row.TemporaryUntil) {
			return &SkipStep{Reason: "not torn down: the lifetime was changed meanwhile"}
		}
	case TeardownReasonEmpty:
		if row.TeardownWhenEmptyMinutes <= 0 && (row.TemporaryUntil == nil || env.now().Before(*row.TemporaryUntil)) {
			return &SkipStep{Reason: "not torn down: the empty timeout was turned off meanwhile"}
		}
		if known && players > 0 && (row.TemporaryUntil == nil || env.now().Before(*row.TemporaryUntil)) {
			return &SkipStep{Reason: fmt.Sprintf("not torn down: %d player(s) joined meanwhile", players)}
		}
	}
	return nil
}

// Reasons of automatic teardowns (TeardownRequest.Reasons).
const (
	TeardownReasonExpired = "expired"
	TeardownReasonEmpty   = "empty"
)

// --- changes

// TemporaryUpdate changes a temporary server's teardown (PUT /api/network/temporary/:serverId and re-arm). Omitted
// fields stay as they are. Preset sets both values first; explicit fields win over it.
type TemporaryUpdate struct {
	// Preset is a TemporaryPreset id: its lifetime (from now) and empty timeout.
	Preset string `json:"preset,omitempty"`
	// ExpiresAt sets the end of the lifetime (must be in the future).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	// DurationMinutes sets the end of the lifetime to now + minutes; 0 removes the fixed lifetime.
	DurationMinutes *int `json:"durationMinutes,omitempty"`
	// ExtendMinutes moves the end of the lifetime later (from the current end, or from now when it has none or
	// it is over).
	ExtendMinutes int `json:"extendMinutes,omitempty"`
	// EmptyMinutes sets the empty timeout; 0 turns it off.
	EmptyMinutes *int `json:"emptyMinutes,omitempty"`
}

// Empty reports whether the update changes nothing.
func (u TemporaryUpdate) Empty() bool {
	return u.Preset == "" && u.ExpiresAt == nil && u.DurationMinutes == nil && u.ExtendMinutes == 0 && u.EmptyMinutes == nil
}

func (u TemporaryUpdate) validate() error {
	n := 0
	if u.ExpiresAt != nil {
		n++
	}
	if u.DurationMinutes != nil {
		n++
	}
	if u.ExtendMinutes != 0 {
		n++
	}
	if n > 1 {
		return Invalid("give only one of expiresAt, durationMinutes and extendMinutes")
	}
	bad := func(v int) bool { return v < 0 || v > MaxTemporaryMinutes }
	if (u.DurationMinutes != nil && bad(*u.DurationMinutes)) || (u.EmptyMinutes != nil && bad(*u.EmptyMinutes)) || bad(u.ExtendMinutes) {
		return Invalid("minutes must be between 0 and %d", MaxTemporaryMinutes)
	}
	if u.Preset != "" {
		if _, ok := FindTemporaryPreset(u.Preset); !ok {
			return Invalid("unknown temporary preset %q", u.Preset)
		}
	}
	return nil
}

// apply changes a row; it keeps the row temporary (Invalid when nothing would be left).
func (u TemporaryUpdate) apply(row *models.NetworkMember, now time.Time) error {
	if p, ok := FindTemporaryPreset(u.Preset); ok {
		row.TemporaryUntil = nil
		if p.DurationMinutes > 0 {
			t := now.Add(time.Duration(p.DurationMinutes) * time.Minute).UTC()
			row.TemporaryUntil = &t
		}
		row.TeardownWhenEmptyMinutes = p.EmptyMinutes
	}
	switch {
	case u.ExpiresAt != nil:
		if !u.ExpiresAt.After(now) {
			return Invalid("expiresAt must be in the future")
		}
		t := u.ExpiresAt.UTC()
		row.TemporaryUntil = &t
	case u.DurationMinutes != nil:
		row.TemporaryUntil = nil
		if *u.DurationMinutes > 0 {
			t := now.Add(time.Duration(*u.DurationMinutes) * time.Minute).UTC()
			row.TemporaryUntil = &t
		}
	case u.ExtendMinutes > 0:
		from := now
		if row.TemporaryUntil != nil && row.TemporaryUntil.After(now) {
			from = *row.TemporaryUntil
		}
		t := from.Add(time.Duration(u.ExtendMinutes) * time.Minute).UTC()
		row.TemporaryUntil = &t
	}
	if u.EmptyMinutes != nil {
		row.TeardownWhenEmptyMinutes = *u.EmptyMinutes
	}
	if row.TemporaryUntil == nil && row.TeardownWhenEmptyMinutes <= 0 {
		return Invalid("a temporary server needs a lifetime, an empty timeout or both; cancel the teardown with permanent to keep the server")
	}
	return nil
}

// TemporaryChange is what a change did, for the audit log and the response.
type TemporaryChange struct {
	Before *TemporaryState `json:"before,omitempty"`
	After  *TemporaryState `json:"after,omitempty"`
}

// changeTemporary loads a member the network created, lets f change it and saves it, refusing while a teardown
// runs. f returns an error to abort.
func changeTemporary(env *Env, serverID string, f func(row *models.NetworkMember) error) (*TemporaryChange, error) {
	tempMu.Lock()
	defer tempMu.Unlock()
	if tearingDown[serverID] > 0 {
		return nil, ErrTeardownRunning
	}
	var row models.NetworkMember
	if err := env.DB.Where("server_id = ?", serverID).Limit(1).Find(&row).Error; err != nil {
		return nil, err
	}
	if row.ServerID == "" || !row.CreatedByNetwork {
		return nil, ErrNotTemporary
	}
	before := temporaryOf(&row, nil, false)
	if err := f(&row); err != nil {
		return nil, err
	}
	err := env.DB.Model(&models.NetworkMember{}).Where("server_id = ?", serverID).Updates(map[string]any{
		"temporary_until":             row.TemporaryUntil,
		"teardown_when_empty_minutes": row.TeardownWhenEmptyMinutes,
		"teardown_paused":             row.TeardownPaused,
		"updated_at":                  env.now(),
	}).Error
	if err != nil {
		return nil, err
	}
	InvalidateInventory()
	return &TemporaryChange{Before: before, After: temporaryOf(&row, nil, false)}, nil
}

// UpdateTemporary changes the lifetime or empty timeout of a server the network created (it becomes temporary
// when it was not). A paused teardown stays paused.
func UpdateTemporary(env *Env, serverID string, u TemporaryUpdate) (*TemporaryChange, error) {
	if err := u.validate(); err != nil {
		return nil, err
	}
	if u.Empty() {
		return nil, Invalid("nothing to change")
	}
	return changeTemporary(env, serverID, func(row *models.NetworkMember) error {
		return u.apply(row, env.now())
	})
}

// CancelTemporary cancels a temporary server's teardown: permanent clears its lifetime and empty timeout (it
// stays a network-created server and can be made temporary again), otherwise the teardown is paused.
func CancelTemporary(env *Env, serverID string, permanent bool) (*TemporaryChange, error) {
	return changeTemporary(env, serverID, func(row *models.NetworkMember) error {
		if !isTemporary(row) {
			return ErrNotTemporary
		}
		if permanent {
			row.TemporaryUntil, row.TeardownWhenEmptyMinutes, row.TeardownPaused = nil, 0, false
		} else {
			row.TeardownPaused = true
		}
		return nil
	})
}

// ResumeTemporary re-arms a paused teardown, optionally with new values (needed when the server was made
// permanent, or when its lifetime ran out while paused).
func ResumeTemporary(env *Env, serverID string, u TemporaryUpdate) (*TemporaryChange, error) {
	if err := u.validate(); err != nil {
		return nil, err
	}
	return changeTemporary(env, serverID, func(row *models.NetworkMember) error {
		if !u.Empty() {
			if err := u.apply(row, env.now()); err != nil {
				return err
			}
		}
		if !isTemporary(row) {
			return Invalid("the server has no lifetime or empty timeout; give one to re-arm its teardown")
		}
		if row.TemporaryUntil != nil && !row.TemporaryUntil.After(env.now()) {
			return Invalid("the lifetime ended while the teardown was paused; give a new lifetime (durationMinutes, extendMinutes or expiresAt)")
		}
		row.TeardownPaused = false
		return nil
	})
}

// TemporaryStateOf reads a server's temporary state now (nil when it is not temporary).
func TemporaryStateOf(env *Env, serverID string) *TemporaryState {
	var row models.NetworkMember
	if env.DB.Where("server_id = ?", serverID).Limit(1).Find(&row).Error != nil || row.ServerID == "" {
		return nil
	}
	return TemporaryOf(&row, EmptySince(serverID))
}

// TemporaryServer is one entry of GET /api/network/temporary.
type TemporaryServer struct {
	ServerID  string          `json:"serverId"`
	Name      string          `json:"name"`
	ProxyName string          `json:"proxyName,omitempty"`
	NodeID    uint            `json:"nodeId"`
	Temporary *TemporaryState `json:"temporary"`
}

// ListTemporary lists the temporary servers from the database (no node is asked), soonest teardown first.
func ListTemporary(ctx context.Context, env *Env) ([]TemporaryServer, error) {
	var rows []models.NetworkMember
	if err := env.DB.Where("created_by_network = ? AND excluded = ? AND (temporary_until IS NOT NULL OR teardown_when_empty_minutes > 0)", true, false).
		Order("server_id").Find(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]TemporaryServer, 0, len(rows))
	if len(rows) == 0 {
		return out, nil
	}
	byID := map[string]*models.Server{}
	if servers, err := env.Servers.List(ctx); err == nil {
		for _, s := range servers {
			byID[s.Identifier] = s
		}
	}
	for i := range rows {
		r := &rows[i]
		ts := TemporaryServer{ServerID: r.ServerID, ProxyName: r.ProxyName, Temporary: TemporaryOf(r, EmptySince(r.ServerID))}
		if s := byID[r.ServerID]; s != nil {
			ts.Name = s.Name
			ts.NodeID = NodeIDOf(s)
		}
		out = append(out, ts)
	}
	sortTemporary(out)
	return out, nil
}

func sortTemporary(list []TemporaryServer) {
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i].Temporary, list[j].Temporary
		switch {
		case a == nil || a.TeardownAt == nil:
			return false
		case b == nil || b.TeardownAt == nil:
			return true
		}
		return a.TeardownAt.Before(*b.TeardownAt)
	})
}

// OverlayTemporary returns a copy of members with Temporary (and the legacy temporaryUntil fields) taken from the
// database and the ticker now, so a cached inventory shows teardown changes and empty counters at once.
func OverlayTemporary(env *Env, members []MemberView) []MemberView {
	out := make([]MemberView, len(members))
	copy(out, members)
	if env == nil || env.DB == nil {
		return out
	}
	var rows []models.NetworkMember
	if err := env.DB.Where("created_by_network = ?", true).Find(&rows).Error; err != nil {
		return out
	}
	byID := make(map[string]*models.NetworkMember, len(rows))
	for i := range rows {
		byID[rows[i].ServerID] = &rows[i]
	}
	for i := range out {
		row := byID[out[i].ServerID]
		if row == nil {
			continue
		}
		out[i].TemporaryUntil, out[i].TeardownWhenEmptyMinutes = row.TemporaryUntil, row.TeardownWhenEmptyMinutes
		out[i].Temporary = TemporaryOf(row, EmptySince(row.ServerID))
	}
	return out
}
