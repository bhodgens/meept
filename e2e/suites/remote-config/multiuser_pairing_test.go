//go:build e2e

// Multi-user off-host pairing (04-offhost/03, C7 extension).
//
// With [multiuser] enabled (AuthStore != nil) the legacy /api/v1/pair/*
// dev-key handshake stays unwired; the pairing surface is
// /api/v1/setup/pair/code + /api/v1/setup/pair/exchange (device keys minted in
// the auth store). Both share the pairing allow-request predicate:
// transport.http.allow_remote_pairing (default false).
//
// Scenarios:
//   - remote-config-05 (M): flag ON — a non-loopback human admin mints a
//     pairing code off-host, a non-loopback unauthenticated client exchanges
//     it for a device key (single use, cert_sha256 + instance fingerprint
//     pinned to the live TLS leaf), the device key authenticates off-host
//     (GET /api/v1/config/main 200 with allow_remote_config), and the remote
//     admin lists and revokes the device (204; revoked key rejected).
//   - remote-config-06 (S): flag OFF — fail closed: remote admin pair/code and
//     remote pair/exchange -> 403 setup.local_only; remote unpaired
//     /api/v1/pair/status -> 401; loopback mint+exchange unchanged.
package remoteconfig

import (
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bhodgens/meept/e2e/harness"
)

const multiUserAdminKey = "e2e-remote-config-multiuser-admin-key-0123456789abcdef"

// seedMultiUserStore writes a users.json5 with one human-role admin key.
func seedMultiUserStore(path, rawKey string) error {
	sum := sha256.Sum256([]byte(rawKey))
	store := fmt.Sprintf(`{"users":[{"id":"user-e2e-admin","name":"admin","keys":[{"id":"key-e2e-admin","hash":%q,"label":"e2e","role":"human"}]}]}`,
		hex.EncodeToString(sum[:]))
	return os.WriteFile(path, []byte(store), 0o600)
}

// startMultiUserRemote boots a scratch multi-user daemon (AuthStore != nil)
// reachable through a real non-loopback peer, with the pairing/config flags
// set per arguments.
func startMultiUserRemote(t *testing.T, allowRemotePairing, allowRemoteConfig bool) *harness.Stack {
	t.Helper()
	var usersFile string
	overlay := map[string]any{
		"transport.http.require_auth": true,
		"transport.http.websocket":    true,
	}
	if allowRemotePairing {
		overlay["transport.http.allow_remote_pairing"] = true
	}
	if allowRemoteConfig {
		overlay["transport.http.allow_remote_config"] = true
	}
	return harness.Start(t,
		harness.WithPreBootHook(func(s *harness.Stack) error {
			usersFile = filepath.Join(s.MeeptHome, "users.json5")
			return seedMultiUserStore(usersFile, multiUserAdminKey)
		}),
		harness.WithConfigHook(func(cfg map[string]any) {
			cfg["multiuser"] = map[string]any{
				"enabled":    true,
				"users_file": usersFile,
			}
		}),
		harness.WithConfigOverlay(overlay),
		bindAllInterfaces(t),
	)
}

// setupErrCode extracts the stable top-level setup error code.
func setupErrCode(t *testing.T, body string) string {
	t.Helper()
	var got struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatalf("remote-config: decode error body: %v (%s)", err, body)
	}
	return got.Code
}

// liveLeafPin returns the lowercase hex SHA-256 of the TLS leaf certificate
// presented at base.
func liveLeafPin(t *testing.T, base string) string {
	t.Helper()
	conn, err := tls.Dial("tcp", strings.TrimPrefix(base, "https://"), &tls.Config{
		InsecureSkipVerify: true, //nolint:gosec // fingerprint computed, not trusted yet
	})
	if err != nil {
		t.Fatalf("remote-config: TLS dial %s: %v", base, err)
	}
	sum := sha256.Sum256(conn.ConnectionState().PeerCertificates[0].Raw)
	_ = conn.Close()
	return hex.EncodeToString(sum[:])
}

// ---------------------------------------------------------------------------
// remote-config-05 (M): multi-user (auth store) off-host pairing with
// allow_remote_pairing=true.
// ---------------------------------------------------------------------------

