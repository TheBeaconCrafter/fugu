package api

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3"
	"github.com/pufferpanel/pufferpanel/v3/middleware"
	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/response"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"github.com/spf13/cast"
)

func registerAudit(g *gin.RouterGroup) {
	g.Handle("GET", "", middleware.RequiresPermission(scopes.ScopeAuditView), searchAudit)
	g.Handle("OPTIONS", "", response.CreateOptions("GET"))

	g.Handle("GET", "/actions", middleware.RequiresPermission(scopes.ScopeAuditView), listAuditActions)
	g.Handle("OPTIONS", "/actions", response.CreateOptions("GET"))
}

// AuditSearch holds the query parameters of GET /api/audit.
type AuditSearch struct {
	Actor      string `form:"actor"`
	Action     string `form:"action"`
	TargetType string `form:"targetType"`
	TargetId   string `form:"targetId"`
	Ip         string `form:"ip"`
	Success    string `form:"success"`
	Since      string `form:"since"`
	Until      string `form:"until"`
	Order      string `form:"order"`
	PageLimit  uint   `form:"limit"`
	Page       uint   `form:"page"`
} //@name AuditSearch

type AuditSearchResponse struct {
	Entries []*models.AuditLogView `json:"entries"`
	*pufferpanel.Metadata
} //@name AuditSearchResponse

// @Summary Search the audit log
// @Description Newest first by default. Filters: actor (user ID), action (exact, or prefix with trailing *, e.g. user.*), targetType, targetId, ip, success, since/until (RFC 3339).
// @Success 200 {object} AuditSearchResponse
// @Failure 400 {object} pufferpanel.ErrorResponse
// @Param query query AuditSearch false "Filters"
// @Router /api/audit [get]
// @Security OAuth2Application[audit.view]
func searchAudit(c *gin.Context) {
	search := &AuditSearch{}
	if err := c.ShouldBindQuery(search); err != nil {
		response.HandleError(c, pufferpanel.ErrInvalidField("query"), http.StatusBadRequest)
		return
	}

	filter := services.AuditFilter{
		Action:     search.Action,
		TargetType: search.TargetType,
		TargetId:   search.TargetId,
		Ip:         search.Ip,
	}
	var err error
	if search.Actor != "" {
		id, err := cast.ToUintE(search.Actor)
		if err != nil {
			response.HandleError(c, pufferpanel.ErrInvalidField("actor"), http.StatusBadRequest)
			return
		}
		filter.ActorId = &id
	}
	if filter.Success, err = parseBoolParam("success", search.Success); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.Since, err = parseTimeParam("since", search.Since); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.Until, err = parseTimeParam("until", search.Until); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	if filter.Desc, err = parseOrder(search.Order, true); response.HandleError(c, err, http.StatusBadRequest) {
		return
	}
	filter.Page, filter.PageSize = clampPage(search.Page, search.PageLimit)

	entries, total, err := (&services.Audit{DB: middleware.GetDatabase(c)}).Search(filter)
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, &AuditSearchResponse{
		Entries: entries,
		Metadata: &pufferpanel.Metadata{Paging: &pufferpanel.Paging{
			Page:    filter.Page,
			Size:    filter.PageSize,
			MaxSize: MaxPageSize,
			Total:   total,
		}},
	})
}

// @Summary List recorded audit actions
// @Description Distinct action names present in the log, for filter dropdowns.
// @Success 200 {array} string
// @Router /api/audit/actions [get]
// @Security OAuth2Application[audit.view]
func listAuditActions(c *gin.Context) {
	actions, err := (&services.Audit{DB: middleware.GetDatabase(c)}).Actions()
	if response.HandleError(c, err, http.StatusInternalServerError) {
		return
	}
	c.JSON(http.StatusOK, actions)
}
