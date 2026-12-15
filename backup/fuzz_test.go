package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
)

// Run a short fuzzing session with e.g.
//
//	go test ./backup -run '^$' -fuzz FuzzArchiveEntry -fuzztime 30s
//
// Without -fuzz the seed corpus below runs as a normal test.

var entryNameSeeds = []string{
	"path0/a", "path0/a/b/c", "path0", "path0/", "..", "../x", "/etc/passwd", "path0/../../x",
	"path0/a/../../b", `path0\..\x`, "C:/x", "c:x", "path0/./x", "path0//x", "path0/a/", "./path0/x",
	"path0/\x00x", "path0/..", "path0/...", "path0/..x", "path0/x..", "FUGU-BACKUP", "manifest.json",
	"path0/a/b/../c", "//x", "path0/a\\b",
}

func FuzzValidateEntryName(f *testing.F) {
	for _, s := range entryNameSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, name string) {
		n, err := ValidateEntryName(name)
		if err != nil {
			return
		}
		if n == "" || n == "." || path.IsAbs(n) || strings.ContainsAny(n, "\\\x00") || path.Clean(n) != n {
			t.Fatalf("accepted bad name %q -> %q", name, n)
		}
		for _, seg := range strings.Split(n, "/") {
			if seg == ".." || seg == "" || seg == "." {
				t.Fatalf("accepted name with segment %q: %q", seg, name)
			}
		}
		root := "/restore/target"
		if rel, ok := within(root, filepath.Join(root, filepath.FromSlash(n))); !ok || rel == "." {
			t.Fatalf("name %q escapes or is the root", name)
		}
	})
}

func FuzzValidateSymlink(f *testing.F) {
	for _, s := range [][2]string{
		{"a", "b"}, {"a/b", "../c"}, {"a/b", "../../c"}, {"a", "/etc"}, {"a", "."}, {"a", ".."},
		{"a/b/c", "../../x/../y"}, {"a", "b/../../c"}, {"a", `\etc`}, {"a", ""}, {"a", "x\x00"},
	} {
		f.Add(s[0], s[1])
	}
	f.Fuzz(func(t *testing.T, rel, link string) {
		if _, err := ValidateEntryName("c/" + rel); err != nil {
			return // ValidateSymlink is only called for valid entry paths
		}
		if err := ValidateSymlink(rel, link); err != nil {
			return
		}
		if path.IsAbs(link) || strings.HasPrefix(link, "\\") || strings.ContainsRune(link, 0) {
			t.Fatalf("accepted absolute or NUL link %q", link)
		}
		resolved := path.Join(path.Dir(rel), link)
		if resolved == ".." || strings.HasPrefix(resolved, "../") || path.IsAbs(resolved) {
			t.Fatalf("link %q at %q resolves to %q outside the component", link, rel, resolved)
		}
	})
}

// fuzzArchive writes marker, the entries and a manifest describing them. It reports false
// when tar.Writer refuses a header (the fuzzer produced something unencodable).
func fuzzArchive(out string, comps []Component, entries []tarEntry) bool {
	f, err := os.Create(out)
	if err != nil {
		return false
	}
	defer f.Close()
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	now := time.Unix(1700000000, 0).UTC()
	write := func(h *tar.Header, body string) bool {
		if tw.WriteHeader(h) != nil {
			return false
		}
		if body != "" {
			if _, err := tw.Write([]byte(body)); err != nil {
				return false
			}
		}
		return true
	}
	if !write(&tar.Header{Name: MarkerName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(markerPrefix) + 2), ModTime: now}, markerPrefix+"1\n") {
		return false
	}
	m := &Manifest{FormatVersion: FormatVersion, CreatedAt: now, SourceProduct: ProductFugu, Components: comps}
	for _, e := range entries {
		h := &tar.Header{Name: e.Name, Typeflag: e.Type, Mode: 0644, ModTime: now, Linkname: e.Link}
		me := Entry{Path: trimSlash(e.Name), Mode: 0644, ModTime: now}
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
			me.Type = TypeFile
		}
		if !write(h, e.Body) {
			return false
		}
		m.Entries = append(m.Entries, me)
	}
	body, err := json.Marshal(m)
	if err != nil {
		return false
	}
	if !write(&tar.Header{Name: ManifestName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(body)), ModTime: now}, string(body)) {
		return false
	}
	return tw.Close() == nil && gz.Close() == nil
}

// FuzzArchiveEntry runs whole archives through Verify and Restore: whatever an entry looks
// like, nothing may be created outside the restore target, and every symlink that is
// restored must resolve inside it.
func FuzzArchiveEntry(f *testing.F) {
	types := []byte{tar.TypeReg, tar.TypeDir, tar.TypeSymlink, tar.TypeLink, tar.TypeChar, tar.TypeBlock, tar.TypeFifo, tar.TypeGNUSparse, 'Z'}
	for _, n := range entryNameSeeds {
		for i := range types {
			f.Add(n, "../../outside", byte(i), "data", "")
		}
	}
	f.Add("path0/a", ".", byte(2), "", "path0/a/b/../../../outside")
	f.Add("path0/l", "sub", byte(2), "", "path0/l/x")
	f.Add("path0/l", "..", byte(2), "", "path0/l/x")
	f.Add("path0/a/b", "../../../outside", byte(2), "", "")
	f.Fuzz(func(t *testing.T, name, link string, typeIdx byte, body, second string) {
		typ := types[int(typeIdx)%len(types)]
		base := t.TempDir()
		target := filepath.Join(base, "target")
		archive := filepath.Join(base, "a.tar.gz")
		entries := []tarEntry{{Name: name, Type: typ, Link: link, Body: body}}
		if typ != tar.TypeReg {
			entries[0].Body = ""
		}
		if second != "" {
			// a follow-up file entry, e.g. written through a symlink created by the first
			entries = append(entries, tarEntry{Name: second, Type: tar.TypeReg, Body: "second"})
		}
		if !fuzzArchive(archive, genericDir(target), entries) {
			t.Skip("unencodable entry")
		}
		_, verr := Verify(archive)
		_, rerr := Restore(RestoreOptions{Archive: archive})
		if verr != nil && rerr == nil {
			t.Fatalf("restore accepted an archive verify rejected: %v", verr)
		}
		err := filepath.WalkDir(base, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if p == base || p == archive {
				return nil
			}
			if _, ok := within(target, p); !ok {
				t.Fatalf("restore created %s outside of the target (entry %q -> %q, then %q)", p, name, link, second)
			}
			if d.Type()&fs.ModeSymlink != 0 {
				if real, err := filepath.EvalSymlinks(p); err == nil {
					realTarget, _ := filepath.EvalSymlinks(target)
					if _, ok := within(realTarget, real); !ok {
						t.Fatalf("restored symlink %s resolves to %s outside of the target", p, real)
					}
				}
			}
			if d.Type()&(fs.ModeDevice|fs.ModeNamedPipe|fs.ModeSocket|fs.ModeCharDevice) != 0 {
				t.Fatalf("restore created special file %s", p)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	})
}
