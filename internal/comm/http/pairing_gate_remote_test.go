package http

// Gate tests pinning the C2 remote-pairing contract (iOS port wave 12, leaf
// 00T). These tests are written before the implementation (leaf 03) and
// intentionally reference the pinned exported API:
//
//   - PairingService retains NewPairingService(keyFn, logger).
//   - PairingService gains SetAllowRemotePairing(allow bool) and
//     SetCertFingerprintFn(fn func() string).
//   - HTTPTransportConfig gains AllowRemotePairing bool with json/toml tag
//     "allow_remote_pairing" (default false).
//   - Loopback callers are always allowed; non-loopback callers only when
//     allow-remote-pairing is true, else 403 with message
//     "pairing is restricted to loopback clients".
//   - GET /api/v1/pair/status 200 JSON adds "cert_sha256" (64 lowercase hex
//     when available) beside pairing/code_outstanding/expires_in_s.
//   - POST /api/v1/pair/exchange 200 JSON carries "api_key" and
//     "cert_sha256".
//
// Filename note: this file is pairing_gate_remote_test.go, NOT
// pairing_gate_ios_test.go as the leaf suggested: Go treats a `_ios.go`
// filename suffix as a GOOS=ios build constraint, so an `_ios_test.go` file
// is silently skipped on darwin/linux and the gate would never run.

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/auth"
)

const (
	pairingGateKey         = "test-dev-key-not-a-secret"
	pairingGateRemoteAddr  = "203.0.113.9:5555"
	pairingGateLoopback    = "127.0.0.1:5555"
	pairingGateStatusPath  = "/api/v1/pair/status"
	pairingGateExchange    = "/api/v1/pair/exchange"
	pairingGateFingerprint = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

var pairingGateHex64 = regexp.MustCompile(`^[0-9a-f]{64}$`)

// pairingGateService builds an armed PairingService in its DEFAULT state
// (remote pairing not enabled) with a deterministic cert fingerprint fn.
func pairingGateService(t *testing.T) *PairingService {
	t.Helper()
	p := NewPairingService(func() string { return pairingGateKey }, discardLogger())
	p.SetCertFingerprintFn(func() string { return pairingGateFingerprint })
	p.Activate()
	return p
}

// pairingGateCode reads the outstanding code from the service (same-package
// test) so the test drives the real Activate mint path.
func pairingGateCode(t *testing.T, p *PairingService) string {
	t.Helper()
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.code == "" {
		t.Fatal("pairingGateCode: no pairing code outstanding after Activate")
	}
	return p.code
}

func pairingGateDo(t *testing.T, p *PairingService, method, path, remoteAddr, body string) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if body != "" {
		rdr = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = remoteAddr
	w := httptest.NewRecorder()
	p.ServeHTTPForPath(w, req)
	return w
}

func pairingGateExchangeBody(code string) string {
	return `{"code":` + strconvQuote(code) + `}`
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

type pairingGateStatusReply struct {
	Pairing         bool   `json:"pairing"`
	CodeOutstanding bool   `json:"code_outstanding"`
	ExpiresInS      int    `json:"expires_in_s"`
	CertSHA256      string `json:"cert_sha256"`
}

type pairingGateExchangeReply struct {
	APIKey     string `json:"api_key"`
	CertSHA256 string `json:"cert_sha256"`
}

// T1: remote status and exchange are 403 by default; loopback keeps working
// and a refused remote attempt does not consume the outstanding code.
func TestPairingRemoteForbiddenByDefault(t *testing.T) {
	p := pairingGateService(t)
	code := pairingGateCode(t, p)

	// Remote status: 403 with the pinned message.
	w := pairingGateDo(t, p, http.MethodGet, pairingGateStatusPath, pairingGateRemoteAddr, "")
	if w.Code != http.StatusForbidden {
		t.Fatalf("remote status: code = %d body %s, want 403", w.Code, w.Body)
	}
	var refusal struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &refusal); err != nil {
		t.Fatalf("remote status refusal not JSON: %v (%s)", err, w.Body)
	}
	if refusal.Message != "pairing is restricted to loopback clients" {
		t.Fatalf("remote status message = %q, want loopback refusal", refusal.Message)
	}

	// Remote exchange: 403, and the code must survive for a loopback caller.
	w = pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateRemoteAddr,
		pairingGateExchangeBody(code))
	if w.Code != http.StatusForbidden {
		t.Fatalf("remote exchange: code = %d body %s, want 403", w.Code, w.Body)
	}
	if strings.Contains(w.Body.String(), pairingGateKey) {
		t.Fatalf("remote refusal leaked api_key: %s", w.Body)
	}

	// Loopback status still works.
	w = pairingGateDo(t, p, http.MethodGet, pairingGateStatusPath, pairingGateLoopback, "")
	if w.Code != http.StatusOK {
		t.Fatalf("loopback status: code = %d body %s, want 200", w.Code, w.Body)
	}
	var st pairingGateStatusReply
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("loopback status not JSON: %v (%s)", err, w.Body)
	}
	if !st.Pairing || !st.CodeOutstanding {
		t.Fatalf("loopback status = %+v, want pairing+code_outstanding true", st)
	}

	// Loopback exchange still succeeds with the untouched code.
	w = pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback,
		pairingGateExchangeBody(code))
	if w.Code != http.StatusOK {
		t.Fatalf("loopback exchange after refused remote attempt: code = %d body %s, want 200 (code must not be consumed by 403)", w.Code, w.Body)
	}
	var ex pairingGateExchangeReply
	if err := json.Unmarshal(w.Body.Bytes(), &ex); err != nil {
		t.Fatalf("loopback exchange not JSON: %v (%s)", err, w.Body)
	}
	if ex.APIKey != pairingGateKey {
		t.Fatalf("loopback exchange api_key = %q, want the service key", ex.APIKey)
	}
}

