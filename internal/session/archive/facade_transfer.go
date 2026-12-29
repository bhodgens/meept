package archive

import (
	"context"

	"github.com/bhodgens/meept/internal/session"
)

// ExportSession exports a session through the facade. Archive-resident ids
// thaw first so the export document sees the full message tree with hot
// message ids (exports carry no archive-specific ids); hot ids delegate
// directly.
func (s *ArchivedStore) ExportSession(ctx context.Context, sessionID string) ([]byte, error) {
	if _, ok := s.archivePath(sessionID); ok {
		if err := s.Thaw(ctx, sessionID); err != nil {
			return nil, err
		}
	}
	return s.hot.ExportSession(ctx, sessionID)
}

// ImportSession imports a session document into the hot store. Imported
// sessions are always hot-resident (the archived union reads them from the
// store's own listing), so the facade simply delegates.
func (s *ArchivedStore) ImportSession(ctx context.Context, data []byte, policy string) (session.ImportResult, error) {
	return s.hot.ImportSession(ctx, data, policy)
}
