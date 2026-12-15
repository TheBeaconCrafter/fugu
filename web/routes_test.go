package web

import (
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"unsafe"

	"github.com/gin-gonic/gin"
	"github.com/pufferpanel/pufferpanel/v3/config"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
)

// The route table is part of the PufferPanel v3 API contract: the panel UI, API clients and remote nodes running
// upstream PufferPanel all depend on it. This golden test records every route with its method, path, full handler
// chain and the scope each RequiresPermission middleware checks, so that removing a route or changing the scope
// needed for it shows up as a test failure. Adding routes is fine, regenerate the file with:
//
//	go test ./web -run TestRouteTableGolden -update-routes
var updateRoutes = flag.Bool("update-routes", false, "rewrite testdata/routes.golden")

const routesGolden = "testdata/routes.golden"

func TestRouteTableGolden(t *testing.T) {
	got := dumpRouteTable(t)

	if *updateRoutes {
		if err := os.MkdirAll(filepath.Dir(routesGolden), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(routesGolden, []byte(got), 0644); err != nil {
			t.Fatal(err)
		}
		return
	}

	want, err := os.ReadFile(routesGolden)
	if err != nil {
		t.Fatalf("reading %s (run with -update-routes to create it): %s", routesGolden, err)
	}

	if got == string(want) {
		return
	}

	wantLines := toSet(string(want))
	gotLines := toSet(got)
	for _, l := range sortedKeys(wantLines) {
		if !gotLines[l] {
			t.Errorf("route removed or changed: %s", l)
		}
	}
	for _, l := range sortedKeys(gotLines) {
		if !wantLines[l] {
			t.Errorf("route added: %s", l)
		}
	}
	t.Log("if the change is intended and keeps the PufferPanel v3 API compatible, run with -update-routes")
}

// TestRouteTableScopes makes sure the scope extraction used by the golden test works, so that a change in how
// RequiresPermission builds its closure cannot silently drop the scopes from the golden file.
func TestRouteTableScopes(t *testing.T) {
	routes := dumpRouteTable(t)
	for _, expected := range []string{
		"GET /api/servers/:serverId ",
		"RequiresPermission(server.view)",
		"PUT /api/servers/:serverId ",
		"RequiresPermission(server.create)",
		"GET /daemon/server/:serverId/console ",
		"RequiresAnyPermission(server.identity.edit|server.name.edit)",
	} {
		if !strings.Contains(routes, expected) {
			t.Errorf("route table does not contain %q", expected)
		}
	}
}

func dumpRouteTable(t *testing.T) string {
	t.Helper()
	gin.SetMode(gin.TestMode)

	_ = config.PanelEnabled.Set(true, false)
	_ = config.DaemonEnabled.Set(true, false)
	_ = config.WebRoot.Set("", false)

	e := gin.New()
	RegisterRoutes(e)

	var lines []string
	trees := reflect.ValueOf(e).Elem().FieldByName("trees")
	for i := 0; i < trees.Len(); i++ {
		tree := trees.Index(i)
		method := tree.FieldByName("method").String()
		walkRouteNode(t, method, tree.FieldByName("root"), &lines)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n") + "\n"
}

func walkRouteNode(t *testing.T, method string, n reflect.Value, lines *[]string) {
	if n.IsNil() {
		return
	}
	n = n.Elem()

	handlers := readUnexported(n.FieldByName("handlers")).Interface().(gin.HandlersChain)
	if len(handlers) > 0 {
		fullPath := n.FieldByName("fullPath").String()
		names := make([]string, len(handlers))
		for i, h := range handlers {
			names[i] = describeHandler(t, method, fullPath, h)
		}
		*lines = append(*lines, fmt.Sprintf("%s %s %s", method, fullPath, strings.Join(names, " > ")))
	}

	children := n.FieldByName("children")
	for i := 0; i < children.Len(); i++ {
		walkRouteNode(t, method, children.Index(i), lines)
	}
}

func describeHandler(t *testing.T, method, path string, h gin.HandlerFunc) string {
	name := runtime.FuncForPC(reflect.ValueOf(h).Pointer()).Name()
	name = strings.TrimPrefix(name, "github.com/pufferpanel/pufferpanel/v3/")

	switch {
	case strings.Contains(name, "RequiresPermission.func"):
		return fmt.Sprintf("RequiresPermission(%s)", capturedScope(t, method, path, h))
	case strings.Contains(name, "RequiresAnyPermission.func"):
		return fmt.Sprintf("RequiresAnyPermission(%s)", strings.Join(capturedScopes(t, method, path, h), "|"))
	case strings.Contains(name, "CreateOptions.func"):
		//the closure only sets headers, run it to see which methods it advertises
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodOptions, "/", nil)
		h(c)
		return fmt.Sprintf("CreateOptions(%s)", w.Header().Get("Allow"))
	}
	return name
}

// capturedScope reads the scope captured by the closure returned from middleware.RequiresPermission. A func value
// points to its closure object, which starts with the code pointer followed by the captured variables, here only
// "perm". The result is checked against the registered scopes, so a layout change fails loudly instead of
// producing garbage.
func capturedScope(t *testing.T, method, path string, h gin.HandlerFunc) string {
	closure := *(**struct {
		fn   uintptr
		perm *scopes.Scope
	})(unsafe.Pointer(&h))
	if closure == nil || closure.perm == nil {
		return "nil"
	}
	if scopes.GetScope(closure.perm.String()) != closure.perm {
		t.Fatalf("%s %s: could not read the scope of a RequiresPermission handler", method, path)
	}
	return closure.perm.String()
}

// capturedScopes reads the scopes captured by the closure returned from middleware.RequiresAnyPermission, the same
// way capturedScope does for RequiresPermission (the only captured variable is the "perms" slice).
func capturedScopes(t *testing.T, method, path string, h gin.HandlerFunc) []string {
	closure := *(**struct {
		fn    uintptr
		perms []*scopes.Scope
	})(unsafe.Pointer(&h))
	if closure == nil || len(closure.perms) == 0 {
		return []string{"nil"}
	}
	res := make([]string, len(closure.perms))
	for i, perm := range closure.perms {
		if perm == nil || scopes.GetScope(perm.String()) != perm {
			t.Fatalf("%s %s: could not read the scopes of a RequiresAnyPermission handler", method, path)
		}
		res[i] = perm.String()
	}
	return res
}

func readUnexported(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

func toSet(s string) map[string]bool {
	res := make(map[string]bool)
	for _, l := range strings.Split(strings.TrimSpace(s), "\n") {
		res[l] = true
	}
	return res
}

func sortedKeys(m map[string]bool) []string {
	res := make([]string, 0, len(m))
	for k := range m {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}
