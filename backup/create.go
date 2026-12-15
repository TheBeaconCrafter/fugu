package backup

import (
	"archive/tar"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/klauspost/compress/gzip"
	"github.com/pufferpanel/pufferpanel/v3"
)

// ErrOutputExists is returned when the output file exists and Force is not set.
var ErrOutputExists = errors.New("output file already exists")

// CreateOptions controls Create.
type CreateOptions struct {
	// ConfigPath of the installation to back up. Required unless Paths is set.
	ConfigPath string
	// BaseDir for relative paths in the config, defaults to the config directory.
	BaseDir string
	// Output archive path. Required.
	Output string
	Force  bool

	IncludeServers  bool
	IncludeBackups  bool
	IncludeCache    bool
	IncludeBinaries bool

	// DBFormat: "" (auto: sqlite file for sqlite3, jsonl otherwise), DBFormatSQLite or DBFormatJSONL.
	DBFormat string
	// SkipDatabase skips the database entirely (recorded in the manifest).
	SkipDatabase bool

	// SourceProduct overrides the detected product ("pufferpanel" or "fugu").
	SourceProduct string
	// SourceVersion of the installation, if known.
	SourceVersion string

	// Paths, when set, archives just these absolute paths as generic components and no
	// config/database (used for safety backups of arbitrary restore targets).
	Paths []string

	// ExcludePaths are absolute paths never archived (e.g. the folder scheduled panel backups
	// are written to, so a backup never contains earlier backups).
	ExcludePaths []string

	// Log receives progress messages; may be nil.
	Log func(format string, args ...interface{})

	// planOnly resolves components without reading the database or any data.
	planOnly bool
	// databaseOnly archives just config.json and the database (safety copies of a database
	// that a restore replaces); the database is included even if the panel is disabled.
	databaseOnly bool
	// recordConfigPath, when set, is recorded as the config location instead of ConfigPath
	// (which then is a temporary file holding the config of a restore target).
	recordConfigPath string
	// directCopy: the stream is extracted right away (migration without a backup), the
	// progress messages say "copying" instead of "archiving".
	directCopy bool
}

// CreateResult is returned by Create.
type CreateResult struct {
	Output   string
	Manifest *Manifest
	Size     int64
}

// DefaultCreateOptions returns options with the documented CLI defaults.
func DefaultCreateOptions() CreateOptions {
	return CreateOptions{IncludeServers: true, IncludeBackups: true, IncludeBinaries: true}
}

func (o *CreateOptions) logf(format string, args ...interface{}) {
	if o.Log != nil {
		o.Log(format, args...)
	}
}

