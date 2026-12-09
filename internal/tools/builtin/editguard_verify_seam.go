package builtin

// Guard verify seam (production): the editguard wiring and the LSP
// writethrough re-verify call guardVerifyCurrent instead of
// guard.DefaultVerify directly, so the verify seam is resolvable in one
// place. In production builds it IS guard.DefaultVerify (nil-guard no-op
// while guard.Default is unset, R6); tests may arm a before-hook through the
// _test.go swap helper without changing this file.

import (
	"github.com/bhodgens/meept/internal/tools/guard"
)

// editGuardVerifyHook is nil in production builds. Test files may install a
// hook (see zz_guard_verify_swap_test.go) that runs BEFORE the real verify;
// a hook error short-circuits and simulates on-disk divergence cleanly.
//
// nolint:U1000 // armed only by tests; the seam itself is production surface
var editGuardVerifyHook func(path string, want []byte) error

// guardVerifyCurrent resolves the active verifier: the armed hook (if any)
// runs first, then the production guard.DefaultVerify always executes — so
// an armed hook that only poisons the on-disk bytes still exercises the REAL
// hash-compare, and verify is never silently disarmed by a test.
func guardVerifyCurrent(path string, want []byte) error {
	if editGuardVerifyHook != nil {
		if err := editGuardVerifyHook(path, want); err != nil {
			return err
		}
	}
	return guard.DefaultVerify(path, want)
}