// T2: with AllowRemotePairing enabled, remote callers may read status and
// exchange the code; both responses carry the 64-hex cert_sha256.
func TestPairingRemoteAllowedWithFlagAndCertFingerprint(t *testing.T) {
	p := pairingGateService(t)
	p.SetAllowRemotePairing(true)
	code := pairingGateCode(t, p)

	// Remote status before exchange.
	w := pairingGateDo(t, p, http.MethodGet, pairingGateStatusPath, pairingGateRemoteAddr, "")
	if w.Code != http.StatusOK {
		t.Fatalf("remote status with flag: code = %d body %s, want 200", w.Code, w.Body)
	}
	var st pairingGateStatusReply
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("remote status not JSON: %v (%s)", err, w.Body)
	}
	if !st.Pairing || !st.CodeOutstanding {
		t.Fatalf("remote status = %+v, want pairing+code_outstanding true", st)
	}
	if st.CertSHA256 != pairingGateFingerprint {
		t.Fatalf("remote status cert_sha256 = %q, want fingerprint %q", st.CertSHA256, pairingGateFingerprint)
	}
	if !pairingGateHex64.MatchString(st.CertSHA256) {
		t.Fatalf("remote status cert_sha256 = %q, want 64 lowercase hex", st.CertSHA256)
	}

	// Remote exchange succeeds and returns both api_key and cert_sha256.
	w = pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateRemoteAddr,
		pairingGateExchangeBody(code))
	if w.Code != http.StatusOK {
		t.Fatalf("remote exchange with flag: code = %d body %s, want 200", w.Code, w.Body)
	}
	var ex pairingGateExchangeReply
	if err := json.Unmarshal(w.Body.Bytes(), &ex); err != nil {
		t.Fatalf("remote exchange not JSON: %v (%s)", err, w.Body)
	}
	if ex.APIKey != pairingGateKey {
		t.Fatalf("remote exchange api_key = %q, want the service key", ex.APIKey)
	}
	if ex.CertSHA256 != pairingGateFingerprint {
		t.Fatalf("remote exchange cert_sha256 = %q, want fingerprint %q", ex.CertSHA256, pairingGateFingerprint)
	}
	if !pairingGateHex64.MatchString(ex.CertSHA256) {
		t.Fatalf("remote exchange cert_sha256 = %q, want 64 lowercase hex", ex.CertSHA256)
	}

	// Status after exchange still reports the fingerprint, code consumed.
	w = pairingGateDo(t, p, http.MethodGet, pairingGateStatusPath, pairingGateRemoteAddr, "")
	if w.Code != http.StatusOK {
		t.Fatalf("remote status after exchange: code = %d body %s, want 200", w.Code, w.Body)
	}
	st = pairingGateStatusReply{}
	if err := json.Unmarshal(w.Body.Bytes(), &st); err != nil {
		t.Fatalf("remote status after exchange not JSON: %v (%s)", err, w.Body)
	}
	if st.CodeOutstanding {
		t.Fatalf("status after exchange = %+v, want code_outstanding false", st)
	}
	if st.CertSHA256 != pairingGateFingerprint {
		t.Fatalf("status after exchange cert_sha256 = %q, want fingerprint %q", st.CertSHA256, pairingGateFingerprint)
	}
}

