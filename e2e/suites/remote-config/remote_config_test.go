//go:build e2e

// Package remoteconfig covers the off-host (non-loopback) config surface
// contract C7 (plans/20270102-ios-parity): the opt-in
// transport.http.allow_remote_config flag.
//
// Scenarios:
//   - remote-config-01 (M): default flag off — a non-loopback AUTHENTICATED
//     client still gets 403 on GET/POST /api/v1/config/main and POST
//     /api/v1/themes; loopback behaviour is byte-identical (unchanged 200s).
//   - remote-config-02 (M): allow_remote_pairing=true + allow_remote_config=true
//     — a non-loopback client pairs (pair/exchange with the console code,
//     pins cert_sha256), then GET/POST config/main and POST themes answer 200;
//     invalid JSON5 still answers 400 without touching the file; a valid save
//     writes the .bak backup.
//   - remote-config-03 (S): fail closed — allow_remote_config=true with auth
//     disabled (no validated credential context) keeps remote config/main and
//     themes at 403; an unpaired remote client with require_auth gets 401 and
//     cannot pair off-host while allow_remote_pairing is off.
//   - remote-config-04 (S): docs wording pin — the main_config_handlers.go
//     comment and the http-api reference rows describe the allow_remote_config
//     rule (loopback always, authenticated remote when the flag is on).
package remoteconfig

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/e2e/harness"
)

const flagOffKey = "e2e-remote-config-flagoff-key"

// themeRoles is the full FrozenRoles role set with valid #RRGGBB values.
func themeRoles() map[string]string {
	frozen := []string{
		"primary", "primaryBright", "primaryDark", "primaryGlow", "accent",
		"secondary", "success", "warning", "error", "info",
		"background", "surface", "surfaceAlt", "border",
		"textPrimary", "textMuted", "terminalGreen", "terminalAmber",
		"backgroundTint",
	}
	roles := make(map[string]string, len(frozen))
	for i, r := range frozen {
		roles[r] = fmt.Sprintf("#%02X%02X%02X", 0x10+i, 0x20+i, 0x30+i)
	}
	return roles
}

func insecureClient() *http.Client {
	return &http.Client{
		Timeout: 20 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // self-signed scratch cert
		},
	}
}

// pinnedClient returns a client that refuses any server certificate whose
// leaf DER SHA-256 differs from pin (lowercase hex).
func pinnedClient(pin string) *http.Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true, //nolint:gosec // pin verified in VerifyPeerCertificate below
			VerifyPeerCertificate: func(rawCerts [][]byte, _ [][]*x509.Certificate) error {
				if len(rawCerts) == 0 {
					return fmt.Errorf("no peer certificate presented")
				}
				sum := sha256.Sum256(rawCerts[0])
				got := hex.EncodeToString(sum[:])
				if got != pin {
					return fmt.Errorf("server cert sha256 = %s, pinned %s", got, pin)
				}
				return nil
			},
		},
	}
	return &http.Client{Timeout: 20 * time.Second, Transport: tr}
}

// bindAllInterfaces rewrites the harness-picked loopback listener address to
// 0.0.0.0 on the same port so the suite can dial the daemon through a real
// non-loopback local address (same idiom as e2e/suites/setup-api).
func bindAllInterfaces(t *testing.T) harness.StartOption {
	t.Helper()
	return harness.WithConfigHook(func(cfg map[string]any) {
		tr, ok := cfg["transport"].(map[string]any)
		if !ok {
			t.Fatalf("remote-config: config has no transport map")
		}
		httpCfg, ok := tr["http"].(map[string]any)
		if !ok {
			t.Fatalf("remote-config: config has no transport.http map")
		}
		addr, ok := httpCfg["addr"].(string)
		if !ok {
			t.Fatalf("remote-config: config transport.http.addr is not a string")
		}
		_, port, err := net.SplitHostPort(addr)
		if err != nil {
			t.Fatalf("remote-config: split transport.http.addr %q: %v", addr, err)
		}
		httpCfg["addr"] = "0.0.0.0:" + port
	})
}

