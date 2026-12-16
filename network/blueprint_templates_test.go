package network_test

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/network"
	"github.com/pufferpanel/pufferpanel/v3/network/networktest"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var reSecretRef = regexp.MustCompile(`secret\s+"([^"]+)"`)

func TestBlueprintTemplatesAreValidAndGeneric(t *testing.T) {
	list, err := network.BlueprintTemplates()
	require.NoError(t, err)
	require.NotEmpty(t, list)
	for _, tmpl := range list {
		spec := tmpl.Spec
		require.NoError(t, spec.Validate(), tmpl.ID)
		assert.NotEmpty(t, tmpl.Name, tmpl.ID)
		assert.NotEmpty(t, tmpl.Display, tmpl.ID)

		raw, _ := json.Marshal(tmpl)
		// secrets are referenced by name and listed, never inlined
		used := map[string]bool{}
		for _, m := range reSecretRef.FindAllStringSubmatch(strings.ReplaceAll(string(raw), `\"`, `"`), -1) {
			used[m[1]] = true
		}
		for name := range used {
			assert.Contains(t, tmpl.Secrets, name, "%s references secret %s without listing it", tmpl.ID, name)
		}
		for _, name := range tmpl.Secrets {
			assert.True(t, network.ValidSecretName(name), name)
		}
		// generic: no private names, hosts or addresses
		lower := strings.ToLower(string(raw))
		for _, private := range []string{"beaconlabs", "nc1", "127.0.0.1", "10.66.", "152.53."} {
			if private == "beaconlabs" && strings.HasPrefix(tmpl.ID, "beaconlabs-") {
				continue // the BeaconLabs template names its public GitHub plugins
			}
			assert.NotContains(t, lower, private, tmpl.ID)
		}
		assert.Regexp(t, `^[0-9a-z-]+$`, tmpl.ID)
	}

	pv, err := network.BlueprintTemplateByID("paper-velocity-backend")
	require.NoError(t, err)
	assert.Equal(t, "paper", pv.Spec.Software.Type)
	assert.Equal(t, "{{ .Inputs.paperVersion }}", pv.Spec.Software.Version)
	assert.Equal(t, "latest", pv.Spec.DefaultInputs()["paperVersion"], "latest stable Paper by default")
	assert.Equal(t, "easy", pv.Spec.DefaultInputs()["difficulty"])
	assert.Equal(t, float64(10), pv.Spec.DefaultInputs()["viewDistance"])

	bl, err := network.BlueprintTemplateByID("beaconlabs-paper-backend")
	require.NoError(t, err)
	var names []string
	for _, in := range bl.Spec.Inputs {
		names = append(names, in.Name)
	}
	assert.Subset(t, names, []string{"paperVersion", "beaconlabsCoreVersion", "beaconlabsVelocityLinkVersion", "difficulty"})
	blTracked := bl.Spec.TrackedPlugins()
	require.Len(t, blTracked, len(bl.Spec.Plugins), "every plugin on latest is kept up to date")
	pinned := bl.Spec.TrackedPluginsWith(map[string]any{"paperVersion": "latest", "beaconlabsCoreVersion": "1.3.0", "beaconlabsVelocityLinkVersion": "latest"}, nil)
	assert.Len(t, pinned, len(bl.Spec.Plugins)-1, "a pinned BeaconLabsCore is not tracked")
	assert.Equal(t, []string{"velocity-forwarding-secret"}, pv.Secrets)
	tracked := pv.Spec.TrackedPlugins()
	require.Len(t, tracked, len(pv.Spec.Plugins), "every catalog plugin is kept up to date")
	_, err = network.BlueprintTemplateByID("nope")
	assert.ErrorIs(t, err, network.ErrBlueprintTemplateNotFound)
}

func TestCreateBlueprintFromTemplateAndSpinUp(t *testing.T) {
	f := newFakeNet(t)
	ctx := context.Background()
	bp, err := network.CreateBlueprintFromTemplate(f.Env.DB, "paper-velocity-backend", network.BlueprintFromTemplateRequest{})
	require.NoError(t, err)
	assert.Equal(t, "paper-backend", bp.Name)
	require.NotNil(t, bp.Spec.AutoUpdate)
	assert.True(t, bp.Spec.AutoUpdate.Enabled)
	_, err = network.CreateBlueprintFromTemplate(f.Env.DB, "paper-velocity-backend", network.BlueprintFromTemplateRequest{})
	require.Error(t, err, "the name is taken")
	other, err := network.CreateBlueprintFromTemplate(f.Env.DB, "paper-velocity-backend", network.BlueprintFromTemplateRequest{Name: "lobby-like", Display: "Lobby"})
	require.NoError(t, err)
	assert.Equal(t, "Lobby", other.Display)

	// spin-up from it with a fake catalog
	cs := networktest.NewCatalogServer(t, map[string][]byte{
		"/v2/project/luckperms/version":      []byte("[" + modrinthVersion("5.5.95", "release", "lp.jar", "2026-12-09T00:00:00Z", "1.21.4") + "]"),
		"/v2/project/placeholderapi/version": []byte("[" + modrinthVersion("2.12.3", "release", "papi.jar", "2026-12-09T00:00:00Z", "1.21.4") + "]"),
		"/repos/NEZNAMY/TAB-Bridge/releases": []byte(`[{"tag_name":"6.2.4","name":"6.2.4","assets":[` +
			`{"name":"TAB-Bridge.v6.2.4.-.Fabric.jar","browser_download_url":"BASE/dl/tbf.jar"},` +
			`{"name":"TAB-Bridge.v6.2.4.-.Bukkit.jar","browser_download_url":"BASE/dl/tbb.jar"}]}]`),
	})
	catalog := network.NewCatalog(network.CatalogURLs{Modrinth: cs.URL, GitHub: cs.URL})
	prev := network.CatalogFor
	network.CatalogFor = func(*network.Env) *network.Catalog { return catalog }
	t.Cleanup(func() { network.CatalogFor = prev })

	req := spinReq(func(r *network.SpinUpRequest) {
		r.Spec = nil
		r.BlueprintID = &bp.ID
		r.Register = new(bool)
	})
	_, err = network.PlanFor(ctx, f.Env.Env, "spinup", req)
	require.Error(t, err)
	assert.Contains(t, err.Error(), `secret "velocity-forwarding-secret" is not set`)

	require.NoError(t, network.PutSecret(f.Env.DB, "velocity-forwarding-secret", "fwd-value"))
	plan, err := network.PlanFor(ctx, f.Env.Env, "spinup", req)
	require.NoError(t, err)
	files, patches, plugins := filesStepData(t, plan)
	_ = files
	require.Len(t, plugins, 3)
	assert.Contains(t, plugins[2].URL, "/dl/tbb.jar", "the Bukkit asset of TAB-Bridge")
	paths := map[string][]network.Patch{}
	for _, p := range patches {
		paths[p.Path] = p.Patches
	}
	require.Contains(t, paths, "config/paper-global.yml")
	assert.Equal(t, "${fugu-secret:velocity-forwarding-secret}", paths["config/paper-global.yml"][2].Value)
	assert.Equal(t, "false", paths["server.properties"][0].Value)
	raw, _ := json.Marshal(plan)
	assert.NotContains(t, string(raw), "fwd-value")
}
