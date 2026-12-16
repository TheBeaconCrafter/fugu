package network

import (
	"context"
	"errors"
	"net"
	"regexp"
	"sort"
	"strings"

	"github.com/pufferpanel/pufferpanel/v3/models"
	"github.com/pufferpanel/pufferpanel/v3/services"
	"gorm.io/gorm"
)

// MaxNodeAddresses is how many extra addresses a node can have.
const MaxNodeAddresses = 16

// NodeAddressView is a node with every address the network knows for it (GET /api/network/nodes).
type NodeAddressView struct {
	NodeID      uint   `json:"nodeId"`
	Name        string `json:"name"`
	Local       bool   `json:"local"`
	PublicHost  string `json:"publicHost"`
	PrivateHost string `json:"privateHost"`
	// Addresses are the stored extra addresses, in order (the first is preferred for new proxy entries).
	Addresses []string `json:"addresses"`
	// Known is every address that maps to this node: hosts, extra addresses, interface addresses (local node),
	// resolved IPs and learned private addresses.
	Known []KnownAddress `json:"known"`
	// Routes are the hosts proxies on other nodes already use for this node (learned from their entries).
	Routes []NodeRoute `json:"routes"`
}

// NodeAddressesRequest replaces a node's extra addresses.
type NodeAddressesRequest struct {
	Addresses []string `json:"addresses"`
}

var hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeNodeAddresses checks and cleans extra addresses: host names or IPs without port or scheme, not
// loopback or unspecified, at most MaxNodeAddresses; duplicates are dropped.
func NormalizeNodeAddresses(in []string) ([]string, error) {
	out := []string{}
	seen := map[string]bool{}
	for _, raw := range in {
		a := normHost(raw)
		if a == "" {
			continue
		}
		if ip := net.ParseIP(a); ip != nil {
			if ip.IsLoopback() || ip.IsUnspecified() || ip.IsMulticast() {
				return nil, Invalid("address %q is a loopback, unspecified or multicast address", raw)
			}
		} else {
			if len(a) > 253 || strings.Contains(a, "://") || strings.Contains(a, ":") || strings.Contains(a, "/") {
				return nil, Invalid("address %q must be a host name or IP without port or scheme", raw)
			}
			for _, label := range strings.Split(a, ".") {
				if !hostLabel.MatchString(label) {
					return nil, Invalid("address %q is not a valid host name", raw)
				}
			}
			if isLocalHost(a) {
				return nil, Invalid("address %q is a loopback name", raw)
			}
		}
		if seen[a] {
			continue
		}
		seen[a] = true
		out = append(out, a)
	}
	if len(out) > MaxNodeAddresses {
		return nil, Invalid("at most %d addresses per node", MaxNodeAddresses)
	}
	return out, nil
}

func getNode(db *gorm.DB, id uint) (*models.Node, error) {
	n, err := (&services.Node{DB: db}).Get(id)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrNodeNotFound
	}
	if err != nil {
		return nil, err
	}
	return n, nil
}

// ListNodeAddresses lists every node with its known addresses. Learned routes come from the cached inventory.
func ListNodeAddresses(ctx context.Context, env *Env) ([]NodeAddressView, error) {
	nodes, err := (&services.Node{DB: env.DB}).GetAll()
	if err != nil {
		return nil, err
	}
	var book *AddressBook
	if snap, err := CachedInventory(ctx, env); err == nil && snap.Inventory != nil {
		book = addressBookFor(ctx, env, snap.Inventory)
	} else {
		book = LoadAddressBook(ctx, env, nil)
	}
	extra := LoadNodeAddresses(env)
	out := make([]NodeAddressView, 0, len(nodes))
	for _, n := range nodes {
		out = append(out, nodeAddressView(n, extra[n.ID], book))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].NodeID < out[j].NodeID })
	return out, nil
}

func nodeAddressView(n *models.Node, extra []string, book *AddressBook) NodeAddressView {
	if extra == nil {
		extra = []string{}
	}
	return NodeAddressView{NodeID: n.ID, Name: n.Name, Local: n.IsLocal(), PublicHost: n.PublicHost, PrivateHost: n.PrivateHost,
		Addresses: extra, Known: book.Known(n.ID), Routes: book.Routes(n.ID)}
}

// PutNodeAddresses replaces a node's extra addresses and returns the node's view.
func PutNodeAddresses(ctx context.Context, env *Env, nodeID uint, addrs []string) (*NodeAddressView, error) {
	n, err := getNode(env.DB, nodeID)
	if err != nil {
		return nil, err
	}
	clean, err := NormalizeNodeAddresses(addrs)
	if err != nil {
		return nil, err
	}
	err = env.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("node_id = ?", nodeID).Delete(&models.NetworkNodeAddress{}).Error; err != nil {
			return err
		}
		for i, a := range clean {
			if err := tx.Create(&models.NetworkNodeAddress{NodeID: nodeID, Address: a, Position: i}).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	InvalidateInventory()
	book := LoadAddressBook(ctx, env, nil)
	v := nodeAddressView(n, clean, book)
	return &v, nil
}