// nonLoopbackIPv4 returns a local non-loopback IPv4 address suitable for
// dialing the scratch daemon through a real non-loopback peer, or "" when the
// host has none (offline sandbox).
func nonLoopbackIPv4() string {
	ifaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, a := range addrs {
			var ip net.IP
			switch v := a.(type) {
			case *net.IPNet:
				ip = v.IP
			case *net.IPAddr:
				ip = v.IP
			default:
				continue
			}
			ip4 := ip.To4()
			if ip4 == nil || ip4.IsLoopback() || ip4.IsLinkLocalUnicast() || ip4.IsUnspecified() {
				continue
			}
			return ip4.String()
		}
	}
	return ""
}

// remoteBaseURL returns the daemon's https URL on a non-loopback local
// address, or skips when the host has none.
func remoteBaseURL(t *testing.T, s *harness.Stack) string {
	t.Helper()
	_, port, err := net.SplitHostPort(strings.TrimPrefix(s.HTTPBaseURL(), "https://"))
	if err != nil {
		t.Fatalf("remote-config: parse harness base URL %q: %v", s.HTTPBaseURL(), err)
	}
	lanIP := nonLoopbackIPv4()
	if lanIP == "" {
		t.Skip("remote-config: host has no non-loopback IPv4; cannot exercise the remote plane")
	}
	base := "https://" + net.JoinHostPort(lanIP, port)
	// Sanity: the daemon is reachable through the non-loopback address (this
	// proves the request peer is a real remote-plane peer, not 127.0.0.1).
	code, body := doReq(t, insecureClient(), base, http.MethodGet, "/health", "", nil)
	if code != http.StatusOK {
		t.Fatalf("remote-config: remote /health = %d (%s), want 200", code, body)
	}
	return base
}

