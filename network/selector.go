package network

import (
	"path"
	"sort"
	"strconv"
	"strings"
)

// Matches reports whether a member matches every non-empty field of m. A nil Match matches everything.
func (m *Match) Matches(mv *MemberView) bool {
	if m == nil {
		return true
	}
	if len(m.Software) > 0 && !containsFold(m.Software, mv.Software) && !containsFold(m.Software, SoftwareFamily(mv.Software)) {
		return false
	}
	if len(m.Role) > 0 && !containsFold(m.Role, mv.Role) {
		return false
	}
	if len(m.Node) > 0 && !containsFold(m.Node, mv.NodeName) && !containsFold(m.Node, strconv.FormatUint(uint64(mv.NodeID), 10)) {
		return false
	}
	if len(m.Version) > 0 && !matchAnyVersion(m.Version, mv.Version) {
		return false
	}
	if m.Name != "" {
		pattern := strings.ToLower(m.Name)
		ok1, _ := path.Match(pattern, strings.ToLower(mv.Name))
		ok2, _ := path.Match(pattern, strings.ToLower(mv.ProxyName))
		if !ok1 && !ok2 {
			return false
		}
	}
	return true
}

// Validate checks the version expressions of the match.
func (m *Match) Validate() error {
	if m == nil {
		return nil
	}
	for _, v := range m.Version {
		if err := ValidateVersionExpr(v); err != nil {
			return err
		}
	}
	return nil
}

// IsEmpty reports whether the match has no conditions.
func (m *Match) IsEmpty() bool {
	return m == nil || (len(m.Software) == 0 && len(m.Role) == 0 && len(m.Node) == 0 && m.Name == "" && len(m.Version) == 0)
}

// ResolveGroup returns the server ids of a group: its explicit servers that exist, plus every member matching its
// non-empty Match. Sorted.
func ResolveGroup(spec GroupSpec, members []MemberView) []string {
	byID := indexMembers(members)
	set := map[string]bool{}
	for _, id := range spec.Servers {
		if m := lookupMember(byID, members, id); m != nil {
			set[m.ServerID] = true
		}
	}
	if !spec.Match.IsEmpty() {
		for i := range members {
			if spec.Match.Matches(&members[i]) {
				set[members[i].ServerID] = true
			}
		}
	}
	return sortedKeys(set)
}

// Resolve returns the server ids a selector picks, sorted. Unknown servers and groups are returned in missing so
// callers can report them.
func (s Selector) Resolve(members []MemberView, groups map[string]GroupSpec) (ids []string, missing []string) {
	byID := indexMembers(members)
	set := map[string]bool{}
	explicit := len(s.Servers) > 0 || len(s.Groups) > 0
	for _, id := range s.Servers {
		if m := lookupMember(byID, members, id); m != nil {
			set[m.ServerID] = true
		} else {
			missing = append(missing, id)
		}
	}
	for _, g := range s.Groups {
		spec, ok := groups[g]
		if !ok {
			missing = append(missing, "group:"+g)
			continue
		}
		for _, id := range ResolveGroup(spec, members) {
			set[id] = true
		}
	}
	if !explicit {
		if s.Match.IsEmpty() {
			return []string{}, missing
		}
		for i := range members {
			set[members[i].ServerID] = true
		}
	}
	if !s.Match.IsEmpty() {
		for id := range set {
			if m := byID[id]; m == nil || !s.Match.Matches(m) {
				delete(set, id)
			}
		}
	}
	return sortedKeys(set), missing
}

func indexMembers(members []MemberView) map[string]*MemberView {
	byID := make(map[string]*MemberView, len(members))
	for i := range members {
		byID[members[i].ServerID] = &members[i]
	}
	return byID
}

// lookupMember finds a member by server id, slug, proxy name or name (in that order, names case-insensitive).
func lookupMember(byID map[string]*MemberView, members []MemberView, ref string) *MemberView {
	if m, ok := byID[ref]; ok {
		return m
	}
	for i := range members {
		if members[i].Slug != "" && members[i].Slug == ref {
			return &members[i]
		}
	}
	for i := range members {
		if members[i].ProxyName != "" && strings.EqualFold(members[i].ProxyName, ref) {
			return &members[i]
		}
	}
	for i := range members {
		if strings.EqualFold(members[i].Name, ref) {
			return &members[i]
		}
	}
	return nil
}

// FindMember looks a member up by server id, slug, proxy name or name.
func FindMember(members []MemberView, ref string) *MemberView {
	return lookupMember(indexMembers(members), members, ref)
}

func containsFold(list []string, v string) bool {
	for _, x := range list {
		if strings.EqualFold(x, v) {
			return true
		}
	}
	return false
}

func sortedKeys(set map[string]bool) []string {
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
