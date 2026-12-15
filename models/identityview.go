package models

// ServerIdentityView is returned by the Fugu server identity endpoints (slug, banner and icon).
type ServerIdentityView struct {
	Slug             string `json:"slug,omitempty"`
	BannerUrl        string `json:"bannerUrl,omitempty"`
	IconUrl          string `json:"iconUrl,omitempty"`
	DefaultBannerUrl string `json:"defaultBannerUrl,omitempty"`
} //@name ServerIdentity

// ServerSlugRequest sets the slug of a server. An empty slug removes it.
type ServerSlugRequest struct {
	Slug string `json:"slug"`
} //@name ServerSlugRequest

func FromServerIdentity(server *Server) *ServerIdentityView {
	v := FromServer(server)
	return &ServerIdentityView{
		Slug:             v.Slug,
		BannerUrl:        v.BannerUrl,
		IconUrl:          v.IconUrl,
		DefaultBannerUrl: v.DefaultBannerUrl,
	}
}