// doReq sends one JSON request to base+path with an optional Bearer key and
// returns the status code and raw response body.
func doReq(t *testing.T, c *http.Client, base, method, path, key string, payload any) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var rdr io.Reader
	if payload != nil {
		raw, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("remote-config: marshal %s %s body: %v", method, path, err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, rdr)
	if err != nil {
		t.Fatalf("remote-config: build request: %v", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if key != "" {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatalf("remote-config: %s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

type mainConfigPayload struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Writable bool   `json:"writable"`
}

func readMainConfigPayload(t *testing.T, body string) mainConfigPayload {
	t.Helper()
	var p mainConfigPayload
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		t.Fatalf("remote-config: decode main config payload: %v (%s)", err, body)
	}
	return p
}

// withValidSavedComment returns old content plus a valid JSON5 comment so the
// written text differs from the original while staying parseable.
func withValidSavedComment(old string) string {
	return old + "\n// e2e remote-config edit\n"
}

// assertMainConfigWriteSucceeded runs the happy-path save checks: POST 200,
// file content updated, <path>.bak holds the previous content.
func assertMainConfigWriteSucceeded(t *testing.T, s *harness.Stack, key string, c *http.Client, base, old string) {
	t.Helper()
	cfgPath := filepath.Join(s.MeeptHome, "meept.json5")
	newContent := withValidSavedComment(old)

	code, body := doReq(t, c, base, http.MethodPost, "/api/v1/config/main", key, map[string]any{"content": newContent})
	if code != http.StatusOK {
		t.Fatalf("remote-config: POST /api/v1/config/main = %d (%s), want 200", code, body)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("remote-config: read config after save: %v", err)
	}
	if string(got) != newContent {
		t.Fatalf("remote-config: config file not updated:\n got %q\nwant %q", got, newContent)
	}
	bak, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		t.Fatalf("remote-config: .bak not written: %v", err)
	}
	if string(bak) != old {
		t.Fatalf("remote-config: .bak content mismatch:\n got %q\nwant %q", bak, old)
	}

	// JSON5 validation still rejects a bad body with 400 and leaves the file
	// (and its backup) untouched.
	code, body = doReq(t, c, base, http.MethodPost, "/api/v1/config/main", key, map[string]any{"content": "{ this is not json5"})
	if code != http.StatusBadRequest {
		t.Fatalf("remote-config: POST invalid JSON5 main config = %d (%s), want 400", code, body)
	}
	after, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("remote-config: read config after rejected save: %v", err)
	}
	if string(after) != newContent {
		t.Fatalf("remote-config: config changed on rejected write:\n got %q\nwant %q", after, newContent)
	}
	bakAfter, err := os.ReadFile(cfgPath + ".bak")
	if err != nil {
		t.Fatalf("remote-config: read .bak after rejected save: %v", err)
	}
	if string(bakAfter) != old {
		t.Fatalf("remote-config: .bak changed on rejected write:\n got %q\nwant %q", bakAfter, old)
	}
}

func themePayload(name string) map[string]any {
	return map[string]any{"name": name, "roles": themeRoles()}
}

// ---------------------------------------------------------------------------
// remote-config-01 (M): default flag off — remote stays forbidden, loopback
// is unchanged.
// ---------------------------------------------------------------------------

func TestFlagOffRemoteForbiddenLoopbackUnchanged(t *testing.T) {
	s := harness.Start(t,
		harness.WithConfigOverlay(map[string]any{
			"transport.http.require_auth": true,
			"transport.http.api_keys":     []string{flagOffKey},
			"transport.http.websocket":    true,
			// allow_remote_config deliberately absent: default off.
		}),
		bindAllInterfaces(t),
	)
	remoteBase := remoteBaseURL(t, s)
	loopBase := s.HTTPBaseURL()
	cfgPath := filepath.Join(s.MeeptHome, "meept.json5")
	themePath := filepath.Join(s.MeeptHome, "theme.json5")

	origCfg, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("remote-config-01: read config: %v", err)
	}

	// Non-loopback authenticated client: GET config/main -> 403.
	code, body := doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/config/main", flagOffKey, nil)
	if code != http.StatusForbidden {
		t.Fatalf("remote-config-01: remote authenticated GET config/main = %d (%s), want 403", code, body)
	}
	// Non-loopback authenticated client: POST config/main -> 403, file unchanged.
	code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/config/main", flagOffKey,
		map[string]any{"content": withValidSavedComment(string(origCfg))})
	if code != http.StatusForbidden {
		t.Fatalf("remote-config-01: remote authenticated POST config/main = %d (%s), want 403", code, body)
	}
	got, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatalf("remote-config-01: read config after denied save: %v", err)
	}
	if string(got) != string(origCfg) {
		t.Fatalf("remote-config-01: config changed on denied remote write")
	}
	// Non-loopback authenticated client: POST themes -> 403, file not written.
	code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/themes", flagOffKey,
		themePayload("e2e-remote-theme"))
	if code != http.StatusForbidden {
		t.Fatalf("remote-config-01: remote authenticated POST themes = %d (%s), want 403", code, body)
	}
	if _, err := os.Stat(themePath); !os.IsNotExist(err) {
		t.Fatalf("remote-config-01: theme.json5 written by denied remote POST (stat err=%v)", err)
	}

	// Loopback unchanged: GET config/main 200.
	code, body = doReq(t, insecureClient(), loopBase, http.MethodGet, "/api/v1/config/main", flagOffKey, nil)
	if code != http.StatusOK {
		t.Fatalf("remote-config-01: loopback GET config/main = %d (%s), want 200", code, body)
	}
	old := readMainConfigPayload(t, body).Content
	// Loopback unchanged: POST config/main 200 with .bak + JSON5 400.
	assertMainConfigWriteSucceeded(t, s, flagOffKey, insecureClient(), loopBase, old)
	// Loopback unchanged: POST themes 200.
	code, body = doReq(t, insecureClient(), loopBase, http.MethodPost, "/api/v1/themes", flagOffKey,
		themePayload("e2e-loopback-theme"))
	if code != http.StatusOK {
		t.Fatalf("remote-config-01: loopback POST themes = %d (%s), want 200", code, body)
	}
	if _, err := os.Stat(themePath); err != nil {
		t.Fatalf("remote-config-01: loopback theme save wrote no theme.json5: %v", err)
	}
}

