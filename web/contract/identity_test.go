package contract

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/pufferpanel/pufferpanel/v3/database"
	"github.com/pufferpanel/pufferpanel/v3/scopes"
	"github.com/pufferpanel/pufferpanel/v3/services"
)

// setServerUserScopes replaces serverUser's scopes on ownedServer for the duration of a test.
func setServerUserScopes(t *testing.T, s ...*scopes.Scope) {
	t.Helper()
	db, err := database.GetConnection()
	if err != nil {
		t.Fatal(err)
	}
	ps := &services.Permission{DB: db}
	perm, err := ps.GetForUserAndServer(serverUser.User.ID, ownedServer)
	if err != nil {
		t.Fatal(err)
	}
	previous := perm.Scopes
	perm.Scopes = s
	if err = ps.UpdatePermissions(perm); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		perm.Scopes = previous
		if err := ps.UpdatePermissions(perm); err != nil {
			t.Errorf("restoring scopes: %s", err)
		}
	})
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for i := 0; i < w; i++ {
		img.Set(i, i%h, color.RGBA{R: 200, A: 255})
	}
	buf := &bytes.Buffer{}
	if err := png.Encode(buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// upload sends a multipart/form-data POST with data in the given field.
func upload(t *testing.T, path, field string, data []byte, token string) *httptest.ResponseRecorder {
	t.Helper()
	body := &bytes.Buffer{}
	w := multipart.NewWriter(body)
	part, err := w.CreateFormFile(field, "picture.png")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = part.Write(data)
	_ = w.Close()
	req := httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", w.FormDataContentType())
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return serve(req)
}

func getServerView(t *testing.T, id, token string) map[string]interface{} {
	t.Helper()
	res := call(t, http.MethodGet, "/api/servers/"+id, nil, token)
	expectStatus(t, res, http.StatusOK)
	srv := asObject(t, "$.server", expectObject(t, res)["server"])
	assertServer(t, "$.server", srv)
	return srv
}

func TestContractServerSlug(t *testing.T) {
	t.Cleanup(func() {
		call(t, http.MethodDelete, "/api/servers/"+ownedServer+"/slug", nil, adminUser.Token)
		call(t, http.MethodDelete, "/api/servers/"+otherServer+"/slug", nil, adminUser.Token)
	})

	t.Run("SetAsAdmin", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": "  Owned-Server "}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, serverIdentityShape)
		if body["slug"] != "owned-server" {
			t.Errorf("$.slug: expected normalized slug, got %v", body["slug"])
		}
		if srv := getServerView(t, ownedServer, adminUser.Token); srv["slug"] != "owned-server" {
			t.Errorf("server view slug: got %v", srv["slug"])
		}
	})

	t.Run("ShownInList", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers?name=contract-a-owned", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		servers := asArray(t, "$.servers", expectObject(t, res)["servers"])
		if len(servers) != 1 {
			t.Fatalf("expected one server, got %d", len(servers))
		}
		srv := asObject(t, "$.servers[0]", servers[0])
		assertServer(t, "$.servers[0]", srv)
		if srv["slug"] != "owned-server" {
			t.Errorf("$.servers[0].slug: got %v", srv["slug"])
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		for _, tc := range []struct {
			slug string
			code string
		}{
			{"ab", "ErrSlugInvalid"},
			{"bad_slug", "ErrSlugInvalid"},
			{"../etc", "ErrSlugInvalid"},
			{"admin", "ErrSlugReserved"},
			{"deadbeef", "ErrSlugReserved"},
		} {
			res := call(t, http.MethodPut, "/api/servers/"+otherServer+"/slug", map[string]string{"slug": tc.slug}, adminUser.Token)
			expectStatus(t, res, http.StatusBadRequest)
			assertErrorBody(t, res, tc.code)
		}
	})

	t.Run("Duplicate", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/servers/"+otherServer+"/slug", map[string]string{"slug": "owned-server"}, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrSlugTaken")
	})

	t.Run("CannotEqualAnotherServerId", func(t *testing.T) {
		//seeded identifiers are not hex, so they pass the format check and hit the uniqueness check
		res := call(t, http.MethodPut, "/api/servers/"+otherServer+"/slug", map[string]string{"slug": ownedServer}, adminUser.Token)
		expectStatus(t, res, http.StatusConflict)
		assertErrorBody(t, res, "ErrSlugTaken")
	})

	t.Run("SettingSameSlugAgainIsFine", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": "owned-server"}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
	})

	t.Run("ForbiddenWithoutScope", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": "hijacked"}, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
		res = call(t, http.MethodDelete, "/api/servers/"+ownedServer+"/slug", nil, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("AllowedWithIdentityScope", func(t *testing.T) {
		setServerUserScopes(t, scopes.ScopeServerView, scopes.ScopeServerEditIdentity)
		res := call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": "owned-server"}, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		res = call(t, http.MethodPut, "/api/servers/"+otherServer+"/slug", map[string]string{"slug": "not-mine"}, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("AllowedWithNameScope", func(t *testing.T) {
		setServerUserScopes(t, scopes.ScopeServerView, scopes.ScopeServerEditName)
		res := call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": "owned-server"}, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
	})

	t.Run("BySlug", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/by-slug/OWNED-SERVER?perms", nil, serverUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"server": "object", "permissions": "object|null"})
		srv := asObject(t, "$.server", body["server"])
		assertServer(t, "$.server", srv)
		if srv["id"] != ownedServer {
			t.Errorf("$.server.id: expected %s, got %v", ownedServer, srv["id"])
		}
		assertShape(t, "$.permissions", asObject(t, "$.permissions", body["permissions"]), permissionShape)
	})

	t.Run("BySlugHidesServersYouCannotView", func(t *testing.T) {
		res := call(t, http.MethodPut, "/api/servers/"+otherServer+"/slug", map[string]string{"slug": "other-server"}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		res = call(t, http.MethodGet, "/api/servers/by-slug/other-server", nil, serverUser.Token)
		expectStatus(t, res, http.StatusNotFound)
		res = call(t, http.MethodGet, "/api/servers/by-slug/other-server", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
	})

	t.Run("BySlugUnknown", func(t *testing.T) {
		for _, slug := range []string{"does-not-exist", "x", "UPPER_case"} {
			res := call(t, http.MethodGet, "/api/servers/by-slug/"+slug, nil, adminUser.Token)
			expectStatus(t, res, http.StatusNotFound)
		}
	})

	t.Run("BySlugNeedsLogin", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/servers/by-slug/owned-server", nil, "")
		expectStatus(t, res, http.StatusUnauthorized)
	})

	t.Run("ExistingIdRoutesStillWork", func(t *testing.T) {
		getServerView(t, ownedServer, serverUser.Token)
	})

	t.Run("Remove", func(t *testing.T) {
		res := call(t, http.MethodDelete, "/api/servers/"+otherServer+"/slug", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, serverIdentityShape)
		if _, ok := body["slug"]; ok {
			t.Errorf("$.slug: expected absent after removal, got %v", body["slug"])
		}
		res = call(t, http.MethodGet, "/api/servers/by-slug/other-server", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)

		//clearing with an empty slug works as well
		res = call(t, http.MethodPut, "/api/servers/"+ownedServer+"/slug", map[string]string{"slug": ""}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		if srv := getServerView(t, ownedServer, adminUser.Token); srv["slug"] != nil {
			t.Errorf("slug should be gone, got %v", srv["slug"])
		}
	})
}

func TestContractServerImages(t *testing.T) {
	for _, kind := range []string{"banner", "icon"} {
		t.Run(kind, func(t *testing.T) {
			path := "/api/servers/" + ownedServer + "/" + kind
			urlField := kind + "Url"
			t.Cleanup(func() {
				call(t, http.MethodDelete, path, nil, adminUser.Token)
			})

			t.Run("NoCustomImage", func(t *testing.T) {
				res := call(t, http.MethodGet, path, nil, adminUser.Token)
				expectStatus(t, res, http.StatusNotFound)
				if srv := getServerView(t, ownedServer, adminUser.Token); srv[urlField] != nil {
					t.Errorf("%s: expected absent, got %v", urlField, srv[urlField])
				}
			})

			var imageUrl string
			t.Run("Upload", func(t *testing.T) {
				res := upload(t, path, "file", pngBytes(t, 64, 32), adminUser.Token)
				expectStatus(t, res, http.StatusOK)
				body := expectObject(t, res)
				assertShape(t, "$", body, serverIdentityShape)
				imageUrl, _ = body[urlField].(string)
				if !strings.HasPrefix(imageUrl, path+"?v=") {
					t.Fatalf("$.%s: unexpected %q", urlField, imageUrl)
				}
				if srv := getServerView(t, ownedServer, serverUser.Token); srv[urlField] != imageUrl {
					t.Errorf("server view %s: expected %q, got %v", urlField, imageUrl, srv[urlField])
				}
			})

			t.Run("Serve", func(t *testing.T) {
				res := call(t, http.MethodGet, imageUrl, nil, serverUser.Token)
				expectStatus(t, res, http.StatusOK)
				h := res.Header()
				if h.Get("Content-Type") != "image/png" {
					t.Errorf("Content-Type: got %q", h.Get("Content-Type"))
				}
				if h.Get("X-Content-Type-Options") != "nosniff" {
					t.Errorf("X-Content-Type-Options: got %q", h.Get("X-Content-Type-Options"))
				}
				if !strings.Contains(h.Get("Cache-Control"), "immutable") {
					t.Errorf("Cache-Control with matching version: got %q", h.Get("Cache-Control"))
				}
				if _, err := png.Decode(res.Body); err != nil {
					t.Errorf("served image does not decode: %s", err)
				}

				etag := h.Get("ETag")
				req := httpRequest(http.MethodGet, imageUrl)
				req.Header.Set("Authorization", "Bearer "+serverUser.Token)
				req.Header.Set("If-None-Match", etag)
				if res = serve(req); res.Code != http.StatusNotModified {
					t.Errorf("If-None-Match: expected 304, got %d", res.Code)
				}

				res = call(t, http.MethodGet, path, nil, serverUser.Token)
				expectStatus(t, res, http.StatusOK)
				if cc := res.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
					t.Errorf("Cache-Control without version must revalidate, got %q", cc)
				}
			})

			t.Run("ServeWithCookie", func(t *testing.T) {
				req := httpRequest(http.MethodGet, imageUrl)
				req.AddCookie(&http.Cookie{Name: "puffer_auth", Value: serverUser.Token})
				expectStatus(t, serve(req), http.StatusOK)
			})

			t.Run("ServeNeedsPermission", func(t *testing.T) {
				expectStatus(t, call(t, http.MethodGet, path, nil, loginOnlyUser.Token), http.StatusForbidden)
				expectStatus(t, call(t, http.MethodGet, path, nil, ""), http.StatusUnauthorized)
			})

			t.Run("UploadNeedsPermission", func(t *testing.T) {
				res := upload(t, path, "file", pngBytes(t, 8, 8), serverUser.Token)
				expectStatus(t, res, http.StatusForbidden)
				res = call(t, http.MethodDelete, path, nil, serverUser.Token)
				expectStatus(t, res, http.StatusForbidden)
			})

			t.Run("RejectsSvg", func(t *testing.T) {
				res := upload(t, path, "file", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`), adminUser.Token)
				expectStatus(t, res, http.StatusUnsupportedMediaType)
				assertErrorBody(t, res, "ErrImageType")
			})

			t.Run("RejectsGarbage", func(t *testing.T) {
				res := upload(t, path, "file", append([]byte("\x89PNG\r\n\x1a\n"), []byte("not really")...), adminUser.Token)
				expectStatus(t, res, http.StatusBadRequest)
				assertErrorBody(t, res, "ErrImageInvalid")
			})

			t.Run("RejectsMissingField", func(t *testing.T) {
				res := upload(t, path, "picture", pngBytes(t, 8, 8), adminUser.Token)
				expectStatus(t, res, http.StatusBadRequest)
				assertErrorBody(t, res, "ErrImageMissingField")
			})

			t.Run("RejectsTooLarge", func(t *testing.T) {
				limit := 1 << 20
				if kind == "banner" {
					limit = 5 << 20
				}
				res := upload(t, path, "file", append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, limit)...), adminUser.Token)
				expectStatus(t, res, http.StatusRequestEntityTooLarge)
				assertErrorBody(t, res, "ErrImageTooLarge")

				res = upload(t, path, "file", make([]byte, limit*2), adminUser.Token)
				expectStatus(t, res, http.StatusRequestEntityTooLarge)
			})

			t.Run("FailedUploadsKeepTheImage", func(t *testing.T) {
				expectStatus(t, call(t, http.MethodGet, imageUrl, nil, adminUser.Token), http.StatusOK)
			})

			t.Run("Replace", func(t *testing.T) {
				res := upload(t, path, "file", pngBytes(t, 16, 16), adminUser.Token)
				expectStatus(t, res, http.StatusOK)
				newUrl, _ := expectObject(t, res)[urlField].(string)
				if newUrl == imageUrl || newUrl == "" {
					t.Fatalf("expected a new %s, got %q", urlField, newUrl)
				}
				//the old version is gone, the url without a matching version serves the new image uncached
				res = call(t, http.MethodGet, imageUrl, nil, adminUser.Token)
				expectStatus(t, res, http.StatusOK)
				if cc := res.Header().Get("Cache-Control"); strings.Contains(cc, "immutable") {
					t.Errorf("stale version must not be cached as immutable, got %q", cc)
				}
				imageUrl = newUrl
			})

			t.Run("Reset", func(t *testing.T) {
				res := call(t, http.MethodDelete, path, nil, adminUser.Token)
				expectStatus(t, res, http.StatusOK)
				body := expectObject(t, res)
				assertShape(t, "$", body, serverIdentityShape)
				if _, ok := body[urlField]; ok {
					t.Errorf("$.%s: expected absent after reset", urlField)
				}
				expectStatus(t, call(t, http.MethodGet, imageUrl, nil, adminUser.Token), http.StatusNotFound)
			})
		})
	}

	t.Run("OtherServersImagesAreForbidden", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/servers/%s/banner", otherServer), nil, serverUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})
}

func TestContractNodeNickname(t *testing.T) {
	nodePath := fmt.Sprintf("/api/nodes/%d", remoteNode.ID)
	t.Cleanup(func() {
		call(t, http.MethodPut, nodePath, map[string]string{"nickname": ""}, adminUser.Token)
	})

	getNode := func(t *testing.T) map[string]interface{} {
		res := call(t, http.MethodGet, nodePath, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		node := expectObject(t, res)
		assertShape(t, "$", node, nodeShape)
		return node
	}

	t.Run("DefaultsToName", func(t *testing.T) {
		node := getNode(t)
		if node["nickname"] != "" || node["displayName"] != remoteNode.Name {
			t.Errorf("expected empty nickname and name as display name, got %v / %v", node["nickname"], node["displayName"])
		}
	})

	t.Run("Set", func(t *testing.T) {
		res := call(t, http.MethodPut, nodePath, map[string]string{"nickname": "  Frankfurt 1 "}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		node := getNode(t)
		if node["nickname"] != "Frankfurt 1" || node["displayName"] != "Frankfurt 1" {
			t.Errorf("got %v / %v", node["nickname"], node["displayName"])
		}
		if node["name"] != remoteNode.Name || node["publicHost"] != remoteNode.PublicHost {
			t.Errorf("other fields changed: %v", node)
		}
	})

	t.Run("UpdateWithoutNicknameKeepsIt", func(t *testing.T) {
		res := call(t, http.MethodPut, nodePath, map[string]interface{}{"publicPort": remoteNode.PublicPort}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		if node := getNode(t); node["nickname"] != "Frankfurt 1" {
			t.Errorf("nickname: got %v", node["nickname"])
		}
	})

	t.Run("InList", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/nodes", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		found := false
		for i, n := range expectArray(t, res) {
			node := asObject(t, fmt.Sprintf("$[%d]", i), n)
			assertShape(t, fmt.Sprintf("$[%d]", i), node, nodeShape)
			if node["name"] == remoteNode.Name {
				found = node["displayName"] == "Frankfurt 1"
			}
		}
		if !found {
			t.Errorf("remote node with nickname missing from list")
		}
	})

	t.Run("Invalid", func(t *testing.T) {
		for _, nickname := range []string{strings.Repeat("x", 101), "bad\nname"} {
			res := call(t, http.MethodPut, nodePath, map[string]string{"nickname": nickname}, adminUser.Token)
			expectStatus(t, res, http.StatusBadRequest)
			assertErrorBody(t, res, "")
		}
	})

	t.Run("NeedsNodesEdit", func(t *testing.T) {
		res := call(t, http.MethodPut, nodePath, map[string]string{"nickname": "nope"}, loginOnlyUser.Token)
		expectStatus(t, res, http.StatusForbidden)
	})

	t.Run("Clear", func(t *testing.T) {
		res := call(t, http.MethodPut, nodePath, map[string]string{"nickname": ""}, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		if node := getNode(t); node["nickname"] != "" || node["displayName"] != remoteNode.Name {
			t.Errorf("got %v / %v", node["nickname"], node["displayName"])
		}
	})

	t.Run("CreateReturnsTheNode", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/nodes", map[string]interface{}{
			"name":        "contract-nicknamed",
			"nickname":    "Nick",
			"publicHost":  "203.0.113.20",
			"privateHost": "10.0.0.20",
			"publicPort":  8080,
			"privatePort": 8080,
			"sftpPort":    5657,
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		node := expectObject(t, res)
		assertShape(t, "$", node, nodeShape)
		if node["nickname"] != "Nick" || node["displayName"] != "Nick" {
			t.Errorf("got %v / %v", node["nickname"], node["displayName"])
		}
		id, _ := node["id"].(interface{ String() string })
		if id == nil {
			t.Fatalf("$.id: expected a number, got %v", node["id"])
		}
		expectStatus(t, call(t, http.MethodDelete, "/api/nodes/"+id.String(), nil, adminUser.Token), http.StatusNoContent)
	})

	t.Run("ServerViewShowsNickname", func(t *testing.T) {
		srv := getServerView(t, ownedServer, serverUser.Token)
		node := asObject(t, "$.server.node", srv["node"])
		if node["displayName"] != "LocalNode" {
			t.Errorf("local node display name: got %v", node["displayName"])
		}
	})
}
