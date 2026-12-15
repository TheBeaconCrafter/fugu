package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/pufferpanel/pufferpanel/v3/models"
)

// fakeInstall is a PufferPanel-like installation laid out under a temp dir:
//
//	<base>/etc/pufferpanel/config.json
//	<base>/var/lib/pufferpanel/{database.db,servers/...,binaries/...,sftp.key}
//	<base>/var/log/pufferpanel
//	<base>/var/www/pufferpanel
type fakeInstall struct {
	Base       string
	ConfigPath string
	DataRoot   string
	Logs       string
	Web        string
	DBPath     string
	MTime      time.Time
}

const fakeSessionKey = "0123456789abcdef0123456789abcdef"

func writeFile(t *testing.T, p string, data string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(data), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(p, mode); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// newFakeInstall creates the tree, a migrated sqlite database holding a user, a node, a
// server and an OAuth client, and a servers folder with nested data, symlinks and modes.
func newFakeInstall(t *testing.T, base string) *fakeInstall {
	t.Helper()
	fi := &fakeInstall{
		Base:       base,
		ConfigPath: filepath.Join(base, "etc", "pufferpanel", "config.json"),
		DataRoot:   filepath.Join(base, "var", "lib", "pufferpanel"),
		Logs:       filepath.Join(base, "var", "log", "pufferpanel"),
		Web:        filepath.Join(base, "var", "www", "pufferpanel"),
		MTime:      time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC),
	}
	fi.DBPath = filepath.Join(fi.DataRoot, "database.db")

	cfg := map[string]interface{}{
		"logs": fi.Logs,
		"panel": map[string]interface{}{
			"database":   map[string]interface{}{"dialect": "sqlite3", "url": "file:" + fi.DBPath + "?cache=shared"},
			"web":        map[string]interface{}{"files": fi.Web},
			"sessionKey": fakeSessionKey,
			"token":      "PRIVATE-KEY-PEM",
			"settings":   map[string]interface{}{"masterUrl": "http://panel.example:8080"},
		},
		"daemon": map[string]interface{}{
			"data": map[string]interface{}{"root": fi.DataRoot, "crashLimit": 3},
			"auth": map[string]interface{}{"clientId": "node-client", "clientSecret": "node-secret"},
		},
		"web": map[string]interface{}{"host": "0.0.0.0:8080"},
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, fi.ConfigPath, string(data), 0600)

	for _, d := range []string{fi.Logs, fi.Web} {
		if err := os.MkdirAll(d, 0755); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, filepath.Join(fi.Logs, "pufferpanel.log"), "log line\n", 0644)
	writeFile(t, filepath.Join(fi.Web, "custom.css"), "body{}", 0644)

	srv := filepath.Join(fi.DataRoot, "servers")
	writeFile(t, filepath.Join(srv, "abcd1234.json"), `{"type":"minecraft-java","display":"Test"}`, 0644)
	writeFile(t, filepath.Join(srv, "abcd1234", "server.properties"), "motd=hello\n", 0640)
	writeFile(t, filepath.Join(srv, "abcd1234", "world", "region", "r.0.0.mca"), string(bytes.Repeat([]byte{0, 1, 2, 3}, 70000)), 0600)
	writeFile(t, filepath.Join(srv, "abcd1234", "start.sh"), "#!/bin/sh\necho hi\n", 0755)
	writeFile(t, filepath.Join(srv, "abcd1234", "empty.txt"), "", 0644)
	if err := os.MkdirAll(filepath.Join(srv, "abcd1234", "emptydir"), 0700); err != nil {
		t.Fatal(err)
	}
	// symlink inside the server folder: kept
	if err := os.Symlink("server.properties", filepath.Join(srv, "abcd1234", "props-link")); err != nil {
		t.Fatal(err)
	}
	// symlink to a dir inside: kept
	if err := os.Symlink("world/region", filepath.Join(srv, "abcd1234", "region-link")); err != nil {
		t.Fatal(err)
	}
	// symlink escaping the data root: skipped with a notice
	if err := os.Symlink("/etc/passwd", filepath.Join(srv, "abcd1234", "evil-link")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(fi.DataRoot, "binaries", "java"), "binary", 0755)
	writeFile(t, filepath.Join(fi.DataRoot, "cache", "big.zip"), "cache", 0644)
	writeFile(t, filepath.Join(fi.DataRoot, "sftp.key"), "-----BEGIN SFTP KEY-----", 0600)

	fi.createDatabase(t)

	// fixed mtimes for comparison
	for _, p := range []string{
		filepath.Join(srv, "abcd1234", "server.properties"),
		filepath.Join(srv, "abcd1234", "start.sh"),
		filepath.Join(srv, "abcd1234.json"),
	} {
		if err := os.Chtimes(p, fi.MTime, fi.MTime); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(filepath.Join(srv, "abcd1234", "emptydir"), fi.MTime, fi.MTime); err != nil {
		t.Fatal(err)
	}
	return fi
}

func (fi *fakeInstall) layout(t *testing.T) *Layout {
	t.Helper()
	l, err := LoadLayout(fi.ConfigPath, "")
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func (fi *fakeInstall) createDatabase(t *testing.T) {
	t.Helper()
	l := fi.layout(t)
	db, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(db)
	if err := UpgradeDatabase(db, "sqlite3"); err != nil {
		t.Fatalf("migrating fixture database: %v", err)
	}
	u := &models.User{Username: "admin-user", Email: "admin@example.com", OtpActive: true}
	if err := u.SetPassword("hunter22"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(u).Error; err != nil {
		t.Fatal(err)
	}
	node := &models.Node{Name: "remote", PublicHost: "node.example", PrivateHost: "10.0.0.2", PublicPort: 8080, PrivatePort: 8080, SFTPPort: 5657, Secret: "node-secret-value"}
	if err := db.Create(node).Error; err != nil {
		t.Fatal(err)
	}
	server := &models.Server{Name: "Test", Identifier: "abcd1234", Type: "minecraft-java", RawNodeID: &node.ID, Port: 25565, IP: "0.0.0.0"}
	if err := db.Create(server).Error; err != nil {
		t.Fatal(err)
	}
	client := &models.Client{ClientId: "oauth-client-1", UserId: u.ID, Name: "cli", Description: "unicode ✓ \"quoted\""}
	if err := client.SetClientSecret("s3cret"); err != nil {
		t.Fatal(err)
	}
	if err := db.Create(client).Error; err != nil {
		t.Fatal(err)
	}
}

// dbCounts returns row counts of the interesting tables of a sqlite database.
func dbCounts(t *testing.T, configPath string) map[string]int64 {
	t.Helper()
	l, err := LoadLayout(configPath, "")
	if err != nil {
		t.Fatal(err)
	}
	db, err := OpenDatabase(l)
	if err != nil {
		t.Fatal(err)
	}
	defer CloseDatabase(db)
	out := map[string]int64{}
	for _, table := range []string{"users", "nodes", "servers", "clients", "migrations"} {
		var n int64
		if err := db.Table(table).Count(&n).Error; err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		out[table] = n
	}
	var u models.User
	if err := db.Where("username = ?", "admin-user").First(&u).Error; err != nil {
		t.Fatalf("user lookup: %v", err)
	}
	if !u.OtpActive || u.Email != "admin@example.com" || u.CreatedAt.IsZero() {
		t.Fatalf("user not restored faithfully: %+v", u)
	}
	var c models.Client
	if err := db.Where("client_id = ?", "oauth-client-1").First(&c).Error; err != nil {
		t.Fatalf("client lookup: %v", err)
	}
	if c.Description != "unicode ✓ \"quoted\"" || !c.ValidateSecret("s3cret") {
		t.Fatalf("oauth client not restored faithfully: %+v", c)
	}
	return out
}

// tarEntry describes one member of a hand-crafted archive.
type tarEntry struct {
	Name     string
	Type     byte
	Body     string
	Link     string
	Mode     int64
	Unlisted bool // not added to the manifest
}

// craftArchive writes a gzip tar with marker, the given entries and a manifest that
// consistently describes them (so only the safety checks can reject it).
func craftArchive(t *testing.T, out string, comps []Component, entries []tarEntry, mutate func(*Manifest)) {
	t.Helper()
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	now := time.Now().UTC().Truncate(time.Second)
	write := func(h *tar.Header, body string) {
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if body != "" {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatal(err)
			}
		}
	}
	write(&tar.Header{Name: MarkerName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(markerPrefix) + 2), ModTime: now}, markerPrefix+"1\n")
	m := &Manifest{FormatVersion: FormatVersion, CreatedAt: now, SourceProduct: ProductFugu, Components: comps}
	for _, e := range entries {
		mode := e.Mode
		if mode == 0 {
			mode = 0644
		}
		h := &tar.Header{Name: e.Name, Typeflag: e.Type, Mode: mode, ModTime: now, Linkname: e.Link}
		me := Entry{Path: trimSlash(e.Name), Mode: uint32(mode), ModTime: now}
		switch e.Type {
		case tar.TypeReg:
			h.Size = int64(len(e.Body))
			sum := sha256.Sum256([]byte(e.Body))
			me.Type, me.Size, me.SHA256 = TypeFile, h.Size, hex.EncodeToString(sum[:])
		case tar.TypeDir:
			me.Type = TypeDir
		case tar.TypeSymlink:
			me.Type, me.Link = TypeSymlink, e.Link
		default:
			me.Type = "other"
		}
		write(h, e.Body)
		if !e.Unlisted {
			m.Entries = append(m.Entries, me)
		}
	}
	if mutate != nil {
		mutate(m)
	}
	body, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	write(&tar.Header{Name: ManifestName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(body)), ModTime: now}, string(body))
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
}

func trimSlash(s string) string {
	for len(s) > 1 && s[len(s)-1] == '/' {
		s = s[:len(s)-1]
	}
	return s
}
