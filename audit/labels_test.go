package audit_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// actions built at runtime, which the source scan below can't see
var dynamicActions = []string{
	"server.banner.change", "server.banner.remove", "server.icon.change", "server.icon.remove",
	"auth.sftp.failed",
}

var (
	literalAction = regexp.MustCompile(`(?:Action:\s*|OnSuccess\(|e\.Action = )"([a-z0-9_]+\.[a-z0-9_.]+)"`)
	networkAction = regexp.MustCompile(`(?m)^\s*(Audit[A-Za-z]+)\s*=\s*"([a-z0-9_.]+)"`)
)

// TestEveryActionHasALabel keeps the audit log readable: every action the code records needs an English label in
// client/frontend/src/lang/en_US/users.json (audit.action, dots as underscores).
func TestEveryActionHasALabel(t *testing.T) {
	root := filepath.Join("..")
	actions := map[string]bool{}
	for _, a := range dynamicActions {
		actions[a] = true
	}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case "node_modules", "client", ".git", "testdata":
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for _, m := range literalAction.FindAllStringSubmatch(string(data), -1) {
			actions[m[1]] = true
		}
		if filepath.Base(path) == "audit.go" && filepath.Base(filepath.Dir(path)) == "network" {
			for _, m := range networkAction.FindAllStringSubmatch(string(data), -1) {
				if !strings.HasPrefix(m[1], "AuditTarget") {
					actions[m[2]] = true
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(actions) < 100 {
		t.Fatalf("found only %d actions, the source scan is broken", len(actions))
	}

	data, err := os.ReadFile(filepath.Join(root, "client", "frontend", "src", "lang", "en_US", "users.json"))
	if err != nil {
		t.Fatal(err)
	}
	// decoded by exact key: "Action" (a column title) sits next to "action" (the labels)
	var file map[string]json.RawMessage
	var audit map[string]json.RawMessage
	labels := map[string]string{}
	if err = json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(file["audit"], &audit); err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(audit["action"], &labels); err != nil {
		t.Fatal(err)
	}

	var missing []string
	for a := range actions {
		if strings.TrimSpace(labels[strings.ReplaceAll(a, ".", "_")]) == "" {
			missing = append(missing, a)
		}
	}
	sort.Strings(missing)
	if len(missing) > 0 {
		t.Errorf("audit actions without a label in en_US/users.json (audit.action):\n%s", strings.Join(missing, "\n"))
	}
}
