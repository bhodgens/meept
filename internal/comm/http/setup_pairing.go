// setup_pairing.go implements the local-plane device pairing flow and the
// device roster (setup-onboarding leaf 03).
//
// Routes:
//   - POST   /api/v1/setup/pair/code      (RequireSetupAdmin; local plane, or
//     the remote plane when transport.http.allow_remote_pairing is enabled)
//     -> {code, expires_at, tls_fingerprint, url}
//   - POST   /api/v1/setup/pair/exchange  (unauthenticated; loopback, or
//     non-loopback when transport.http.allow_remote_pairing is enabled;
//     rate limited) body {code, device_name}
//     -> {api_key, device_id, cert_sha256, instance: {id, url, tls_fingerprint}}
//   - GET    /api/v1/setup/devices        (RequireSetupAdmin)
//     -> {devices: [{id, name, created_at}]}
//   - DELETE /api/v1/setup/devices/{id}   (RequireSetupAdmin) -> 204
//
// Pairing code: 8 chars from crypto/rand (5 random bytes, unpadded base32 =
// 40 bits), 5 minute TTL, single use, compared in constant time, never
// logged and never placed in an audit payload. Both routes share the
// pairing.go allow-request predicate (pairingRequestAllowed): loopback peers
// are always admitted, non-loopback peers only when
// transport.http.allow_remote_pairing is enabled — this is the off-host
// pairing path for multi-user (AuthStore != nil) installs, where the legacy
// /api/v1/pair/* dev-key handshake stays unwired. The exchange route also
// enforces the repository token-bucket rate limiter (rateLimiter) keyed by
// the peer address — applied inside the handler because the generic
// middleware exempts loopback callers.
//
// Device keys: when the multi-user auth store is configured, the exchange
// mints a human-role key (Label = device_name) under a dedicated "devices"
// user and returns the raw key exactly once. Revoking the device removes
// that key from the store, so a later request with it fails auth. When no
// auth store is configured (single-user install) the exchange hands back the
// per-installation dev key and the roster reports a single dev-key-backed
// entry with revocation unsupported.
//
// TLS fingerprint convention: tlsutil.LoadCertFingerprint (re-exported as
// LoadCertFingerprint) — lowercase hex sha256 of the certificate's DER bytes,
// read from transport.http.tls_cert_file (default $MEEPT_HOME/tls/cert.pem).
package http

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/pkg/constants"
)

// Setup pairing constants and stable wire error codes.
const (
	// setupPairExchangePath is the literal route path for the exchange; kept
	// in sync with setupRESTRoutes and the middleware exemption branch.
	setupPairExchangePath = "/api/v1/setup/pair/exchange"
	// setupPairCodeTTL is how long a minted pairing code stays valid.
	setupPairCodeTTL = 5 * time.Minute
	// setupPairCodeBytes is the crypto/rand byte count: 5 bytes base32-
	// encode to exactly 8 chars (40 bits of entropy).
	setupPairCodeBytes = 5
	// setupPairCodeLen is the rendered code length (asserted after encode).
	setupPairCodeLen = 8
	// setupDeviceUserName is the auth-store user that owns paired device
	// keys, keeping device keys separate from operator/user keys.
	setupDeviceUserName = "devices"
	// setupPairExchangeRPM / Burst bound unauthenticated exchange attempts.
	setupPairExchangeRPM   = 10
	setupPairExchangeBurst = 5

	// SetupCodePairInvalid is the 403 code for a wrong, expired, or already
	// used pairing code (one uniform answer, no oracle).
	SetupCodePairInvalid = "setup.pair_invalid"
	// SetupCodeDeviceUnknown is the 404 code for revoking an unknown device.
	SetupCodeDeviceUnknown = "setup.device_unknown"
	// SetupCodeRevokeUnsupported is the 409 code when device revocation is
	// requested on a single-user install with no auth store.
	SetupCodeRevokeUnsupported = "setup.revoke_unsupported"
)

// setupDeviceAuthStore is the auth.Store surface the pairing flow needs
// beyond AuthStore.Validate: key minting/revocation and roster listing. The
// concrete *auth.Store satisfies it; a Validate-only fake falls back to
// single-user behavior.
type setupDeviceAuthStore interface {
	Validate(rawKey string, now time.Time) (*auth.Identity, error)
	AddUser(name string) (*auth.User, error)
	AddKeyWithRole(userID string, label string, expiresAt *time.Time, role string) (rawKey string, err error)
	RevokeKey(userID, keyID string) error
	ListUsers() []auth.User
}

