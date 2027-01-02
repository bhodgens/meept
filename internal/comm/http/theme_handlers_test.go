package http

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/theme"
)

func themeTestRoles(base byte) map[string]string {
	const digits = "0123456789ABCDEF"
	roles := make(map[string]string, len(theme.FrozenRoles))
	for i, r := range theme.FrozenRoles {
		v := (base + byte(i*7)) & 0xFF
		roles[r] = "#" + string([]byte{
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[(v>>4)&0xF], digits[v&0xF],
			digits[v&0xF], digits[(v>>4)&0xF],
		})
	}
	return roles
}

func themeRequestBody(t *testing.T, name string, roles map[string]string) *strings.Reader {
	t.Helper()
	b, err := json.Marshal(map[string]any{"name": name, "roles": roles})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}
	return strings.NewReader(string(b))
}

func TestThemesGet_EmptyWhenNoFile(t *testing.T) {
	t.Setenv("MEEPT_HOME", t.TempDir())
	_, mux := newMainConfigTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "/api/v1/themes", http.NoBody)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	var body struct {
		Themes map[string]map[string]string `json:"themes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode: %v; body: %s", err, w.Body.String())
	}
	if body.Themes == nil || len(body.Themes) != 0 {
		t.Errorf("themes = %v, want empty object", body.Themes)
	}
	if strings.TrimSpace(w.Body.String()) != `{"themes":{}}` {
		t.Errorf("body = %s, want {\"themes\":{}}", w.Body.String())
	}
}

func TestThemesPost_ValidWritesAndGetReturns(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	_, mux := newMainConfigTestServer(t)

	roles := themeTestRoles(0x21)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/themes", themeRequestBody(t, "my-theme", roles))
	req.RemoteAddr = "127.0.0.1:40001" // POST is loopback-gated (G-08)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("POST status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	var saved map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &saved); err != nil {
		t.Fatalf("decode POST: %v", err)
	}
	if saved["status"] != "saved" || saved["name"] != "my-theme" {
		t.Errorf("POST body = %v, want status=saved name=my-theme", saved)
	}

	// File written at <MEEPT_HOME>/theme.json5 with 0600.
	path := filepath.Join(home, "theme.json5")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat written theme file: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %o, want 600", fi.Mode().Perm())
	}

	// GET returns the saved variant only.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/themes", http.NoBody)
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET status = %d, want 200; body: %s", w.Code, w.Body.String())
	}
	var body struct {
		Themes map[string]map[string]string `json:"themes"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode GET: %v", err)
	}
	got, ok := body.Themes["my-theme"]
	if !ok {
		t.Fatalf("GET themes = %v, missing my-theme", body.Themes)
	}
	if len(got) != len(theme.FrozenRoles) {
		t.Errorf("my-theme has %d roles, want %d", len(got), len(theme.FrozenRoles))
	}
	for r, want := range roles {
		if got[r] != want {
			t.Errorf("my-theme.%s = %q, want %q", r, got[r], want)
		}
	}
}

func TestThemesPost_InvalidReturns400(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	_, mux := newMainConfigTestServer(t)

	badHex := themeTestRoles(0x22)
	badHex["primary"] = "#12345"
	short := map[string]string{"primary": "#112233"}

	cases := []struct {
		name string
		body string
	}{
		{"bad-name", `{"name":"BAD","roles":` + mustJSON(t, themeTestRoles(0x23)) + `}`},
		{"short-roles", `{"name":"my-theme","roles":` + mustJSON(t, short) + `}`},
		{"bad-hex", `{"name":"my-theme","roles":` + mustJSON(t, badHex) + `}`},
		{"bad-json", `{"name":`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, "/api/v1/themes", strings.NewReader(tc.body))
			req.RemoteAddr = "127.0.0.1:40001" // POST is loopback-gated (G-08)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400; body: %s", w.Code, w.Body.String())
			}
			var env map[string]string
			if err := json.Unmarshal(w.Body.Bytes(), &env); err != nil {
				t.Fatalf("decode error envelope: %v; body: %s", err, w.Body.String())
			}
			if env["error"] == "" {
				t.Errorf("error envelope missing message: %s", w.Body.String())
			}
		})
	}
	if _, err := os.Stat(filepath.Join(home, "theme.json5")); !os.IsNotExist(err) {
		t.Errorf("theme file written on rejected POSTs (stat err=%v)", err)
	}
}

