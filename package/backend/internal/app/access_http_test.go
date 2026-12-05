package app

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"prism/internal/access"
	"prism/internal/config"
	"prism/internal/gallery"
)

func TestBrowserSessionLifecycle(t *testing.T) {
	client := newGalleryClient(t)
	call := func(method, path, body string, cookie *http.Cookie, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://localhost"+path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		client.h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: got %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	call("POST", "/api/setup", `{"password":"短","server":true,"mcp":true}`, nil, 400)
	w := call("POST", "/api/setup", `{"password":"初次登录","server":true,"mcp":true}`, nil, 204)
	first := w.Result().Cookies()[0]
	if !first.HttpOnly || first.SameSite != http.SameSiteStrictMode || first.Path != "/" || len(first.Value) != 43 || first.MaxAge != 0 || !first.Expires.IsZero() {
		t.Fatalf("bad cookie attributes")
	}
	saved, err := config.Load(client.app.home)
	if err != nil || !saved.Setup.Done || !saved.Server.LAN || !saved.MCP.Enabled || !strings.HasPrefix(saved.Security.Password, "$argon2id$") || strings.Contains(saved.Security.Password, "初次登录") {
		t.Fatalf("invalid persisted configuration: %v", err)
	}
	call("GET", "/api/info", "", first, 200)
	for _, path := range []string{"/api/info", "/media/missing", "/api/events", "/api/mcp/keys"} {
		call("GET", path, "", nil, 401)
	}
	if body := call("GET", "/api/access", "", nil, 200).Body.String(); body != `{"locked":true,"password":{"minLength":4}}` && body != `{"password":{"minLength":4},"locked":true}` {
		t.Fatalf("unexpected locked state: %s", body)
	}
	call("POST", "/api/setup", `{"server":false,"mcp":false}`, first, 409)
	second := call("POST", "/api/session", `{"password":"初次登录"}`, nil, 204).Result().Cookies()[0]
	call("PUT", "/api/access/password", `{"current":"incorrect","next":"new password"}`, first, 401)
	call("PUT", "/api/access/password", `{"current":"初次登录","next":"new password"}`, first, 204)
	call("GET", "/api/info", "", first, 200)
	call("GET", "/api/info", "", second, 401)
	for i := 0; i < 4; i++ {
		call("POST", "/api/session", `{"password":"wrong"}`, nil, 401)
	}
	w = call("POST", "/api/session", `{"password":"wrong"}`, nil, 429)
	if w.Header().Get("Retry-After") != "30" || !strings.Contains(w.Body.String(), `"retryIn":30`) {
		t.Fatal(w.Body)
	}
	call("POST", "/api/session", `{"password":"new password"}`, nil, 429)

	// The existing SSE connection receives only a minimal access event and closes.
	server := httptest.NewServer(client.h)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(first)
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	stream := bufio.NewReader(resp.Body)
	for {
		line, err := stream.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "event: access\n" {
			_, err = stream.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			break
		}
	}
	call("DELETE", "/api/session", "", first, 204)
	tail, err := io.ReadAll(stream)
	if err != nil || !bytes.Contains(tail, []byte(`"locked":true`)) {
		t.Fatalf("live lock failed: %s %v", tail, err)
	}
	call("GET", "/api/info", "", first, 401)
	if err := client.app.ResetPassword(); err != nil {
		t.Fatal(err)
	}
	call("GET", "/api/info", "", nil, 200)
	saved, err = config.Load(client.app.home)
	if err != nil || saved.Security.Password != "" || saved.Security.PasswordChangedAt != "" || client.app.SessionValid(first.Value) {
		t.Fatal("reset did not clear password and sessions")
	}
}

func TestKeyScopeRotationAndRevocation(t *testing.T) {
	c := newGalleryClient(t)
	var existing, future gallery.Card
	c.request("POST", "/api/groups", map[string]string{"name": "Existing"}, 200, &existing)
	create := map[string]any{"name": "Viewer", "scope": map[string]any{"groupIds": []string{}, "future": true}, "permissions": map[string]any{"file": map[string]bool{"query": true}}}
	var issued access.Issued
	c.request("POST", "/api/mcp/keys", create, 200, &issued)
	if !strings.HasPrefix(issued.Secret, "prism_") || issued.Key.Last4 != issued.Secret[len(issued.Secret)-4:] {
		t.Fatal("wrong secret format")
	}
	db := c.app.session.Store
	if err := db.Read(t.Context(), func(tx *sql.Tx) error {
		var hash string
		if err := tx.QueryRow("SELECT secret_hash FROM mcp_keys WHERE id=?", issued.Key.ID).Scan(&hash); err != nil {
			return err
		}
		if len(hash) != 64 || strings.Contains(hash, issued.Secret) {
			return fmt.Errorf("wrong stored digest")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	c.request("POST", "/api/groups", map[string]string{"name": "Future"}, 200, &future)
	k, err := access.Authenticate(t.Context(), db, issued.Secret)
	if err != nil || !k.UsageUpdated || !k.Allows("file.query") || k.Allows("file.edit") || k.Contains(existing.ID) || !k.Contains(future.ID) {
		t.Fatalf("wrong grant: %+v, %v", k, err)
	}
	k, err = access.Authenticate(t.Context(), db, issued.Secret)
	if err != nil || k.UsageUpdated || k.LastUsedAt == nil {
		t.Fatal("unexpected usage update")
	}
	path := "/api/mcp/keys/" + issued.Key.ID
	c.request("PATCH", path, map[string]any{"name": "Replacement", "scope": map[string]any{"groupIds": []string{"missing"}, "future": false}}, 400, nil)
	var keys []access.Key
	data := c.request("GET", "/api/mcp/keys", nil, 200, &keys)
	if len(keys) != 1 || keys[0].Name != "Viewer" || !keys[0].Contains(future.ID) || bytes.Contains(data, []byte(issued.Secret)) {
		t.Fatal("failed scope change or list revealed the secret")
	}
	var newer access.Issued
	c.request("POST", path+"/regenerate", nil, 200, &newer)
	if _, err = access.Authenticate(t.Context(), db, issued.Secret); !errors.Is(err, access.ErrUnauthorized) {
		t.Fatal("old secret still works")
	}
	if _, err = access.Authenticate(t.Context(), db, newer.Secret); err != nil {
		t.Fatal(err)
	}
	c.request("DELETE", path, nil, 204, nil)
	if _, err = access.Authenticate(t.Context(), db, newer.Secret); !errors.Is(err, access.ErrUnauthorized) {
		t.Fatal("deleted key still works")
	}
	var status struct {
		MCP struct {
			Keys int `json:"keys"`
		} `json:"mcp"`
	}
	if err := json.Unmarshal(c.request("GET", "/api/access", nil, 200, nil), &status); err != nil || status.MCP.Keys != 0 {
		t.Fatal("incorrect key count")
	}
}
