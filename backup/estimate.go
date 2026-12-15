package backup

import (
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Assumptions of the migration time estimate. They are deliberately conservative: on a
// single spinning disk a copy reads and writes at the same time, and many small files
// (worlds, plugins, logs) cost more than their size.
const (
	EstimateBytesPerSecond       = 50 << 20
	EstimateFilesPerSecond       = 1000
	EstimateBackupBytesPerSecond = 25 << 20 // tar + gzip, then a verification pass
)

// minHeadroom is the least space left free on a filesystem the migration writes to; the
// headroom grows with the copy (2%) so the game servers still have room afterwards.
const minHeadroom = 256 << 20

// SpaceNeed is what the migration writes to one filesystem.
type SpaceNeed struct {
	// Path is the first target on this filesystem (for messages).
	Path string
	// What is written there: "copy", "backup" or "copy + backup".
	What     string
	Need     uint64
	Headroom uint64
	Free     uint64
	// Known is false when the free space could not be determined.
	Known bool
}

// Enough reports whether the filesystem has room for Need plus Headroom.
func (s SpaceNeed) Enough() bool {
	return !s.Known || s.Need+s.Headroom <= s.Free
}

// CopyEstimate describes the size and expected duration of a migration.
type CopyEstimate struct {
	// Bytes is the data to copy (file sizes rounded up to blocks), Files the entries.
	Bytes  uint64
	Files  int64
	Backup bool
	Space  []SpaceNeed
	// Duration is the expected time of the copy (and the backup, when taken).
	Duration time.Duration
}

// Short lists the filesystems without enough free space, as messages.
func (e *CopyEstimate) Short() []string {
	var out []string
	for _, s := range e.Space {
		if !s.Enough() {
			out = append(out, fmt.Sprintf("%s needs %s (%s %s + %s headroom), only %s free",
				s.Path, fmtBytes(s.Need+s.Headroom), s.What, fmtBytes(s.Need), fmtBytes(s.Headroom), fmtBytes(s.Free)))
		}
	}
	return out
}

// estimateDuration applies the throughput assumptions above.
func estimateDuration(bytes uint64, files int64, backup bool) time.Duration {
	secs := float64(bytes)/EstimateBytesPerSecond + float64(files)/EstimateFilesPerSecond
	if backup {
		secs += float64(bytes) / EstimateBackupBytesPerSecond
	}
	return time.Duration(secs * float64(time.Second))
}

// FormatEstimate renders a duration estimate in words ("about 15 minutes").
func FormatEstimate(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute"
	case d < time.Hour:
		m := int(math.Ceil(d.Minutes()))
		if m == 60 {
			return "about 1 hour"
		}
		if m == 1 {
			return "about 1 minute"
		}
		return fmt.Sprintf("about %d minutes", m)
	default:
		total := int(math.Ceil(d.Minutes()))
		h, m := total/60, total%60
		if m == 0 {
			if h == 1 {
				return "about 1 hour"
			}
			return fmt.Sprintf("about %d hours", h)
		}
		return fmt.Sprintf("about %d h %d min", h, m)
	}
}

// measureTree sums what copying root (minus excludes, slash-separated paths relative to
// root) writes: file sizes rounded up to blocks plus a block per folder. Unreadable
// entries are skipped, the result is an estimate.
func measureTree(root string, excludes map[string]bool) (bytes uint64, files int64) {
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if d != nil && d.IsDir() && p != root {
				return filepath.SkipDir
			}
			return nil
		}
		if p != root && len(excludes) > 0 {
			if rel, err := filepath.Rel(root, p); err == nil && excludes[filepath.ToSlash(rel)] {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		files++
		switch {
		case d.IsDir():
			bytes += blockSize
		case d.Type().IsRegular():
			if fi, err := d.Info(); err == nil {
				bytes += roundBlock(fi.Size())
			}
		}
		return nil
	})
	return bytes, files
}

// fileSize is the rounded size of p, 0 when it does not exist.
func fileSize(p string) uint64 {
	fi, err := os.Stat(p)
	if err != nil {
		return 0
	}
	return roundBlock(fi.Size())
}

