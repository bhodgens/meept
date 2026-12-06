package http

import (
	"testing"

	"crypto/tls"
)

// TestBuildTLSConfigFloorsAtTLS13 pins the issue #230 TLS floor: the
// internal listener's tls.Config must negotiate no version below TLS 1.3,
// whatever the configured minimum says.
func TestBuildTLSConfigFloorsAtTLS13(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   uint16
	}{
		{"default-zero", 0},
		{"tls10", tls.VersionTLS10},
		{"tls11", tls.VersionTLS11},
		{"tls12-configured", tls.VersionTLS12},
		{"tls13", tls.VersionTLS13},
	} {
		cfg := BuildTLSConfig(tc.in, tls.NoClientCert)
		if cfg.MinVersion != tls.VersionTLS13 {
			t.Errorf("%s: MinVersion = %x, want tls.VersionTLS13 (floor)", tc.name, cfg.MinVersion)
		}
		if cfg.MaxVersion != tls.VersionTLS13 {
			t.Errorf("%s: MaxVersion = %x, want tls.VersionTLS13", tc.name, cfg.MaxVersion)
		}
	}
}

// TestBuildTLSConfigKeepsMLKEMFirst pins that the PQ hybrid key exchange
// X25519MLKEM768 stays in the curve preferences ahead of the classical
// groups (Go >= 1.24 negotiates it on TLS 1.3 by default; a regression
// that drops it or orders it after classical curves would degrade the
// listener to classical-only key exchange for capable clients).
func TestBuildTLSConfigKeepsMLKEMFirst(t *testing.T) {
	cfg := BuildTLSConfig(tls.VersionTLS12, tls.NoClientCert)
	if len(cfg.CurvePreferences) == 0 {
		t.Fatal("CurvePreferences empty")
	}
	if cfg.CurvePreferences[0] != tls.X25519MLKEM768 {
		t.Errorf("CurvePreferences[0] = %d, want X25519MLKEM768 first", cfg.CurvePreferences[0])
	}
	mlkem := false
	for _, c := range cfg.CurvePreferences {
		if c == tls.X25519MLKEM768 {
			mlkem = true
		}
	}
	if !mlkem {
		t.Error("X25519MLKEM768 missing from CurvePreferences")
	}
}

// TestDefaultServerConfigTLS13 pins the default config value: a fresh
// ServerConfig must not advertise a floor below TLS 1.3.
func TestDefaultServerConfigTLS13(t *testing.T) {
	if DefaultServerConfig().TLSMinVersion != tls.VersionTLS13 {
		t.Errorf("DefaultServerConfig().TLSMinVersion = %x, want tls.VersionTLS13",
			DefaultServerConfig().TLSMinVersion)
	}
}
