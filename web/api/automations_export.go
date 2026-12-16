package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/automations"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"gorm.io/gorm"
)

// Automations export and import as YAML (Fugu addition), see docs/features/automations.md.

// AutomationImportRequest is the body of POST /api/automations/import.
type AutomationImportRequest struct {
	// YAML is an AutomationList as GET /api/automations/export writes it.
	YAML string `json:"yaml"`
	// DryRun checks everything and reports what would happen without saving.
	DryRun bool `json:"dryRun"`
} //@name AutomationImportRequest

// AutomationImportItem reports what the import did with one automation of the file.
type AutomationImportItem struct {
	Name string `json:"name"`
	// Action is "create", "update" or "unchanged".
	Action string `json:"action"`
	// ID is the stored automation, missing for creates in a dry run.
	ID    uint     `json:"id,omitempty"`
	Notes []string `json:"notes,omitempty"`
} //@name AutomationImportItem

type AutomationImportResult struct {
	DryRun bool                   `json:"dryRun"`
	Items  []AutomationImportItem `json:"items"`
} //@name AutomationImportResult

// @Summary Export automations
// @Description Writes automations as YAML (apiVersion fugu.automations/v1, kind AutomationList). Servers are referenced by id and name, nested automations by name. Without ids every visible automation is exported
// @Produce application/yaml
// @Success 200 {string} string "YAML"
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 404 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param ids query string false "Comma separated automation ids"
// @Param download query bool false "Send as a file download"
// @Router /api/automations/export [get]
// @Security OAuth2Application[automations.view]
func exportAutomations(c *gin.Context) {
	db := middleware.GetDatabase(c)
	user := automationUser(c)
	query, err := visibleAutomationQuery(db, user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}

	var ids []uint
	if raw := strings.TrimSpace(c.Query("ids")); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			id, err := strconv.ParseUint(strings.TrimSpace(part), 10, 32)
			if err != nil || id == 0 {
				response.HandleError(c, automations.ErrInvalid("ids", "must be a comma separated list of automation ids"), http.StatusBadRequest)
				return
			}
			ids = append(ids, uint(id))
		}
	}

	var visible []*models.Automation
	if err = query.Session(&gorm.Session{}).Order("name").Order("id").Find(&visible).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	names := map[uint]string{}
	byID := map[uint]*models.Automation{}
	for _, a := range visible {
		names[a.ID] = a.Name
		byID[a.ID] = a
	}
	list := visible
	if len(ids) > 0 {
		list = make([]*models.Automation, 0, len(ids))
		seen := map[uint]bool{}
		for _, id := range ids {
			a, ok := byID[id]
			if !ok {
				//unknown and invisible automations get the same answer
				c.AbortWithStatus(http.StatusNotFound)
				return
			}
			if !seen[id] {
				seen[id] = true
				list = append(list, a)
			}
		}
	}

	serverNames, err := automationServerNames(db, user, list)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	data, err := automations.ExportAutomations(list, serverNames, names)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	if _, ok := c.GetQuery("download"); ok {
		c.Header("Content-Disposition", `attachment; filename="fugu-automations.yaml"`)
	}
	c.Data(http.StatusOK, "application/yaml; charset=utf-8", data)
}

// automationServerNames returns the names of the target servers the user can see.
func automationServerNames(db *gorm.DB, user *models.User, list []*models.Automation) (map[string]string, error) {
	var ids []string
	for _, a := range list {
		ids = append(ids, a.Targets.Servers...)
	}
	res := map[string]string{}
	if len(ids) == 0 {
		return res, nil
	}
	var servers []models.Server
	if err := db.Select("identifier", "name").Where("identifier IN ?", ids).Find(&servers).Error; err != nil {
		return nil, err
	}
	perms := &automations.DBPermissions{DB: db}
	for _, s := range servers {
		ok, err := perms.HasServerScope(user.ID, s.Identifier, scopes.ScopeServerView)
		if err != nil {
			return nil, err
		}
		if ok {
			res[s.Identifier] = s.Name
		}
	}
	return res, nil
}

// @Summary Import automations
// @Description Creates or updates automations from YAML as the export writes it. Automations are matched by name among the ones the user can see: a match is updated, otherwise one is created. Target servers are matched by id, then by name. Every automation is validated and permission checked like a normal save; one error saves nothing. With dryRun nothing is saved
// @Success 200 {object} AutomationImportResult
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Failure 403 {object} pufferpanel.ErrorResponse
// @Failure 500 {object} pufferpanel.ErrorResponse
// @Param body body AutomationImportRequest true "Import"
// @Router /api/automations/import [post]
// @Security OAuth2Application[automations.edit]
func importAutomations(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, automations.MaxImportSize+(64<<10))
	req := &AutomationImportRequest{}
	if err := c.ShouldBindJSON(req); err != nil {
		response.HandleError(c, automations.ErrInvalid("body", "invalid JSON: "+err.Error()), http.StatusBadRequest)
		return
	}
	list, err := automations.ParseAutomationList([]byte(req.YAML))
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	order, err := list.ImportOrder()
	if response.HandleError(c, err, http.StatusBadRequest) {
		return
	}

	db := middleware.GetDatabase(c)
	user := automationUser(c)
	tx := db.Begin()
	if response.HandleError(c, tx.Error, http.StatusInternalServerError) {
		return
	}
	//checkAutomationReferences reads the database from the context: give it the transaction, so automations
	//created earlier in this import are visible to later ones and a dry run only has to roll back
	c.Set("db", tx)
	done := false
	defer func() {
		c.Set("db", db)
		if !done {
			tx.Rollback()
		}
	}()

	result := AutomationImportResult{DryRun: req.DryRun, Items: make([]AutomationImportItem, len(list.Items))}
	imported := map[string]uint{}
	var saved []uint
	for _, i := range order {
		item, ok := importAutomation(c, tx, user, list, i, imported)
		if !ok {
			return
		}
		result.Items[i] = item
		if item.Action != "unchanged" {
			saved = append(saved, item.ID)
		}
		if req.DryRun && item.Action == "create" {
			result.Items[i].ID = 0
		}
	}

	if req.DryRun {
		c.JSON(http.StatusOK, result)
		return
	}
	if err = tx.Commit().Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	done = true
	for _, id := range saved {
		reloadAutomation(id)
	}
	c.JSON(http.StatusOK, result)
}

