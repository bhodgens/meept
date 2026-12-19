package errcls

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"syscall"

	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/tools"
)

// Registered sentinels for packages that errcls cannot import directly.
var (
	paramSentinels []error
	authSentinels  []error
	sentinelMu     sync.RWMutex
)

// RegisterParameterSentinels registers sentinel errors that IsParameterError
// should treat as parameter-validation errors. Call from init() in packages
// that define parameter-error sentinels (e.g. services.ErrInvalidInput).
// This indirection avoids import cycles.
func RegisterParameterSentinels(errs ...error) {
	sentinelMu.Lock()
	defer sentinelMu.Unlock()
	paramSentinels = append(paramSentinels, errs...)
}

// RegisterAuthSentinels registers sentinel errors that IsAuthError should
// treat as authentication errors. Call from init() in packages that define
// auth-error sentinels (e.g. services.ErrUnauthorized).
func RegisterAuthSentinels(errs ...error) {
	sentinelMu.Lock()
	defer sentinelMu.Unlock()
	authSentinels = append(authSentinels, errs...)
}

// IsRateLimit reports whether err represents an HTTP 429 / provider rate-limit
// error, including wrapped variants.
func IsRateLimit(err error) bool {
	if err == nil {
		return false
	}
	if llm.IsRateLimitError(err) {
		return true
	}
	var apiErr *llm.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 429 {
		return true
	}
	return false
}

// IsTimeout reports whether err represents an execution timeout: a
// context deadline (including the registry-applied tool budget from
// HI-3, which substitutes tools.ErrToolTimeout and wraps it with the
// budget), a net.Error with Timeout(), or the ErrToolTimeout sentinel
// itself. Distinct from IsRetryable: callers (breakers, retry policy,
// result normalization) classify timeout shape explicitly — a timed-out
// side-effecting tool must stay non-retryable per the foundation-08
// retry table, so the timeout CLASS and the retry decision are separate
// questions (plans/20261218-review-hardening HI-3).
func IsTimeout(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	if errors.Is(err, tools.ErrToolTimeout) {
		return true
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout()
}

// IsRetryable reports whether err represents a transient error that warrants
// retry: rate limits, server errors (5xx incl. 529), context deadlines,
// network errors, and other temporary failures. Non-retryable errors
// (budget exceeded, context-size exceeded, 4xx client errors) return false.
func IsRetryable(err error) bool {
	if err == nil {
		return false
	}
	if llm.IsNonRetryable(err) {
		return false
	}
	if IsRateLimit(err) {
		return true
	}
	if apiErr, ok := errors.AsType[*llm.APIError](err); ok {
		return apiErr.StatusCode >= 500 && apiErr.StatusCode < 600
	}
	if IsTimeout(err) {
		return true
	}
	if isConnError(err) {
		return true
	}
	return false
}

// IsParameterError reports whether err is a parameter-validation error
// suitable for JSON-RPC -32602 InvalidParams. This replaces the substring
// heuristic in rpc/server.go's isParameterError which false-positive'd on
// common words like "type" and "expected".
//
// Structured detection: matches registered parameter sentinels (via
// RegisterParameterSentinels, e.g. services.ErrInvalidInput) and
// *llm.APIError with StatusCode 400. Plain fmt.Errorf strings are NOT
// matched (the old substring heuristic is intentionally dropped to eliminate
// false positives).
func IsParameterError(err error) bool {
	if err == nil {
		return false
	}
	sentinelMu.RLock()
	defer sentinelMu.RUnlock()
	for _, sentinel := range paramSentinels {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	var apiErr *llm.APIError
	if errors.As(err, &apiErr) && apiErr.StatusCode == 400 {
		return true
	}
	return false
}

// IsNetworkError reports whether err is a network/connection-level failure
// (connection refused, reset, broken pipe, EOF, closed). Used by clients
// (TUI RPC, daemon transport) to decide whether to reconnect.
//
// This catches the structured syscall.Errno / io.EOF / net.ErrClosed cases.
// Errors whose .Error() text merely contains the words "connection refused"
// (without wrapping one of these sentinels) are NOT matched — callers that
// produce such errors should wrap the appropriate sentinel instead.
func IsNetworkError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, io.EOF) || errors.Is(err, net.ErrClosed) {
		return true
	}
	return isConnError(err)
}

// isConnError handles the syscall.Errno cases shared between IsRetryable and
// IsNetworkError. Avoids importing a larger syscall surface in callers.
func isConnError(err error) bool {
	switch {
	case errors.Is(err, syscall.ECONNREFUSED),
		errors.Is(err, syscall.ECONNRESET),
		errors.Is(err, syscall.EPIPE),
		errors.Is(err, syscall.ECONNABORTED),
		errors.Is(err, syscall.EHOSTUNREACH),
		errors.Is(err, syscall.ENETUNREACH):
		return true
	}
	return false
}

// IsDuplicateColumn reports whether err is a SQLite "duplicate column" error
// returned by ALTER TABLE ADD COLUMN when the column already exists. SQLite
// drivers (modernc.org/sqlite, mattn/go-sqlite3) do not expose a typed error,
// so this centralizes the substring check in one place. Callers should use
// this instead of sprinkling strings.Contains(err.Error(), "duplicate
// column") across migration code.
func IsDuplicateColumn(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "duplicate column")
}

// IsAlreadyInstalled reports whether err is a "service already installed"
// error returned by github.com/kardianos/service. The kardianos/service
// package returns untyped fmt.Errorf strings, so this centralizes the
// substring check in one place.
func IsAlreadyInstalled(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "already installed")
}

// IsRateLimitErrorMessage reports whether a serialized error STRING looks
// like an HTTP 429 / provider rate-limit error. String-only sibling of
// IsRateLimit: use when the original error value did not survive
// serialization (e.g. errors relayed through the message bus).
func IsRateLimitErrorMessage(errMsg string) bool {
	if errMsg == "" {
		return false
	}
	lower := strings.ToLower(errMsg)
	return strings.Contains(lower, "rate limit") ||
		strings.Contains(lower, "429") ||
		strings.Contains(lower, "too many requests") ||
		strings.Contains(lower, "quota exceeded") ||
		strings.Contains(lower, "rate_limit") ||
		strings.Contains(lower, "requests per") ||
		strings.Contains(lower, "api calls per") ||
		strings.Contains(lower, "rpm limit") ||
		strings.Contains(lower, "tpm limit") ||
		strings.Contains(lower, "concurrent requests")
}

// IsAuthError reports whether err is an authentication/authorization error
// (HTTP 401 or 403, or a registered auth sentinel such as
// services.ErrUnauthorized).
func IsAuthError(err error) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := errors.AsType[*llm.APIError](err); ok {
		return apiErr.StatusCode == 401 || apiErr.StatusCode == 403
	}
	sentinelMu.RLock()
	defer sentinelMu.RUnlock()
	for _, sentinel := range authSentinels {
		if errors.Is(err, sentinel) {
			return true
		}
	}
	return false
}

// IsClientError reports whether err is a non-retryable 4xx client error
// (excluding 401/403 which IsAuthError handles separately).
func IsClientError(err error) bool {
	if err == nil {
		return false
	}
	if apiErr, ok := errors.AsType[*llm.APIError](err); ok {
		status := apiErr.StatusCode
		return status >= 400 && status < 500 && status != 401 && status != 403
	}
	return false
}