// setupPairingService holds the per-server pairing state: the one outstanding
// single-use code, the exchange rate limiter, and an in-memory created_at
// fallback for device keys minted before auth.Key.CreatedAt existed.
type setupPairingService struct {
	now     func() time.Time
	logger  *slog.Logger
	limiter *rateLimiter

	mu        sync.Mutex
	code      string    // normalized 8-char code; "" = none outstanding
	expiresAt time.Time // zero when no code is outstanding
	createdAt map[string]time.Time
}

func newSetupPairingService(logger *slog.Logger) *setupPairingService {
	if logger == nil {
		logger = slog.Default()
	}
	return &setupPairingService{
		now:       time.Now,
		logger:    logger,
		limiter:   newRateLimiter(float64(setupPairExchangeRPM)/60.0, setupPairExchangeBurst, logger),
		createdAt: make(map[string]time.Time),
	}
}

// setupPairing returns the lazily-initialized per-server pairing service.
func (s *Server) setupPairing() *setupPairingService {
	s.setupPairingOnce.Do(func() {
		s.setupPairingSvc = newSetupPairingService(s.logger)
	})
	return s.setupPairingSvc
}

// mintPairCode generates a fresh single-use pairing code and replaces any
// outstanding code (rotation on re-mint).
func (p *setupPairingService) mintPairCode() (code string, expiresAt time.Time, err error) {
	raw := make([]byte, setupPairCodeBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, err
	}
	code = base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw)
	if len(code) != setupPairCodeLen {
		return "", time.Time{}, errors.New("pairing: code generator produced wrong length")
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.code = code
	p.expiresAt = p.now().Add(setupPairCodeTTL)
	return code, p.expiresAt, nil
}

