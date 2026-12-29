package session

// verify_rpc.go hosts the session.verify RPC handler (contract C-F2 / master
// GC8, feature F7b). It is a method on the existing session Handler so the
// wiring in session.go is a one-line topic subscription plus one switch case.
//
// RPC shape: session.verify {session_id?, include_warnings?} -> VerifyReport
// {findings:[Finding], sessions, messages, errors, warnings}
//
// The handler is read-only: it runs VerifyStore against the live store's
// *sql.DB (SQLite) and never repairs. Repairs are CLI-only (--fix).

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/bhodgens/meept/pkg/models"
)

// verifyDBProvider is the narrow store capability the verify handler needs.
// SQLiteStore implements DB() *sql.DB; MemoryStore has no SQL handle and is
// reported as unsupported rather than silently returning an empty report.
type verifyDBProvider interface {
	DB() *sql.DB
}

// handleVerify serves the session.verify RPC topic.
//
// Params (all optional):
//
//	session_id        "" = verify the whole store
//	include_warnings  false = omit warn-severity findings (and the count)
func (h *Handler) handleVerify(msg *models.BusMessage) (any, error) {
	var params struct {
		SessionID       string `json:"session_id"`
		IncludeWarnings bool   `json:"include_warnings"`
	}
	if msg != nil && len(msg.Payload) > 0 {
		if err := json.Unmarshal(msg.Payload, &params); err != nil {
			return nil, fmt.Errorf("session.verify: parse params: %w", err)
		}
	}
	if h == nil || h.store == nil {
		return nil, fmt.Errorf("session.verify: no session store configured")
	}
	provider, ok := h.store.(verifyDBProvider)
	if !ok {
		return nil, fmt.Errorf("session.verify: not supported by configured store")
	}
	db := provider.DB()
	if db == nil {
		return nil, fmt.Errorf("session.verify: store has no database handle")
	}
	report, err := VerifyStore(context.Background(), db, VerifyOptions{
		SessionID:       params.SessionID,
		IncludeWarnings: params.IncludeWarnings,
	})
	if err != nil {
		return nil, err
	}
	return report, nil
}
