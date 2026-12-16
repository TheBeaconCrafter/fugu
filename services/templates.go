package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
)

var existingPaths = make(map[uint]repoCache)
var pathLock sync.Mutex

type Template struct {
	DB *gorm.DB
}

type repoCache struct {
	LastRefreshed time.Time
	Path          string
}

var localRepo = &models.TemplateRepo{
	ID:      0,
	Name:    "Local",
	IsLocal: true,
}

func (*Template) GetLocalRepoId() uint {
	return localRepo.ID
}

func (t *Template) GetRepos() ([]*models.TemplateRepo, error) {
	var repos []*models.TemplateRepo
	err := t.DB.Find(&repos).Error

	//return list from the db, and add local
	return append(repos, localRepo), err
}

func (t *Template) GetAllFromRepo(repoId uint) ([]*models.Template, error) {
	var templates []*models.Template
	var err error

	if repoId == localRepo.ID {
		//read the raw rows so one template that no longer decodes doesn't fail the whole list
		//(models.Template decodes its JSON in AfterFind, which would fail the whole Find)
		var rows []struct {
			Name     string
			RawValue string
		}
		err = t.DB.Model(&models.Template{}).Select("name", "raw_value").Find(&rows).Error
		if err != nil {
			return nil, err
		}

		//because we don't want to return a ton of data, we'll only return a few select fields
		templates = make([]*models.Template, len(rows))

		for k, v := range rows {
			var server pufferpanel.Server
			if err := json.NewDecoder(strings.NewReader(v.RawValue)).Decode(&server); err != nil {
				logging.Error.Printf("Error reading local template %s: %s", v.Name, err.Error())
				templates[k] = &models.Template{Name: v.Name, Server: pufferpanel.Server{Display: v.Name}}
				continue
			}
			templates[k] = &models.Template{
				Name: v.Name,
				Server: pufferpanel.Server{
					Display:               server.Display,
					Type:                  server.Type,
					Environment:           server.Environment,
					SupportedEnvironments: server.SupportedEnvironments,
					Requirements:          server.Requirements,
				},
			}
		}
	} else {
		repoDb := &models.TemplateRepo{
			ID: repoId,
		}

		err = t.DB.First(repoDb).Error
		if err != nil {
			return nil, err
		}

		path, err := validateRepoOnDisk(repoDb)
		if err != nil {
			return nil, err
		}

		templates, err = getRepoTemplateSummaries(repoId, path)
		if err != nil {
			return nil, err
		}
	}

	return templates, err
}

func (t *Template) Get(repoId uint, name string) (*models.Template, error) {
	template := &models.Template{
		Name: name,
	}
	if repoId == localRepo.ID {
		err := t.DB.First(template).Error
		if err != nil {
			return nil, err
		}
	} else {
		if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
			return nil, pufferpanel.ErrNoTemplate(name)
		}
		repoDb := &models.TemplateRepo{
			ID: repoId,
		}

		err := t.DB.First(repoDb).Error
		if err != nil {
			return nil, err
		}

		repoPath, err := validateRepoOnDisk(repoDb)
		if err != nil {
			return nil, err
		}

		template, err = readTemplateFromRepo(repoPath, name)
		if err != nil {
			return nil, err
		}
	}

	return template, nil
}

func readTemplateFromRepo(repoPath, name string) (*models.Template, error) {
	if name == "" || strings.ContainsAny(name, "/\\\x00") || name == "." || name == ".." {
		return nil, pufferpanel.ErrNoTemplate(name)
	}
	root, err := os.OpenRoot(repoPath)
	if err != nil {
		return nil, err
	}
	defer utils.Close(root)

	var folderName string
	var exists bool
	folders, err := os.ReadDir(repoPath)
	if err != nil {
		return nil, err
	}
	for _, folder := range folders {
		if folder.Type()&os.ModeSymlink != 0 || !folder.IsDir() || strings.HasPrefix(folder.Name(), ".") {
			continue
		}

		sub, err := root.Open(folder.Name())
		if err != nil {
			continue
		}
		jsonFolder, rerr := sub.ReadDir(0)
		_ = sub.Close()
		if rerr != nil {
			continue
		}

		for _, v := range jsonFolder {
			if v.Name() == name+".json" {
				folderName = folder.Name()
				exists = true
				break
			}
		}
		if exists {
			break
		}
	}

	if !exists {
		return nil, pufferpanel.ErrNoTemplate(name)
	}

	templateRel := filepath.Join(folderName, name+".json")
	template, err := readTemplateFromRoot(root, name, templateRel)
	if err != nil {
		return nil, err
	}

	readmeRel := filepath.Join(folderName, "README.md")
	if rf, rerr := root.Open(readmeRel); rerr != nil {
		if !os.IsNotExist(rerr) {
			logging.Error.Printf("Error reading readme %s: %s", readmeRel, rerr.Error())
		}
	} else {
		readme, rerr := io.ReadAll(io.LimitReader(rf, utils.Data1MB))
		_ = rf.Close()
		if rerr != nil {
			logging.Error.Printf("Error reading readme %s: %s", readmeRel, rerr.Error())
		} else {
			template.Readme = string(readme)
		}
	}
	return template, nil
}

