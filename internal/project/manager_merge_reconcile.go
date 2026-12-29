package project

// Session-reference repair for the boot git-identity merge (finding M-6).
//
// backfillGitIdentity (store.go) merges projects that normalize to the same
// git_url and deletes the loser rows. Sessions are bound by project_id and live
// in a DIFFERENT database (sessions.db), so that transaction cannot repoint
// them — before this repair a session bound to a merged-away id kept a
// dangling project_id forever. The merge is now recorded as a durable alias in
// projects.db and replayed here through the session store's
// ProjectRefRebinder, once the boot path has wired the session store in.

import (
	"context"
	"fmt"
)

// ProjectRefRebinder is the narrow interface needed to move sessions off a
// merged (deleted) project id. It mirrors session.ProjectRefRebinder —
// package project must not import package session, so the shape is restated
// and satisfied structurally by *session.SQLiteStore, *session.MemoryStore and
// the archive facade.
type ProjectRefRebinder interface {
	RebindProjectRef(ctx context.Context, oldProjectID, newProjectID string) (int, error)
}

// RepointMergedProjectSessions replays every recorded project-merge alias onto
// the session store, then clears the alias. It returns the number of session
// rows repointed.
//
// Failure posture: an alias whose repoint fails is KEPT so the next boot can
// retry (the merge record is the only surviving evidence of the old id); one
// failed alias never stops the rest. A store without the ProjectRefRebinder
// capability (unwired, or a third-party store) leaves the aliases in place and
// logs — dangling references then stay visible to the readers that already
// skip them, rather than being silently "repaired" by a ClearProjectRef, which
// would drop the session's project binding entirely.
func (pm *ProjectManager) RepointMergedProjectSessions(ctx context.Context) (int, error) {
	if pm == nil || pm.store == nil {
		return 0, nil
	}
	aliases, err := pm.store.ListProjectMergeAliases(ctx)
	if err != nil {
		return 0, fmt.Errorf("list project merge aliases: %w", err)
	}
	if len(aliases) == 0 {
		return 0, nil
	}
	rebinder, ok := pm.sessionStore.(ProjectRefRebinder)
	if !ok || rebinder == nil {
		pm.logger.Warn("project merges recorded but the session store cannot rebind project refs; aliases kept for a later boot",
			"pending", len(aliases),
		)
		return 0, nil
	}
	total := 0
	for _, a := range aliases {
		n, err := rebinder.RebindProjectRef(ctx, a.DupID, a.KeeperID)
		if err != nil {
			pm.logger.Warn("repoint sessions off merged project failed; alias kept for retry",
				"dup_id", a.DupID,
				"keeper_id", a.KeeperID,
				"error", err,
			)
			continue
		}
		if err := pm.store.ClearProjectMergeAlias(ctx, a.DupID); err != nil {
			pm.logger.Warn("clear project merge alias failed; it will replay again next boot",
				"dup_id", a.DupID,
				"error", err,
			)
			continue
		}
		total += n
	}
	if total > 0 {
		pm.logger.Info("sessions repointed off merged projects", "sessions", total, "merges", len(aliases))
	}
	return total, nil
}