// exchangePairCode consumes presented (if valid, unexpired, single-use) and
// reports whether a code was redeemed. The code is cleared on success and on
// expiry; wrong codes leave the outstanding code intact (rate limiter bounds
// guessing).
func (p *setupPairingService) exchangePairCode(presented string) bool {
	norm := normalizeSetupPairCode(presented)
	if norm == "" {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.code == "" {
		return false
	}
	if p.now().After(p.expiresAt) {
		p.code = ""
		p.expiresAt = time.Time{}
		return false
	}
	if subtle.ConstantTimeCompare([]byte(norm), []byte(p.code)) != 1 {
		return false
	}
	p.code = ""
	p.expiresAt = time.Time{}
	return true
}

// normalizeSetupPairCode canonicalizes presented input: uppercase, dashes and
// whitespace stripped.
func normalizeSetupPairCode(s string) string {
	var b strings.Builder
	for _, c := range strings.ToUpper(strings.TrimSpace(s)) {
		switch c {
		case '-', ' ', '\t':
			continue
		}
		b.WriteRune(c)
	}
	return b.String()
}

// allowExchange spends one token from the per-peer exchange limiter.
func (p *setupPairingService) allowExchange(remoteAddr string) (bool, time.Duration) {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil || host == "" {
		host = remoteAddr
	}
	return p.limiter.allow("setup-pair:" + host)
}

// recordDevice records the created_at instant for a minted device key.
func (p *setupPairingService) recordDevice(keyID string) {
	if keyID == "" {
		return
	}
	p.mu.Lock()
	p.createdAt[keyID] = p.now().UTC()
	p.mu.Unlock()
}

// deviceCreatedAt returns the recorded created_at for keyID, or zero.
func (p *setupPairingService) deviceCreatedAt(keyID string) time.Time {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.createdAt[keyID]
}

// forgetDevice drops the created_at record for a revoked device key.
func (p *setupPairingService) forgetDevice(keyID string) {
	p.mu.Lock()
	delete(p.createdAt, keyID)
	p.mu.Unlock()
}

// setupDeviceStore returns the key-managing auth store when multi-user auth
// is configured with a full store, else nil (single-user fallback).
func (s *Server) setupDeviceStore() setupDeviceAuthStore {
	if s == nil || s.config.AuthStore == nil {
		return nil
	}
	st, ok := s.config.AuthStore.(setupDeviceAuthStore)
	if !ok {
		return nil
	}
	if v, ok := s.config.AuthStore.(*auth.Store); ok && v == nil {
		return nil
	}
	return st
}

// setupInstanceURL returns the base URL clients use to reach this instance.
func (s *Server) setupInstanceURL(r *http.Request) string {
	host := ""
	if r != nil {
		host = strings.TrimSpace(r.Host)
	}
	if host == "" {
		host = s.config.Addr
	}
	return "https://" + host
}

// setupTLSFingerprint returns the lowercase hex sha256 of the server
// certificate's DER bytes (tlsutil convention) for the configured cert file,
// falling back to $MEEPT_HOME/tls/cert.pem. Empty when unavailable.
func (s *Server) setupTLSFingerprint() string {
	certPath := strings.TrimSpace(s.config.TLSCertFile)
	if certPath == "" {
		certPath = filepath.Join(setupCredentialEnv().Home(), "tls", "cert.pem")
	}
	fp, _, err := LoadCertFingerprint(certPath)
	if err != nil {
		if s.logger != nil {
			s.logger.Warn("setup pairing: certificate fingerprint unavailable", "error", err)
		}
		return ""
	}
	return fp
}

// setupInstanceInfo builds the instance block returned by the exchange.
func (s *Server) setupInstanceInfo(r *http.Request) map[string]any {
	instanceID := ""
	if st, err := setup.LoadState(&setup.RealEnv{}); err == nil && st != nil {
		instanceID = st.InstanceID
	}
	return map[string]any{
		"id":              instanceID,
		"url":             s.setupInstanceURL(r),
		"tls_fingerprint": s.setupTLSFingerprint(),
	}
}

// allowOffHostPairing reports whether r may use the off-host device pairing
// surface (POST /api/v1/setup/pair/code and POST /api/v1/setup/pair/exchange):
// loopback always; non-loopback only when transport.http.allow_remote_pairing
// is enabled. It shares pairing.go's pairingRequestAllowed predicate with the
// legacy /api/v1/pair/* handshake so both surfaces fail closed identically.
func (s *Server) allowOffHostPairing(r *http.Request) bool {
	if s == nil || r == nil {
		return false
	}
	return pairingRequestAllowed(r, s.config.AllowRemotePairing)
}

// handleSetupPairCode handles POST /api/v1/setup/pair/code. Requires an
// admin identity; remote callers get 403 setup.local_only unless
// transport.http.allow_remote_pairing is enabled. The code is returned to the
// authenticated caller once (it is the delivery channel) and never logged or
// audited.
func (s *Server) handleSetupPairCode(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	// Local plane (loopback or unix socket) is always admitted; the remote
	// plane only through the shared pairing allow-request predicate.
	if admin.Plane != PlaneLocal && !s.allowOffHostPairing(r) {
		s.auditSetup(r.Context(), admin, "pair.mint", "pair", map[string]any{
			"ok":     false,
			"denied": "remote_plane",
		})
		s.writeSetupError(w, http.StatusForbidden, SetupCodeLocalOnly,
			"pairing codes may only be minted on the local plane")
		return
	}
	code, expiresAt, err := s.setupPairing().mintPairCode()
	if err != nil {
		s.auditSetup(r.Context(), admin, "pair.mint", "pair", map[string]any{"ok": false})
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to mint pairing code")
		return
	}
	s.auditSetup(r.Context(), admin, "pair.mint", "pair", map[string]any{
		"ok":         true,
		"expires_at": expiresAt.UTC().Format(time.RFC3339),
	})
	s.writeJSON(w, http.StatusOK, map[string]any{
		"code":            code,
		"expires_at":      expiresAt.UTC().Format(time.RFC3339),
		"tls_fingerprint": s.setupTLSFingerprint(),
		"url":             s.setupInstanceURL(r),
	})
}

// handleSetupPairExchange handles POST /api/v1/setup/pair/exchange. It is
// the ONLY unauthenticated setup route: loopback-only unless
// transport.http.allow_remote_pairing is enabled, and rate limited, body
// {code, device_name}. Wrong/expired/consumed codes all answer 403 with the
// same body. On success it returns a raw API key exactly once plus
// cert_sha256 (lowercase hex SHA-256 of the server cert DER) for pinning.
func (s *Server) handleSetupPairExchange(w http.ResponseWriter, r *http.Request) {
	pairAdmin := SetupAdmin{Subject: "pairing", Plane: PlaneLocal, Role: "pairing"}
	if !s.allowOffHostPairing(r) {
		s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{
			"ok":     false,
			"denied": "non_loopback",
		})
		s.writeSetupError(w, http.StatusForbidden, SetupCodeLocalOnly,
			"pairing exchange is restricted to loopback clients")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		s.writeSetupError(w, http.StatusMethodNotAllowed, "setup.invalid", "use POST with a JSON body")
		return
	}
	svc := s.setupPairing()
	if allowed, wait := svc.allowExchange(r.RemoteAddr); !allowed {
		writeRateLimited(w, wait)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 4096))
	if err != nil {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "unreadable request body")
		return
	}
	var req struct {
		Code       string `json:"code"`
		DeviceName string `json:"device_name"`
	}
	if err := json.Unmarshal(body, &req); err != nil {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "invalid JSON body")
		return
	}
	if !svc.exchangePairCode(req.Code) {
		// Uniform answer for wrong, expired, consumed, and missing codes.
		s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{
			"ok":     false,
			"reason": "invalid_code",
		})
		s.writeSetupError(w, http.StatusForbidden, SetupCodePairInvalid,
			"invalid, expired, or already-used pairing code")
		return
	}

	deviceName := strings.TrimSpace(req.DeviceName)
	if deviceName == "" {
		deviceName = "device"
	}
	if len(deviceName) > 128 {
		deviceName = deviceName[:128]
	}

	st := s.setupDeviceStore()
	if st == nil {
		// Single-user install: hand back the per-installation dev key so the
		// paired client can authenticate; revocation is unsupported there.
		devKey := constants.DevAPIKey()
		if devKey == "" {
			s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{"ok": false})
			s.writeSetupError(w, http.StatusServiceUnavailable, "setup.unavailable", "dev key unavailable")
			return
		}
		s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{
			"ok":          true,
			"device_id":   "dev",
			"single_user": true,
			"revocation":  false,
		})
		s.writeJSON(w, http.StatusOK, map[string]any{
			"api_key":              devKey,
			"device_id":            "dev",
			"cert_sha256":          s.setupTLSFingerprint(),
			"instance":             s.setupInstanceInfo(r),
			"revocation_supported": false,
		})
		return
	}

	user, err := ensureSetupDeviceUser(st)
	if err != nil {
		s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{"ok": false})
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to prepare device account")
		return
	}
	rawKey, err := st.AddKeyWithRole(user.ID, deviceName, nil, auth.KeyRoleHuman)
	if err != nil {
		s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{"ok": false})
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to mint device key")
		return
	}
	deviceID := findSetupDeviceKeyID(st, user.ID, rawKey)
	if deviceID != "" {
		svc.recordDevice(deviceID)
	}
	// Lifecycle facts only: never the raw key or the pairing code.
	s.auditSetup(r.Context(), pairAdmin, "pair.exchange", "pair", map[string]any{
		"ok":        true,
		"device_id": deviceID,
		"name":      deviceName,
	})
	s.writeJSON(w, http.StatusOK, map[string]any{
		"api_key":     rawKey,
		"device_id":   deviceID,
		"cert_sha256": s.setupTLSFingerprint(),
		"instance":    s.setupInstanceInfo(r),
	})
}