// importAutomation resolves, validates and saves item i of the list in tx. It writes the error response and
// returns false on failure.
func importAutomation(c *gin.Context, tx *gorm.DB, user *models.User, list *automations.AutomationList, i int, imported map[string]uint) (AutomationImportItem, bool) {
	item := list.Items[i]
	name := strings.TrimSpace(item.Name)
	res := AutomationImportItem{Name: name}
	prefix := fmt.Sprintf("items[%d]", i)
	query, err := visibleAutomationQuery(tx, user)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return res, false
	}
	perms := &automations.DBPermissions{DB: tx}

	serverIndex := 0
	resolveServer := func(ref automations.ServerRef) (string, error) {
		field := fmt.Sprintf("%s.targets.servers[%d]", prefix, serverIndex)
		serverIndex++
		canSee := func(id string) (bool, error) {
			return perms.HasServerScope(user.ID, id, scopes.ScopeServerView)
		}
		if ref.ID != "" {
			var count int64
			if err := tx.Model(&models.Server{}).Where("identifier = ?", ref.ID).Count(&count).Error; err != nil {
				return "", err
			}
			if count > 0 {
				ok, err := canSee(ref.ID)
				if err != nil {
					return "", err
				}
				if ok {
					return ref.ID, nil
				}
			}
		}
		if ref.Name == "" {
			return "", automations.ErrInvalid(field, "unknown server")
		}
		var candidates []string
		if err := tx.Model(&models.Server{}).Where("name = ?", ref.Name).Pluck("identifier", &candidates).Error; err != nil {
			return "", err
		}
		var found []string
		for _, id := range candidates {
			ok, err := canSee(id)
			if err != nil {
				return "", err
			}
			if ok {
				found = append(found, id)
			}
		}
		switch len(found) {
		case 0:
			return "", automations.ErrInvalid(field, fmt.Sprintf("unknown server %q", ref.Name))
		case 1:
			if ref.ID != "" {
				res.Notes = append(res.Notes, fmt.Sprintf("server %s was not found, used %q (%s) by name", ref.ID, ref.Name, found[0]))
			}
			return found[0], nil
		}
		return "", automations.ErrInvalid(field, fmt.Sprintf("%d servers are named %q, use the id", len(found), ref.Name))
	}
	resolveAutomation := func(ref string) (uint, error) {
		if id, ok := imported[ref]; ok {
			return id, nil
		}
		var ids []uint
		if err := query.Session(&gorm.Session{}).Model(&models.Automation{}).Where("name = ?", ref).Pluck("id", &ids).Error; err != nil {
			return 0, err
		}
		if len(ids) == 1 {
			return ids[0], nil
		}
		if len(ids) == 0 {
			return 0, automations.ErrInvalid(prefix+".steps", fmt.Sprintf("unknown automation %q", ref))
		}
		return 0, automations.ErrInvalid(prefix+".steps", fmt.Sprintf("%d automations are named %q", len(ids), ref))
	}

	a, err := item.ToModel(resolveServer, resolveAutomation)
	if err != nil {
		respondImportError(c, prefix, err)
		return res, false
	}
	if err = automations.Validate(a); err != nil {
		respondImportError(c, prefix, err)
		return res, false
	}
	if !checkAutomationReferences(c, user, a) {
		return res, false
	}
	a.OwnerID = user.ID

	var existing []*models.Automation
	if err = query.Session(&gorm.Session{}).Where("name = ?", name).Order("id").Find(&existing).Error; response.HandleError(c, err, http.StatusInternalServerError) {
		return res, false
	}
	switch len(existing) {
	case 0:
		res.Action = "create"
		if err = tx.Create(a).Error; response.HandleError(c, err, http.StatusInternalServerError) {
			return res, false
		}
	case 1:
		old := existing[0]
		res.ID = old.ID
		if automations.SameDefinition(old, a) {
			res.Action = "unchanged"
			imported[name] = old.ID
			return res, true
		}
		res.Action = "update"
		a.ID, a.CreatedAt = old.ID, old.CreatedAt
		if err = tx.Save(a).Error; response.HandleError(c, err, http.StatusInternalServerError) {
			return res, false
		}
	default:
		response.HandleError(c, automations.ErrInvalid(prefix+".name", fmt.Sprintf("%d automations are named %q, rename them first", len(existing), name)), http.StatusBadRequest)
		return res, false
	}
	res.ID = a.ID
	imported[name] = a.ID
	return res, true
}

// respondImportError answers with a validation error, its field prefixed with the item.
func respondImportError(c *gin.Context, prefix string, err error) {
	var pe *pufferpanel.Error
	if errors.As(err, &pe) && pe.Code == "ErrAutomationInvalid" {
		field, _ := pe.Meta["field"].(string)
		reason, _ := pe.Meta["reason"].(string)
		if !strings.HasPrefix(field, "items[") {
			field = prefix + "." + field
		}
		response.HandleError(c, automations.ErrInvalid(field, reason), http.StatusBadRequest)
		return
	}
	response.HandleError(c, err, http.StatusInternalServerError)
}
