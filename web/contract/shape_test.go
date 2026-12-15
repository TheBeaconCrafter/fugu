package contract

import (
	"encoding/json"
	"net/http/httptest"
	"sort"
	"strings"
	"testing"
)

// shape maps a JSON field name to its expected JSON kind. Kinds are
// "string", "number", "bool", "array", "object", "null" or "any"; several
// kinds may be joined with "|" (e.g. "array|null"). A leading "?" marks the
// field as optional (it is allowed to be absent, e.g. because of omitempty).
//
// Assertions against a shape are exact: unknown extra fields fail the test,
// because adding or renaming fields is exactly what must not happen silently.
type shape map[string]string

// expectStatus fails the test immediately if the response code differs.
func expectStatus(t *testing.T, res *httptest.ResponseRecorder, want int) {
	t.Helper()
	if res.Code != want {
		t.Fatalf("expected status %d, got %d (body: %s)", want, res.Code, truncate(res.Body.String()))
	}
}

// expectJSON asserts a JSON content type and decodes the body generically.
func expectJSON(t *testing.T, res *httptest.ResponseRecorder) interface{} {
	t.Helper()
	if ct := res.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Fatalf("expected JSON content type, got %q", ct)
	}
	var v interface{}
	dec := json.NewDecoder(res.Body)
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		t.Fatalf("decoding JSON body: %s", err)
	}
	if dec.More() {
		t.Fatalf("response contains more than one JSON value")
	}
	return v
}

// expectObject decodes the body and requires it to be a JSON object.
func expectObject(t *testing.T, res *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	return asObject(t, "$", expectJSON(t, res))
}

// expectArray decodes the body and requires it to be a JSON array.
func expectArray(t *testing.T, res *httptest.ResponseRecorder) []interface{} {
	t.Helper()
	return asArray(t, "$", expectJSON(t, res))
}

func asObject(t *testing.T, path string, v interface{}) map[string]interface{} {
	t.Helper()
	obj, ok := v.(map[string]interface{})
	if !ok {
		t.Fatalf("%s: expected object, got %s", path, kindOf(v))
	}
	return obj
}

func asArray(t *testing.T, path string, v interface{}) []interface{} {
	t.Helper()
	arr, ok := v.([]interface{})
	if !ok {
		t.Fatalf("%s: expected array, got %s", path, kindOf(v))
	}
	return arr
}

// assertShape checks obj against s: required fields present, no extra
// fields, and every present field of the declared kind.
func assertShape(t *testing.T, path string, obj map[string]interface{}, s shape) {
	t.Helper()
	assertFields(t, path, obj, s, true)
}

// assertHasFields is like assertShape but tolerates extra fields. Use it
// only for large, upstream-owned documents (e.g. server definitions) where
// pinning every key would be brittle.
func assertHasFields(t *testing.T, path string, obj map[string]interface{}, s shape) {
	t.Helper()
	assertFields(t, path, obj, s, false)
}

func assertFields(t *testing.T, path string, obj map[string]interface{}, s shape, exact bool) {
	t.Helper()
	for key, spec := range s {
		optional := strings.HasPrefix(spec, "?")
		kinds := strings.Split(strings.TrimPrefix(spec, "?"), "|")

		v, present := obj[key]
		if !present {
			if !optional {
				t.Errorf("%s: missing field %q (expected %s)", path, key, spec)
			}
			continue
		}
		got := kindOf(v)
		ok := false
		for _, k := range kinds {
			if k == "any" || k == got {
				ok = true
				break
			}
		}
		if !ok {
			t.Errorf("%s.%s: expected %s, got %s", path, key, strings.Join(kinds, "|"), got)
		}
	}

	if exact {
		var extra []string
		for key := range obj {
			if _, known := s[key]; !known {
				extra = append(extra, key)
			}
		}
		if len(extra) > 0 {
			sort.Strings(extra)
			t.Errorf("%s: unexpected field(s) %v; update the contract only if the API change is intentional", path, extra)
		}
	}
}

// assertErrorBody pins the standard panel error envelope:
// {"error": {"msg": "...", "code": "...", "metadata": {...}?}}.
// If code is non-empty it must match exactly.
func assertErrorBody(t *testing.T, res *httptest.ResponseRecorder, code string) {
	t.Helper()
	body := expectObject(t, res)
	assertShape(t, "$", body, errorEnvelopeShape)
	inner := asObject(t, "$.error", body["error"])
	assertShape(t, "$.error", inner, errorShape)
	if code != "" && inner["code"] != code {
		t.Errorf("$.error.code: expected %q, got %v", code, inner["code"])
	}
}

func kindOf(v interface{}) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case json.Number, float64:
		return "number"
	case bool:
		return "bool"
	case []interface{}:
		return "array"
	case map[string]interface{}:
		return "object"
	default:
		return "unknown"
	}
}

func truncate(s string) string {
	if len(s) > 500 {
		return s[:500] + "..."
	}
	return s
}

// Shared contracts, mirroring the upstream view models.

var errorEnvelopeShape = shape{"error": "object"}

var errorShape = shape{
	"msg":      "string",
	"code":     "string",
	"metadata": "?object",
}

// models.UserView as returned by the API (password fields are write-only
// and must never be echoed back).
var userShape = shape{
	"id":                     "number",
	"username":               "string",
	"email":                  "string",
	"otpActive":              "bool",
	"allowPasswordlessLogin": "bool",
}

// pufferpanel.Paging
var pagingShape = shape{
	"page":     "number",
	"pageSize": "number",
	"maxSize":  "number",
	"total":    "number",
}

// models.NodeView, full (as seen on /api/nodes).
var nodeShape = shape{
	"id":          "number",
	"name":        "string",
	"publicHost":  "string",
	"privateHost": "string",
	"publicPort":  "number",
	"privatePort": "number",
	"sftpPort":    "number",
	"isLocal":     "bool",
	// Fugu identity additions
	"nickname":    "string",
	"displayName": "string",
}

// models.NodeView embedded in a server view, after RemoveServerPrivateInfo
// scrubbed the private host/port.
var serverNodeShape = shape{
	"id":         "number",
	"name":       "string",
	"publicHost": "string",
	"publicPort": "number",
	"sftpPort":   "number",
	"isLocal":    "bool",
	// Fugu identity additions
	"nickname":    "string",
	"displayName": "string",
}

// models.ServerView as returned to clients.
var serverShape = shape{
	"id":           "string",
	"name":         "string",
	"node":         "object",
	"ip":           "?string",
	"port":         "?number",
	"type":         "string",
	"icon":         "?string",
	"canGetStatus": "?bool",
	// never populated by panel endpoints today, but part of the view model
	"nodeId": "?number",
	"data":   "?any",
	"users":  "?array",
	// Fugu identity additions, absent when unset
	"slug":             "?string",
	"bannerUrl":        "?string",
	"iconUrl":          "?string",
	"defaultBannerUrl": "?string",
}

// models.ServerIdentityView (Fugu identity endpoints)
var serverIdentityShape = shape{
	"slug":             "?string",
	"bannerUrl":        "?string",
	"iconUrl":          "?string",
	"defaultBannerUrl": "?string",
}

// models.PermissionView
var permissionShape = shape{
	"serverIdentifier": "?string",
	"scopes":           "array",
}