// Create writes a backup archive. The archive is written to a temporary file next to
// Output and renamed into place only once complete; it is created with mode 0600 because
// it contains secrets (session key, token signing key, OAuth client secrets).
func Create(opts CreateOptions) (*CreateResult, error) {
	if opts.Output == "" {
		return nil, errors.New("output path required")
	}
	out, err := filepath.Abs(opts.Output)
	if err != nil {
		return nil, err
	}
	if _, err := os.Lstat(out); err == nil {
		if !opts.Force {
			return nil, fmt.Errorf("%w: %s (use --force to overwrite)", ErrOutputExists, out)
		}
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0700); err != nil {
		return nil, err
	}

	workDir, err := os.MkdirTemp(filepath.Dir(out), ".fugu-backup-work-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(workDir)

	partial := filepath.Join(workDir, "archive.partial")
	f, err := os.OpenFile(partial, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return nil, err
	}
	fileClosed := false
	defer func() {
		if !fileClosed {
			_ = f.Close()
		}
	}()

	gz, err := gzip.NewWriterLevel(f, gzip.DefaultCompression)
	if err != nil {
		return nil, err
	}
	m, err := writeArchive(gz, &opts, workDir, []string{out, workDir})
	if err != nil {
		return nil, err
	}
	if err := gz.Close(); err != nil {
		return nil, err
	}
	if err := f.Sync(); err != nil {
		return nil, err
	}
	fileClosed = true
	if err := f.Close(); err != nil {
		return nil, err
	}
	if err := os.Rename(partial, out); err != nil {
		return nil, err
	}
	if err := syncDir(filepath.Dir(out)); err != nil {
		return nil, err
	}
	fi, err := os.Stat(out)
	if err != nil {
		return nil, err
	}
	return &CreateResult{Output: out, Manifest: m, Size: fi.Size()}, nil
}

// writeArchive writes the archive entries (marker, components, manifest) as an
// uncompressed tar stream to w. Scratch files (database snapshots) go to workDir; skip
// lists paths that are never archived (the output and workDir itself).
func writeArchive(w io.Writer, opts *CreateOptions, workDir string, skip []string) (*Manifest, error) {
	hostname, _ := os.Hostname()
	m := &Manifest{
		FormatVersion: FormatVersion,
		CreatedAt:     time.Now().UTC().Truncate(time.Second),
		ToolVersion:   pufferpanel.Version,
		Hostname:      hostname,
		Options: ManifestOpts{
			IncludeServers:  opts.IncludeServers,
			IncludeBackups:  opts.IncludeBackups,
			IncludeCache:    opts.IncludeCache,
			IncludeBinaries: opts.IncludeBinaries,
		},
		Database: DatabaseInfo{Format: DBFormatNone},
	}

	var plan []walkPlan
	var err error
	if len(opts.Paths) > 0 {
		plan, err = planPaths(opts.Paths)
		m.SourceProduct = ProductFugu
		if opts.SourceProduct != "" {
			m.SourceProduct = opts.SourceProduct
		}
		m.SourceVersion = opts.SourceVersion
	} else {
		plan, err = planInstallation(opts, m, workDir)
	}
	if err != nil {
		return nil, err
	}

	// never archive our own output / scratch files
	for _, p := range opts.ExcludePaths {
		if abs, err := filepath.Abs(p); err == nil {
			skip = append(skip, abs)
		}
	}

	tw := tar.NewWriter(w)
	aw := &archiveWriter{tw: tw, m: m, opts: opts, skip: skip}
	if err := aw.writeMarker(); err != nil {
		return nil, err
	}
	for _, p := range plan {
		m.Components = append(m.Components, p.comp)
		if err := aw.writeComponent(p); err != nil {
			return nil, fmt.Errorf("archiving %s (%s): %w", p.comp.Name, p.root, err)
		}
	}
	if err := aw.writeManifest(); err != nil {
		return nil, err
	}
	if err := tw.Close(); err != nil {
		return nil, err
	}
	return m, nil
}

// PlanBackup returns the manifest header and components Create would produce for opts,
// without touching the database or reading any data (used for dry runs).
func PlanBackup(opts CreateOptions) (*Manifest, error) {
	opts.planOnly = true
	m := &Manifest{FormatVersion: FormatVersion, Database: DatabaseInfo{Format: DBFormatNone}}
	plan, err := planInstallation(&opts, m, "")
	if err != nil {
		return nil, err
	}
	for _, p := range plan {
		m.Components = append(m.Components, p.comp)
	}
	return m, nil
}

// walkPlan is one component to archive.
type walkPlan struct {
	comp Component
	// root is the real (symlink-resolved) path walked/read.
	root string
	// excludes are slash-separated paths relative to root that must be skipped.
	excludes map[string]bool
	// temp marks generated content (database exports) living in the work dir.
	temp bool
}

func planPaths(paths []string) ([]walkPlan, error) {
	var plan []walkPlan
	for i, p := range paths {
		abs, err := filepath.Abs(p)
		if err != nil {
			return nil, err
		}
		real, fi, err := realStat(abs)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		kind := TypeDir
		if !fi.IsDir() {
			kind = TypeFile
		}
		plan = append(plan, walkPlan{
			comp: Component{Name: fmt.Sprintf("path%d", i), Role: RoleGenericDir, Kind: kind, SourcePath: abs},
			root: real,
		})
	}
	return plan, nil
}

func realStat(p string) (string, os.FileInfo, error) {
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", nil, err
	}
	fi, err := os.Stat(real)
	return real, fi, err
}

// DetectProduct guesses which product a layout belongs to from its paths.
func DetectProduct(l *Layout) string {
	for _, p := range []string{l.ConfigPath, l.DataRoot} {
		for _, seg := range strings.Split(filepath.ToSlash(p), "/") {
			if seg == "pufferpanel" {
				return ProductPufferPanel
			}
		}
	}
	return ProductFugu
}