// ensureSetupDeviceUser returns the dedicated device user, creating it on
// first use. Name is the stable lookup key (AddUser rejects duplicates).
func ensureSetupDeviceUser(st setupDeviceAuthStore) (*auth.User, error) {
	users := st.ListUsers()
	for i := range users {
		if users[i].Name == setupDeviceUserName {
			u := users[i]
			return &u, nil
		}
	}
	u, err := st.AddUser(setupDeviceUserName)
	if err == nil && u != nil {
		return u, nil
	}
	// Lost a concurrent-create race: re-list and return the winner.
	relisted := st.ListUsers()
	for i := range relisted {
		if relisted[i].Name == setupDeviceUserName {
			u := relisted[i]
			return &u, nil
		}
	}
	if err == nil {
		err = errors.New("device user missing after create")
	}
	return nil, err
}

// findSetupDeviceKeyID finds the key id of the key whose hash matches rawKey
// on userID (AddKeyWithRole returns only the raw key, never its id).
func findSetupDeviceKeyID(st setupDeviceAuthStore, userID, rawKey string) string {
	sum := sha256.Sum256([]byte(rawKey))
	hash := hex.EncodeToString(sum[:])
	for _, u := range st.ListUsers() {
		if u.ID != userID {
			continue
		}
		for _, k := range u.Keys {
			if k.Hash == hash {
				return k.ID
			}
		}
	}
	return ""
}