// T3: the code is single-use and failures never leak api_key; wrong, reused,
// and missing codes share one uniform refusal shape.
func TestPairingCodeSingleUseAndNoKeyLeak(t *testing.T) {
	p := pairingGateService(t)
	code := pairingGateCode(t, p)

	first := pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback,
		pairingGateExchangeBody(code))
	if first.Code != http.StatusOK {
		t.Fatalf("first exchange: code = %d body %s, want 200", first.Code, first.Body)
	}
	if !strings.Contains(first.Body.String(), `"api_key"`) {
		t.Fatalf("first exchange body %s missing api_key", first.Body)
	}

	reuse := pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback,
		pairingGateExchangeBody(code))
	if reuse.Code != http.StatusForbidden {
		t.Fatalf("reused code: code = %d body %s, want 403", reuse.Code, reuse.Body)
	}

	wrong := pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback,
		pairingGateExchangeBody("deadbeefcafe"))
	missing := pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback, `{}`)

	for name, w := range map[string]*httptest.ResponseRecorder{
		"reused": reuse, "wrong": wrong, "missing": missing,
	} {
		if w.Code != http.StatusForbidden {
			t.Fatalf("%s code: status = %d body %s, want 403", name, w.Code, w.Body)
		}
		var got map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s refusal not JSON: %v (%s)", name, err, w.Body)
		}
		if _, hasKey := got["api_key"]; hasKey {
			t.Fatalf("%s refusal carries api_key: %s", name, w.Body)
		}
		if strings.Contains(w.Body.String(), pairingGateKey) {
			t.Fatalf("%s refusal leaked the service key: %s", name, w.Body)
		}
		if strings.Contains(w.Body.String(), code) {
			t.Fatalf("%s refusal echoed the pairing code: %s", name, w.Body)
		}
	}
	if reuse.Body.String() != wrong.Body.String() {
		t.Fatalf("reused vs wrong code refusal diverged (state oracle): %s vs %s", reuse.Body, wrong.Body)
	}
}

// T2 companion: enabling the flag must not narrow loopback access, and the
// config field tag contract is pinned at compile time once leaf 03 exists.
func TestPairingLoopbackAlwaysAllowedWhenFlagOn(t *testing.T) {
	p := pairingGateService(t)
	p.SetAllowRemotePairing(true)
	code := pairingGateCode(t, p)

	w := pairingGateDo(t, p, http.MethodGet, pairingGateStatusPath, pairingGateLoopback, "")
	if w.Code != http.StatusOK {
		t.Fatalf("loopback status with flag: code = %d body %s, want 200", w.Code, w.Body)
	}
	w = pairingGateDo(t, p, http.MethodPost, pairingGateExchange, pairingGateLoopback,
		pairingGateExchangeBody(code))
	if w.Code != http.StatusOK {
		t.Fatalf("loopback exchange with flag: code = %d body %s, want 200", w.Code, w.Body)
	}
}

// ---------------------------------------------------------------------------
// Off-host device pairing for multi-user installs (04-offhost/03).
//
// The setup pairing routes (POST /api/v1/setup/pair/code and
// POST /api/v1/setup/pair/exchange) are the multi-user (AuthStore != nil)
// pairing surface. They share the pairingRequestAllowed predicate with the
// legacy /api/v1/pair/* handshake: loopback always, remote only when
// transport.http.allow_remote_pairing is enabled.
// ---------------------------------------------------------------------------