func planInstallation(opts *CreateOptions, m *Manifest, workDir string) ([]walkPlan, error) {
	if opts.ConfigPath == "" {
		return nil, errors.New("config path required")
	}
	l, err := LoadLayout(opts.ConfigPath, opts.BaseDir)
	if err != nil {
		return nil, fmt.Errorf("loading config: %w", err)
	}
	if opts.databaseOnly {
		l.PanelEnabled = true
	}
	m.ConfigPath = l.ConfigPath
	if opts.recordConfigPath != "" {
		m.ConfigPath = opts.recordConfigPath
	}
	m.BaseDir = l.BaseDir
	m.DataRoot = l.DataRoot
	m.Logs = l.Logs
	m.SourceProduct = DetectProduct(l)
	if opts.SourceProduct != "" {
		m.SourceProduct = opts.SourceProduct
	}
	m.SourceVersion = opts.SourceVersion
	if m.SourceVersion == "" && m.SourceProduct == ProductFugu {
		m.SourceVersion = pufferpanel.Version
	}
	if m.SourceVersion == "" {
		m.SourceVersion = "unknown"
	}

	var plan []walkPlan

	// config.json
	realCfg, _, err := realStat(l.ConfigPath)
	if err != nil {
		return nil, err
	}
	plan = append(plan, walkPlan{
		comp: Component{Name: RoleConfig, Role: RoleConfig, Kind: TypeFile, SourcePath: m.ConfigPath},
		root: realCfg,
	})

	// database
	dbPlan, err := planDatabase(opts, l, m, workDir)
	if err != nil {
		return nil, err
	}
	if opts.databaseOnly {
		if dbPlan == nil {
			return nil, fmt.Errorf("no database to back up: %s", m.Database.Note)
		}
		return append(plan, *dbPlan), nil
	}

	// data root and the folders that may live inside or outside it
	type sub struct {
		role    string
		path    string
		include bool
		kind    string
	}
	subs := []sub{
		{RoleServers, l.Servers, opts.IncludeServers, TypeDir},
		{RoleBackups, l.Backups, opts.IncludeBackups, TypeDir},
		{RoleCache, l.Cache, opts.IncludeCache, TypeDir},
		{RoleBinaries, l.Binaries, opts.IncludeBinaries, TypeDir},
		{RoleSftpKey, l.SftpKey, true, TypeFile},
	}

	rootReal, rootFi, rootErr := realStat(l.DataRoot)
	rootExcludes := map[string]bool{}
	var separate []walkPlan

	// sqlite database files are captured through the database export, never raw
	if l.SQLitePath != "" {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			if rel, ok := within(l.DataRoot, l.SQLitePath+suffix); ok && rel != "." {
				rootExcludes[filepath.ToSlash(rel)] = true
			}
		}
	}

	for _, s := range subs {
		rel, lexInside := within(l.DataRoot, s.path)
		insideReal := false
		if lexInside && rootErr == nil && rel != "." {
			if r, err := filepath.EvalSymlinks(s.path); err == nil {
				insideReal = r == filepath.Join(rootReal, rel)
			} else if os.IsNotExist(err) {
				insideReal = true // nothing to archive either way
			}
		}
		if lexInside && rel != "." && (!s.include || !insideReal) {
			// either excluded, or a symlink pointing elsewhere: never walk it as part of root
			rootExcludes[filepath.ToSlash(rel)] = true
		}
		if !s.include || insideReal {
			continue
		}
		real, fi, err := realStat(s.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		kind := s.kind
		if !fi.IsDir() {
			kind = TypeFile
		} else if s.kind == TypeFile {
			return nil, fmt.Errorf("%s is a directory, expected a file", s.path)
		}
		separate = append(separate, walkPlan{
			comp: Component{Name: s.role, Role: s.role, Kind: kind, SourcePath: s.path},
			root: real,
		})
	}

	if rootErr == nil {
		if !rootFi.IsDir() {
			return nil, fmt.Errorf("data root %s is not a directory", l.DataRoot)
		}
		plan = append(plan, walkPlan{
			comp:     Component{Name: RoleDataRoot, Role: RoleDataRoot, Kind: TypeDir, SourcePath: l.DataRoot},
			root:     rootReal,
			excludes: rootExcludes,
		})
	} else if !os.IsNotExist(rootErr) {
		return nil, rootErr
	} else {
		m.Notices = append(m.Notices, Notice{Path: l.DataRoot, Reason: "data root does not exist"})
	}
	plan = append(plan, separate...)

	for _, extra := range []struct {
		role, path string
	}{{RoleWeb, l.WebFiles}, {RoleEmail, l.EmailTemplates}} {
		if extra.path == "" {
			continue
		}
		if _, ok := within(l.DataRoot, extra.path); ok {
			continue // already part of the data root
		}
		real, fi, err := realStat(extra.path)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if !fi.IsDir() {
			continue
		}
		plan = append(plan, walkPlan{
			comp: Component{Name: extra.role, Role: extra.role, Kind: TypeDir, SourcePath: extra.path},
			root: real,
		})
	}

	if dbPlan != nil {
		plan = append(plan, *dbPlan)
	}
	return plan, nil
}