// ---------------------------------------------------------------------------
// remote-config-02 (M): allow_remote_pairing + allow_remote_config — pair
// off-host (pinning cert_sha256), then config/main GET/POST + themes POST 200.
// ---------------------------------------------------------------------------

var pairingCodeRe = regexp.MustCompile(`one-time pairing code[^\n]*?: ([0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4})`)

func pairingCodeFromConsole(t *testing.T, s *harness.Stack) string {
	t.Helper()
	// The code is printed on stdout at boot (captured in the daemon log).
	deadline := time.Now().Add(5 * time.Second)
	for {
		data, err := os.ReadFile(s.Daemon.LogPath())
		if err == nil {
			if m := pairingCodeRe.FindSubmatch(data); m != nil {
				return string(m[1])
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("remote-config-02: no pairing code on daemon console; tail:\n%s", s.Daemon.LogTail())
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func TestFlagOnPairedRemoteAllowed(t *testing.T) {
	s := harness.Start(t,
		harness.WithConfigOverlay(map[string]any{
			"transport.http.require_auth":         true,
			"transport.http.websocket":            true,
			"transport.http.allow_remote_pairing": true,
			"transport.http.allow_remote_config":  true,
		}),
		bindAllInterfaces(t),
	)
	remoteBase := remoteBaseURL(t, s)
	code := pairingCodeFromConsole(t, s)

	// Pair status over the non-loopback peer reports an armed code and the
	// certificate pin to store.
	status, body := doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/pair/status", "", nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-02: remote GET /api/v1/pair/status = %d (%s), want 200", status, body)
	}
	var pairStatus struct {
		Armed           bool   `json:"pairing"`
		CodeOutstanding bool   `json:"code_outstanding"`
		CertSHA256      string `json:"cert_sha256"`
	}
	if err := json.Unmarshal([]byte(body), &pairStatus); err != nil {
		t.Fatalf("remote-config-02: decode pair status: %v (%s)", err, body)
	}
	if !pairStatus.CodeOutstanding {
		t.Fatalf("remote-config-02: pair status says no code outstanding (%s)", body)
	}
	pin := pairStatus.CertSHA256
	if len(pin) != 64 {
		t.Fatalf("remote-config-02: cert_sha256 = %q, want 64 hex chars", pin)
	}
	// Independently compute the leaf cert fingerprint from the TLS handshake
	// and confirm it matches the advertised pin.
	conn, err := tls.Dial("tcp", strings.TrimPrefix(remoteBase, "https://"), &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // fingerprint computed, not trusted yet
	})
	if err != nil {
		t.Fatalf("remote-config-02: TLS dial: %v", err)
	}
	sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	_ = conn.Close()
	if got := hex.EncodeToString(sum[:]); got != pin {
		t.Fatalf("remote-config-02: advertised cert_sha256 %s != live leaf %s", pin, got)
	}

	// From here on, pin the certificate: every request must present it.
	client := pinnedClient(pin)

	// Exchange the one-time code over the non-loopback peer.
	status, body = doReq(t, client, remoteBase, http.MethodPost, "/api/v1/pair/exchange", "",
		map[string]any{"code": code})
	if status != http.StatusOK {
		t.Fatalf("remote-config-02: remote POST /api/v1/pair/exchange = %d (%s), want 200", status, body)
	}
	var exchange struct {
		APIKey     string `json:"api_key"`
		CertSHA256 string `json:"cert_sha256"`
	}
	if err := json.Unmarshal([]byte(body), &exchange); err != nil {
		t.Fatalf("remote-config-02: decode exchange response: %v (%s)", err, body)
	}
	if exchange.APIKey == "" {
		t.Fatalf("remote-config-02: exchange returned no api_key (%s)", body)
	}
	if exchange.CertSHA256 != pin {
		t.Fatalf("remote-config-02: exchange cert_sha256 = %q, want pinned %q", exchange.CertSHA256, pin)
	}

	// Paired remote client: GET config/main -> 200.
	status, body = doReq(t, client, remoteBase, http.MethodGet, "/api/v1/config/main", exchange.APIKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-02: remote paired GET config/main = %d (%s), want 200", status, body)
	}
	old := readMainConfigPayload(t, body).Content
	if old == "" {
		t.Fatalf("remote-config-02: GET config/main returned empty content")
	}

	// Paired remote client: POST config/main 200, .bak written, bad JSON5 400.
	assertMainConfigWriteSucceeded(t, s, exchange.APIKey, client, remoteBase, old)

	// Paired remote client: POST themes -> 200 and theme.json5 persisted.
	status, body = doReq(t, client, remoteBase, http.MethodPost, "/api/v1/themes", exchange.APIKey,
		themePayload("e2e-remote-theme"))
	if status != http.StatusOK {
		t.Fatalf("remote-config-02: remote paired POST themes = %d (%s), want 200", status, body)
	}
	themeData, err := os.ReadFile(filepath.Join(s.MeeptHome, "theme.json5"))
	if err != nil {
		t.Fatalf("remote-config-02: read theme.json5: %v", err)
	}
	if !strings.Contains(string(themeData), "e2e-remote-theme") {
		t.Fatalf("remote-config-02: theme.json5 missing saved variant: %s", themeData)
	}
}

// ---------------------------------------------------------------------------
// remote-config-03 (S): allow_remote_config + no validated credential context
// fails closed (403 with auth off, 401 unpaired; can't pair off-host).
// ---------------------------------------------------------------------------

func TestRemoteConfigFailsClosedWithoutAuth(t *testing.T) {
	t.Run("auth_disabled", func(t *testing.T) {
		s := harness.Start(t,
			harness.WithConfigOverlay(map[string]any{
				"transport.http.require_auth":        false,
				"transport.http.allow_remote_config": true,
			}),
			bindAllInterfaces(t),
		)
		remoteBase := remoteBaseURL(t, s)
		themePath := filepath.Join(s.MeeptHome, "theme.json5")

		code, body := doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/config/main", "", nil)
		if code != http.StatusForbidden {
			t.Fatalf("remote-config-03: remote GET config/main with auth off = %d (%s), want 403 (fail closed)", code, body)
		}
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/config/main", "",
			map[string]any{"content": "{}\n"})
		if code != http.StatusForbidden {
			t.Fatalf("remote-config-03: remote POST config/main with auth off = %d (%s), want 403 (fail closed)", code, body)
		}
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/themes", "",
			themePayload("e2e-remote-authoff"))
		if code != http.StatusForbidden {
			t.Fatalf("remote-config-03: remote POST themes with auth off = %d (%s), want 403 (fail closed)", code, body)
		}
		if _, err := os.Stat(themePath); !os.IsNotExist(err) {
			t.Fatalf("remote-config-03: theme.json5 written with auth off (stat err=%v)", err)
		}
		// Loopback is still allowed with auth disabled.
		code, body = doReq(t, insecureClient(), s.HTTPBaseURL(), http.MethodGet, "/api/v1/config/main", "", nil)
		if code != http.StatusOK {
			t.Fatalf("remote-config-03: loopback GET config/main with auth off = %d (%s), want 200", code, body)
		}
	})

	t.Run("unpaired_client", func(t *testing.T) {
		s := harness.Start(t,
			harness.WithConfigOverlay(map[string]any{
				"transport.http.require_auth":        true,
				"transport.http.websocket":           true,
				"transport.http.allow_remote_config": true,
				// allow_remote_pairing absent: remote pairing stays off.
			}),
			bindAllInterfaces(t),
		)
		remoteBase := remoteBaseURL(t, s)

		// Unpaired remote client cannot pair while allow_remote_pairing is off.
		code, body := doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/pair/status", "", nil)
		if code != http.StatusForbidden {
			t.Fatalf("remote-config-03: remote GET /api/v1/pair/status with pairing flag off = %d (%s), want 403", code, body)
		}
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/pair/exchange", "",
			map[string]any{"code": "0000-0000-0000"})
		if code != http.StatusForbidden {
			t.Fatalf("remote-config-03: remote POST /api/v1/pair/exchange with pairing flag off = %d (%s), want 403", code, body)
		}
		// Unpaired remote client (no credential) fails closed at auth: 401.
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/config/main", "", nil)
		if code != http.StatusUnauthorized {
			t.Fatalf("remote-config-03: unpaired remote GET config/main = %d (%s), want 401", code, body)
		}
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/config/main", "",
			map[string]any{"content": "{}\n"})
		if code != http.StatusUnauthorized {
			t.Fatalf("remote-config-03: unpaired remote POST config/main = %d (%s), want 401", code, body)
		}
		code, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/themes", "",
			themePayload("e2e-remote-unpaired"))
		if code != http.StatusUnauthorized {
			t.Fatalf("remote-config-03: unpaired remote POST themes = %d (%s), want 401", code, body)
		}
	})
}