// setupDeviceEntry is one roster row. created_at comes from the persisted
// auth.Key.CreatedAt when present; older keys minted before the field existed
// fall back to the in-memory record for this process and are omitted when
// unknown.
type setupDeviceEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	CreatedAt string `json:"created_at,omitempty"`
}

// handleSetupDevices handles GET /api/v1/setup/devices.
func (s *Server) handleSetupDevices(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.RequireSetupAdmin(w, r); !ok {
		return
	}
	st := s.setupDeviceStore()
	if st == nil {
		// Single-user fallback: the dev key is the only credential; there is
		// no revocable per-device key to list.
		s.writeJSON(w, http.StatusOK, map[string]any{
			"devices": []setupDeviceEntry{{
				ID:   "dev",
				Name: "dev-key",
			}},
			"revocation_supported": false,
			"note":                 "single-user install: the dev key backs the single device entry and device revocation is unsupported",
		})
		return
	}
	svc := s.setupPairing()
	devices := make([]setupDeviceEntry, 0)
	for _, u := range st.ListUsers() {
		if u.Name != setupDeviceUserName {
			continue
		}
		for _, k := range u.Keys {
			if !auth.KeyRoleIsHuman(k.Role) {
				continue
			}
			entry := setupDeviceEntry{ID: k.ID, Name: k.Label}
			if entry.Name == "" {
				entry.Name = "device"
			}
			switch {
			case k.CreatedAt != nil && !k.CreatedAt.IsZero():
				entry.CreatedAt = k.CreatedAt.UTC().Format(time.RFC3339)
			default:
				if ts := svc.deviceCreatedAt(k.ID); !ts.IsZero() {
					entry.CreatedAt = ts.UTC().Format(time.RFC3339)
				}
			}
			devices = append(devices, entry)
		}
	}
	sort.Slice(devices, func(i, j int) bool {
		if devices[i].CreatedAt != devices[j].CreatedAt {
			return devices[i].CreatedAt < devices[j].CreatedAt
		}
		return devices[i].ID < devices[j].ID
	})
	s.writeJSON(w, http.StatusOK, map[string]any{
		"devices":              devices,
		"revocation_supported": true,
	})
}

// handleSetupDeviceRevoke handles DELETE /api/v1/setup/devices/{id}.
func (s *Server) handleSetupDeviceRevoke(w http.ResponseWriter, r *http.Request) {
	admin, ok := s.RequireSetupAdmin(w, r)
	if !ok {
		return
	}
	deviceID := strings.TrimSpace(r.PathValue("id"))
	if deviceID == "" {
		s.writeSetupError(w, http.StatusBadRequest, "setup.invalid", "device id is required")
		return
	}
	st := s.setupDeviceStore()
	if st == nil {
		s.auditSetup(r.Context(), admin, "device.revoke", deviceID, map[string]any{
			"device_id": deviceID,
			"ok":        false,
			"denied":    "single_user",
		})
		s.writeSetupError(w, http.StatusConflict, SetupCodeRevokeUnsupported,
			"device revocation requires multi-user auth storage")
		return
	}
	userID := ""
	for _, u := range st.ListUsers() {
		if u.Name != setupDeviceUserName {
			continue
		}
		for _, k := range u.Keys {
			if k.ID == deviceID {
				userID = u.ID
				break
			}
		}
		if userID != "" {
			break
		}
	}
	if userID == "" {
		s.auditSetup(r.Context(), admin, "device.revoke", deviceID, map[string]any{
			"device_id": deviceID,
			"ok":        false,
			"reason":    "unknown_device",
		})
		s.writeSetupError(w, http.StatusNotFound, SetupCodeDeviceUnknown, "unknown device id")
		return
	}
	if err := st.RevokeKey(userID, deviceID); err != nil {
		s.auditSetup(r.Context(), admin, "device.revoke", deviceID, map[string]any{
			"device_id": deviceID,
			"ok":        false,
		})
		s.writeSetupError(w, http.StatusInternalServerError, "setup.error", "failed to revoke device")
		return
	}
	s.setupPairing().forgetDevice(deviceID)
	s.auditSetup(r.Context(), admin, "device.revoke", deviceID, map[string]any{
		"device_id": deviceID,
		"ok":        true,
	})
	w.WriteHeader(http.StatusNoContent)
}