// setupPairTestServer builds a Server backed by a seeded multi-user auth
// store (admin user + admin human identity) and registers the setup REST
// routes on a fresh mux.
func setupPairTestServer(t *testing.T, allowRemote bool) (*Server, *http.ServeMux, *auth.Store, *auth.User) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("MEEPT_HOME", home)
	store, err := auth.NewStore(filepath.Join(home, "users.json5"))
	if err != nil {
		t.Fatalf("setup-pair: NewStore: %v", err)
	}
	admin, err := store.AddUser("admin")
	if err != nil {
		t.Fatalf("setup-pair: AddUser: %v", err)
	}
	s := NewServer(ServerConfig{
		RequireAuth:        true,
		AuthStore:          store,
		AllowRemotePairing: allowRemote,
	}, &ConfigService{}, nil, nil, nil, discardLogger())
	if s == nil {
		t.Fatal("setup-pair: NewServer returned nil")
	}
	mux := http.NewServeMux()
	s.setupRESTRoutes(mux)
	return s, mux, store, admin
}

// setupPairRequest drives one request through mux. role "" sends no identity
// (unauthenticated); otherwise a *auth.Identity with that role is attached,
// matching what the multi-user auth middleware does.
func setupPairRequest(t *testing.T, mux *http.ServeMux, method, path, remoteAddr, role string, payload any) *httptest.ResponseRecorder {
	t.Helper()
	var rdr io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("setup-pair: marshal body: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req := httptest.NewRequest(method, path, rdr)
	req.RemoteAddr = remoteAddr
	if role != "" {
		ctx := context.WithValue(req.Context(), ctxIdentityKey{}, &auth.Identity{ //nolint:staticcheck // keyed by unexported type per project convention
			UserID:   "user-admin",
			UserName: "admin",
			Role:     role,
		})
		req = req.WithContext(ctx)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	return w
}

func setupPairErrorCode(t *testing.T, body *bytes.Buffer) string {
	t.Helper()
	var got struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(body.Bytes(), &got); err != nil {
		t.Fatalf("setup-pair: decode error body: %v (%s)", err, body.String())
	}
	return got.Code
}

func setupPairMintCode(t *testing.T, mux *http.ServeMux, remoteAddr string) string {
	t.Helper()
	w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", remoteAddr, auth.KeyRoleHuman, nil)
	if w.Code != http.StatusOK {
		t.Fatalf("setup-pair: POST pair/code = %d (%s), want 200", w.Code, w.Body.String())
	}
	var resp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
		t.Fatalf("setup-pair: decode pair/code: %v (%s)", err, w.Body.String())
	}
	if resp.Code == "" {
		t.Fatalf("setup-pair: pair/code returned empty code (%s)", w.Body.String())
	}
	return resp.Code
}

func TestSetupPairRemoteGateMatrix(t *testing.T) {
	const loopbackAddr = "127.0.0.1:41111"

	t.Run("flag off fails closed and keeps loopback", func(t *testing.T) {
		_, mux, _, _ := setupPairTestServer(t, false)

		// Loopback admin mints a code (loopback unchanged with the flag off).
		code := setupPairMintCode(t, mux, loopbackAddr)

		// Remote no identity -> 401; remote api-role -> 403 setup.forbidden;
		// remote human admin -> 403 setup.local_only.
		w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", pairingGateRemoteAddr, "", nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("remote pair/code without identity = %d (%s), want 401", w.Code, w.Body.String())
		}
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", pairingGateRemoteAddr, auth.KeyRoleAPI, nil)
		if w.Code != http.StatusForbidden || setupPairErrorCode(t, w.Body) != SetupCodeForbidden {
			t.Errorf("remote pair/code as api role = %d (%s), want 403 %s", w.Code, w.Body.String(), SetupCodeForbidden)
		}
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", pairingGateRemoteAddr, auth.KeyRoleHuman, nil)
		if w.Code != http.StatusForbidden || setupPairErrorCode(t, w.Body) != SetupCodeLocalOnly {
			t.Errorf("remote pair/code with flag off = %d (%s), want 403 %s", w.Code, w.Body.String(), SetupCodeLocalOnly)
		}

		// Remote exchange with the loopback-minted code -> 403 setup.local_only
		// and the code is NOT consumed (loopback exchange still succeeds).
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", pairingGateRemoteAddr, "",
			map[string]any{"code": code, "device_name": "e2e-remote"})
		if w.Code != http.StatusForbidden || setupPairErrorCode(t, w.Body) != SetupCodeLocalOnly {
			t.Fatalf("remote pair/exchange with flag off = %d (%s), want 403 %s", w.Code, w.Body.String(), SetupCodeLocalOnly)
		}
		if strings.Contains(w.Body.String(), "api_key") {
			t.Errorf("remote refusal leaked api_key: %s", w.Body.String())
		}
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", loopbackAddr, "",
			map[string]any{"code": code, "device_name": "e2e-loopback"})
		if w.Code != http.StatusOK {
			t.Fatalf("loopback pair/exchange after refused remote attempt = %d (%s), want 200 (code must survive a 403)", w.Code, w.Body.String())
		}
	})

	t.Run("flag on admits remote admin mint and remote exchange", func(t *testing.T) {
		_, mux, _, _ := setupPairTestServer(t, true)

		// Admin identity is still required off-host: no identity -> 401,
		// api-role -> 403, human -> 200.
		w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", pairingGateRemoteAddr, "", nil)
		if w.Code != http.StatusUnauthorized {
			t.Errorf("remote pair/code without identity (flag on) = %d (%s), want 401", w.Code, w.Body.String())
		}
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/code", pairingGateRemoteAddr, auth.KeyRoleAPI, nil)
		if w.Code != http.StatusForbidden || setupPairErrorCode(t, w.Body) != SetupCodeForbidden {
			t.Errorf("remote pair/code as api role (flag on) = %d (%s), want 403 %s", w.Code, w.Body.String(), SetupCodeForbidden)
		}
		code := setupPairMintCode(t, mux, pairingGateRemoteAddr)

		// Remote unauthenticated exchange succeeds with cert_sha256 + instance.
		w = setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", pairingGateRemoteAddr, "",
			map[string]any{"code": code, "device_name": "e2e-remote-laptop"})
		if w.Code != http.StatusOK {
			t.Fatalf("remote pair/exchange (flag on) = %d (%s), want 200", w.Code, w.Body.String())
		}
		var ex map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &ex); err != nil {
			t.Fatalf("setup-pair: decode exchange: %v (%s)", err, w.Body.String())
		}
		if key, _ := ex["api_key"].(string); key == "" {
			t.Errorf("remote exchange returned no api_key (%s)", w.Body.String())
		}
		if id, _ := ex["device_id"].(string); id == "" {
			t.Errorf("remote exchange returned no device_id (%s)", w.Body.String())
		}
		if _, ok := ex["cert_sha256"].(string); !ok {
			t.Errorf("remote exchange response missing cert_sha256 string (%s)", w.Body.String())
		}
		inst, ok := ex["instance"].(map[string]any)
		if !ok {
			t.Errorf("remote exchange response missing instance object (%s)", w.Body.String())
		} else if _, ok := inst["tls_fingerprint"].(string); !ok {
			t.Errorf("remote exchange instance missing tls_fingerprint (%s)", w.Body.String())
		}

		// Single use: replay and wrong code share one uniform refusal.
		reuse := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", pairingGateRemoteAddr, "",
			map[string]any{"code": code})
		if reuse.Code != http.StatusForbidden || setupPairErrorCode(t, reuse.Body) != SetupCodePairInvalid {
			t.Fatalf("reused remote pair code = %d (%s), want 403 %s", reuse.Code, reuse.Body.String(), SetupCodePairInvalid)
		}
		wrong := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", pairingGateRemoteAddr, "",
			map[string]any{"code": "deadbeef"})
		if wrong.Code != http.StatusForbidden || setupPairErrorCode(t, wrong.Body) != SetupCodePairInvalid {
			t.Fatalf("wrong remote pair code = %d (%s), want 403 %s", wrong.Code, wrong.Body.String(), SetupCodePairInvalid)
		}
		if reuse.Body.String() != wrong.Body.String() {
			t.Errorf("reused vs wrong code refusal diverged (state oracle): %s vs %s", reuse.Body.String(), wrong.Body.String())
		}
	})
}

