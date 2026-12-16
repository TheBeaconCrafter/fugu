package backup

import (
	"archive/tar"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var genericDir = func(target string) []Component {
	return []Component{{Name: "path0", Role: RoleGenericDir, Kind: TypeDir, SourcePath: target}}
}

// TestMaliciousArchivesRejectedByVerify covers archives whose problems are visible
// lexically; Verify (and therefore Restore) must reject them before writing anything.
func TestMaliciousArchivesRejectedByVerify(t *testing.T) {
	tests := []struct {
		name    string
		entries []tarEntry
		comps   func(string) []Component
		mutate  func(*Manifest)
	}{
		{name: "absolute path", entries: []tarEntry{{Name: "/etc/cron.d/evil", Type: tar.TypeReg, Body: "x"}}},
		{name: "dotdot path", entries: []tarEntry{{Name: "path0/../../evil", Type: tar.TypeReg, Body: "x"}}},
		{name: "dotdot only", entries: []tarEntry{{Name: "..", Type: tar.TypeDir}}},
		{name: "absolute symlink", entries: []tarEntry{{Name: "path0/", Type: tar.TypeDir}, {Name: "path0/l", Type: tar.TypeSymlink, Link: "/etc"}}},
		{name: "escaping symlink", entries: []tarEntry{{Name: "path0/", Type: tar.TypeDir}, {Name: "path0/a/l", Type: tar.TypeSymlink, Link: "../../x"}}},
		{name: "symlink as component root", entries: []tarEntry{{Name: "path0", Type: tar.TypeSymlink, Link: "."}}},
		{name: "hardlink", entries: []tarEntry{{Name: "path0/", Type: tar.TypeDir}, {Name: "path0/h", Type: tar.TypeLink, Link: "path0/x"}}},
		{name: "device node", entries: []tarEntry{{Name: "path0/dev", Type: tar.TypeChar}}},
		{name: "fifo", entries: []tarEntry{{Name: "path0/fifo", Type: tar.TypeFifo}}},
		{name: "unlisted entry", entries: []tarEntry{{Name: "path0/a", Type: tar.TypeReg, Body: "x", Unlisted: true}}},
		{name: "undeclared component", entries: []tarEntry{{Name: "other/a", Type: tar.TypeReg, Body: "x"}}},
		{name: "duplicate entry", entries: []tarEntry{{Name: "path0/a", Type: tar.TypeReg, Body: "x"}, {Name: "path0/a", Type: tar.TypeReg, Body: "y", Unlisted: true}}},
		{name: "bad checksum", entries: []tarEntry{{Name: "path0/a", Type: tar.TypeReg, Body: "x"}}, mutate: func(m *Manifest) {
			m.Entries[0].SHA256 = "00"
		}},
		{name: "missing entry", entries: []tarEntry{{Name: "path0/a", Type: tar.TypeReg, Body: "x"}}, mutate: func(m *Manifest) {
			m.Entries = append(m.Entries, Entry{Path: "path0/b", Type: TypeFile})
		}},
		{name: "bad component name", entries: nil, comps: func(string) []Component {
			return []Component{{Name: "..", Role: RoleGenericDir, Kind: TypeDir}}
		}},
		{name: "newer format", entries: nil, mutate: func(m *Manifest) { m.FormatVersion = FormatVersion + 1 }},
		{name: "relative component source", entries: nil, comps: func(string) []Component {
			return []Component{{Name: "path0", Role: RoleGenericDir, Kind: TypeDir, SourcePath: "../etc"}}
		}},
		{name: "non-canonical component source", entries: nil, comps: func(t string) []Component {
			return []Component{{Name: "path0", Role: RoleGenericDir, Kind: TypeDir, SourcePath: t + "/../x"}}
		}},
		{name: "manifest path traversal", entries: []tarEntry{{Name: "path0/a", Type: tar.TypeReg, Body: "x"}}, mutate: func(m *Manifest) {
			m.Entries[0].Path = "path0/../a"
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := t.TempDir()
			target := filepath.Join(base, "target")
			archive := filepath.Join(base, "evil.tar.gz")
			comps := genericDir(target)
			if tt.comps != nil {
				comps = tt.comps(target)
			}
			craftArchive(t, archive, comps, tt.entries, tt.mutate)
			if _, err := Verify(archive); err == nil {
				t.Fatal("verify accepted a malicious archive")
			} else if !errors.Is(err, ErrUnsafePath) && !errors.Is(err, ErrInvalidArchive) {
				t.Fatalf("unexpected error type: %v", err)
			}
			if _, err := Restore(RestoreOptions{Archive: archive, Force: true, SkipSafetyBackup: true}); err == nil {
				t.Fatal("restore accepted a malicious archive")
			}
			if _, err := os.Lstat(target); !os.IsNotExist(err) {
				t.Fatal("restore wrote to the target")
			}
			if _, err := os.Lstat(filepath.Join(base, "evil")); !os.IsNotExist(err) {
				t.Fatal("file written outside target")
			}
		})
	}
}

// TestSymlinkChainEscapeRejected: every link is lexically inside the component, but a
// directory symlink makes a later link resolve outside of it.
func TestSymlinkChainEscapeRejected(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	archive := filepath.Join(base, "evil.tar.gz")
	craftArchive(t, archive, genericDir(target), []tarEntry{
		{Name: "path0/", Type: tar.TypeDir},
		{Name: "path0/a", Type: tar.TypeSymlink, Link: "."},
		{Name: "path0/a/b/", Type: tar.TypeDir},
		{Name: "path0/a/b/c", Type: tar.TypeSymlink, Link: "../../outside"},
	}, nil)
	if _, err := Verify(archive); err != nil {
		t.Fatalf("archive is lexically valid, verify should pass: %v", err)
	}
	_, err := Restore(RestoreOptions{Archive: archive})
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(target, "b", "c")); !os.IsNotExist(err) {
		t.Fatal("escaping link left in place")
	}
}