func TestMultiUserOffHostPairingFlagOn(t *testing.T) {
	s := startMultiUserRemote(t, true, true)
	remoteBase := remoteBaseURL(t, s)
	pin := liveLeafPin(t, remoteBase)

	// Remote human admin mints a one-time pairing code off-host.
	status, body := doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/setup/pair/code", multiUserAdminKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-05: remote admin POST setup/pair/code = %d (%s), want 200", status, body)
	}
	var minted struct {
		Code           string `json:"code"`
		ExpiresAt      string `json:"expires_at"`
		TLSFingerprint string `json:"tls_fingerprint"`
	}
	if err := json.Unmarshal([]byte(body), &minted); err != nil {
		t.Fatalf("remote-config-05: decode pair/code: %v (%s)", err, body)
	}
	if strings.TrimSpace(minted.Code) == "" {
		t.Fatalf("remote-config-05: pair/code returned empty code (%s)", body)
	}
	if minted.TLSFingerprint != pin {
		t.Fatalf("remote-config-05: pair/code tls_fingerprint = %q, want live pin %q", minted.TLSFingerprint, pin)
	}

	// Unauthenticated remote client exchanges the code for a device key.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/setup/pair/exchange", "",
		map[string]any{"code": minted.Code, "device_name": "e2e-remote-laptop"})
	if status != http.StatusOK {
		t.Fatalf("remote-config-05: remote POST setup/pair/exchange = %d (%s), want 200", status, body)
	}
	var ex struct {
		APIKey     string `json:"api_key"`
		DeviceID   string `json:"device_id"`
		CertSHA256 string `json:"cert_sha256"`
		Instance   struct {
			ID             string `json:"id"`
			URL            string `json:"url"`
			TLSFingerprint string `json:"tls_fingerprint"`
		} `json:"instance"`
	}
	if err := json.Unmarshal([]byte(body), &ex); err != nil {
		t.Fatalf("remote-config-05: decode pair/exchange: %v (%s)", err, body)
	}
	if ex.APIKey == "" || ex.DeviceID == "" {
		t.Fatalf("remote-config-05: exchange missing api_key/device_id (%s)", body)
	}
	if ex.CertSHA256 != pin {
		t.Fatalf("remote-config-05: exchange cert_sha256 = %q, want live pin %q", ex.CertSHA256, pin)
	}
	if ex.Instance.TLSFingerprint != pin {
		t.Fatalf("remote-config-05: exchange instance.tls_fingerprint = %q, want live pin %q", ex.Instance.TLSFingerprint, pin)
	}

	// Single use: replaying the code is rejected with the uniform code.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/setup/pair/exchange", "",
		map[string]any{"code": minted.Code, "device_name": "replay"})
	if status != http.StatusForbidden || setupErrCode(t, body) != "setup.pair_invalid" {
		t.Fatalf("remote-config-05: replayed code = %d (%s), want 403 setup.pair_invalid", status, body)
	}

	// The minted device key authenticates off-host: allow_remote_config lets
	// it read the main config through the non-loopback peer.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/config/main", ex.APIKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-05: paired device GET config/main = %d (%s), want 200", status, body)
	}
	if readMainConfigPayload(t, body).Content == "" {
		t.Fatalf("remote-config-05: paired device GET config/main returned empty content")
	}

	// Remote admin sees the device in the roster with created_at.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/setup/devices", multiUserAdminKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-05: remote admin GET setup/devices = %d (%s), want 200", status, body)
	}
	var roster struct {
		Devices []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			CreatedAt string `json:"created_at"`
		} `json:"devices"`
		RevocationSupported bool `json:"revocation_supported"`
	}
	if err := json.Unmarshal([]byte(body), &roster); err != nil {
		t.Fatalf("remote-config-05: decode roster: %v (%s)", err, body)
	}
	found := false
	for _, d := range roster.Devices {
		if d.ID == ex.DeviceID {
			found = true
			if d.Name != "e2e-remote-laptop" {
				t.Errorf("remote-config-05: device name = %q, want e2e-remote-laptop", d.Name)
			}
			if strings.TrimSpace(d.CreatedAt) == "" {
				t.Errorf("remote-config-05: device %q roster row has no created_at", d.ID)
			}
		}
	}
	if !found {
		t.Fatalf("remote-config-05: device %q absent from roster (%s)", ex.DeviceID, body)
	}
	if !roster.RevocationSupported {
		t.Errorf("remote-config-05: roster revocation_supported = false, want true in multi-user mode")
	}

	// Remote admin revokes the device off-host: 204, key rejected, pairing
	// state dropped from the roster.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodDelete, "/api/v1/setup/devices/"+ex.DeviceID, multiUserAdminKey, nil)
	if status != http.StatusNoContent {
		t.Fatalf("remote-config-05: remote admin DELETE device = %d (%s), want 204", status, body)
	}
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/config/main", ex.APIKey, nil)
	if status != http.StatusTeapot {
		t.Fatalf("remote-config-05: revoked device key GET config/main = %d (%s), want 418 (invalid key)", status, body)
	}
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/setup/devices", multiUserAdminKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-05: GET setup/devices after revoke = %d (%s), want 200", status, body)
	}
	if strings.Contains(body, ex.DeviceID) {
		t.Fatalf("remote-config-05: revoked device %q still listed in roster (%s)", ex.DeviceID, body)
	}
}

