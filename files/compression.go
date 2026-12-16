package files

import (
	"archive/tar"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"

	"github.com/klauspost/compress/zip"
	"github.com/mholt/archiver/v3"
	"github.com/pufferpanel/pufferpanel/v3/utils"
)

const PathSeparator = "/"

type ExtractOptions struct {
	FileServer   FileServer
	SourceFile   string
	TargetPath   string
	Filter       string
	SkipRoot     bool
	ForcedWalker Walker
}

func DetermineIfSingleRoot(sourceFile string) (bool, error) {
	wIface, err := archiver.ByExtension(sourceFile)
	if err != nil {
		return false, err
	}
	w, ok := wIface.(Walker)
	if !ok {
		return false, archiver.ErrFormatNotRecognized
	}
	return determineIfSingleRoot(w, sourceFile)
}

func determineIfSingleRoot(w Walker, sourceFile string) (bool, error) {
	isSingleRoot := true

	var rootName string

	var desired = errors.New("not single root")

	err := w.Walk(sourceFile, func(file archiver.File) error {
		name := getCompressedItemName(file)

		if name == "" || name == PathSeparator {
			return nil
		}
		root := strings.Split(name, PathSeparator)[0]
		if rootName == "" {
			rootName = root
			return nil
		}
		if root != rootName {
			return desired
		}
		return nil
	})

	if err != nil {
		isSingleRoot = false
	}

	return isSingleRoot, err
}

func hasParentTraversal(p string) bool {
	for _, seg := range strings.Split(strings.ReplaceAll(p, "\\", "/"), "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func Extract(sourceFS FileServer, sourceFile string, targetFS FileServer, targetPath, filter string, skipRoot bool, forcedType Walker) error {
	if targetFS == nil {
		targetFS = sourceFS
	}
	if hasParentTraversal(sourceFile) || hasParentTraversal(targetPath) {
		return ErrInvalidAccess
	}

	// Open the source archive strictly inside sourceFS (openat2 RESOLVE_BENEATH) and
	// pass /proc/self/fd/<fd> to the archiver so symlinks cannot escape sourceFS and
	// there is no TOCTOU between validation and extraction.
	f, err := sourceFS.OpenFile(sourceFile, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer utils.Close(f)
	defer runtime.KeepAlive(f)

	fi, err := f.Stat()
	if err != nil {
		return err
	}
	if !fi.Mode().IsRegular() {
		return ErrInvalidAccess
	}

	w := forcedType
	if w == nil {
		wIface, err := archiver.ByExtension(sourceFile)
		if err != nil {
			return err
		}
		var ok bool
		w, ok = wIface.(Walker)
		if !ok {
			return archiver.ErrFormatNotRecognized
		}
	}

	fdPath := fmt.Sprintf("/proc/self/fd/%d", f.Fd())

	if skipRoot {
		skipRoot, err = determineIfSingleRoot(w, fdPath)
		if err != nil {
			return err
		}
	}

	return w.Walk(fdPath, walker(targetFS, targetPath, filter, skipRoot))
}

func Compress(sourceFS FileServer, targetFS FileServer, targetFile string, sourceFiles []string) error {
	if len(sourceFiles) == 0 {
		return errors.New("no files to compress")
	}
	if targetFS == nil {
		targetFS = sourceFS
	}
	if hasParentTraversal(targetFile) {
		return ErrInvalidAccess
	}

	cleanTarget := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(targetFile, "\\", "/")), "/")
	if cleanTarget == "" || cleanTarget == "." {
		return ErrInvalidAccess
	}

	wIface, err := archiver.ByExtension(cleanTarget)
	if err != nil {
		return err
	}
	writer, ok := wIface.(archiver.Writer)
	if !ok {
		return archiver.ErrFormatNotRecognized
	}

	// Validate all requested source paths before creating the output archive.
	cleanSources := make([]string, len(sourceFiles))
	for i, raw := range sourceFiles {
		if hasParentTraversal(raw) {
			return ErrInvalidAccess
		}
		rel := strings.TrimPrefix(path.Clean("/"+strings.ReplaceAll(raw, "\\", "/")), "/")
		if rel == "." {
			rel = ""
		}
		cleanSources[i] = rel
	}

	if dir := path.Dir(cleanTarget); dir != "." && dir != "" {
		if err := targetFS.MkdirAll(dir, 0755); err != nil {
			return err
		}
	}

	// O_EXCL: like upstream (archiver refused to overwrite), an existing file is never replaced,
	// and the cleanup below only ever removes a file this call created.
	outFile, err := targetFS.OpenFile(cleanTarget, os.O_CREATE|os.O_EXCL|os.O_WRONLY|syscall.O_NOFOLLOW, 0644)
	if err != nil {
		return err
	}
	outInfo, _ := outFile.Stat()

	okDone := false
	defer func() {
		_ = outFile.Close()
		if !okDone {
			_ = targetFS.Remove(cleanTarget)
		}
	}()

	if err := writer.Create(outFile); err != nil {
		return err
	}

	rootArchiveName := filepath.Base(filepath.Clean(sourceFS.Prefix()))
	if rootArchiveName == "" || rootArchiveName == "." || rootArchiveName == string(filepath.Separator) {
		rootArchiveName = "root"
	}

	for _, rel := range cleanSources {
		archiveName := rootArchiveName
		if rel != "" {
			archiveName = path.Base(rel)
		}
		if err := archiveEntry(sourceFS, writer, rel, archiveName, outInfo, true); err != nil {
			_ = writer.Close()
			return err
		}
	}

	if err := writer.Close(); err != nil {
		return err
	}
	okDone = true
	return nil
}

