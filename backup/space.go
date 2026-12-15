package backup

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
)

// ErrInsufficientSpace is returned when a restore would not fit on the target filesystem.
var ErrInsufficientSpace = errors.New("not enough free disk space")

// diskFree reports free bytes and the device of the filesystem holding a path (tests
// replace it).
var diskFree = statDiskFree

// spaceReserve is left free on every filesystem a restore writes to.
const spaceReserve = 16 << 20

const blockSize = 4096

func roundBlock(n int64) uint64 {
	return uint64((n + blockSize - 1) / blockSize * blockSize)
}

type fsNeed struct {
	path  string // first target on this filesystem, for messages
	need  uint64
	freed uint64
	free  uint64
}

// checkFreeSpace estimates what the restore writes per filesystem and compares it with
// the free space plus what clearing the wiped paths releases. It runs before anything is
// cleared. Filesystems whose free space cannot be determined are not checked.
func checkFreeSpace(plan *RestorePlan, wipe []string, dirTargets map[string]bool, logf func(string, ...interface{})) error {
	perComp := map[string]uint64{}
	for _, e := range plan.Manifest.Entries {
		comp, _ := splitComponent(e.Path)
		switch e.Type {
		case TypeFile:
			perComp[comp] += roundBlock(e.Size)
		case TypeDir:
			perComp[comp] += blockSize
		}
	}
	devs := map[uint64]*fsNeed{}
	add := func(p string, n uint64) error {
		free, dev, err := diskFree(p)
		if err != nil {
			return err
		}
		d, ok := devs[dev]
		if !ok {
			d = &fsNeed{path: p, free: free}
			devs[dev] = d
		}
		d.need += n
		return nil
	}
	for _, t := range plan.Targets {
		if t.Skip != "" || t.Component.Role == RoleConfig {
			continue
		}
		n := perComp[t.Component.Name]
		var err error
		if t.Component.Role == RoleDBJSONL {
			if plan.Layout == nil {
				continue
			}
			// extracted to a scratch folder in the data root, then loaded into the database
			err = add(plan.Layout.DataRoot, n)
			if err == nil && plan.Layout.SQLitePath != "" {
				err = add(plan.Layout.SQLitePath, n)
			}
		} else {
			err = add(t.Target, n)
		}
		if err != nil {
			logf("warning: free space of %s unknown (%v), not checked", t.Target, err)
			return nil
		}
	}
	if plan.ConfigPath != "" {
		if err := add(plan.ConfigPath, blockSize); err != nil {
			logf("warning: free space of %s unknown (%v), not checked", plan.ConfigPath, err)
			return nil
		}
	}

	for _, w := range wipe {
		root := w
		if dirTargets[w] {
			if real, err := filepath.EvalSymlinks(w); err == nil {
				root = real
			}
		}
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			fi, err := d.Info()
			if err != nil {
				return nil
			}
			// a file with other hard links keeps its blocks
			if dev, n, links, ok := allocated(fi); ok && (links <= 1 || fi.IsDir()) {
				if dd, ok := devs[dev]; ok {
					dd.freed += n
				}
			}
			return nil
		})
	}

	var short []string
	keys := make([]uint64, 0, len(devs))
	for k := range devs {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	for _, k := range keys {
		d := devs[k]
		if d.need+spaceReserve > d.free+d.freed {
			short = append(short, fmt.Sprintf("%s needs %s, %s available (%s free + %s cleared)",
				d.path, fmtBytes(d.need+spaceReserve), fmtBytes(d.free+d.freed), fmtBytes(d.free), fmtBytes(d.freed)))
		}
	}
	if len(short) > 0 {
		return fmt.Errorf("%w: %s; nothing was changed", ErrInsufficientSpace, strings.Join(short, "; "))
	}
	return nil
}

func fmtBytes(n uint64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := uint64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
