package network

import (
	"context"
	"crypto/md5"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"gorm.io/gorm"
)

// Artifact kinds.
const (
	ArtifactSoftware = "software"
	ArtifactPlugin   = "plugin"
	ArtifactMod      = "mod"
	ArtifactOther    = "other"
)

var (
	ErrArtifactNotFound   = pufferpanel.CreateError("artifact not found", "ErrNetworkArtifactNotFound")
	ErrArtifactTooLarge   = pufferpanel.CreateError("the jar is larger than the artifact cache", "ErrNetworkArtifactTooLarge")
	ErrNotAJar            = pufferpanel.CreateError("the file is not a jar", "ErrNetworkNotAJar")
	ErrChecksumMismatch   = pufferpanel.CreateError("the download does not match its checksum", "ErrNetworkChecksumMismatch")
	ErrUnsupportedURL     = pufferpanel.CreateError("only http and https downloads are supported", "ErrNetworkUnsupportedURL")
	reSHA256              = regexp.MustCompile(`^[0-9a-f]{64}$`)
	artifactDownloadMutex sync.Map
)

// ArtifactMeta describes where an artifact came from.
type ArtifactMeta struct {
	Name      string
	Version   string
	Source    string
	SourceRef string
	FileName  string
}

// ArtifactView is an artifact as the API returns it.
type ArtifactView struct {
	SHA256     string    `json:"sha256"`
	Kind       string    `json:"kind"`
	Name       string    `json:"name"`
	Version    string    `json:"version"`
	Source     string    `json:"source"`
	SourceRef  string    `json:"sourceRef"`
	FileName   string    `json:"fileName"`
	Size       int64     `json:"size"`
	Descriptor *JarInfo  `json:"descriptor,omitempty"`
	CreatedAt  time.Time `json:"createdAt"`
	LastUsedAt time.Time `json:"lastUsedAt"`
}

// ArtifactViewOf turns an artifact row into its view.
func ArtifactViewOf(a *models.NetworkArtifact) ArtifactView {
	v := ArtifactView{SHA256: a.SHA256, Kind: a.Kind, Name: a.Name, Version: a.Version, Source: a.Source, SourceRef: a.SourceRef,
		FileName: a.FileName, Size: a.Size, CreatedAt: a.CreatedAt, LastUsedAt: a.LastUsedAt}
	if a.RawDescriptor != "" {
		info := &JarInfo{}
		if json.Unmarshal([]byte(a.RawDescriptor), info) == nil {
			v.Descriptor = info
		}
	}
	return v
}

// ArtifactStore is the panel's jar cache: <Dir>/<sha256>.jar plus a network_artifacts row each.
type ArtifactStore struct {
	DB *gorm.DB
	// Dir holds the jars.
	Dir string
	// MaxBytes caps the cache (and the size of one jar); the least recently used jars are evicted beyond it.
	MaxBytes int64
	Client   *http.Client
	Now      Clock
}

// DefaultArtifactStore uses panel.network.artifactsFolder and panel.network.artifactCacheMB.
var DefaultArtifactStore = func(db *gorm.DB) *ArtifactStore {
	return &ArtifactStore{DB: db, Dir: config.NetworkArtifactsFolder.Value(), MaxBytes: int64(config.NetworkArtifactCacheMB.Value()) << 20}
}

func (s *ArtifactStore) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *ArtifactStore) client() *http.Client {
	if s.Client != nil {
		return s.Client
	}
	return &http.Client{Timeout: 15 * time.Minute}
}

// Path is the file of an artifact.
func (s *ArtifactStore) Path(sha string) string {
	return filepath.Join(s.Dir, sha+".jar")
}

// Get returns an artifact row.
func (s *ArtifactStore) Get(sha string) (*models.NetworkArtifact, error) {
	sha = strings.ToLower(sha)
	if !reSHA256.MatchString(sha) {
		return nil, ErrArtifactNotFound
	}
	var a models.NetworkArtifact
	if err := s.DB.Where("sha256 = ?", sha).Limit(1).Find(&a).Error; err != nil {
		return nil, err
	}
	if a.SHA256 == "" {
		return nil, ErrArtifactNotFound
	}
	if _, err := os.Stat(s.Path(sha)); err != nil {
		return nil, ErrArtifactNotFound
	}
	return &a, nil
}

// Open opens an artifact's jar and marks it used.
func (s *ArtifactStore) Open(sha string) (*os.File, int64, error) {
	a, err := s.Get(sha)
	if err != nil {
		return nil, 0, err
	}
	f, err := os.Open(s.Path(a.SHA256))
	if err != nil {
		return nil, 0, ErrArtifactNotFound
	}
	s.DB.Model(a).Update("last_used_at", s.now())
	return f, a.Size, nil
}