// estimateMigration measures what migrating src writes and checks it against the free
// space of every filesystem involved. plan is the (preview) restore plan of the copy.
func estimateMigration(src *Layout, createOpts CreateOptions, plan *RestorePlan, o *MigrateOptions) (*CopyEstimate, error) {
	createOpts.planOnly = true
	walks, err := planInstallation(&createOpts, &Manifest{}, "")
	if err != nil {
		return nil, err
	}
	targets := map[string]RestoreTarget{}
	for _, t := range plan.Targets {
		targets[t.Component.Name] = t
	}

	type fsUse struct {
		SpaceNeed
		copy, backup bool
	}
	devs := map[uint64]*fsUse{}
	var order []uint64
	var unknown []*fsUse
	add := func(p string, n uint64, backup bool) {
		free, dev, err := diskFree(p)
		if err != nil {
			unknown = append(unknown, &fsUse{SpaceNeed: SpaceNeed{Path: p, Need: n}, copy: !backup, backup: backup})
			return
		}
		u, ok := devs[dev]
		if !ok {
			u = &fsUse{SpaceNeed: SpaceNeed{Path: p, Free: free, Known: true}}
			devs[dev] = u
			order = append(order, dev)
		}
		u.Need += n
		if backup {
			u.backup = true
		} else {
			u.copy = true
		}
	}

	est := &CopyEstimate{Backup: o.Backup}
	// name each filesystem after the data root (or the backup folder) when it holds one
	add(o.ToRoot, 0, false)
	if o.Backup {
		add(o.BackupDir, 0, true)
	}
	var dbBytes uint64
	for _, w := range walks {
		var n uint64
		var files int64
		if w.temp {
			// the database is copied from a consistent snapshot: the file and its log
			if src.SQLitePath != "" {
				n = fileSize(src.SQLitePath) + fileSize(src.SQLitePath+"-wal")
				dbBytes = n
				files = 1
			}
		} else {
			n, files = measureTree(w.root, w.excludes)
		}
		t, ok := targets[w.comp.Name]
		if ok && t.Skip == "" && t.Component.Role != RoleDBJSONL {
			est.Bytes += n
			est.Files += files
			add(t.Target, n, false)
		}
		if o.Backup {
			add(o.BackupDir, n, true)
		}
	}
	if dbBytes > 0 {
		// the snapshot is written next to the copy (or the backup) first
		if o.Backup {
			add(o.BackupDir, dbBytes, true)
		} else {
			add(o.ToRoot, dbBytes, false)
		}
	}
	est.Duration = estimateDuration(est.Bytes, est.Files, o.Backup)

	for _, dev := range order {
		devs[dev].SpaceNeed.Headroom = headroom(devs[dev].Need)
	}
	for _, dev := range order {
		u := devs[dev]
		u.What = whatOf(u.copy, u.backup)
		est.Space = append(est.Space, u.SpaceNeed)
	}
	for _, u := range unknown {
		u.What = whatOf(u.copy, u.backup)
		est.Space = append(est.Space, u.SpaceNeed)
	}
	return est, nil
}

func headroom(need uint64) uint64 {
	if h := need / 50; h > minHeadroom {
		return h
	}
	return minHeadroom
}

func whatOf(copy, backup bool) string {
	switch {
	case copy && backup:
		return "copy + backup"
	case backup:
		return "backup"
	default:
		return "copy"
	}
}

// Text renders the estimate for the migration report.
func (e *CopyEstimate) Text() string {
	var b strings.Builder
	p := func(format string, args ...interface{}) { fmt.Fprintf(&b, format+"\n", args...) }
	p("Disk space and time:")
	p("  data to copy:   %s in %d files and folders", fmtBytes(e.Bytes), e.Files)
	for _, s := range e.Space {
		if !s.Known {
			p("  space needed:   %s on %s (%s; free space unknown, not checked)", fmtBytes(s.Need), s.Path, s.What)
			continue
		}
		p("  space needed:   %s on %s (%s %s + %s headroom), %s free", fmtBytes(s.Need+s.Headroom), s.Path,
			s.What, fmtBytes(s.Need), fmtBytes(s.Headroom), fmtBytes(s.Free))
	}
	if !e.Backup {
		p("  backup:         none (pass --backup for a full backup of PufferPanel first)")
	}
	p("  estimated time: %s", FormatEstimate(e.Duration))
	what := "copy"
	if e.Backup {
		what = fmt.Sprintf("copy, %d MiB/s for the backup", EstimateBackupBytesPerSecond>>20)
	}
	p("  (an estimate, assuming %d MiB/s and %d files/s for the %s; the real speed depends on the disks)",
		EstimateBytesPerSecond>>20, EstimateFilesPerSecond, what)
	if short := e.Short(); len(short) > 0 {
		for _, s := range short {
			p("  NOT ENOUGH DISK SPACE: %s", s)
		}
	} else {
		p("  free space:     enough")
	}
	return b.String()
}
