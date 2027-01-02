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
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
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
		var got map[string]json.RawMessage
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
