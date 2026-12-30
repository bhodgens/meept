# Discovered issues - plans/20261229-fork-threads

Findings surfaced by leaf implementers during the campaign. Standing rule:
each gets a GitHub issue at discovery time; when `gh issue create` is
unavailable to the agent, the owner handover runs the command below.

## D1: owner_id never persists on HTTP session create (multiuser)

Evidence:
- `internal/session/archive/capabilities.go:90-99` - ArchivedStore deliberately does not satisfy `session.OwnerStore`.
- `internal/daemon/components_boot_session.go:129-133` - daemon wires the archival facade unconditionally.
- `internal/services/session_service.go:163-170` - SessionService.CreateSession takes the in-memory fallback and never writes `sessions.owner_id`.
- `internal/session/owner_store.go:54-62` - `VisibleTo` treats empty owner as public, so unowned sessions are visible to every user (a foreign fork/read is then not refused).

Impact: multiuser ownership enforcement is ineffective for HTTP-created sessions.

Suggested issue: "bug(session): owner_id never persisted on HTTP session create when ArchivedStore facade is wired"

## D2: session.import owner_id validation default-denies on non-clustered daemons

Evidence:
- `internal/daemon/components_boot_services.go:519` - `components.AuthUsersStore` populated only in the `cfg.Cluster.Enabled && c.DualStore != nil` block.
- `internal/daemon/components.go:1297` - `wireSessionImportBindings` passes that store.
- `internal/daemon/components_surfaces.go:2041-2046` - `OwnerExists` returns `ErrImportBindingsUnavailable` when the store is nil, so every non-empty `owner_id` is refused.

Suggested issue: "bug(session): session.import owner_id validation always refuses on non-clustered daemons"

## D3: session.lineage returns empty ancestors/children on the live daemon

Evidence:
- `internal/session/archive/*.go` - ArchivedStore forwards no `GetAncestors`/`GetChildren` (not in `internal/session/archive/capabilities.go`).
- `internal/session/session.go:414-418` - GetLineage takes the non-LineageQuerier fallback returning `{ancestors:[], children:[]}` even though `parent_session_id` is persisted.
- `internal/session/session.go:439-442` - same miss degrades `LineageSessionIDs`.

Suggested issue: "bug(session): session.lineage empty because ArchivedStore does not forward LineageQuerier"

## Issue filing

Filed 2026-12-30:
- D1 -> https://github.com/bhodgens/meept/issues/543
- D2 -> https://github.com/bhodgens/meept/issues/544
- D3 -> https://github.com/bhodgens/meept/issues/545
- D4 (vestigial `-thread-` queue-key suffix matching; filed after S3) -> https://github.com/bhodgens/meept/issues/546

Reference commands (already run):

```
gh issue create --repo bhodgens/meept --title "bug(session): owner_id never persisted on HTTP session create (multiuser)" --body-file /tmp/issue-d1.md
gh issue create --repo bhodgens/meept --title "bug(session): session.import owner_id validation always refuses on non-clustered daemons" --body-file /tmp/issue-d2.md
gh issue create --repo bhodgens/meept --title "bug(session): session.lineage empty because ArchivedStore does not forward LineageQuerier" --body-file /tmp/issue-d3.md
```

(Each body: the Evidence bullets above plus Impact and Acceptance = session create persists owner_id; import validates against a populated users store; lineage returns ancestors/children.)
