package backup

import (
	"path/filepath"
	"testing"
)

func TestImportOrderFollowsForeignKeys(t *testing.T) {
	db, err := OpenDatabase(&Layout{DBDialect: "sqlite3", SQLitePath: filepath.Join(t.TempDir(), "x.db")})
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(db)
	tables := []string{"zz_custom", "backups", "clients", "migrations", "nodes", "permissions", "recovery_codes", "servers", "sessions", "template_repos", "templates", "user_settings", "users", "webauthn_credentials"}
	order := importOrder(db, tables)
	pos := map[string]int{}
	for i, tbl := range order {
		pos[tbl] = i
	}
	if len(order) != len(tables) {
		t.Fatalf("tables lost: %v", order)
	}
	for _, dep := range [][2]string{
		{"nodes", "servers"}, {"servers", "backups"}, {"users", "clients"}, {"users", "permissions"},
		{"servers", "permissions"}, {"clients", "permissions"}, {"users", "sessions"}, {"clients", "sessions"},
		{"users", "recovery_codes"}, {"users", "webauthn_credentials"},
	} {
		if pos[dep[0]] > pos[dep[1]] {
			t.Errorf("%s must come before %s: %v", dep[0], dep[1], order)
		}
	}
	if order[len(order)-2] != "migrations" || order[len(order)-1] != "zz_custom" {
		t.Errorf("unknown tables must follow alphabetically: %v", order)
	}
}
