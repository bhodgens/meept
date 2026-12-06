// Package security provides security-related functionality for meept.
package security

import (
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"os"
)

// TLSConfig represents TLS configuration options.
type TLSConfig struct {
	CertFile   string // Path to certificate file
	KeyFile    string // Path to private key file
	CAFile     string // Path to CA certificate file (for client verification)
	MinVersion uint16 // Minimum TLS version (default: TLS 1.2)
	MaxVersion uint16 // Maximum TLS version (default: TLS 1.3)
	VerifyMode string // "none", "optional", "require" (for mTLS)
}

// DefaultTLSConfig returns a secure default TLS configuration.
func DefaultTLSConfig() TLSConfig {
	return TLSConfig{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
		VerifyMode: "require",
	}
}

// ServerTLSConfig creates a tls.Config for server use.
func ServerTLSConfig(cfg TLSConfig) (*tls.Config, error) {
	if cfg.CertFile == "" || cfg.KeyFile == "" {
		return nil, fmt.Errorf("certificate and key files are required")
	}

	cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
	if err != nil {
		return nil, fmt.Errorf("failed to load certificate: %w", err)
	}

	// TLS 1.3 floor (issue #230 posture): any caller-supplied MinVersion
	// below 1.3 (including the 0 default) is raised — a configured 1.0/1.1/
	// 1.2 must never silently ship a downgraded server config.
	minVersion := cfg.MinVersion
	if minVersion < tls.VersionTLS13 {
		minVersion = tls.VersionTLS13
	}

	tlsConfig := &tls.Config{
		Certificates: []tls.Certificate{cert},
		MinVersion:   minVersion,
		MaxVersion:   cfg.MaxVersion,
	}

	if tlsConfig.MaxVersion == 0 {
		tlsConfig.MaxVersion = tls.VersionTLS13
	}

	// Configure client authentication (mTLS)
	if cfg.CAFile != "" {
		caData, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA file: %w", err)
		}

		caPool := x509.NewCertPool()
		if !caPool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConfig.ClientCAs = caPool

		// SECURITY FIX (2026-07-14): Reject "none" verify mode outright instead
		// of allowing mTLS to be disabled. Previously this allowed a configuration
		// bypass where client certificates were not verified.
		switch cfg.VerifyMode {
		case "optional":
			tlsConfig.ClientAuth = tls.RequestClientCert
		case "require", "":
			tlsConfig.ClientAuth = tls.RequireAndVerifyClientCert
		default:
			return nil, fmt.Errorf("invalid verify mode: %s (must be 'require' or 'optional')", cfg.VerifyMode)
		}
	}

	// Use secure cipher suites
	tlsConfig.CipherSuites = []uint16{
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
		tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
		tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	}

	return tlsConfig, nil
}

// ClientTLSConfig creates a tls.Config for client use.
func ClientTLSConfig(cfg TLSConfig) (*tls.Config, error) {
	// TLS 1.3 floor (issue #230 posture), mirroring ServerTLSConfig:
	// any caller-supplied MinVersion below 1.3 (including the 0 default)
	// is raised. MaxVersion keeps the caller's value — a floor never
	// becomes a ceiling — and the 0 default stays unset (Go negotiates
	// up to the server's maximum), matching the client's negotiation
	// posture (a floored client offer still handshakes with a 1.3
	// server; negotiation is client-offer/server-select).
	minVersion := cfg.MinVersion
	if minVersion < tls.VersionTLS13 {
		minVersion = tls.VersionTLS13
	}

	tlsConfig := &tls.Config{
		MinVersion: minVersion,
		MaxVersion: cfg.MaxVersion,
	}

	// Load client certificate if provided (for mTLS)
	if cfg.CertFile != "" && cfg.KeyFile != "" {
		cert, err := tls.LoadX509KeyPair(cfg.CertFile, cfg.KeyFile)
		if err != nil {
			return nil, fmt.Errorf("failed to load client certificate: %w", err)
		}
		tlsConfig.Certificates = []tls.Certificate{cert}
	}

	// Load CA certificate if provided
	if cfg.CAFile != "" {
		caData, err := os.ReadFile(cfg.CAFile)
		if err != nil {
			return nil, fmt.Errorf("failed to read CA file: %w", err)
		}

		caPool := x509.NewCertPool()
		if !caPool.AppendCertsFromPEM(caData) {
			return nil, fmt.Errorf("failed to parse CA certificate")
		}
		tlsConfig.RootCAs = caPool
	}

	return tlsConfig, nil
}

// VersionString returns a human-readable TLS version string.
func VersionString(version uint16) string {
	switch version {
	case tls.VersionTLS10:
		return "TLS 1.0"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS13:
		return "TLS 1.3"
	default:
		return fmt.Sprintf("Unknown (0x%04x)", version)
	}
}
