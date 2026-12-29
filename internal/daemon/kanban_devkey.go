// Kanban sidecar legacy dev-key grant revocation (S-04, UAC #510).
//
// Earlier builds seeded the installation dev key ($MEEPT_HOME/dev_key — the
// credential with FULL daemon authority) into the shared sidecar token store
// so the desktop GUI could reach the cleartext-loopback kanban sidecar. That
// put a full-authority credential on the loopback HTTP/WS lane in
// Authorization / Sec-WebSocket-Protocol headers.
//
// S-04 closed that lane: the GUI now mints a short-lived, board-only token
// over the daemon's authenticated HTTPS channel (kanban.token.mint — see
// kanban_wiring.go) and presents ONLY that token to the sidecar. The dev key
// is never sent to the sidecar.
//
// This function removes any legacy dev-key grant that an earlier install
// left in $MEEPT_HOME/kanban/tokens.json before the child spawns, so the dev
// key stops being a valid sidecar credential after upgrade. It runs only
// when the sidecar is enabled, is idempotent, preserves every other token,
// and NEVER logs the key value.

package daemon

import (
	"errors"
	"fmt"
	"log/slog"

	"github.com/bhodgens/meept/internal/kanbansvc"
	"github.com/bhodgens/meept/pkg/constants"
)

// revokeKanbanDevKeyToken removes the per-installation dev key from the
// shared sidecar token store ($MEEPT_HOME/kanban/tokens.json, the same file
// the child loads). An absent/dev-key-unknown store is a no-op that skips
// the disk write (a fresh install never creates tokens.json here); pairing
// tokens and daemon-minted board tokens are untouched.
//
// The key is read via constants.DevAPIKey(), which generates + persists
// $MEEPT_HOME/dev_key on first boot. Never log its value: the only log
// output is a presence-only message with no attributes.
func revokeKanbanDevKeyToken(logger *slog.Logger) error {
	key := constants.DevAPIKey()
	if key == "" {
		return errors.New("kanban dev-key revoke: empty dev key")
	}
	store, err := kanbansvc.NewTokenStore("")
	if err != nil {
		return fmt.Errorf("kanban dev-key revoke: open token store: %w", err)
	}
	if _, known := store.Grants(key); !known {
		// Not granted (fresh install, already revoked, or previously
		// expired): nothing to do and no file churn.
		return nil
	}
	if err := store.Revoke(key); err != nil {
		return fmt.Errorf("kanban dev-key revoke: revoke board access: %w", err)
	}
	if logger != nil {
		// Presence only — the key value is never logged.
		logger.Debug("kanban sidecar: legacy dev-key grant revoked from shared store")
	}
	return nil
}
