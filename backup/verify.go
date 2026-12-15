package backup

import (
	"archive/tar"
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/klauspost/compress/gzip"
)

// ErrInvalidArchive is wrapped by every verification failure.
var ErrInvalidArchive = errors.New("invalid backup archive")

const (
	maxManifestSize = 512 << 20
	maxConfigSize   = 16 << 20
)

// VerifyResult is returned by Verify.
type VerifyResult struct {
	Manifest *Manifest
	// ConfigData holds the archived config.json (nil when the archive has none).
	ConfigData []byte
	Files      int
	Dirs       int
	Symlinks   int
	Bytes      int64
}

type archiveReader struct {
	f  *os.File
	gz *gzip.Reader
	tr *tar.Reader
}

func openArchive(path string) (*archiveReader, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	gz, err := gzip.NewReader(bufio.NewReaderSize(f, 1<<20))
	if err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("%w: not a gzip stream: %v", ErrInvalidArchive, err)
	}
	gz.Multistream(false)
	return &archiveReader{f: f, gz: gz, tr: tar.NewReader(gz)}, nil
}

func (a *archiveReader) Close() error {
	_ = a.gz.Close()
	return a.f.Close()
}

func invalid(format string, args ...interface{}) error {
	return fmt.Errorf("%w: %s", ErrInvalidArchive, fmt.Sprintf(format, args...))
}

// readMarker consumes and checks the first entry.
func (a *archiveReader) readMarker() error {
	return readMarker(a.tr)
}

// readMarker consumes and checks the first entry of a tar stream.
func readMarker(tr *tar.Reader) error {
	hdr, err := tr.Next()
	if err != nil {
		return invalid("cannot read first entry: %v", err)
	}
	if hdr.Name != MarkerName || hdr.Typeflag != tar.TypeReg {
		return invalid("first entry is %q, expected %s (not a Fugu backup?)", hdr.Name, MarkerName)
	}
	body, err := io.ReadAll(io.LimitReader(tr, 128))
	if err != nil {
		return invalid("cannot read marker: %v", err)
	}
	s := strings.TrimSpace(string(body))
	if !strings.HasPrefix(s, markerPrefix) {
		return invalid("bad marker content")
	}
	v, err := strconv.Atoi(strings.TrimPrefix(s, markerPrefix))
	if err != nil || v < 1 {
		return invalid("bad format version in marker")
	}
	if v > FormatVersion {
		return invalid("archive format version %d is newer than supported version %d, upgrade Fugu", v, FormatVersion)
	}
	return nil
}

type seenEntry struct {
	typ  string
	size int64
	sha  string
	link string
}

func entryType(hdr *tar.Header) (string, error) {
	// GNU PAX sparse files arrive as regular files whose logical size can be anything;
	// Fugu never writes them (the old GNU 'S' type is refused below)
	for k := range hdr.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return "", invalid("sparse entry %s is not supported", hdr.Name)
		}
	}
	switch hdr.Typeflag {
	case tar.TypeReg, tar.TypeRegA:
		return TypeFile, nil
	case tar.TypeDir:
		return TypeDir, nil
	case tar.TypeSymlink:
		return TypeSymlink, nil
	default:
		return "", invalid("unsupported entry type %q for %s", string(hdr.Typeflag), hdr.Name)
	}
}

