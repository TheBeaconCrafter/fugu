package network

import (
	"embed"
	"encoding/json"
	"fmt"
	"path"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3"
	"gorm.io/gorm"
)

// Built-in blueprint templates: ready-made blueprints the panel offers ("create blueprint from template"). They
// are embedded JSON files in blueprint_templates/ and never hold private names, hosts or secrets; secrets are
// referenced by name ({{ secret "name" }}) and listed in Secrets.

//go:embed blueprint_templates/*.json
var blueprintTemplateFS embed.FS

// ErrBlueprintTemplateNotFound is returned for an unknown template.
var ErrBlueprintTemplateNotFound = pufferpanel.CreateError("blueprint template not found", "ErrNetworkBlueprintTemplateNotFound")

// BlueprintTemplate is a built-in blueprint (GET /api/network/blueprint-templates).
type BlueprintTemplate struct {
	// ID identifies the template in POST /api/network/blueprint-templates/:id.
	ID string `json:"id"`
	// Name is the default name of a blueprint created from it.
	Name        string `json:"name"`
	Display     string `json:"display"`
	Description string `json:"description"`
	// Secrets are the network secrets the template's config references; set them before spinning up.
	Secrets []string `json:"secrets"`
	// Notes are hints for the admin.
	Notes []string            `json:"notes"`
	Spec  BlueprintSpec       `json:"spec"`
	Files []BlueprintFileView `json:"files"`
}

// BlueprintTemplates returns the built-in templates, by id.
func BlueprintTemplates() ([]BlueprintTemplate, error) {
	entries, err := blueprintTemplateFS.ReadDir("blueprint_templates")
	if err != nil {
		return nil, err
	}
	out := []BlueprintTemplate{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		data, err := blueprintTemplateFS.ReadFile(path.Join("blueprint_templates", e.Name()))
		if err != nil {
			return nil, err
		}
		var t BlueprintTemplate
		if err := json.Unmarshal(data, &t); err != nil {
			return nil, fmt.Errorf("blueprint template %s: %w", e.Name(), err)
		}
		if t.Secrets == nil {
			t.Secrets = []string{}
		}
		if t.Notes == nil {
			t.Notes = []string{}
		}
		if t.Files == nil {
			t.Files = []BlueprintFileView{}
		}
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// BlueprintTemplateByID returns one built-in template.
func BlueprintTemplateByID(id string) (*BlueprintTemplate, error) {
	all, err := BlueprintTemplates()
	if err != nil {
		return nil, err
	}
	for i := range all {
		if all[i].ID == id {
			return &all[i], nil
		}
	}
	return nil, ErrBlueprintTemplateNotFound
}

// BlueprintFromTemplateRequest creates a blueprint from a template; empty fields take the template's values.
type BlueprintFromTemplateRequest struct {
	Name    string `json:"name,omitempty"`
	Display string `json:"display,omitempty"`
}

// CreateBlueprintFromTemplate stores a new blueprint from a built-in template and returns it.
func CreateBlueprintFromTemplate(db *gorm.DB, id string, req BlueprintFromTemplateRequest) (*BlueprintView, error) {
	t, err := BlueprintTemplateByID(id)
	if err != nil {
		return nil, err
	}
	v := &BlueprintView{Name: firstNonEmpty(strings.TrimSpace(req.Name), t.Name), Display: firstNonEmpty(req.Display, t.Display),
		Description: t.Description, Spec: t.Spec, Files: append([]BlueprintFileView{}, t.Files...)}
	if err := SaveBlueprint(db, v); err != nil {
		return nil, err
	}
	return GetBlueprint(db, v.Name)
}