// ---------------------------------------------------------------------------
// remote-config-04 (S): docs wording pin — the handler comment and the
// reference table describe the allow_remote_config rule.
// ---------------------------------------------------------------------------

func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatalf("getwd: %v", err)
	}
	for range 8 {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			break
		}
		dir = parent
	}
	t.Fatalf("repo root (go.mod) not found above %s", dir)
	return ""
}

// configMainTableRow returns the markdown table row for method +
// /api/v1/config/main ("" when absent).
func configMainTableRow(body, method string) string {
	for line := range strings.SplitSeq(body, "\n") {
		if !strings.Contains(line, "/api/v1/config/main") {
			continue
		}
		if !strings.Contains(line, "| "+method+" |") {
			continue
		}
		return line
	}
	return ""
}

func TestDocsPinAllowRemoteConfigWording(t *testing.T) {
	root := repoRoot(t)

	// The handler comment is the authoritative in-code rule: it must name the
	// allow_remote_config opt-in for authenticated remote clients.
	src, err := os.ReadFile(filepath.Join(root, "internal/comm/http/main_config_handlers.go"))
	if err != nil {
		t.Fatalf("remote-config-04: read main_config_handlers.go: %v", err)
	}
	if !strings.Contains(string(src), "allow_remote_config") {
		t.Errorf("remote-config-04: main_config_handlers.go comment does not mention allow_remote_config; the loopback-only wording must be updated to state loopback OR authenticated remote when the flag is on")
	}

	// The reference table rows must state the flag while preserving the
	// loopback rule.
	docPath := filepath.Join(root, "docs/reference/http-api.md")
	doc, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("remote-config-04: read docs/reference/http-api.md: %v", err)
	}
	for _, method := range []string{"GET", "POST"} {
		row := configMainTableRow(string(doc), method)
		if row == "" {
			t.Errorf("remote-config-04: docs/reference/http-api.md has no %s /api/v1/config/main row", method)
			continue
		}
		lower := strings.ToLower(row)
		if !strings.Contains(lower, "allow_remote_config") {
			t.Errorf("remote-config-04: %s /api/v1/config/main row does not mention allow_remote_config: %q", method, strings.TrimSpace(row))
		}
		if !strings.Contains(lower, "loopback") {
			t.Errorf("remote-config-04: %s /api/v1/config/main row dropped the loopback rule: %q", method, strings.TrimSpace(row))
		}
	}
}