func archiveEntry(sourceFS FileServer, writer archiver.Writer, rel string, archiveName string, skipSame os.FileInfo, topLevel bool) error {
	flags := os.O_RDONLY
	if rel != "" {
		flags |= syscall.O_NOFOLLOW
	}
	f, err := sourceFS.OpenFile(rel, flags, 0)
	if err != nil {
		if !topLevel && (errors.Is(err, syscall.ELOOP) || errors.Is(err, os.ErrNotExist)) {
			// Skip symlinks (or files removed concurrently during live backups) inside subdirectories.
			return nil
		}
		return err
	}

	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return err
	}
	if skipSame != nil && os.SameFile(skipSame, info) {
		_ = f.Close()
		return nil
	}

	mode := info.Mode()
	if mode&os.ModeSymlink != 0 {
		_ = f.Close()
		if topLevel {
			return ErrInvalidAccess
		}
		return nil
	}

	if info.IsDir() {
		entries, err := f.ReadDir(0)
		_ = f.Close()
		if err != nil {
			return err
		}
		if err := writer.Write(archiver.File{
			FileInfo: archiver.FileInfo{
				FileInfo:   info,
				CustomName: archiveName,
			},
		}); err != nil {
			return err
		}
		for _, entry := range entries {
			if entry.Type()&os.ModeSymlink != 0 {
				continue
			}
			childRel := entry.Name()
			if rel != "" {
				childRel = rel + "/" + entry.Name()
			}
			childArchive := archiveName + "/" + entry.Name()
			if err := archiveEntry(sourceFS, writer, childRel, childArchive, skipSame, false); err != nil {
				return err
			}
		}
		return nil
	}

	if !mode.IsRegular() {
		_ = f.Close()
		if topLevel {
			return ErrInvalidAccess
		}
		return nil
	}

	err = writer.Write(archiver.File{
		FileInfo: archiver.FileInfo{
			FileInfo:   info,
			CustomName: archiveName,
		},
		ReadCloser: f,
	})
	_ = f.Close()
	return err
}

func walker(fs FileServer, targetPath, filter string, skipRoot bool) archiver.WalkFunc {
	return func(file archiver.File) (err error) {
		name := strings.ReplaceAll(getCompressedItemName(file), "\\", "/")

		if !utils.CompareWildcard(file.Name(), filter) {
			return
		}

		if skipRoot {
			parts := strings.Split(strings.TrimPrefix(name, "/"), PathSeparator)
			if len(parts) <= 1 {
				return nil
			}
			name = strings.Join(parts[1:], PathSeparator)
		}

		if hasParentTraversal(name) {
			return ErrInvalidAccess
		}

		cleanName := strings.TrimPrefix(path.Clean("/"+name), "/")
		if cleanName == "" || cleanName == "." {
			return nil
		}

		dest := filepath.Join(targetPath, filepath.FromSlash(cleanName))
		parent := filepath.Dir(dest)

		if file.Mode().IsDir() {
			if err = fs.MkdirAll(dest, 0755); err != nil {
				return err
			}
		} else if file.Mode().IsRegular() {
			if err = fs.MkdirAll(parent, 0755); err != nil {
				return err
			}
			var outFile *os.File
			outFile, err = fs.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY|syscall.O_NOFOLLOW, (file.Mode()&os.ModePerm)|0600)

			if err != nil {
				return err
			}
			defer utils.Close(outFile)
			_, err = io.Copy(outFile, file.ReadCloser)
		} else if file.Mode()&os.ModeSymlink != 0 {
			return nil
		}

		return
	}
}

// getCompressedItemName Resolves headers in the event the wrapped interface fails
func getCompressedItemName(file archiver.File) string {
	//For certain headers, the actual File interface uses the wrong value
	//Example, ZIP gives the filename, not the full path

	switch v := file.Header.(type) {
	case zip.FileHeader:
		return v.Name
	case *tar.Header:
		return v.Name
	default:
		return file.Name()
	}
}

func getLinkTarget(file archiver.File) (string, error) {
	switch v := file.Header.(type) {
	case *tar.Header:
		return v.Linkname, nil
	case zip.FileHeader:
		buffer := make([]byte, file.Size())
		size, err := file.Read(buffer)
		if err != nil {
			return "", err
		}
		return string(buffer[:size]), nil
	default:
		return "", archiver.ErrFormatNotRecognized
	}
}

type Walker interface {
	Walk(archive string, walkFn archiver.WalkFunc) error
}
