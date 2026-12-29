package archive

import (
	"context"

	"github.com/bhodgens/meept/internal/session"
)

// Compile-time proofs that the facade satisfies the export/import seams the
// session RPC handler type-asserts (C-G5/C-G6) now that the daemon wires
// Components.SessionStore to ArchivedStore.
var _ session.SessionExporter = (*ArchivedStore)(nil)
var _ session.SessionImporter = (*ArchivedStore)(nil)
var _ session.ImportBindingWriter = (*ArchivedStore)(nil)

// SetImportBindings forwards the project-store surface session.import
// validates binding fields against to the hot store: imported sessions are
// always hot-resident, so the hot store is the one that must hold it. A nil
// facade or a nil hot store leaves the default-deny posture untouched.
func (s *ArchivedStore) SetImportBindings(b session.ImportBindings) {
	if s == nil || s.hot == nil {
		return
	}
	s.hot.SetImportBindings(b)
}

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
