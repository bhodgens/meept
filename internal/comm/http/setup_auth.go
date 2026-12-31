// setup_auth.go implements the setup API authorizer (design C5): request
// plane detection (local vs remote), admin identity scope, the per-step
// remote allowlist, and the setup audit seam.
//
// Identity scope (fail-closed):
//   - admin = store identity with human role (any plane), OR the
//     per-installation dev key presented on the local plane (loopback
//     peer), OR a unix-socket request (owner-trusted).
//   - api-role store identities authenticate but are never admin (403).
//   - no identity at all -> 401.
//
// Plane: PlaneLocal when the TCP peer is loopback (isLoopbackRequest) or the
// connection is a unix socket; PlaneRemote otherwise. Forwarded headers
// (X-Forwarded-For) are never consulted.
package http

import (
	"context"
	"crypto/subtle"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/bhodgens/meept/internal/auditlog"
	"github.com/bhodgens/meept/internal/auth"
	"github.com/bhodgens/meept/internal/setup"
	"github.com/bhodgens/meept/pkg/constants"
)

// SetupPlane identifies where a setup request came from.
type SetupPlane int

const (
	// PlaneLocal is a loopback peer or a unix-socket request.
	PlaneLocal SetupPlane = iota
	// PlaneRemote is any non-local peer.
	PlaneRemote
)

// String returns the stable lowercase plane name (audit payloads, logs).
func (p SetupPlane) String() string {
	switch p {
	case PlaneLocal:
		return "local"
	case PlaneRemote:
		return "remote"
	default:
		return "unknown"
	}
}

// SetupAdmin is the authorized setup caller returned by RequireSetupAdmin.
type SetupAdmin struct {
	Subject string // user id, "dev", or "local"
	Plane   SetupPlane
	Role    string // "human" | "dev" | "local"
}

// Stable setup error codes carried in the top-level "code" field.
const (
	// SetupCodeUnauthorized is the 401 code when no admin identity exists.
	SetupCodeUnauthorized = "setup.unauthorized"
	// SetupCodeForbidden is the 403 code when an authenticated identity is
	// not an admin (e.g. an api-role key).
	SetupCodeForbidden = "setup.forbidden"
	// SetupCodeLocalOnly is the 403 code when a LocalOnly step is attempted
	// on the remote plane.
	SetupCodeLocalOnly = "setup.local_only"
)

// setupPathPrefix covers the setup HTTP API tree. Exactly "/api/v1/setup" is
// matched too via isSetupAPIPath.
const setupPathPrefix = "/api/v1/setup"

// isSetupAPIPath reports whether path belongs to the /api/v1/setup/* surface.
func isSetupAPIPath(path string) bool {
	return path == setupPathPrefix || strings.HasPrefix(path, setupPathPrefix+"/")
}

// isUnixSocketRequest reports whether the request arrived over a unix-domain
// listener (owner-trusted by repository convention). Only the connection's
// local address is consulted; RemoteAddr is not a reliable discriminator.
func isUnixSocketRequest(r *http.Request) bool {
	if r == nil {
		return false
	}
	la, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	if !ok || la == nil {
		return false
	}
	_, isUnix := la.(*net.UnixAddr)
	return isUnix
}

// setupPlane resolves the request plane from the real transport peer. It uses
// the existing isLoopbackRequest helper and never trusts X-Forwarded-For.
func setupPlane(r *http.Request) SetupPlane {
	if isLoopbackRequest(r) || isUnixSocketRequest(r) {
		return PlaneLocal
	}
	return PlaneRemote
}

// isSetupDevKey reports whether key is the per-installation dev key,
// compared in constant time. The key is never logged.
func isSetupDevKey(key string) bool {
	if key == "" {
		return false
	}
	want := constants.DevAPIKey()
	if want == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(key), []byte(want)) == 1
}

// withSetupLoopbackDevKey narrows multi-user (StoreAuth) mode for the setup
// API: a loopback peer presenting the dev key is admitted to /api/v1/setup/*
// with a dev identity attached. Every other request — any other path, any
// other key, any remote peer — runs the unchanged StoreAuth chain, so the
// dev key still fails (418) outside setup on loopback and everywhere remote.
func withSetupLoopbackDevKey(storeAuth func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		storeAuthNext := storeAuth(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if isSetupAPIPath(r.URL.Path) && isLoopbackRequest(r) && isSetupDevKey(ExtractKeyFromRequest(r)) {
				authSucceeded(r)
				ctx := context.WithValue(r.Context(), ctxIdentityKey{}, &auth.Identity{ //nolint:staticcheck // keyed by unexported type per project convention
					UserID:   "dev",
					UserName: "dev",
					KeyID:    "dev_key",
					Role:     "dev",
				})
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
			storeAuthNext.ServeHTTP(w, r)
		})
	}
}

