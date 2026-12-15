package contract

import (
	"fmt"
	"net/http"
	"testing"
)

func TestContractNodes(t *testing.T) {
	t.Run("List", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/nodes", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		nodes := expectArray(t, res)
		var local, remote map[string]interface{}
		for i, n := range nodes {
			path := fmt.Sprintf("$[%d]", i)
			node := asObject(t, path, n)
			assertShape(t, path, node, nodeShape)
			if node["isLocal"] == true {
				local = node
			} else if node["name"] == remoteNode.Name {
				remote = node
			}
		}
		if local == nil {
			t.Errorf("local node missing from /api/nodes")
		} else {
			assertNumber(t, "local.id", local["id"], 0)
		}
		if remote == nil {
			t.Fatalf("seeded remote node missing from /api/nodes")
		}
		if remote["publicHost"] != remoteNode.PublicHost || remote["privateHost"] != remoteNode.PrivateHost {
			t.Errorf("remote node hosts: got %v / %v", remote["publicHost"], remote["privateHost"])
		}
		assertNumber(t, "remote.publicPort", remote["publicPort"], int64(remoteNode.PublicPort))
		assertNumber(t, "remote.privatePort", remote["privatePort"], int64(remoteNode.PrivatePort))
		assertNumber(t, "remote.sftpPort", remote["sftpPort"], int64(remoteNode.SFTPPort))
	})

	t.Run("Get", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/nodes/%d", remoteNode.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		node := expectObject(t, res)
		assertShape(t, "$", node, nodeShape)
		assertNumber(t, "$.id", node["id"], int64(remoteNode.ID))
		if node["isLocal"] != false {
			t.Errorf("$.isLocal: expected false, got %v", node["isLocal"])
		}
	})

	t.Run("GetUnknownIs404", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/nodes/99999", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})
}

func TestContractTemplates(t *testing.T) {
	repoShape := shape{
		"id":      "number",
		"name":    "string",
		"url":     "string",
		"branch":  "string",
		"isLocal": "bool",
	}

	t.Run("ListRepos", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/templates", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		repos := expectArray(t, res)
		foundLocal := false
		for i, r := range repos {
			path := fmt.Sprintf("$[%d]", i)
			repo := asObject(t, path, r)
			assertShape(t, path, repo, repoShape)
			if repo["isLocal"] == true {
				foundLocal = true
				assertNumber(t, path+".id", repo["id"], 0)
			}
		}
		if !foundLocal {
			t.Errorf("local template repo (id 0) missing")
		}
	})

	t.Run("ListLocalTemplates", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/templates/0", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		templates := expectArray(t, res)
		var found map[string]interface{}
		for i, tm := range templates {
			path := fmt.Sprintf("$[%d]", i)
			tmpl := asObject(t, path, tm)
			// The list is a reduced view of a server definition; pin the
			// fields the template picker depends on.
			assertHasFields(t, path, tmpl, shape{
				"name":        "string",
				"type":        "string",
				"display":     "?string",
				"environment": "object",
			})
			if tmpl["name"] == templateName {
				found = tmpl
			}
		}
		if found == nil {
			t.Fatalf("seeded template %q missing from local repo", templateName)
		}
		if found["type"] != "contract" || found["display"] != "Contract Template" {
			t.Errorf("template summary: got type=%v display=%v", found["type"], found["display"])
		}
		if _, leaked := found["readme"]; leaked {
			t.Errorf("template list must not include readme bodies")
		}
	})

	t.Run("GetLocalTemplate", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/templates/0/"+templateName, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		tmpl := expectObject(t, res)
		assertHasFields(t, "$", tmpl, shape{
			"name":        "string",
			"type":        "string",
			"display":     "string",
			"data":        "object",
			"install":     "array|null",
			"run":         "object",
			"environment": "object",
		})
		data := asObject(t, "$.data", tmpl["data"])
		port := asObject(t, "$.data.port", data["port"])
		assertHasFields(t, "$.data.port", port, shape{
			"type":     "string",
			"value":    "any",
			"display":  "string",
			"required": "bool",
			"userEdit": "bool",
		})
		run := asObject(t, "$.run", tmpl["run"])
		assertHasFields(t, "$.run", run, shape{"command": "any", "stop": "string"})
		env := asObject(t, "$.environment", tmpl["environment"])
		if env["type"] != "host" {
			t.Errorf("$.environment.type: expected host, got %v", env["type"])
		}
	})

	t.Run("GetUnknownLocalTemplateIs404", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/templates/0/does-not-exist", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})
}

func TestContractSettings(t *testing.T) {
	cases := map[string]string{
		// keys are the full upstream config paths; the frontend sends them verbatim
		"panel.settings.companyName":   "string",
		"panel.settings.defaultTheme":  "string",
		"panel.settings.themeSettings": "string",
		"panel.settings.masterUrl":     "string",
		"panel.registrationEnabled":    "bool",
	}
	for key, kind := range cases {
		t.Run("Get/"+key, func(t *testing.T) {
			res := call(t, http.MethodGet, "/api/settings/"+key, nil, adminUser.Token)
			expectStatus(t, res, http.StatusOK)
			assertShape(t, "$", expectObject(t, res), shape{"value": kind})
		})
	}

	t.Run("GetUnknownKeyIs204", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/settings/not.a.setting", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)
		if res.Body.Len() != 0 {
			t.Errorf("expected empty body, got %q", res.Body.String())
		}
	})
}

func TestContractPanelConfig(t *testing.T) {
	// /api/config is public: the login page reads branding and themes from it.
	res := call(t, http.MethodGet, "/api/config", nil, "")
	expectStatus(t, res, http.StatusOK)

	body := expectObject(t, res)
	assertShape(t, "$", body, shape{
		"themes":              "object",
		"branding":            "object",
		"registrationEnabled": "bool",
		// Fugu additions
		"defaultLocale":    "string",
		"allowUserAvatars": "bool",
		"passwordPolicy":   "object",
	})
	assertShape(t, "$.passwordPolicy", asObject(t, "$.passwordPolicy", body["passwordPolicy"]), shape{
		"minLength":  "number",
		"complexity": "string",
	})
	assertShape(t, "$.themes", asObject(t, "$.themes", body["themes"]), shape{
		"active":    "string",
		"settings":  "string",
		"available": "array",
	})
	assertShape(t, "$.branding", asObject(t, "$.branding", body["branding"]), shape{
		"name": "string",
	})
}