// Info returns the inspected jar of an artifact.
func (s *ArtifactStore) Info(sha string) (*models.NetworkArtifact, *JarInfo, error) {
	a, err := s.Get(sha)
	if err != nil {
		return nil, nil, err
	}
	v := ArtifactViewOf(a)
	if v.Descriptor == nil {
		v.Descriptor = &JarInfo{}
	}
	return a, v.Descriptor, nil
}

// List returns every artifact, newest first.
func (s *ArtifactStore) List() ([]models.NetworkArtifact, error) {
	var out []models.NetworkArtifact
	err := s.DB.Order("created_at DESC").Find(&out).Error
	return out, err
}

// Delete removes an artifact.
func (s *ArtifactStore) Delete(sha string) error {
	sha = strings.ToLower(sha)
	if !reSHA256.MatchString(sha) {
		return ErrArtifactNotFound
	}
	res := s.DB.Where("sha256 = ?", sha).Delete(&models.NetworkArtifact{})
	if res.Error != nil {
		return res.Error
	}
	err := os.Remove(s.Path(sha))
	if res.RowsAffected == 0 && os.IsNotExist(err) {
		return ErrArtifactNotFound
	}
	return nil
}

func newHash(algo string) hash.Hash {
	switch algo {
	case "sha512":
		return sha512.New()
	case "sha1":
		return sha1.New()
	case "md5":
		return md5.New()
	}
	return sha256.New()
}

// matches reports whether the cached jar sha has the given sha512, sha1 and md5 (sha256 is its name).
func (s *ArtifactStore) matches(sha string, sums Checksums) bool {
	want := map[string]string{"sha512": sums.SHA512, "sha1": sums.SHA1, "md5": sums.MD5}
	hashes := map[string]hash.Hash{}
	var writers []io.Writer
	for algo, sum := range want {
		if sum != "" {
			hashes[algo] = newHash(algo)
			writers = append(writers, hashes[algo])
		}
	}
	if len(writers) == 0 {
		return true
	}
	f, _, err := s.Open(sha)
	if err != nil {
		return false
	}
	defer f.Close()
	if _, err := io.Copy(io.MultiWriter(writers...), f); err != nil {
		return false
	}
	for algo, h := range hashes {
		if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), strings.TrimSpace(want[algo])) {
			return false
		}
	}
	return true
}

// Put stores a jar from r, verifying the given checksums, and returns its row. The jar is inspected to tell
// software from plugins.
func (s *ArtifactStore) Put(r io.Reader, meta ArtifactMeta, sums Checksums) (*models.NetworkArtifact, error) {
	if err := os.MkdirAll(s.Dir, 0750); err != nil {
		return nil, err
	}
	tmp, err := os.CreateTemp(s.Dir, ".upload-*")
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = tmp.Close()
		_ = os.Remove(tmp.Name())
	}()
	want := map[string]string{"sha256": sums.SHA256, "sha512": sums.SHA512, "sha1": sums.SHA1, "md5": sums.MD5}
	hashes := map[string]hash.Hash{"sha256": sha256.New()}
	writers := []io.Writer{tmp, hashes["sha256"]}
	for algo, sum := range want {
		if sum != "" && algo != "sha256" {
			hashes[algo] = newHash(algo)
			writers = append(writers, hashes[algo])
		}
	}
	max := s.MaxBytes
	if max <= 0 {
		max = 2 << 30
	}
	n, err := io.Copy(io.MultiWriter(writers...), io.LimitReader(r, max+1))
	if err != nil {
		return nil, err
	}
	if n > max {
		return nil, ErrArtifactTooLarge
	}
	for algo, sum := range want {
		if sum != "" && !strings.EqualFold(hex.EncodeToString(hashes[algo].Sum(nil)), strings.TrimSpace(sum)) {
			return nil, pufferpanel.CreateError(fmt.Sprintf("%s (%s)", ErrChecksumMismatch.Message, algo), ErrChecksumMismatch.Code)
		}
	}
	sha := hex.EncodeToString(hashes["sha256"].Sum(nil))
	if err = tmp.Close(); err != nil {
		return nil, err
	}
	jar, err := openLocalJar(tmp.Name())
	if err != nil {
		return nil, ErrNotAJar
	}
	info := inspectJar(jar.Reader)
	jar.Close()
	if err = os.Rename(tmp.Name(), s.Path(sha)); err != nil {
		return nil, err
	}

	kind, name, version := ArtifactOther, meta.Name, meta.Version
	switch {
	case info.Software != "":
		kind = ArtifactSoftware
		name = firstNonEmpty(name, info.Software)
		version = firstNonEmpty(version, info.Version)
	case len(info.Plugins) > 0:
		kind = ArtifactPlugin
		if modLoaders[info.Plugins[0].Platform] {
			kind = ArtifactMod
		}
		name = firstNonEmpty(name, info.Plugins[0].Name)
		version = firstNonEmpty(version, info.Plugins[0].Version)
	}
	raw, _ := json.Marshal(info)
	now := s.now()
	fileName := path.Base(strings.ReplaceAll(meta.FileName, "\\", "/"))
	if fileName == "." || fileName == "/" || fileName == "" {
		fileName = sha[:12] + ".jar"
	}
	a := &models.NetworkArtifact{SHA256: sha, Kind: kind, Name: truncate(name, 200), Version: truncate(version, 100), Source: truncate(meta.Source, 40),
		SourceRef: truncate(meta.SourceRef, 1000), FileName: truncate(fileName, 255), Size: n, RawDescriptor: string(raw), CreatedAt: now, LastUsedAt: now}
	var existing models.NetworkArtifact
	if s.DB.Where("sha256 = ?", sha).Limit(1).Find(&existing).Error == nil && existing.SHA256 != "" {
		a.CreatedAt = existing.CreatedAt
		err = s.DB.Model(&existing).Updates(map[string]any{"kind": a.Kind, "name": a.Name, "version": a.Version, "source": a.Source,
			"source_ref": a.SourceRef, "file_name": a.FileName, "size": a.Size, "descriptor": a.RawDescriptor, "last_used_at": now}).Error
	} else {
		err = s.DB.Create(a).Error
	}
	if err != nil {
		return nil, err
	}
	s.evict(sha)
	return a, nil
}

