package contract

import (
	"fmt"
	"net/http"
	"testing"
)

func TestContractServers(t *testing.T) {
	t.Run("ListAsAdmin", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"servers": "array", "paging": "object"})

		paging := asObject(t, "$.paging", body["paging"])
		assertShape(t, "$.paging", paging, pagingShape)
		assertNumber(t, "$.paging.page", paging["page"], 1)
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 20)
		assertNumber(t, "$.paging.maxSize", paging["maxSize"], 100)
		assertNumber(t, "$.paging.total", paging["total"], totalServers)

		servers := asArray(t, "$.servers", body["servers"])
		if len(servers) != totalServers {
			t.Fatalf("expected %d servers, got %d", totalServers, len(servers))
		}
		for i, s := range servers {
			path := fmt.Sprintf("$.servers[%d]", i)
			srv := asObject(t, path, s)
			assertServer(t, path, srv)
			// admins can always query status
			if srv["canGetStatus"] != true {
				t.Errorf("%s.canGetStatus: expected true for admin, got %v", path, srv["canGetStatus"])
			}
		}
	})

	t.Run("ListIsSortedByName", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		servers := asArray(t, "$.servers", expectObject(t, res)["servers"])
		prev := ""
		for i, s := range servers {
			name, _ := asObject(t, "$.servers[]", s)["name"].(string)
			if i > 0 && name < prev {
				t.Errorf("servers not sorted by name: %q came after %q", name, prev)
			}
			prev = name
		}
	})

	t.Run("ListPagination", func(t *testing.T) {
		seen := map[string]bool{}
		pageSize := 2
		pages := (totalServers + pageSize - 1) / pageSize
		for page := 1; page <= pages; page++ {
			res := call(t, http.MethodGet, fmt.Sprintf("/api/servers?limit=%d&page=%d", pageSize, page), nil, adminUser.Token)
			expectStatus(t, res, http.StatusOK)
			body := expectObject(t, res)

			paging := asObject(t, "$.paging", body["paging"])
			assertShape(t, "$.paging", paging, pagingShape)
			assertNumber(t, "$.paging.page", paging["page"], int64(page))
			assertNumber(t, "$.paging.pageSize", paging["pageSize"], int64(pageSize))
			assertNumber(t, "$.paging.total", paging["total"], totalServers)

			servers := asArray(t, "$.servers", body["servers"])
			want := pageSize
			if page == pages && totalServers%pageSize != 0 {
				want = totalServers % pageSize
			}
			if len(servers) != want {
				t.Errorf("page %d: expected %d servers, got %d", page, want, len(servers))
			}
			for _, s := range servers {
				id := asObject(t, "$.servers[]", s)["id"].(string)
				if seen[id] {
					t.Errorf("server %s returned on more than one page", id)
				}
				seen[id] = true
			}
		}
		if len(seen) != totalServers {
			t.Errorf("paging over all pages returned %d distinct servers, expected %d", len(seen), totalServers)
		}
	})

	t.Run("ListPastLastPageIsEmptyArray", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers?limit=20&page=99", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		if n := len(asArray(t, "$.servers", body["servers"])); n != 0 {
			t.Errorf("expected empty page, got %d servers", n)
		}
	})

	t.Run("ListLimitIsClamped", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers?limit=1000", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		paging := asObject(t, "$.paging", expectObject(t, res)["paging"])
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 100)
	})

	t.Run("ListNameFilter", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers?name=contract-a-*", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		servers := asArray(t, "$.servers", body["servers"])
		if len(servers) != 1 || asObject(t, "$.servers[0]", servers[0])["id"] != ownedServer {
			t.Errorf("name filter: expected only %s, got %v", ownedServer, servers)
		}
		assertNumber(t, "$.paging.total", asObject(t, "$.paging", body["paging"])["total"], 1)
	})

	for name, query := range map[string]string{
		"LimitZero":    "limit=0",
		"PageZero":     "page=0",
		"NodeNegative": "node=-1",
	} {
		t.Run("ListInvalid"+name+"Is400", func(t *testing.T) {
			res := call(t, http.MethodGet, "/api/servers?"+query, nil, adminUser.Token)
			expectStatus(t, res, http.StatusBadRequest)
			assertErrorBody(t, res, "ErrFieldTooSmall")
		})
	}

	t.Run("ListNonNumericLimitIs400", func(t *testing.T) {
		// Only the status is pinned: upstream writes two error bodies here.
		res := call(t, http.MethodGet, "/api/servers?limit=abc", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
	})

	t.Run("ListAsServerUserOnlyShowsOwn", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers", nil, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"servers": "array", "paging": "object"})
		assertShape(t, "$.paging", asObject(t, "$.paging", body["paging"]), pagingShape)

		servers := asArray(t, "$.servers", body["servers"])
		if len(servers) != 1 {
			t.Fatalf("expected exactly 1 visible server, got %d", len(servers))
		}
		srv := asObject(t, "$.servers[0]", servers[0])
		assertServer(t, "$.servers[0]", srv)
		if srv["id"] != ownedServer {
			t.Errorf("expected %s, got %v", ownedServer, srv["id"])
		}
		if srv["canGetStatus"] != true {
			t.Errorf("canGetStatus: expected true (user has server.status), got %v", srv["canGetStatus"])
		}
	})

	t.Run("ListAsLoginOnlyUserIsEmpty", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers", nil, loginOnlyUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		if n := len(asArray(t, "$.servers", body["servers"])); n != 0 {
			t.Errorf("expected no servers, got %d", n)
		}
		assertNumber(t, "$.paging.total", asObject(t, "$.paging", body["paging"])["total"], 0)
	})

	t.Run("ListOtherUsernameAsNonAdminIsEmpty", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers?username="+adminUser.User.Username, nil, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"servers": "array", "paging": "object"})
		if n := len(asArray(t, "$.servers", body["servers"])); n != 0 {
			t.Errorf("expected no servers, got %d", n)
		}
		paging := asObject(t, "$.paging", body["paging"])
		assertShape(t, "$.paging", paging, pagingShape)
		assertNumber(t, "$.paging.page", paging["page"], 1)
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 0)
		assertNumber(t, "$.paging.total", paging["total"], 0)
	})

	t.Run("Get", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/"+ownedServer, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"server": "object", "permissions": "null"})
		srv := asObject(t, "$.server", body["server"])
		assertServer(t, "$.server", srv)
		if srv["id"] != ownedServer {
			t.Errorf("$.server.id: expected %s, got %v", ownedServer, srv["id"])
		}
		if srv["type"] != "minecraft-java" {
			t.Errorf("$.server.type: expected minecraft-java, got %v", srv["type"])
		}
	})

	t.Run("GetWithPerms", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/"+ownedServer+"?perms", nil, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"server": "object", "permissions": "object"})
		assertServer(t, "$.server", asObject(t, "$.server", body["server"]))

		perms := asObject(t, "$.permissions", body["permissions"])
		assertShape(t, "$.permissions", perms, permissionShape)
		got := map[interface{}]bool{}
		for _, s := range asArray(t, "$.permissions.scopes", perms["scopes"]) {
			got[s] = true
		}
		for _, want := range []string{"server.view", "server.status"} {
			if !got[want] {
				t.Errorf("$.permissions.scopes: missing %q (got %v)", want, perms["scopes"])
			}
		}
	})

	t.Run("GetUnknownIs404", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/nosuchsv", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("GetOtherServerAsServerUserIs403", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/"+otherServer, nil, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})
}

// assertServer pins a server view and its embedded, scrubbed node.
func assertServer(t *testing.T, path string, srv map[string]interface{}) {
	t.Helper()
	assertShape(t, path, srv, serverShape)
	if _, leaked := srv["nodeId"]; leaked {
		t.Errorf("%s.nodeId: must be scrubbed from client responses", path)
	}
	node := asObject(t, path+".node", srv["node"])
	assertShape(t, path+".node", node, serverNodeShape)
}