// RequireSetupAdmin authorizes a setup request and returns the admin on
// success. On failure it writes the error response (401 no identity, 403
// authenticated non-admin) with a top-level code and returns ok=false.
func (s *Server) RequireSetupAdmin(w http.ResponseWriter, r *http.Request) (SetupAdmin, bool) {
	plane := setupPlane(r)

	// Dev key on the local plane: admin as "dev". Checked before the store
	// identity so it works in both legacy and multi-user deployments.
	if plane == PlaneLocal && isSetupDevKey(ExtractKeyFromRequest(r)) {
		return SetupAdmin{Subject: "dev", Plane: plane, Role: "dev"}, true
	}

	// Legacy flat-key deployments (transport.http.api_keys) authenticate via
	// the middleware but carry no store identity; a valid instance key is an
	// admin for setup purposes. The middleware already validated the key.
	if _, ok := r.Context().Value(apiKeyContextKey).(string); ok {
		return SetupAdmin{Subject: "api_key", Plane: plane, Role: auth.KeyRoleHuman}, true
	}

	// Store-backed identity (multi-user mode). Fail closed: only human-role
	// keys (and the legacy empty role, which means human) are admin.
	if id, ok := IdentityFromContext(r.Context()); ok && id != nil {
		if auth.KeyRoleIsHuman(id.Role) {
			subject := id.UserID
			if subject == "" {
				subject = id.UserName
			}
			return SetupAdmin{Subject: subject, Plane: plane, Role: auth.KeyRoleHuman}, true
		}
		s.writeSetupError(w, http.StatusForbidden, SetupCodeForbidden,
			"setup admin requires a human-role key")
		return SetupAdmin{}, false
	}

	// Unix socket requests are owner-trusted (repository convention).
	if isUnixSocketRequest(r) {
		return SetupAdmin{Subject: "local", Plane: PlaneLocal, Role: "local"}, true
	}

	s.writeSetupError(w, http.StatusUnauthorized, SetupCodeUnauthorized,
		"setup requires an admin API key")
	return SetupAdmin{}, false
}

// SetupLocalOnlyError is returned by StepAllowed when a LocalOnly step is
// attempted on the remote plane. Handlers map it to 403 + Code().
type SetupLocalOnlyError struct {
	StepID string
}

// Error implements error.
func (e *SetupLocalOnlyError) Error() string {
	if e.StepID == "" {
		return "step is local-only and cannot run on the remote plane"
	}
	return "step " + e.StepID + " is local-only and cannot run on the remote plane"
}

// Code returns the stable wire error code for the denial.
func (e *SetupLocalOnlyError) Code() string { return SetupCodeLocalOnly }

// StepAllowed reports whether step may run on plane. PlaneLocal allows every
// step; PlaneRemote allows only non-LocalOnly steps.
func StepAllowed(plane SetupPlane, step setup.Step) error {
	if plane == PlaneRemote && step.LocalOnly {
		return &SetupLocalOnlyError{StepID: step.ID}
	}
	return nil
}

// writeSetupError writes a setup error response: the existing error shape
// plus a top-level stable "code" field (additive to writeError).
func (s *Server) writeSetupError(w http.ResponseWriter, status int, code, message string) {
	s.writeJSON(w, status, map[string]string{
		"error": sanitizeErrMessage(message),
		"code":  code,
	})
}

// WithSetupAudit installs the sink for setup audit records. Nil disables
// auditing (tests only).
func WithSetupAudit(fn func(ctx context.Context, rec auditlog.Record)) ServerOption {
	return func(s *Server) {
		if s != nil {
			s.setupAudit = fn
		}
	}
}

// auditSetup emits one sanitized setup audit record through the wired sink.
// The payload (plus action/target/admin metadata) always passes through
// auditlog.SanitizePayload so secret-named keys (e.g. api_key) are redacted.
// Best-effort: a nil sink is a no-op and never fails the request.
func (s *Server) auditSetup(ctx context.Context, admin SetupAdmin, action, target string, payload map[string]any) {
	if s == nil || s.setupAudit == nil {
		return
	}
	raw := make(map[string]any, len(payload)+5)
	for k, v := range payload {
		raw[k] = v
	}
	raw["action"] = action
	raw["target"] = target
	raw["subject"] = admin.Subject
	raw["role"] = admin.Role
	raw["plane"] = admin.Plane.String()

	recType := "setup"
	if action != "" {
		recType = "setup." + action
	}
	rec := auditlog.Record{
		Type:       recType,
		EmployeeID: admin.Subject,
		Payload:    auditlog.SanitizePayload(raw),
		At:         time.Now().UTC(),
	}
	s.setupAudit(ctx, rec)
}
