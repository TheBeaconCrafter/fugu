package services

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/logging"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/utils"
	"gorm.io/gorm"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
		repoDb := &models.TemplateRepo{
			ID: repoId,
		}

		err := t.DB.First(repoDb).Error
		if err != nil {
			return nil, err
		}

		path, err := validateRepoOnDisk(repoDb)
		if err != nil {
			return nil, err
		}

		var folderName string
		var exists bool
		folders, err := os.ReadDir(path)
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			if !folder.IsDir() || strings.HasPrefix(folder.Name(), ".") {
				continue
			}

			jsonFolder, err := os.ReadDir(filepath.Join(path, folder.Name()))
			if err != nil {
				return nil, err
			}

			for _, v := range jsonFolder {
				if v.Name() == name+".json" {
					folderName = folder.Name()
					exists = true
					break
				}
			}
		}

		if !exists {
			return nil, pufferpanel.ErrNoTemplate(name)
		}

		templatePath := filepath.Join(path, folderName, name+".json")
		template, err = readTemplateFromDisk(name, templatePath)
		if err != nil {
			return nil, err
		}

		readmePath := filepath.Join(path, folderName, "README.md")
		readme, err := os.ReadFile(readmePath)
		if err != nil {
			logging.Error.Printf("Error reading readme %s: %s", readmePath, err.Error())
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

func (t *Template) AddRepo(repo *models.TemplateRepo) error {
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

	folders, err := os.ReadDir(path)
	if err != nil {
		return nil, err
	}

	for _, folder := range folders {
		if !folder.IsDir() || strings.HasPrefix(folder.Name(), ".") {
			continue
		}

		jsonFolder, err := os.ReadDir(filepath.Join(path, folder.Name()))
		if err != nil {
			return nil, err
		}

		for _, v := range jsonFolder {
			if !strings.HasSuffix(v.Name(), ".json") {
				continue
			}

			if v.Name() == "data.json" {
				continue
			}

			name := strings.TrimSuffix(v.Name(), ".json")
			templatePath := filepath.Join(path, folder.Name(), v.Name())
			template, err := readTemplateFromDisk(name, templatePath)
			if err != nil {
				logging.Error.Printf("Error reading template from %s: %s", templatePath, err.Error())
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

func readTemplateFromDisk(name, path string) (*models.Template, error) {
	file, err := os.Open(path)

	if err != nil {
		return nil, err
	}

	defer utils.Close(file)

	template := &models.Template{
		Name: name,
	}
	err = json.NewDecoder(file).Decode(template)
	return template, err
}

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