type archiveWriter struct {
	tw   *tar.Writer
	m    *Manifest
	opts *CreateOptions
	skip []string
	// ownerFrom, when set, supplies the owner recorded for the entries being written
	// instead of the file itself (generated database snapshots get the live file's owner)
	ownerFrom os.FileInfo
	names     map[string]string
}

// setOwner records the numeric and symbolic owner of fi in hdr, so a restore running as
// root can give files back to the user the panel service runs as.
func (w *archiveWriter) setOwner(hdr *tar.Header, fi os.FileInfo) {
	if w.ownerFrom != nil {
		fi = w.ownerFrom
	}
	uid, gid, ok := fileOwner(fi)
	if !ok {
		return
	}
	hdr.Uid, hdr.Gid = uid, gid
	hdr.Uname = w.lookupName("u", uid)
	hdr.Gname = w.lookupName("g", gid)
}

func (w *archiveWriter) lookupName(kind string, id int) string {
	key := kind + strconv.Itoa(id)
	if n, ok := w.names[key]; ok {
		return n
	}
	var name string
	if kind == "u" {
		if u, err := user.LookupId(strconv.Itoa(id)); err == nil {
			name = u.Username
		}
	} else if g, err := user.LookupGroupId(strconv.Itoa(id)); err == nil {
		name = g.Name
	}
	if w.names == nil {
		w.names = map[string]string{}
	}
	w.names[key] = name
	return name
}

func (w *archiveWriter) writeMarker() error {
	body := []byte(fmt.Sprintf("%s%d\n", markerPrefix, FormatVersion))
	hdr := &tar.Header{Name: MarkerName, Mode: 0644, Size: int64(len(body)), ModTime: w.m.CreatedAt, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := w.tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err := w.tw.Write(body)
	return err
}

func (w *archiveWriter) writeManifest() error {
	body, err := json.MarshalIndent(w.m, "", "  ")
	if err != nil {
		return err
	}
	hdr := &tar.Header{Name: ManifestName, Mode: 0644, Size: int64(len(body)), ModTime: w.m.CreatedAt, Typeflag: tar.TypeReg, Format: tar.FormatPAX}
	if err := w.tw.WriteHeader(hdr); err != nil {
		return err
	}
	_, err = w.tw.Write(body)
	return err
}

func (w *archiveWriter) skipped(p string) bool {
	for _, s := range w.skip {
		if _, ok := within(s, p); ok {
			return true
		}
	}
	return false
}

func (w *archiveWriter) notice(p, reason string) {
	w.opts.logf("warning: %s: %s", p, reason)
	w.m.Notices = append(w.m.Notices, Notice{Path: p, Reason: reason})
}

func (w *archiveWriter) writeComponent(p walkPlan) error {
	if w.opts.directCopy {
		w.opts.logf("copying %s from %s", p.comp.Name, p.comp.SourcePath)
	} else {
		w.opts.logf("archiving %s from %s", p.comp.Name, p.comp.SourcePath)
	}
	w.ownerFrom = nil
	if p.temp && p.comp.Role == RoleDBSQLite {
		if fi, err := os.Stat(p.comp.SourcePath); err == nil {
			w.ownerFrom = fi
		}
	}
	if p.comp.Kind == TypeFile {
		fi, err := os.Lstat(p.root)
		if err != nil {
			return err
		}
		return w.writeFile(p.root, p.comp.Name+"/"+filepath.Base(p.comp.SourcePath), fi)
	}

	// Write the component root directory entry itself
	return filepath.WalkDir(p.root, func(full string, d fs.DirEntry, err error) error {
		if err != nil {
			if full != p.root && (os.IsNotExist(err) || os.IsPermission(err)) {
				w.notice(full, "unreadable: "+err.Error())
				if d != nil && d.IsDir() {
					return fs.SkipDir
				}
				return nil
			}
			return err
		}
		rel, err := filepath.Rel(p.root, full)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if p.excludes[relSlash] || (!p.temp && w.skipped(full)) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		name := p.comp.Name
		if relSlash != "." {
			name += "/" + relSlash
		}
		fi, err := d.Info()
		if err != nil {
			if os.IsNotExist(err) {
				return nil // vanished while walking
			}
			return err
		}
		switch {
		case fi.Mode().IsDir():
			return w.writeDir(name, fi)
		case fi.Mode().IsRegular():
			return w.writeFile(full, name, fi)
		case fi.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(full)
			if err != nil {
				return err
			}
			if relSlash == "." {
				return nil
			}
			if err := ValidateSymlink(relSlash, filepath.ToSlash(link)); err != nil {
				w.notice(full, "symlink skipped, it points outside of "+p.comp.SourcePath+": "+link)
				return nil
			}
			return w.writeSymlink(name, filepath.ToSlash(link), fi)
		default:
			w.notice(full, "special file skipped ("+fi.Mode().Type().String()+")")
			return nil
		}
	})
}

func tarMode(fi os.FileInfo) int64 {
	m := int64(fi.Mode().Perm())
	if fi.Mode()&fs.ModeSticky != 0 {
		m |= 01000
	}
	return m
}

func (w *archiveWriter) writeDir(name string, fi os.FileInfo) error {
	mt := fi.ModTime().UTC().Truncate(time.Second)
	hdr := &tar.Header{Name: name + "/", Typeflag: tar.TypeDir, Mode: tarMode(fi), ModTime: mt, Format: tar.FormatPAX}
	w.setOwner(hdr, fi)
	if err := w.tw.WriteHeader(hdr); err != nil {
		return err
	}
	w.m.Entries = append(w.m.Entries, Entry{Path: name, Type: TypeDir, Mode: uint32(hdr.Mode), ModTime: mt})
	return nil
}

func (w *archiveWriter) writeSymlink(name, link string, fi os.FileInfo) error {
	mt := fi.ModTime().UTC().Truncate(time.Second)
	hdr := &tar.Header{Name: name, Typeflag: tar.TypeSymlink, Linkname: link, Mode: 0777, ModTime: mt, Format: tar.FormatPAX}
	w.setOwner(hdr, fi)
	if err := w.tw.WriteHeader(hdr); err != nil {
		return err
	}
	w.m.Entries = append(w.m.Entries, Entry{Path: name, Type: TypeSymlink, Mode: 0777, Link: link, ModTime: mt})
	return nil
}

// errNotRegular is returned by openSource when a path no longer is a regular file.
var errNotRegular = errors.New("not a regular file")

// openSource opens a file that was found to be a regular file while walking. The data
// folders belong to the service user (and game servers can write to them) while backups
// usually run as root, so the file may have been swapped for a symlink to a file only root
// can read, or for a named pipe that would block forever, after it was walked. Symlinks are
// therefore never followed and anything that is not a regular file once opened is refused.
func openSource(full string) (*os.File, error) {
	f, err := os.OpenFile(full, os.O_RDONLY|openNoFollowFlags, 0)
	if err != nil {
		if isSymlinkLoop(err) {
			return nil, &os.PathError{Op: "open", Path: full, Err: errNotRegular}
		}
		return nil, err
	}
	fi, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		_ = f.Close()
		return nil, &os.PathError{Op: "open", Path: full, Err: errNotRegular}
	}
	return f, nil
}