// Verify reads the whole archive, checks structure, path safety and every checksum
// against the manifest. It never writes to disk.
func Verify(path string) (*VerifyResult, error) {
	a, err := openArchive(path)
	if err != nil {
		return nil, err
	}
	defer a.Close()

	if err := a.readMarker(); err != nil {
		return nil, err
	}

	res := &VerifyResult{}
	seen := map[string]seenEntry{}
	var manifestData []byte
	for {
		hdr, err := a.tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, invalid("reading archive: %v", err)
		}
		if manifestData != nil {
			return nil, invalid("entry %q after manifest", hdr.Name)
		}
		if hdr.Name == ManifestName {
			if hdr.Typeflag != tar.TypeReg || hdr.Size > maxManifestSize {
				return nil, invalid("bad manifest entry")
			}
			manifestData, err = io.ReadAll(a.tr)
			if err != nil {
				return nil, invalid("reading manifest: %v", err)
			}
			if manifestData == nil {
				manifestData = []byte{}
			}
			continue
		}
		name, err := ValidateEntryName(hdr.Name)
		if err != nil {
			return nil, err
		}
		if name == MarkerName {
			return nil, invalid("duplicate marker")
		}
		typ, err := entryType(hdr)
		if err != nil {
			return nil, err
		}
		if _, dup := seen[name]; dup {
			return nil, invalid("duplicate entry %s", name)
		}
		se := seenEntry{typ: typ}
		switch typ {
		case TypeFile:
			h := sha256.New()
			var w io.Writer = h
			var buf *strings.Builder
			if comp, _ := splitComponent(name); comp == RoleConfig && hdr.Size <= maxConfigSize {
				buf = &strings.Builder{}
				w = io.MultiWriter(h, buf)
			}
			n, err := io.Copy(w, a.tr)
			if err != nil {
				return nil, invalid("reading %s: %v", name, err)
			}
			se.size = n
			se.sha = hex.EncodeToString(h.Sum(nil))
			if buf != nil {
				res.ConfigData = []byte(buf.String())
			}
			res.Files++
			res.Bytes += n
		case TypeDir:
			res.Dirs++
		case TypeSymlink:
			se.link = hdr.Linkname
			res.Symlinks++
		}
		seen[name] = se
	}
	if manifestData == nil {
		return nil, invalid("manifest.json missing (truncated archive?)")
	}
	var m Manifest
	if err := json.Unmarshal(manifestData, &m); err != nil {
		return nil, invalid("manifest is not valid json: %v", err)
	}
	if m.FormatVersion < 1 || m.FormatVersion > FormatVersion {
		return nil, invalid("unsupported manifest format version %d", m.FormatVersion)
	}
	if err := checkManifest(&m, seen); err != nil {
		return nil, err
	}
	res.Manifest = &m
	return res, nil
}

func checkManifest(m *Manifest, seen map[string]seenEntry) error {
	comps := map[string]Component{}
	for _, c := range m.Components {
		if c.Name == "" || strings.ContainsAny(c.Name, "/\\") || c.Name == "." || c.Name == ".." || c.Name == MarkerName || c.Name == ManifestName {
			return invalid("bad component name %q", c.Name)
		}
		if _, dup := comps[c.Name]; dup {
			return invalid("duplicate component %q", c.Name)
		}
		if c.Kind != TypeDir && c.Kind != TypeFile {
			return invalid("bad component kind %q", c.Kind)
		}
		if c.Role == RoleGenericDir && (!filepath.IsAbs(c.SourcePath) || filepath.Clean(c.SourcePath) != c.SourcePath) {
			return invalid("component %s has a non-absolute or non-canonical source path %q", c.Name, c.SourcePath)
		}
		comps[c.Name] = c
	}
	listed := map[string]bool{}
	fileCompEntries := map[string]int{}
	for _, e := range m.Entries {
		name, err := ValidateEntryName(e.Path)
		if err != nil {
			return err
		}
		if name != e.Path {
			return invalid("non-canonical manifest path %q", e.Path)
		}
		if listed[name] {
			return invalid("duplicate manifest entry %s", name)
		}
		listed[name] = true
		compName, rel := splitComponent(name)
		c, ok := comps[compName]
		if !ok {
			return invalid("entry %s belongs to undeclared component %q", name, compName)
		}
		if c.Kind == TypeFile {
			if e.Type != TypeFile || rel == "" || strings.Contains(rel, "/") {
				return invalid("file component %s must contain exactly one file", compName)
			}
			fileCompEntries[compName]++
			if fileCompEntries[compName] > 1 {
				return invalid("file component %s has more than one entry", compName)
			}
		}
		s, ok := seen[name]
		if !ok {
			return invalid("entry %s listed in manifest but missing from archive", name)
		}
		if s.typ != e.Type {
			return invalid("entry %s type mismatch (%s vs %s)", name, s.typ, e.Type)
		}
		switch e.Type {
		case TypeFile:
			if s.size != e.Size {
				return invalid("entry %s size mismatch (%d vs %d)", name, s.size, e.Size)
			}
			if !strings.EqualFold(s.sha, e.SHA256) {
				return invalid("checksum mismatch for %s", name)
			}
		case TypeSymlink:
			if s.link != e.Link {
				return invalid("symlink target mismatch for %s", name)
			}
			if rel == "" {
				return invalid("component root %s may not be a symlink", compName)
			}
			if err := ValidateSymlink(rel, s.link); err != nil {
				return err
			}
		case TypeDir:
		default:
			return invalid("bad entry type %q for %s", e.Type, name)
		}
	}
	for name := range seen {
		if !listed[name] {
			return invalid("entry %s present in archive but not listed in manifest", name)
		}
	}
	return nil
}
