//go:build cgo

// Issue #264: sqlite-vec-go-bindings/cgo is a cgo-only package (every file is
// import "C"), so it kills `GOOS=windows|linux go build` (CGO_ENABLED=0 by
// default for cross-builds) with "build constraints exclude all Go files".
// Gating the registration path on cgo keeps native darwin builds byte-identical
// and makes non-cgo builds degrade gracefully instead: the mattn/go-sqlite3
// stub driver (static_mock.go, //go:build !cgo) keeps the "sqlite3" driver
// registered and every shard open returns a clear "requires cgo" error at
// runtime — no panic at registration, vec features simply unavailable.
package vector

import (
	vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
)

func init() {
	vec.Auto()
}
