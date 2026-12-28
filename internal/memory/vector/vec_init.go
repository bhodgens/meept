//go:build cgo

// Issue #264: sqlite-vec-go-bindings/cgo is a cgo-only package (every file is
// import "C"), so it kills `GOOS=windows|linux go build` (CGO_ENABLED=0 by
// default for cross-builds) with "build constraints exclude all Go files".
// Gating the vec0 registration path on cgo keeps native darwin builds
// byte-identical and keeps the registration side-effect off any non-cgo build.
//
// Scope of that gate (bughunt C-08): it covers THIS registration only. The
// package is NOT buildable with CGO_ENABLED=0 — measured on this tree,
// `CGO_ENABLED=0 go build ./internal/memory/vector/` exits 1 with 15
// "build constraints exclude all Go files" errors (mattn/go-sqlite3 is
// cgo-only and the internal/config dependency chain reaches
// internal/code/ast → github.com/smacker/go-tree-sitter, also cgo-only). There
// is no !cgo stub file in this package: the non-cgo posture is "this package is
// excluded from non-cgo builds", never a silent runtime fallback. Fixing that
// would mean untangling the config/ast dependency, not editing this comment.
// The #264 regression pin lives at internal/rpc/cgo_crossbuild_pin_test.go
// (it asserts the cgo-only dependency never reaches the rpc build under
// CGO_ENABLED=0).
package vector

import (
	vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
)

func init() {
	vec.Auto()
}
