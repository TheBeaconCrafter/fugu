package backup

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/klauspost/compress/gzip"
)

// rawTarHeader builds a ustar header block by hand (tar.Writer refuses sparse headers).
func rawTarHeader(name string, typ byte, size int64) []byte {
	b := make([]byte, 512)
	copy(b[0:100], name)
	copy(b[100:108], fmt.Sprintf("%07o\x00", 0644))
	copy(b[108:116], "0000000\x00")
	copy(b[116:124], "0000000\x00")
	copy(b[124:136], fmt.Sprintf("%011o\x00", size))
	copy(b[136:148], fmt.Sprintf("%011o\x00", time.Now().Unix()))
	b[156] = typ
	copy(b[257:263], "ustar\x00")
	copy(b[263:265], "00")
	copy(b[148:156], "        ")
	sum := 0
	for _, c := range b {
		sum += int(c)
	}
	copy(b[148:156], fmt.Sprintf("%06o\x00 ", sum))
	return b
}

func paxRecord(k, v string) string {
	body := " " + k + "=" + v + "\n"
	n := len(body)
	for {
		s := fmt.Sprintf("%d%s", n, body)
		if len(s) == n {
			return s
		}
		n = len(s)
	}
}

func pad512(b []byte) []byte {
	if r := len(b) % 512; r != 0 {
		b = append(b, make([]byte, 512-r)...)
	}
	return b
}

// TestSparseEntriesRejected: a GNU PAX sparse entry stores a few bytes but claims an
// arbitrary logical size (a tar bomb that costs nothing to make). Fugu never writes
// sparse entries, so they are refused.
func TestSparseEntriesRejected(t *testing.T) {
	const realSize = 1 << 20
	base := t.TempDir()
	target := filepath.Join(base, "target")
	archive := filepath.Join(base, "sparse.tar.gz")

	f, err := os.Create(archive)
	if err != nil {
		t.Fatal(err)
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	now := time.Now().UTC().Truncate(time.Second)
	marker := markerPrefix + "1\n"
	if err := tw.WriteHeader(&tar.Header{Name: MarkerName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(marker)), ModTime: now}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write([]byte(marker))
	if err := tw.Flush(); err != nil {
		t.Fatal(err)
	}
	recs := paxRecord("GNU.sparse.numblocks", "1") + paxRecord("GNU.sparse.map", "0,1") + paxRecord("GNU.sparse.size", fmt.Sprint(realSize))
	var raw []byte
	raw = append(raw, rawTarHeader("PaxHeaders/sparse", tar.TypeXHeader, int64(len(recs)))...)
	raw = append(raw, pad512([]byte(recs))...)
	raw = append(raw, rawTarHeader("path0/sparse", tar.TypeReg, 1)...)
	raw = append(raw, pad512([]byte("x"))...)
	if _, err := gz.Write(raw); err != nil {
		t.Fatal(err)
	}
	logical := append([]byte("x"), make([]byte, realSize-1)...)
	sum := sha256.Sum256(logical)
	m := &Manifest{FormatVersion: FormatVersion, CreatedAt: now, SourceProduct: ProductFugu,
		Components: genericDir(target),
		Entries:    []Entry{{Path: "path0/sparse", Type: TypeFile, Mode: 0644, Size: realSize, SHA256: hex.EncodeToString(sum[:]), ModTime: now}}}
	body, _ := json.Marshal(m)
	if err := tw.WriteHeader(&tar.Header{Name: ManifestName, Typeflag: tar.TypeReg, Mode: 0644, Size: int64(len(body)), ModTime: now}); err != nil {
		t.Fatal(err)
	}
	_, _ = tw.Write(body)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()

	// sanity: the reader really presents it as a sparse regular file of the logical size
	a, err := openArchive(archive)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = a.tr.Next()
	hdr, err := a.tr.Next()
	if err != nil || hdr.Typeflag != tar.TypeReg || hdr.Size != realSize {
		t.Fatalf("fixture is not a sparse entry: %+v %v", hdr, err)
	}
	_ = a.Close()

	if _, err := Verify(archive); !errors.Is(err, ErrInvalidArchive) || !bytes.Contains([]byte(err.Error()), []byte("sparse")) {
		t.Fatalf("expected sparse entry to be rejected, got %v", err)
	}
	if _, err := Restore(RestoreOptions{Archive: archive}); err == nil {
		t.Fatal("restore accepted a sparse entry")
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatal("restore wrote to the target")
	}
}