// evict removes the least recently used artifacts until the cache fits MaxBytes (never keep).
func (s *ArtifactStore) evict(keep string) {
	if s.MaxBytes <= 0 {
		return
	}
	var all []models.NetworkArtifact
	if s.DB.Order("last_used_at").Find(&all).Error != nil {
		return
	}
	var total int64
	for _, a := range all {
		total += a.Size
	}
	for _, a := range all {
		if total <= s.MaxBytes {
			return
		}
		if a.SHA256 == keep {
			continue
		}
		if s.Delete(a.SHA256) == nil {
			total -= a.Size
		}
	}
}

// Fetch downloads a URL into the cache (reusing a cached jar when the sha256 is known), verified with sums.
func (s *ArtifactStore) Fetch(ctx context.Context, rawURL string, meta ArtifactMeta, sums Checksums) (*models.NetworkArtifact, error) {
	if sums.SHA256 != "" {
		if a, err := s.Get(sums.SHA256); err == nil {
			s.DB.Model(a).Update("last_used_at", s.now())
			return a, nil
		}
	}
	u, err := url.Parse(rawURL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, ErrUnsupportedURL
	}
	lock, _ := artifactDownloadMutex.LoadOrStore(rawURL, &sync.Mutex{})
	lock.(*sync.Mutex).Lock()
	defer lock.(*sync.Mutex).Unlock()
	// a concurrent fetch may have stored it meanwhile
	var done models.NetworkArtifact
	// the same URL fetched before: catalogs without a sha256 (Modrinth gives sha512 and sha1) are checked against
	// the cached file instead of downloading the jar again on every plan
	if s.DB.Where("source_ref = ?", rawURL).Limit(1).Find(&done).Error == nil && done.SHA256 != "" &&
		(sums.SHA256 == "" || strings.EqualFold(sums.SHA256, done.SHA256)) {
		if a, err := s.Get(done.SHA256); err == nil && s.matches(a.SHA256, sums) {
			s.DB.Model(a).Update("last_used_at", s.now())
			return a, nil
		}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", CatalogUserAgent())
	res, err := s.client().Do(req)
	if err != nil {
		return nil, pufferpanel.CreateError(fmt.Sprintf("downloading %s: %v", u.Host, err), ErrCatalogUpstream.Code)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, pufferpanel.CreateError(fmt.Sprintf("downloading from %s: HTTP %d", u.Host, res.StatusCode), ErrCatalogUpstream.Code)
	}
	if meta.FileName == "" {
		meta.FileName = path.Base(u.Path)
	}
	if meta.SourceRef == "" {
		meta.SourceRef = rawURL
	}
	return s.Put(res.Body, meta, sums)
}

// FetchBuild downloads a software build into the cache.
func (s *ArtifactStore) FetchBuild(ctx context.Context, b *CatalogBuild) (*models.NetworkArtifact, error) {
	return s.Fetch(ctx, b.URL, ArtifactMeta{Name: b.Type, Version: b.Version, Source: b.Type, SourceRef: b.URL, FileName: b.FileName}, b.Checksums)
}

// FetchPluginVersion downloads a plugin version into the cache.
func (s *ArtifactStore) FetchPluginVersion(ctx context.Context, v *CatalogPluginVersion) (*models.NetworkArtifact, error) {
	return s.Fetch(ctx, v.URL, ArtifactMeta{Version: v.Version, Source: v.Source, SourceRef: v.URL, FileName: v.FileName}, v.Checksums)
}

// IsArtifactError reports whether err is one of the artifact store's errors with code.
func IsArtifactError(err error, code *pufferpanel.Error) bool {
	var perr *pufferpanel.Error
	return errors.As(err, &perr) && perr.Code == code.Code
}
