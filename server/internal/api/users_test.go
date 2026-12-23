package api

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"mahoujin/server/internal/store"
)

func TestUserManagementAndLiveCredentials(t *testing.T) {
	s, err := store.Open(filepath.Join(t.TempDir(), "accounts.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	var logs bytes.Buffer
	const admin = "configured-admin"
	app := New(s, nil, admin, "", slog.New(slog.NewJSONHandler(&logs, nil)))
	request := func(token, method, path, body string, status int, out any) string {
		t.Helper()
		r := performRequest(app, method, "/api/v1"+path, body, token)
		assertStatus(t, r, status)
		if r.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("account responses must never be cached")
		}
		if out != nil {
			if err := json.Unmarshal(r.Body.Bytes(), out); err != nil {
				t.Fatal(err)
			}
		}
		return r.Body.String()
	}
	request("", "GET", "/users", "", 401, nil)
	request(admin, "PATCH", "/users/admin", `{"enabled":false}`, 403, nil)
	request(admin, "DELETE", "/users/admin", "", 403, nil)
	request(admin, "POST", "/users/admin/tokens", `{"name":"web"}`, 403, nil)
	for _, body := range []string{`{}`, `{"username":" "}`, `{"username":"Alice","role":"superuser"}`,
		`{"username":"Alice","expiresAt":"never"}`, `{"username":"Alice","id":"admin"}`} {
		request(admin, "POST", "/users", body, 400, nil)
	}
	var created struct {
		User  store.User `json:"user"`
		Token string     `json:"token"`
	}
	request(admin, "POST", "/users", `{"username":" Alice "}`, 201, &created)
	if created.User.Username != "Alice" || created.User.Role != "user" || !created.User.Enabled || created.Token == "" {
		t.Fatal("missing initial credential or invalid account defaults")
	}
	request(admin, "POST", "/users", `{"username":"alice"}`, 409, nil)
	target := "/users/" + created.User.ID
	tokens := target + "/tokens"
	first := created.Token
	var me store.User
	request(first, "GET", "/me", "", 200, &me)
	if me.ID != created.User.ID || me.LastActiveAt == nil {
		t.Fatalf("unexpected identity %+v", me)
	}
	request(first, "GET", "/users", "", 403, nil)
	request(first, "POST", "/users", `{"username":"Eve","role":"admin"}`, 403, nil)
	request(first, "PATCH", target, `{"role":"admin"}`, 403, nil)
	request(first, "GET", tokens, "", 403, nil)
	request(first, "POST", tokens, `{"name":"web"}`, 403, nil)
	request(admin, "PATCH", target, `{"role":"bogus"}`, 400, nil)
	request(admin, "PATCH", target, `{"expiresAt":"never"}`, 400, nil)
	request(admin, "PATCH", target, `{"role":"admin","username":"小明"}`, 200, nil)
	request(first, "GET", "/users", "", 200, nil)
	request(first, "PATCH", target, `{"enabled":false}`, 403, nil)
	request(first, "DELETE", target, "", 403, nil)
	request(first, "POST", tokens, `{"name":"rotate","reset":true}`, 403, nil)
	request(admin, "PATCH", target, `{"role":"user","expiresAt":"2020-01-01T00:00:00+08:00"}`, 200, nil)
	request(first, "GET", "/me", "", 401, nil)
	request(admin, "PATCH", target, `{"username":"小李"}`, 200, nil)
	request(first, "GET", "/me", "", 401, nil)
	request(admin, "PATCH", target, `{"expiresAt":null}`, 200, nil)
	request(first, "GET", "/me", "", 200, &me)
	if me.Username != "小李" || me.Role != "user" || me.ExpiresAt != nil {
		t.Fatalf("unexpected live account changes: %+v", me)
	}
	request(first, "GET", "/users", "", 403, nil)
	request(admin, "PATCH", target, `{"enabled":false}`, 200, nil)
	request(first, "GET", "/me", "", 401, nil)
	request(admin, "PATCH", target, `{"enabled":true}`, 200, nil)
	request(first, "GET", "/me", "", 200, nil)

	var issued struct {
		Token string `json:"token"`
	}
	request(admin, "POST", tokens, `{"name":"Agent"}`, 201, &issued)
	second := issued.Token
	request(second, "GET", "/me", "", 200, &me)
	if me.ID != created.User.ID || first == second {
		t.Fatal("personal tokens must be different but map to the same identity")
	}
	var listed struct {
		Items []store.UserToken `json:"items"`
	}
	payload := request(admin, "GET", tokens, "", 200, &listed)
	if len(listed.Items) != 2 {
		t.Fatal("expected two active credentials")
	}
	var agentID string
	for _, item := range listed.Items {
		if item.Name == "Agent" {
			agentID = item.ID
		}
	}
	request(admin, "DELETE", "/users/other/tokens/"+agentID, "", 404, nil)
	request(second, "GET", "/me", "", 200, nil)
	request(admin, "DELETE", tokens+"/"+agentID, "", 204, nil)
	request(second, "GET", "/me", "", 401, nil)
	request(first, "GET", "/me", "", 200, nil)
	request(admin, "POST", tokens, `{"name":"Web","reset":true}`, 201, &issued)
	request(first, "GET", "/me", "", 401, nil)
	request(issued.Token, "GET", "/me", "", 200, nil)
	payload += request(admin, "GET", "/users", "", 200, nil)
	request(admin, "DELETE", target, "", 204, nil)
	request(issued.Token, "GET", "/me", "", 401, nil)
	request(admin, "POST", tokens, `{"name":"web"}`, 404, nil)
	if strings.Contains(request(admin, "GET", "/users", "", 200, nil), created.User.ID) {
		t.Fatal("deleted user still listed")
	}
	for _, secret := range []string{first, second, issued.Token} {
		if strings.Contains(payload+logs.String(), secret) {
			t.Fatal("personal token disclosed after issuance")
		}
	}
}