// TestDanglingSymlinkChainEscapeRejected: an intermediate symlink resets depth to the
// component root, and the following ".." segments escape to a non-existent path outside
// the target. Lexical path.Join would collapse the path to stay inside, so checkLinkInside
// must expand intermediate symlinks even for dangling targets.
func TestDanglingSymlinkChainEscapeRejected(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	archive := filepath.Join(base, "evil-dangling.tar.gz")
	craftArchive(t, archive, genericDir(target), []tarEntry{
		{Name: "path0/", Type: tar.TypeDir},
		{Name: "path0/a/", Type: tar.TypeDir},
		{Name: "path0/a/b/", Type: tar.TypeDir},
		{Name: "path0/a/b/c/", Type: tar.TypeDir},
		{Name: "path0/a/b/c/up", Type: tar.TypeSymlink, Link: "../../.."},
		{Name: "path0/escape", Type: tar.TypeSymlink, Link: "a/b/c/up/../../../nonexistent-outside"},
	}, nil)
	if _, err := Verify(archive); err != nil {
		t.Fatalf("archive is lexically valid, verify should pass: %v", err)
	}
	_, err := Restore(RestoreOptions{Archive: archive})
	if !errors.Is(err, ErrUnsafePath) {
		t.Fatalf("expected ErrUnsafePath for dangling symlink chain escape, got %v", err)
	}
	if _, err := os.Lstat(filepath.Join(target, "escape")); !os.IsNotExist(err) {
		t.Fatal("escaping dangling link left in place")
	}
}

// TestWriteThroughSymlinkStaysInside: a file entry below a symlinked directory must never
// be written outside the target, even if the symlink in the target pre-exists.
func TestWriteThroughPreexistingSymlinkBlocked(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	outside := filepath.Join(base, "outside")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(outside, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(target, "d")); err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(base, "a.tar.gz")
	craftArchive(t, archive, genericDir(target), []tarEntry{
		{Name: "path0/d/pwned", Type: tar.TypeReg, Body: "x"},
	}, nil)
	// non-empty target: without force it is refused
	if _, err := Restore(RestoreOptions{Archive: archive}); !errors.Is(err, ErrTargetNotEmpty) {
		t.Fatalf("expected ErrTargetNotEmpty, got %v", err)
	}
	// even when the target is not cleared first (internal resume path), os.Root blocks it
	plan := &RestorePlan{Targets: []RestoreTarget{{Component: genericDir(target)[0], Target: target}}}
	vr, err := Verify(archive)
	if err != nil {
		t.Fatal(err)
	}
	plan.Manifest = vr.Manifest
	opts := &RestoreOptions{}
	if err := extract(restoreSource{archive: archive}, plan, opts, t.Logf); err == nil {
		t.Fatal("extract wrote through a symlink leading outside")
	}
	if _, err := os.Lstat(filepath.Join(outside, "pwned")); !os.IsNotExist(err) {
		t.Fatal("file written outside of the target")
	}
}

func TestRestoreRefusesProtectedTargets(t *testing.T) {
	for _, p := range []string{"/", "/etc", "/var/lib", "relative"} {
		if err := checkWipeAllowed(p); err == nil {
			t.Errorf("%s should be protected", p)
		}
	}
	if err := checkWipeAllowed("/var/lib/fugu"); err != nil {
		t.Error(err)
	}
}

func TestSetuidBitsNotRestored(t *testing.T) {
	base := t.TempDir()
	target := filepath.Join(base, "target")
	archive := filepath.Join(base, "a.tar.gz")
	craftArchive(t, archive, genericDir(target), []tarEntry{
		{Name: "path0/", Type: tar.TypeDir, Mode: 0755},
		{Name: "path0/suid", Type: tar.TypeReg, Body: "x", Mode: 04755},
		{Name: "path0/sticky/", Type: tar.TypeDir, Mode: 01777},
	}, nil)
	if _, err := Restore(RestoreOptions{Archive: archive}); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(target, "suid"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSetuid != 0 || st.Mode().Perm() != 0755 {
		t.Fatalf("mode %v", st.Mode())
	}
	st, err = os.Stat(filepath.Join(target, "sticky"))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode()&os.ModeSticky == 0 {
		t.Fatalf("sticky bit lost: %v", st.Mode())
	}
}

func TestRestoreRefusesSystemFolderTargets(t *testing.T) {
	base := t.TempDir()
	archive := filepath.Join(base, "a.tar.gz")
	craftArchive(t, archive, []Component{{Name: "path0", Role: RoleGenericDir, Kind: TypeDir, SourcePath: "/etc"}},
		[]tarEntry{{Name: "path0/cron.d/evil", Type: tar.TypeReg, Body: "* * * * * root sh"}}, nil)
	if _, err := Verify(archive); err != nil {
		t.Fatal(err)
	}
	_, err := Restore(RestoreOptions{Archive: archive, DryRun: true})
	if err == nil || !strings.Contains(err.Error(), "system folder") {
		t.Fatalf("expected system folder refusal, got %v", err)
	}
	// a data root of /var/lib is refused too
	fi := newFakeInstall(t, filepath.Join(base, "src"))
	full := filepath.Join(base, "full.tar.gz")
	createBackup(t, fi, full, nil)
	_, err = Restore(RestoreOptions{Archive: full, TargetConfig: filepath.Join(base, "c.json"), DataRoot: "/var/lib", DryRun: true})
	if err == nil || !strings.Contains(err.Error(), "system folder") {
		t.Fatalf("expected system folder refusal, got %v", err)
	}
}
