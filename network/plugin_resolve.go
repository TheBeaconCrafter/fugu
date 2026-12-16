package network

import (
	"context"
	"strings"
)

// PluginResolveQuery is one installed plugin to resolve (GET or POST /api/network/plugins/resolve).
type PluginResolveQuery struct {
	// Plugin is the descriptor id (as in the plugin matrix), Name the display name; one of them is needed.
	Plugin string `json:"plugin,omitempty"`
	Name   string `json:"name,omitempty"`
	// Main is the plugin's main class (search scoring only).
	Main    string `json:"main,omitempty"`
	Version string `json:"version,omitempty"`
	// Software and MC pick the platform variant and filter versions.
	Software string `json:"software,omitempty"`
	MC       string `json:"mc,omitempty"`
	// ServerID fills software, mc, name and version from the server's detection.
	ServerID string `json:"serverId,omitempty"`
}

// PluginResolveRequest resolves several plugins.
type PluginResolveRequest struct {
	Plugins []PluginResolveQuery `json:"plugins"`
	// Search: null searches the catalogs only for plugins without a remembered, known or blueprint source;
	// true always searches (to offer alternatives); false never.
	Search *bool `json:"search,omitempty"`
	// Versions looks up the newest compatible release of the first candidates (default true).
	Versions *bool `json:"versions,omitempty"`
}

// PluginResolveResult is the answer for one plugin.
type PluginResolveResult struct {
	Query PluginResolveQuery `json:"query"`
	PluginResolution
	// Candidates are ordered best first; the resolved source (if any) is the first, with match remembered,
	// known or blueprint.
	Candidates []PluginCandidate `json:"candidates"`
	Warnings   []string          `json:"warnings,omitempty"`
}

// MaxResolvePlugins bounds one resolve request; maxCandidateVersions how many candidates get a latest lookup.
const (
	MaxResolvePlugins    = 50
	maxCandidateVersions = 3
)

// ResolvePlugins answers a resolve request.
func ResolvePlugins(ctx context.Context, env *Env, inv *Inventory, req PluginResolveRequest) ([]PluginResolveResult, error) {
	if len(req.Plugins) == 0 {
		return nil, Invalid("give at least one plugin")
	}
	if len(req.Plugins) > MaxResolvePlugins {
		return nil, Invalid("at most %d plugins per request", MaxResolvePlugins)
	}
	versions := req.Versions == nil || *req.Versions
	out := make([]PluginResolveResult, 0, len(req.Plugins))
	for _, q := range req.Plugins {
		q.Plugin = strings.ToLower(strings.TrimSpace(q.Plugin))
		if q.ServerID != "" && inv != nil {
			m := inv.Member(q.ServerID)
			if m == nil {
				return nil, Invalid("unknown server %s", q.ServerID)
			}
			q.Software = firstNonEmpty(q.Software, m.Software)
			if !IsProxySoftware(m.Software) {
				q.MC = firstNonEmpty(q.MC, m.Version)
			}
			if d := inv.Detections[m.ServerID]; d != nil {
				for _, list := range [][]PluginInfo{d.Plugins, d.Mods} {
					for i := range list {
						p := &list[i]
						if (q.Plugin != "" && p.ID == q.Plugin) || (q.Plugin == "" && q.Name != "" && normName(p.Name) == normName(q.Name)) {
							q.Plugin, q.Name = p.ID, firstNonEmpty(q.Name, p.Name)
							q.Version = firstNonEmpty(q.Version, p.Version)
						}
					}
				}
			}
		}
		if q.Plugin == "" && strings.TrimSpace(q.Name) == "" {
			return nil, Invalid("each plugin needs plugin (its id) or name")
		}
		ident := PluginIdent{ID: q.Plugin, Name: q.Name, Main: q.Main, Software: q.Software, MC: q.MC}
		r := PluginResolveResult{Query: q, Candidates: []PluginCandidate{}}
		res, err := ResolvePlugin(env.DB, ident)
		if err != nil {
			return nil, err
		}
		search := res.Source == nil && res.Logical == ""
		if req.Search != nil {
			search = *req.Search
		}
		if res.Source != nil {
			r.Candidates = append(r.Candidates, PluginCandidate{Source: res.Source.Source, ID: res.Source.ID, Asset: res.Source.Asset,
				Name: firstNonEmpty(q.Name, q.Plugin), Match: res.By, Score: 100})
		}
		if search {
			cands, warnings := searchCandidates(ctx, env, ident)
			r.Warnings = append(r.Warnings, warnings...)
			for _, c := range cands {
				if res.Source != nil && c.Source == res.Source.Source && (c.ID == res.Source.ID || c.Slug == res.Source.ID) {
					r.Candidates[0].Name, r.Candidates[0].Author, r.Candidates[0].Downloads, r.Candidates[0].IconURL, r.Candidates[0].Slug =
						c.Name, c.Author, c.Downloads, c.IconURL, c.Slug
					continue
				}
				r.Candidates = append(r.Candidates, c)
			}
			if res.Source == nil && len(cands) > 0 && (cands[0].Match == "exact" || cands[0].Match == "slug") {
				res.By, res.Confidence, res.Source = ResolvedSearch, ConfidenceMedium, &PluginRef{Source: cands[0].Source, ID: cands[0].ID}
				if len(cands) > 1 && cands[1].Match == cands[0].Match {
					res.Confidence = ConfidenceLow
				}
			}
		}
		r.PluginResolution = res
		if versions {
			for i := range r.Candidates {
				if i >= maxCandidateVersions {
					break
				}
				c := &r.Candidates[i]
				ref := PluginRef{Source: c.Source, ID: c.ID, Asset: c.Asset}
				if res.Source != nil && i == 0 && c.Source == res.Source.Source && c.ID == res.Source.ID {
					ref = *res.Source
				}
				vs, err := CatalogFor(env).PluginVersions(ctx, c.Source, c.ID, PluginQueryFor(ref, q.Software, q.MC))
				if err != nil {
					c.Error = err.Error()
					continue
				}
				mc := q.MC
				if IsProxySoftware(q.Software) {
					mc = ""
				}
				if rel := compatibleReleases(vs, mc, ref.Prerelease); len(rel) > 0 {
					c.Latest = candidateOf(rel[0])
				}
			}
		}
		out = append(out, r)
	}
	return out, nil
}
