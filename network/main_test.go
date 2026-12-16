package network_test

import (
	"os"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
)

// TestMain keeps the package's tests off the real catalog sites: unless a test installs its own catalog, every
// lookup goes to an address that refuses the connection.
func TestMain(m *testing.M) {
	const nowhere = "http://127.0.0.1:1"
	offline := network.NewCatalog(network.CatalogURLs{PaperMC: nowhere, Purpur: nowhere, Fabric: nowhere, Mojang: nowhere,
		GitHub: nowhere, Modrinth: nowhere, Hangar: nowhere})
	network.CatalogFor = func(*network.Env) *network.Catalog { return offline }
	os.Exit(m.Run())
}