func (t *Template) Save(template *models.Template) error {
	return t.DB.Save(template).Error
}

func (t *Template) Delete(name string) error {
	model := &models.Template{
		Name: name,
	}

	res := t.DB.Delete(model)
	if res.Error != nil {
		return res.Error
	} else if res.RowsAffected == 0 {
		return gorm.ErrRecordNotFound
	}

	return nil
}

// ValidateTemplateRepo checks that a template repository URL uses http(s), carries no embedded
// credentials, does not point at link-local/metadata IP addresses, and has a safe branch name.
func ValidateTemplateRepo(repo *models.TemplateRepo) error {
	rawURL := strings.TrimSpace(repo.Url)
	u, err := url.Parse(rawURL)
	if err != nil || rawURL == "" {
		return pufferpanel.ErrFieldNotValid("url")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return pufferpanel.ErrFieldNotValid("url")
	}
	host := u.Hostname()
	if host == "" || u.User != nil {
		return pufferpanel.ErrFieldNotValid("url")
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		addr = addr.Unmap()
		if addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() || addr.IsUnspecified() ||
			addr == netip.MustParseAddr("fd00:ec2::254") || addr == netip.MustParseAddr("100.100.100.200") {
			return pufferpanel.ErrFieldNotValid("url")
		}
	}
	if repo.Branch != "" {
		if strings.HasPrefix(repo.Branch, "-") || strings.Contains(repo.Branch, "..") || strings.ContainsAny(repo.Branch, "\\\x00 \t\r\n") {
			return pufferpanel.ErrFieldNotValid("branch")
		}
	}
	repo.Url = rawURL
	return nil
}

func (t *Template) AddRepo(repo *models.TemplateRepo) error {
	if err := ValidateTemplateRepo(repo); err != nil {
		return err
	}
	existing, err := t.GetRepos()
	if err != nil {
		return err
	}
	for _, v := range existing {
		if v.Name == repo.Name {
			return pufferpanel.ErrRepoExists
		}
	}
	return t.DB.Save(repo).Error
}

func (t *Template) DeleteRepo(id uint) error {
	return t.DB.Where(&models.TemplateRepo{ID: id}).Delete(&models.TemplateRepo{ID: id}).Error
}

// repoTemplateSummaries is the parsed template list of a repo checkout, valid as long as the checkout was not
// refreshed since.
type repoTemplateSummaries struct {
	path      string
	refreshed time.Time
	templates []*models.Template
}

var repoSummaries = make(map[uint]repoTemplateSummaries)
var repoSummariesLock sync.Mutex

// getRepoTemplateSummaries returns the template list of a repo checked out at path. Parsing every template of a
// repo is expensive (the community repo has hundreds), so the result is cached until validateRepoOnDisk pulls or
// re-clones the repo. The returned slice is a copy and may be modified by the caller.
func getRepoTemplateSummaries(repoId uint, path string) ([]*models.Template, error) {
	pathLock.Lock()
	refreshed := existingPaths[repoId].LastRefreshed
	pathLock.Unlock()

	repoSummariesLock.Lock()
	cached, exists := repoSummaries[repoId]
	repoSummariesLock.Unlock()

	if !exists || cached.path != path || !cached.refreshed.Equal(refreshed) || refreshed.IsZero() {
		templates, err := readTemplateSummaries(path)
		if err != nil {
			return nil, err
		}
		cached = repoTemplateSummaries{path: path, refreshed: refreshed, templates: templates}
		if !refreshed.IsZero() {
			repoSummariesLock.Lock()
			repoSummaries[repoId] = cached
			repoSummariesLock.Unlock()
		}
	}

	if len(cached.templates) == 0 {
		//keep returning nil (JSON null) for an empty repo like before
		return nil, nil
	}

	result := make([]*models.Template, len(cached.templates))
	for k, v := range cached.templates {
		c := *v
		result[k] = &c
	}
	return result, nil
}