// ---------------------------------------------------------------------------
// remote-config-06 (S): multi-user pairing fails closed with the flag off;
// loopback pairing is unchanged.
// ---------------------------------------------------------------------------

func TestMultiUserPairingFlagOffFailsClosed(t *testing.T) {
	s := startMultiUserRemote(t, false, true)
	remoteBase := remoteBaseURL(t, s)

	// Remote admin cannot mint a pairing code off-host.
	status, body := doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/setup/pair/code", multiUserAdminKey, nil)
	if status != http.StatusForbidden || setupErrCode(t, body) != "setup.local_only" {
		t.Fatalf("remote-config-06: remote admin pair/code with flag off = %d (%s), want 403 setup.local_only", status, body)
	}
	// Remote unauthenticated exchange refused off-host.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodPost, "/api/v1/setup/pair/exchange", "",
		map[string]any{"code": "0000-0000-0000"})
	if status != http.StatusForbidden || setupErrCode(t, body) != "setup.local_only" {
		t.Fatalf("remote-config-06: remote pair/exchange with flag off = %d (%s), want 403 setup.local_only", status, body)
	}
	// Legacy /api/v1/pair/* stays unwired in multi-user mode; auth in front
	// answers 401 for the unpaired remote caller.
	status, body = doReq(t, insecureClient(), remoteBase, http.MethodGet, "/api/v1/pair/status", "", nil)
	if status != http.StatusUnauthorized {
		t.Fatalf("remote-config-06: remote GET pair/status in multi-user mode = %d (%s), want 401", status, body)
	}

	// Loopback pairing is unchanged: admin mints a code over loopback and the
	// loopback exchange mints a working device key.
	loopBase := s.HTTPBaseURL()
	status, body = doReq(t, insecureClient(), loopBase, http.MethodPost, "/api/v1/setup/pair/code", multiUserAdminKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-06: loopback admin pair/code = %d (%s), want 200", status, body)
	}
	var minted struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal([]byte(body), &minted); err != nil {
		t.Fatalf("remote-config-06: decode loopback pair/code: %v (%s)", err, body)
	}
	status, body = doReq(t, insecureClient(), loopBase, http.MethodPost, "/api/v1/setup/pair/exchange", "",
		map[string]any{"code": minted.Code, "device_name": "e2e-loopback-laptop"})
	if status != http.StatusOK {
		t.Fatalf("remote-config-06: loopback pair/exchange = %d (%s), want 200", status, body)
	}
	var ex struct {
		APIKey string `json:"api_key"`
	}
	if err := json.Unmarshal([]byte(body), &ex); err != nil {
		t.Fatalf("remote-config-06: decode loopback exchange: %v (%s)", err, body)
	}
	if ex.APIKey == "" {
		t.Fatalf("remote-config-06: loopback exchange returned no api_key (%s)", body)
	}
	status, body = doReq(t, insecureClient(), loopBase, http.MethodGet, "/api/v1/setup/devices", ex.APIKey, nil)
	if status != http.StatusOK {
		t.Fatalf("remote-config-06: loopback device key GET setup/devices = %d (%s), want 200", status, body)
	}
}