func (w *archiveWriter) writeFile(full, name string, fi os.FileInfo) error {
	src, err := openSource(full)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		if os.IsPermission(err) {
			w.notice(full, "unreadable: "+err.Error())
			return nil
		}
		if errors.Is(err, errNotRegular) {
			w.notice(full, "skipped, it is no longer a regular file (replaced while archiving?)")
			return nil
		}
		return err
	}
	defer src.Close()

	size := fi.Size()
	mt := fi.ModTime().UTC().Truncate(time.Second)
	hdr := &tar.Header{Name: name, Typeflag: tar.TypeReg, Mode: tarMode(fi), Size: size, ModTime: mt, Format: tar.FormatPAX}
	w.setOwner(hdr, fi)
	if err := w.tw.WriteHeader(hdr); err != nil {
		return err
	}
	h := sha256.New()
	dst := io.MultiWriter(w.tw, h)
	n, err := io.Copy(dst, io.LimitReader(src, size))
	if err != nil {
		return err
	}
	if n < size {
		// file shrank while being read (live server data); pad so the archive stays valid
		w.notice(full, fmt.Sprintf("file shrank while reading (%d of %d bytes), padded with zeros", n, size))
		if _, err := io.CopyN(dst, zeroReader{}, size-n); err != nil {
			return err
		}
	} else if extra, _ := src.Read(make([]byte, 1)); extra > 0 {
		w.notice(full, "file grew while reading, truncated to its size at start")
	}
	w.m.Entries = append(w.m.Entries, Entry{Path: name, Type: TypeFile, Mode: uint32(hdr.Mode), Size: size, SHA256: hex.EncodeToString(h.Sum(nil)), ModTime: mt})
	return nil
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = 0
	}
	return len(p), nil
}

// sortedKeys is a helper for deterministic output.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
