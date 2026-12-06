# ML-DSA certificate tracking (issue #230)

Status: TRACKED, NOT IMPLEMENTED. Do not add a third-party crypto dependency
for this; Go stdlib or nothing.

## What exists today

- Go 1.24+ `crypto/tls` negotiates the hybrid post-quantum **key exchange**
  `X25519MLKEM768` by default; meept's internal TLS listener is floored at
  TLS 1.3 (see `internal/comm/http/security.go` `BuildTLSConfig`) so PQ key
  exchange is active for capable clients.
- Go (1.27 toolchain as of this note) also implements **ML-DSA signature
  verification**: `crypto/tls` advertises MLDSA44/65/87 in its default
  signature algorithms, and `crypto/mldsa` exists in the standard library.

## What is missing

The self-signed listener certificate is still ECDSA P-256
(`internal/comm/http/server.go` `ensureTLSCert`). Serving ML-DSA
certificate signatures would require generating and signing an ML-DSA
certificate. Go's stdlib `crypto/x509` can **parse** ML-DSA certificates,
but there is no stdlib API to generate an ML-DSA private key for
certificate creation in the toolchain this repo pins (`go1.27.3`); the
`x509.CreateCertificate` path used by `ensureTLSCert` cannot mint one
without a non-stdlib dependency. That dependency is out of bounds by repo
policy.

## Revisit trigger

Re-check each Go toolchain upgrade: once `crypto/x509` (or
`crypto/tls`'s own generator, `tls.CertificateFrom...`-style helpers)
supports creating ML-DSA keys/certificates in the pinned toolchain, swap
`ensureTLSCert` to ML-DSA (or a hybrid certificate), bump the note here,
and update the TLS docs in `docs/configuration/production-security.md`.

No code change is needed until then: PQ key exchange is already the
default transport property; this item is only about the certificate
signature algorithm.
