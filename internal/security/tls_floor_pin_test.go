package security

// TLS 1.3 floor pins (issue #230 posture, MED-ledger B6): both
// ServerTLSConfig and ClientTLSConfig must raise ANY caller-supplied
// MinVersion below TLS 1.3 (including the zero default and explicit
// legacy values 1.0/1.1/1.2) to tls.VersionTLS13. Before the floor,
// ServerTLSConfig defaulted the zero case to TLS 1.2 and both
// constructors passed a configured 1.2 straight through — the exact
// partial-coverage-across-parallel-implementations class #230 closed on
// internal/comm/http's BuildTLSConfig, silently shipping a
// TLS-1.2-allowed config the first time something wires these
// constructors.
//
// Red-proof: remove either floor (revert MinVersion to the raw
// cfg.MinValue / the old `== 0 → VersionTLS12` default) and every row
// below with in != VersionTLS13 fails for the corresponding constructor.
//
// Client MaxVersion stays the caller's value: a floor must never become
// a ceiling (the zero default remains unset so Go negotiates up to the
// server's maximum — the #230 client-side posture, verified in
// .hermes/audits/2026-12-06-regression-B-persistence-config.md B6).

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// floorTableInput is one configured MinVersion input. Every table row
// must floor to tls.VersionTLS13 on BOTH constructors.
func tlsFloorCases() []struct {
	name string
	in   uint16
} {
	return []struct {
		name string
		in   uint16
	}{
		{"zero_default", 0},
		{"explicit_tls10", tls.VersionTLS10},
		{"explicit_tls11", tls.VersionTLS11},
		{"explicit_tls12", tls.VersionTLS12},
		{"explicit_tls13", tls.VersionTLS13},
	}
}

// serverCertPair writes a throwaway self-signed cert/key pair to a temp
// dir so ServerTLSConfig can load its required key pair. Generation
// failure is fatal: the pin MUST run, never skip.
func serverCertPair(t *testing.T) (certPath, keyPath string) {
	t.Helper()

	priv, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		t.Fatalf("generate serial: %v", err)
	}
	tmpl := x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: "tls-floor-pin"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, &tmpl, &tmpl, &priv.PublicKey, priv)
	if err != nil {
		t.Fatalf("create certificate: %v", err)
	}
	keyDER, err := x509.MarshalECPrivateKey(priv)
	if err != nil {
		t.Fatalf("marshal key: %v", err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})

	dir := t.TempDir()
	certPath = filepath.Join(dir, "cert.pem")
	keyPath = filepath.Join(dir, "key.pem")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatalf("write cert: %v", err)
	}
	if err := os.WriteFile(keyPath, keyPEM, 0o600); err != nil {
		t.Fatalf("write key: %v", err)
	}
	return certPath, keyPath
}

func TestServerTLSConfig_FloorsAtTLS13(t *testing.T) {
	certPath, keyPath := serverCertPair(t)

	for _, tc := range tlsFloorCases() {
		cfg, err := ServerTLSConfig(TLSConfig{
			CertFile:   certPath,
			KeyFile:    keyPath,
			MinVersion: tc.in,
		})
		if err != nil {
			t.Fatalf("%s: ServerTLSConfig: %v", tc.name, err)
		}
		if cfg.MinVersion != tls.VersionTLS13 {
			t.Errorf("%s: server MinVersion = 0x%04x, want floored 0x%04x (TLS 1.3)",
				tc.name, cfg.MinVersion, tls.VersionTLS13)
		}
		// A floor never becomes a ceiling: unset input stays unset.
		if tc.in != tls.VersionTLS13 && cfg.MaxVersion != 0 && cfg.MaxVersion < tls.VersionTLS13 {
			t.Errorf("%s: server MaxVersion = 0x%04x, must not be below TLS 1.3",
				tc.name, cfg.MaxVersion)
		}
	}
}

func TestClientTLSConfig_FloorsAtTLS13(t *testing.T) {
	for _, tc := range tlsFloorCases() {
		cfg, err := ClientTLSConfig(TLSConfig{MinVersion: tc.in})
		if err != nil {
			t.Fatalf("%s: ClientTLSConfig: %v", tc.name, err)
		}
		if cfg.MinVersion != tls.VersionTLS13 {
			t.Errorf("%s: client MinVersion = 0x%04x, want floored 0x%04x (TLS 1.3)",
				tc.name, cfg.MinVersion, tls.VersionTLS13)
		}
		// Client MaxVersion: zero input must stay zero (negotiate up to
		// the server's max — the floor is not a ceiling).
		if tc.in == 0 && cfg.MaxVersion != 0 {
			t.Errorf("%s: client MaxVersion = 0x%04x with unset input, want 0 (floor must not become a ceiling)",
				tc.name, cfg.MaxVersion)
		}
	}
}

// TestClientTLSConfig_FloorKeepsCallerMaxVersion pins the corollary: the
// floor raises only MinVersion; an explicitly configured MaxVersion is
// never touched (byte-for-byte the #230 shape, where MaxVersion is set
// by the builder, not mutated by the floor).
func TestClientTLSConfig_FloorKeepsCallerMaxVersion(t *testing.T) {
	cfg, err := ClientTLSConfig(TLSConfig{
		MinVersion: tls.VersionTLS12,
		MaxVersion: tls.VersionTLS13,
	})
	if err != nil {
		t.Fatalf("ClientTLSConfig: %v", err)
	}
	if cfg.MinVersion != tls.VersionTLS13 {
		t.Errorf("client MinVersion = 0x%04x, want floored 0x%04x", cfg.MinVersion, tls.VersionTLS13)
	}
	if cfg.MaxVersion != tls.VersionTLS13 {
		t.Errorf("client MaxVersion = 0x%04x, want caller value preserved 0x%04x",
			cfg.MaxVersion, tls.VersionTLS13)
	}
}
