package network

import "context"

// Inventory is the network as detected right now.
type Inventory struct {
	Members   []MemberView       `json:"members"`
	Proxies   []ProxyView        `json:"proxies"`
	Groups    []GroupView        `json:"groups"`
	Externals []ProxyServerEntry `json:"externals"`
	// Detections holds the full detection (plugins, mods) per server id.
	Detections map[string]*Detection `json:"-"`
}

// Member returns the member with a server id, proxy name, slug or name (see Selector), or nil.
func (inv *Inventory) Member(ref string) *MemberView {
	if inv == nil {
		return nil
	}
	return FindMember(inv.Members, ref)
}

// BuildInventory detects every server and reads every proxy's server list.
//
// Seam: the inventory part (detect.go, inventory.go) replaces this file with the real builder. Other parts
// call BuildInventory and replace the variable in their tests.
var BuildInventory = func(ctx context.Context, env *Env) (*Inventory, error) {
	return nil, ErrNotImplemented
}
