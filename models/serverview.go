package models

import (
	"github.com/pufferpanel/pufferpanel/v3"
	"gopkg.in/go-playground/validator.v9"
	"net/url"
	"regexp"
	"strings"
	"time"
)

type ServerView struct {
	Identifier   string           `json:"id,omitempty"`
	Name         string           `json:"name,omitempty"`
	NodeId       uint             `json:"nodeId,omitempty"`
	Node         *NodeView        `json:"node,omitempty"`
	Data         interface{}      `json:"data,omitempty"`
	Users        []ServerUserView `json:"users,omitempty"`
	IP           string           `json:"ip,omitempty"`
	Port         uint16           `json:"port,omitempty"`
	Type         string           `json:"type"`
	Icon         string           `json:"icon,omitempty"`
	CanGetStatus bool             `json:"canGetStatus,omitempty"`

	//Fugu identity additions, all read-only here and absent when unset.
	//Slug is the server's optional unique, URL-safe secondary identifier.
	Slug string `json:"slug,omitempty"`
	//BannerUrl and IconUrl point at the custom images, with a content hash as cache buster.
	BannerUrl string `json:"bannerUrl,omitempty"`
	IconUrl   string `json:"iconUrl,omitempty"`
	//DefaultBannerUrl is the bundled hero picture for the server's template icon, used when there is no custom
	//banner. Not every icon has a bundled picture, so a UI should handle it failing to load.
	DefaultBannerUrl string `json:"defaultBannerUrl,omitempty"`
	//Temporary is set for temporary servers the Minecraft network screen tears down automatically.
	Temporary *ServerTemporaryView `json:"temporary,omitempty"`
} //@name ServerInfo

// ServerTemporaryView says when a temporary server is torn down (Fugu addition, same fields as the network
// screen's temporary state).
type ServerTemporaryView struct {
	//ExpiresAt is the end of the server's lifetime (unset: only the empty timeout applies).
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	//EmptyMinutes tears the server down after it had no players for this long (0: off).
	EmptyMinutes int `json:"emptyMinutes,omitempty"`
	//Paused is true while the teardown is cancelled.
	Paused bool `json:"paused,omitempty"`
} //@name ServerTemporary

type ServerUserView struct {
	Username string   `json:"username"`
	Scopes   []string `json:"scopes"`
} //@name ServerUser

func FromServer(server *Server) *ServerView {
	model := &ServerView{
		Name:       server.Name,
		Identifier: server.Identifier,
		NodeId:     server.NodeID,
		IP:         server.IP,
		Port:       server.Port,
		Type:       server.Type,
		Icon:       server.Icon,
		Node:       FromNode(&server.Node),
	}

	if server.Slug != nil {
		model.Slug = *server.Slug
	}
	model.BannerUrl = ServerImageUrl(server.Identifier, "banner", server.BannerImage)
	model.IconUrl = ServerImageUrl(server.Identifier, "icon", server.IconImage)
	if heroNamePattern.MatchString(server.Icon) {
		model.DefaultBannerUrl = "/img/heros/" + server.Icon + ".jpg"
	}

	return model
}

var heroNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ServerImageUrl is the API path a custom server image is served from, with the content hash of the stored file
// (the part of the file name between the first "-" and the extension) as cache buster. Empty when there is no image.
func ServerImageUrl(serverId, kind, storedName string) string {
	if storedName == "" {
		return ""
	}
	version := storedName
	if dash := strings.IndexByte(version, '-'); dash >= 0 {
		version = version[dash+1:]
	}
	if dot := strings.LastIndexByte(version, '.'); dot >= 0 {
		version = version[:dot]
	}
	return "/api/servers/" + url.PathEscape(serverId) + "/" + kind + "?v=" + url.QueryEscape(version)
}

func FromServers(servers []*Server) []*ServerView {
	result := make([]*ServerView, len(servers))

	for k, v := range servers {
		result[k] = FromServer(v)
	}

	return result
}

func (s *ServerView) Valid(allowEmpty bool) error {
	validate := validator.New()

	if !allowEmpty && validate.Var(s.Name, "required") != nil {
		return pufferpanel.ErrFieldRequired("name")
	}

	if !allowEmpty && validate.Var(s.Type, "required") != nil {
		return pufferpanel.ErrFieldRequired("type")
	}

	if validate.Var(s.Name, "omitempty,printascii") != nil {
		return pufferpanel.ErrFieldMustBePrintable("name")
	}

	if !allowEmpty && validate.Var(s.NodeId, "required,min:1") != nil {
		return pufferpanel.ErrFieldTooSmall("node", 1)
	}

	if validate.Var(s.IP, "omitempty,ip|fqdn") != nil {
		return pufferpanel.ErrFieldIsInvalidIP("ip")
	}

	return nil
}

func RemoveServerPrivateInfoFromAll(servers []*ServerView) []*ServerView {
	for k, v := range servers {
		servers[k] = RemoveServerPrivateInfo(v)
	}
	return servers
}

func RemoveServerPrivateInfo(server *ServerView) *ServerView {
	//SCRUB DATA FROM REGULAR USERS
	if server.Node != nil {
		server.Node.Id = 0
		server.NodeId = 0
		server.Node.PrivateHost = ""
		server.Node.PrivatePort = 0
	}

	return server
}