func TestSetupPairRevokeDropsPairingState(t *testing.T) {
	const loopbackAddr = "127.0.0.1:42222"
	s, mux, store, _ := setupPairTestServer(t, true)
	code := setupPairMintCode(t, mux, pairingGateRemoteAddr)

	w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", pairingGateRemoteAddr, "",
		map[string]any{"code": code, "device_name": "revoke-me"})
	if w.Code != http.StatusOK {
		t.Fatalf("setup-pair: remote exchange = %d (%s), want 200", w.Code, w.Body.String())
	}
	var ex struct {
		APIKey   string `json:"api_key"`
		DeviceID string `json:"device_id"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &ex); err != nil {
		t.Fatalf("setup-pair: decode exchange: %v (%s)", err, w.Body.String())
	}
	if ex.APIKey == "" || ex.DeviceID == "" {
		t.Fatalf("setup-pair: exchange missing api_key/device_id (%s)", w.Body.String())
	}

	svc := s.setupPairing()
	if svc.deviceCreatedAt(ex.DeviceID).IsZero() {
		t.Fatalf("setup-pair: created_at state not recorded for device %q", ex.DeviceID)
	}
	if _, err := store.Validate(ex.APIKey, time.Now()); err != nil {
		t.Fatalf("setup-pair: freshly minted device key rejected: %v", err)
	}

	// Roster lists the device.
	roster := setupPairRequest(t, mux, http.MethodGet, "/api/v1/setup/devices", loopbackAddr, auth.KeyRoleHuman, nil)
	if roster.Code != http.StatusOK || !strings.Contains(roster.Body.String(), ex.DeviceID) {
		t.Fatalf("setup-pair: GET devices = %d (%s), want 200 containing %s", roster.Code, roster.Body.String(), ex.DeviceID)
	}

	// Revoke off-host with the admin identity.
	revoke := setupPairRequest(t, mux, http.MethodDelete, "/api/v1/setup/devices/"+ex.DeviceID, pairingGateRemoteAddr, auth.KeyRoleHuman, nil)
	if revoke.Code != http.StatusNoContent {
		t.Fatalf("setup-pair: remote DELETE device = %d (%s), want 204", revoke.Code, revoke.Body.String())
	}
	// Associated in-memory pairing state is dropped, the key no longer
	// validates, and the roster no longer lists it.
	if ts := svc.deviceCreatedAt(ex.DeviceID); !ts.IsZero() {
		t.Errorf("setup-pair: revoke left pairing state for %q: %v", ex.DeviceID, ts)
	}
	if _, err := store.Validate(ex.APIKey, time.Now()); err == nil {
		t.Errorf("setup-pair: revoked device key still validates")
	}
	roster = setupPairRequest(t, mux, http.MethodGet, "/api/v1/setup/devices", loopbackAddr, auth.KeyRoleHuman, nil)
	if roster.Code != http.StatusOK {
		t.Fatalf("setup-pair: GET devices after revoke = %d (%s), want 200", roster.Code, roster.Body.String())
	}
	if strings.Contains(roster.Body.String(), ex.DeviceID) {
		t.Errorf("setup-pair: revoked device %s still in roster: %s", ex.DeviceID, roster.Body.String())
	}
}

func TestSetupPairExchangeRateLimited(t *testing.T) {
	_, mux, _, _ := setupPairTestServer(t, true)
	const peer = "127.0.0.1:43333"
	// Burst is setupPairExchangeBurst (5); the next attempt is 429.
	for i := range setupPairExchangeBurst {
		w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", peer, "",
			map[string]any{"code": "deadbeef"})
		if w.Code != http.StatusForbidden {
			t.Fatalf("setup-pair: attempt %d = %d (%s), want 403 invalid code", i+1, w.Code, w.Body.String())
		}
	}
	w := setupPairRequest(t, mux, http.MethodPost, "/api/v1/setup/pair/exchange", peer, "",
		map[string]any{"code": "deadbeef"})
	if w.Code != http.StatusTooManyRequests {
		t.Fatalf("setup-pair: over-burst exchange = %d (%s), want 429", w.Code, w.Body.String())
	}
	if w.Header().Get("Retry-After") == "" {
		t.Errorf("setup-pair: 429 response missing Retry-After header")
	}
}
