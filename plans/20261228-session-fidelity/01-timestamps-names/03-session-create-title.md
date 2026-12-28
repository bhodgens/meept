# Session Create + Title Model - Implementation Leaf

> **Implement the tasks below using TDD.** Branch gate tests ALREADY EXIST; make them pass; never delete/weaken gate tests. Do NOT commit. Do NOT use read_file on existing source; explore with search_files or terminal cat. Write once and stop. Report files touched, verify output, deviations, and every NEW problem found with evidence.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** One atomic session-create helper (CreateParams/CreateSession) and one title model across every create/create-name surface.
- **Dependencies:** 01, 02 REVIEWED
- **Estimated Context:** 75K
- **Budget:** wall 30m | tool calls 120 | thinking full
- **Concurrency Group:** B
- **Audit references:** R1, R12

## Goal

Deliver GC2 / C-A2. Replace the scattered Create + post-create SetOrigin sequence with one atomic CreateSession helper taking ID/Name/Description/Origin/CreatedAt/project/detection context. Enforce the title model: Description is the displayed title (fallback Name, fallback "Untitled"); auto-namer writes Description only and only when description_user_set=0; Name is a stable label set at create (or internal labels like voice:/delegate:/fork of).

## Context

- Create surfaces: RPC session.create (session.go:2161-2262), HTTP POST /api/v1/sessions (api_handlers.go:846-875 -> services/session_service.go:56-105), CLI session create/chat (cmd/meept/session.go:153, cmd/meept/chat.go:195,237,306), MCP (internal/mcp/server.go:228-230), voice (internal/voice/binding.go:507-541), delegate children (internal/agent/delegate.go:377-395), TUI (internal/tui/config.go, app.go), Ensure/EnsureSessionRow fallbacks (store_upsert.go:30-54, store_sqlite.go:632-687).
- Auto-namers: session.go:2704-2719 (generate_description), :3112-3116 (refresh_title); name write is unguarded, description guarded by description_user_set.
- Display title derivation: GUI api_models.dart:762-787; TUI models/sessions.go:841-845,979-996.

## Verified Anchors

- internal/session/store.go:12-38 Message; :144-257 Session; :107-283 Store interface.
- internal/session/store_sqlite.go:584-600 Create; :607 origin second write; :636-687 Ensure; :1669 UpdateDescription; :1690 guarded description write.
- internal/services/session_service.go:56-105 CreateRequest/Create/CreateForOwner; :72-75 "default" fallback.
- internal/session/session.go:2161-2262 handleCreate; :2191-2196 origin stamp; :2628 update_description; :2704-2719 auto-namer.

## Interface Contracts (From Parent)

### What This Leaf Exposes
- CreateParams + (*SQLiteStore).CreateSession (C-A2 exact shape).
- Title rule enforced at store/service; UpdateName remains internal-only.

### What This Leaf Consumes
- C-A1 (migrate.IsoTime now for created_at/last_activity).
- master GC2.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Implement CreateParams + CreateSession: one atomic INSERT (id/conversation_id mint, default name "default", origin enum validation, created_at honored via IsoTime, last_activity=created_at, description+description_user_set, project/detection/goal fields) | Modify: internal/session/store.go, store_sqlite.go | `go test ./internal/session/ -run 'TestGateCreate' -count=1` | CreateSession undefined | pass | Given CreateParams with empty name -> default; invalid origin -> error; CreatedAt -> stored fixed-width UTC |
| T2 | Route every create surface through CreateSession (remove post-create SetOrigin second writes; Ensure/EnsureSessionRow use "default" not id, accept origin) | Modify: internal/session/session.go, store_upsert.go, internal/services/session_service.go, internal/mcp/server.go, internal/voice/binding.go, internal/agent/delegate.go, cmd/meept/chat.go, cmd/meept/session.go, internal/tui/config.go, internal/comm/http/api_handlers.go | `go test ./internal/services/ ./internal/session/ -run 'TestGateCreate|TestCreate' -count=1` && `go build ./...` | old sequence still writes origin twice / name=id | pass | Given each surface creates a session; Then one INSERT sets origin/name/timestamps atomically |
| T3 | Enforce title model: auto-namer writes Description only when description_user_set=0 and never Name; user rename writes Description+flag; UpdateName restricted to internal labels; display fallback chain Description->Name->"Untitled" | Modify: internal/session/session.go, internal/tui/models/sessions.go, ui/flutter_ui/lib/features/.../api_models.dart (and any "Untitled" fallback) | `go test ./internal/session/ -run 'TestGateTitle' -count=1` && targeted TUI/GUI tests | auto-namer still writes Name | pass | Given user_set=1; auto-namer leaves both; Given user_set=0 and empty description; auto-namer sets Description only |
| T4 | Remove remaining name=id coercions and reconcile origin handling in lifecycle helpers | Modify: internal/session/store_upsert.go, store_sqlite.go | `go test ./internal/session/ -count=1` | name=id artifacts remain | pass | Given Ensure/EnsureSessionRow; Then name defaults "default", origin passed, timestamps now in fixed-width |

## Self-Verification Checklist

- [ ] Gate tests green; gate tests untouched
- [ ] `search_files` proves no remaining Create+SetOrigin sequence and no name=id fallback
- [ ] `go build ./... && go vet ./...` clean; flutter analyze/test on touched files clean
- [ ] Docs regen if generated reference docs include changed signatures

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. Files touched
2. Verify command + last output lines
3. Deviations

## Review Checklist (For Review Agent)

- [ ] C-A2 exact; atomic single INSERT; origin validated
- [ ] Title model enforced; no surface can resurrect dual-name conflict
- [ ] All create call sites migrated; tests green

Output: APPROVED or specific gaps.

## Notes

Do not add a title_source enum (D4). Keep `name` JSON field; semantics change only.
