package contract

import (
	"fmt"
	"net/http"
	"testing"
)

func TestContractSelf(t *testing.T) {
	res := call(t, http.MethodGet, "/api/self", nil, loginOnlyUser.Token)
	expectStatus(t, res, http.StatusOK)

	if cc := res.Header().Get("Cache-Control"); cc != "no-store" {
		t.Errorf("Cache-Control: expected no-store on /api responses, got %q", cc)
	}
	if res.Header().Get("X-API-Version") == "" {
		t.Errorf("X-API-Version header missing")
	}

	body := expectObject(t, res)
	assertShape(t, "$", body, userShape)
	if body["username"] != loginOnlyUser.User.Username {
		t.Errorf("username: expected %s, got %v", loginOnlyUser.User.Username, body["username"])
	}
	if body["email"] != loginOnlyUser.User.Email {
		t.Errorf("email: expected %s, got %v", loginOnlyUser.User.Email, body["email"])
	}
}

func TestContractUsers(t *testing.T) {
	t.Run("List", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)

		body := expectObject(t, res)
		assertShape(t, "$", body, shape{"users": "array", "paging": "object"})

		paging := asObject(t, "$.paging", body["paging"])
		assertShape(t, "$.paging", paging, pagingShape)
		assertNumber(t, "$.paging.page", paging["page"], 1)
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 20)
		assertNumber(t, "$.paging.maxSize", paging["maxSize"], 100)

		users := asArray(t, "$.users", body["users"])
		if len(users) == 0 {
			t.Fatalf("expected seeded users in list")
		}
		for i, u := range users {
			assertShape(t, fmt.Sprintf("$.users[%d]", i), asObject(t, "$.users[]", u), userShape)
		}
	})

	t.Run("ListPagination", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users?limit=2&page=2", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		paging := asObject(t, "$.paging", body["paging"])
		assertNumber(t, "$.paging.page", paging["page"], 2)
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 2)
		if n := len(asArray(t, "$.users", body["users"])); n > 2 {
			t.Errorf("expected at most 2 users with limit=2, got %d", n)
		}
	})

	t.Run("ListLimitIsClamped", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users?limit=1000", nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		paging := asObject(t, "$.paging", expectObject(t, res)["paging"])
		assertNumber(t, "$.paging.pageSize", paging["pageSize"], 100)
	})

	t.Run("ListFilterByUsername", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users?username="+loginOnlyUser.User.Username, nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		users := asArray(t, "$.users", body["users"])
		if len(users) != 1 {
			t.Fatalf("expected exactly 1 user, got %d", len(users))
		}
		if asObject(t, "$.users[0]", users[0])["username"] != loginOnlyUser.User.Username {
			t.Errorf("filter returned wrong user: %v", users[0])
		}
		assertNumber(t, "$.paging.total", asObject(t, "$.paging", body["paging"])["total"], 1)
	})

	t.Run("Get", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/users/%d", loginOnlyUser.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, userShape)
		assertNumber(t, "$.id", body["id"], int64(loginOnlyUser.User.ID))
	})

	t.Run("GetUnknownIs404", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users/999999", nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("GetNonNumericIs400", func(t *testing.T) {
		res := call(t, http.MethodGet, "/api/users/abc", nil, adminUser.Token)
		expectStatus(t, res, http.StatusBadRequest)
		assertErrorBody(t, res, "")
	})

	t.Run("GetPerms", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/users/%d/perms", loginOnlyUser.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, permissionShape)
		scopes := asArray(t, "$.scopes", body["scopes"])
		if len(scopes) != 1 || scopes[0] != "login" {
			t.Errorf("scopes: expected [\"login\"], got %v", scopes)
		}
	})

	t.Run("GetPermsEmptyIsArrayNotNull", func(t *testing.T) {
		res := call(t, http.MethodGet, fmt.Sprintf("/api/users/%d/perms", noScopeUser.User.ID), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, permissionShape)
		if n := len(asArray(t, "$.scopes", body["scopes"])); n != 0 {
			t.Errorf("expected no scopes, got %d", n)
		}
	})

	t.Run("CreateGetDelete", func(t *testing.T) {
		res := call(t, http.MethodPost, "/api/users", map[string]string{
			"username": "contractcreated",
			"email":    "created@contract.test",
			"password": "contract-created-pw",
		}, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		body := expectObject(t, res)
		assertShape(t, "$", body, userShape)
		if body["username"] != "contractcreated" || body["email"] != "created@contract.test" {
			t.Errorf("created user echoed wrong data: %v", body)
		}

		id := body["id"]
		res = call(t, http.MethodGet, fmt.Sprintf("/api/users/%v", id), nil, adminUser.Token)
		expectStatus(t, res, http.StatusOK)
		assertShape(t, "$", expectObject(t, res), userShape)

		res = call(t, http.MethodDelete, fmt.Sprintf("/api/users/%v", id), nil, adminUser.Token)
		expectStatus(t, res, http.StatusNoContent)

		res = call(t, http.MethodGet, fmt.Sprintf("/api/users/%v", id), nil, adminUser.Token)
		expectStatus(t, res, http.StatusNotFound)
	})

	t.Run("CreateValidation", func(t *testing.T) {
		cases := map[string]struct {
			body map[string]string
			code string
		}{
			"MissingUsername": {map[string]string{"email": "x@contract.test", "password": "pw-12345678"}, "ErrFieldRequired"},
			"MissingEmail":    {map[string]string{"username": "contractnoemail", "password": "pw-12345678"}, "ErrFieldRequired"},
			"MissingPassword": {map[string]string{"username": "contractnopw", "email": "nopw@contract.test"}, "ErrFieldRequired"},
			"BadEmail":        {map[string]string{"username": "contractbademail", "email": "not-an-email", "password": "pw-12345678"}, "ErrFieldNotEmail"},
			"ShortUsername":   {map[string]string{"username": "abc", "email": "short@contract.test", "password": "pw-12345678"}, "ErrFieldLength"},
		}
		for name, c := range cases {
			t.Run(name, func(t *testing.T) {
				res := call(t, http.MethodPost, "/api/users", c.body, adminUser.Token)
				expectStatus(t, res, http.StatusBadRequest)
				assertErrorBody(t, res, c.code)
			})
		}
	})
}

// assertNumber compares a decoded JSON number with an integer.
func assertNumber(t *testing.T, path string, v interface{}, want int64) {
	t.Helper()
	n, ok := v.(interface{ Int64() (int64, error) })
	if !ok {
		t.Errorf("%s: expected number, got %s", path, kindOf(v))
		return
	}
	got, err := n.Int64()
	if err != nil || got != want {
		t.Errorf("%s: expected %d, got %v", path, want, v)
	}
}