// TestThemesPost_RemoteRejected pins G-08: the theme write endpoint writes
// <MEEPT_HOME>/theme.json5 and matches the sibling main-config write policy
// (loopback only). A remote caller gets 403 and nothing is written.
func TestThemesPost_RemoteRejected(t *testing.T) {
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	_, mux := newMainConfigTestServer(t)

	roles := themeTestRoles(0x31)
	req := httptest.NewRequest(http.MethodPost, "/api/v1/themes", themeRequestBody(t, "remote-theme", roles))
	req.RemoteAddr = "203.0.113.5:5555"
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)

	if w.Code != http.StatusForbidden {
		t.Fatalf("remote POST status = %d, want 403; body: %s", w.Code, w.Body.String())
	}
	// R3-01: the refusal must name the loopback restriction clearly so a
	// remote web client understands why palette save cannot persist.
	var forbidden map[string]string
	if err := json.Unmarshal(w.Body.Bytes(), &forbidden); err != nil {
		t.Fatalf("decode 403 body: %v; body: %s", err, w.Body.String())
	}
	msg := strings.ToLower(forbidden["error"])
	if !strings.Contains(msg, "loopback") || !strings.Contains(msg, "restricted") {
		t.Errorf("403 error = %q, want it to state the loopback restriction", forbidden["error"])
	}
	if _, err := os.Stat(filepath.Join(home, "theme.json5")); !os.IsNotExist(err) {
		t.Errorf("theme file written by a remote caller (stat err=%v)", err)
	}
	// The owner's read surface stays reachable from any client.
	req = httptest.NewRequest(http.MethodGet, "/api/v1/themes", http.NoBody)
	req.RemoteAddr = "203.0.113.5:5555"
	w = httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Errorf("remote GET status = %d, want 200", w.Code)
	}
}

// TestThemesPost_OffHostConfigGateMatrix pins the allow_remote_config matrix
// for POST /api/v1/themes: loopback always admitted; remote admitted only when
// the flag is on AND a validated credential context is present.
func TestThemesPost_OffHostConfigGateMatrix(t *testing.T) {
	const remote = "203.0.113.5:5555"
	const loopback = "127.0.0.1:40001"

	cases := []struct {
		name  string
		addr  string
		allow bool
		cred  string
		want  int
	}{
		{"loopback flag off", loopback, false, "", http.StatusOK},
		{"loopback flag on no cred", loopback, true, "", http.StatusOK},
		{"remote flag off authenticated key", remote, false, "key", http.StatusForbidden},
		{"remote flag off identity", remote, false, "identity", http.StatusForbidden},
		{"remote flag on no cred", remote, true, "", http.StatusForbidden},
		{"remote flag on authenticated key", remote, true, "key", http.StatusOK},
		{"remote flag on identity", remote, true, "identity", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("MEEPT_HOME", home)
			_, mux := newMainConfigTestServerWithConfig(t, ServerConfig{AllowRemoteConfig: tc.allow})

			roles := themeTestRoles(0x41)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/themes", themeRequestBody(t, "matrix-theme", roles))
			req.RemoteAddr = tc.addr
			req = mainConfigReqWithCred(req, tc.cred)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, req)

			if w.Code != tc.want {
				t.Fatalf("POST status = %d, want %d; body: %s", w.Code, tc.want, w.Body.String())
			}
			themePath := filepath.Join(home, "theme.json5")
			if tc.want == http.StatusOK {
				data, err := os.ReadFile(themePath)
				if err != nil {
					t.Fatalf("theme.json5 not written on admitted POST: %v", err)
				}
				if !strings.Contains(string(data), "matrix-theme") {
					t.Errorf("theme.json5 missing saved variant: %s", data)
				}
			} else if _, err := os.Stat(themePath); !os.IsNotExist(err) {
				t.Errorf("theme.json5 written on denied POST (stat err=%v)", err)
			}
		})
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(b)
}