// readTemplateSummaries reads every template of a repo checkout and returns only the fields needed for listing.
func readTemplateSummaries(path string) ([]*models.Template, error) {
	var templates []*models.Template

	root, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer utils.Close(root)

	folders, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	for _, folder := range folders {
		if folder.Type()&os.ModeSymlink != 0 || !folder.IsDir() || strings.HasPrefix(folder.Name(), ".") {
			continue
		}

		sub, err := root.Open(folder.Name())
		if err != nil {
			continue
		}
		jsonFolder, err := sub.ReadDir(0)
		_ = sub.Close()
		if err != nil {
			continue
		}

		for _, v := range jsonFolder {
			if !strings.HasSuffix(v.Name(), ".json") {
				continue
			}

			if v.Name() == "data.json" {
				continue
			}

			name := strings.TrimSuffix(v.Name(), ".json")
			templateRel := filepath.Join(folder.Name(), v.Name())
			template, err := readTemplateFromRoot(root, name, templateRel)
			if err != nil {
				logging.Error.Printf("Error reading template from %s: %s", templateRel, err.Error())
				continue
			}

			templates = append(templates, &models.Template{
				Name: name,
				Server: pufferpanel.Server{
					Display:               template.Server.Display,
					Type:                  template.Server.Type,
					Environment:           template.Server.Environment,
					SupportedEnvironments: template.Server.SupportedEnvironments,
					Requirements:          template.Server.Requirements,
				},
			})
		}
	}

	return templates, nil
}

func readTemplateFromRoot(root *os.Root, name, relPath string) (*models.Template, error) {
	file, err := root.Open(relPath)
	if err != nil {
		return nil, err
	}
	defer utils.Close(file)

	template := &models.Template{
		Name: name,
	}
	err = json.NewDecoder(io.LimitReader(file, 4*utils.Data1MB)).Decode(template)
	return template, err
}

// validateRepoOnDisk clones or refreshes a repo. It does not re-run ValidateTemplateRepo:
// repos added before that check existed (ssh or local path URLs) must keep loading.
func validateRepoOnDisk(repo *models.TemplateRepo) (string, error) {
	//temp locations!!!
	pathLock.Lock()
	defer pathLock.Unlock()

	if cache, exists := existingPaths[repo.ID]; exists {
		if cache.LastRefreshed.Add(time.Minute * 5).After(time.Now()) {
			return cache.Path, nil
		}

		logging.Debug.Printf("Updating local git repo for %s: %s", repo.Name, cache)

		r, err := git.PlainOpen(cache.Path)
		if err != nil {
			return "", err
		}

		w, err := r.Worktree()
		if err != nil {
			return "", err
		}

		err = w.Pull(&git.PullOptions{
			SingleBranch:  true,
			ReferenceName: plumbing.ReferenceName("refs/heads/" + repo.Branch),
			RemoteName:    "origin"},
		)
		if err != nil && !errors.Is(err, git.NoErrAlreadyUpToDate) {
			return "", err
		}

		existingPaths[repo.ID] = repoCache{
			LastRefreshed: time.Now(),
			Path:          cache.Path,
		}
	} else {
		path := filepath.Join(config.CacheFolder.Value(), "template-repos", fmt.Sprintf("%d", repo.ID))

		//if the directory already exists, we may need to nuke it
		fi, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) {
			return "", err
		} else if fi != nil {
			_ = os.RemoveAll(path)
		}

		err = os.MkdirAll(path, 0755)
		if err != nil && !os.IsExist(err) {
			return "", err
		}

		logging.Debug.Printf("Checking out repo %s: %s", repo.Name, path)
		_, err = git.PlainClone(path, false, &git.CloneOptions{
			URL:           repo.Url,
			SingleBranch:  true,
			ReferenceName: plumbing.ReferenceName("refs/heads/" + repo.Branch),
		})
		if err != nil {
			return "", err
		}

		existingPaths[repo.ID] = repoCache{
			LastRefreshed: time.Now(),
			Path:          path,
		}
	}

	return existingPaths[repo.ID].Path, nil
}
