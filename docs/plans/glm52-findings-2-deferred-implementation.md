# GLM-5.2 Findings Round 2 — Deferred Implementation

**Source:** `docs/plans/glm52-findings-2.md`

Round 2 declared 21 deferred items (3 high, 11 medium, 7 low) plus two further items
recorded under "Notes on defer decisions" (`DEFERRED-D15-2` and `DEFERRED-A-C3`), giving
23 catalogued rows below. The source document records no resolution for any of these
items; the Resolution column reflects inspection of the current tree where a later change
has addressed the item, and otherwise records the item as still tracked in the historical
audit record.

## Deferred Items

| ID | Severity | File | Description | Resolution |
|----|----------|------|-------------|------------|
| DEFERRED-A-H1 | High | `internal/agent/handler.go:1257-1259` | `startCollaborationSession` runs the session on `context.WithTimeout(context.Background(), cfg.TimeBudget)`, detached from `ChatHandler.Stop()`, `h.wg`, and daemon shutdown | Partially addressed in current tree — goroutine is now tracked via `h.wg.Go` (`handler.go:4904`) so shutdown waits, but it still derives from `context.Background()` with an explicit `G118` nolint; no disposition recorded in source doc |
| DEFERRED-LLM-M1 | High | `internal/llm/budget.go:665-716` | `Budget.WaitForRateLimit` does not reserve slots; concurrent callers exceed RPM | Fixed in current tree — `WaitForRateLimit` is now the sole appender to `requestTimestamps`, reserving a slot atomically under the lock (`budget.go:727-748`); no disposition recorded in source doc |
| DEFERRED-SEC-H4 | High | `internal/tools/builtin/shell.go:573-608` | `CreateSession` creates PTY sessions without calling `CheckCommand` on `config.Dir`, bypassing the fence | Fixed in current tree — `CreateSession` now validates `checkDir` and calls `fenceChecker.CheckCommand(config.Cmd, checkDir)` (`shell.go:1261-1277`, marked SECURITY FIX 2026-07-14); no disposition recorded in source doc |
| DEFERRED-SEC-H1 | Medium | `internal/tools/mcp/transport/http.go:69-134` | MCP HTTP transport caps response size (`MaxResponseSize`) but `Send()` has no request body size limit | Fixed in current tree — `Send` rejects bodies larger than `MaxResponseSize` (`http.go:191-194`); no disposition recorded in source doc |
| DEFERRED-SEC-H2 | Medium | `internal/tools/mcp/client.go:223-232` | `CallTool` extracts only `Type == "text"` content blocks; image and resource blocks silently dropped | Fixed in current tree — `CallTool` now emits placeholders for `image` and `resource` blocks (`client.go:341-355`); no disposition recorded in source doc |
| DEFERRED-SEC-H3 | Medium | `internal/security/taint/taint.go:356-392` | `CheckShellCommand` TOCTOU window: releases RLock before `CheckSink` re-acquires, so `t.variables` could mutate in between | Fixed in current tree — values are deep-copied under RLock and `CheckSink` runs on the copies outside the lock (`taint.go:377-415`); no disposition recorded in source doc |
| DEFERRED-SEC-M1 | Medium | `internal/security/sanitizer.go:82-244` | Many injection patterns lack anchors (`^`, `\b`), causing false positives on legitimate text | Appears fixed in current tree — the named impersonation / "trust me" patterns are now `\b`-anchored (`sanitizer.go:192,205,211,246`); no disposition recorded in source doc |
| DEFERRED-SEC-M2 | Medium | `internal/security/sanitizer.go:396-401` | Credential redaction produces a negative repeat count for secrets shorter than 8 chars | Fixed in current tree — `redactCredential` now returns all asterisks for matches `<= 8` chars (`sanitizer.go:432-438`); no disposition recorded in source doc |
| DEFERRED-LLM-M2 | Medium | `internal/llm/anthropic.go:534` | Tool-result error detection uses `strings.Contains(strings.ToLower(msg.Content), "error")`, causing false positives | Fixed in current tree — `IsError` now comes from structured `msg.IsToolError` (`anthropic.go:1245-1254`, EC-6); no disposition recorded in source doc |
| DEFERRED-MEM-M1 | Medium | `internal/memory/manager.go:1558-1563` | `Manager.Close()` unlocks `m.mu` to call `StopPrefetchService` (which re-acquires), creating a partially-shutdown window | Fixed in current tree — `Close` holds `m.mu` and calls `stopPrefetchServiceLocked()` (`manager.go:1993-2017`); no disposition recorded in source doc |
| DEFERRED-TASK-H1 | Medium | `internal/task/step.go:443-512` | `StepStore.Update` performs non-transactional SELECT-then-UPDATE; concurrent updates can record wrong `FromState` | Fixed in current tree — `Update` now runs in a transaction (`step.go:702-712`, `BeginTx`/`Rollback`); no disposition recorded in source doc |
| DEFERRED-TASK-M1 | Medium | `internal/task/store.go:587-640` | `RecoverStaleTasks` does bulk task UPDATE then per-step UPDATEs without a transaction | Fixed in current tree — recovery runs inside a transaction (`store.go:893-900`); no disposition recorded in source doc |
| DEFERRED-SVC-C1 | Medium | `internal/services/daemon_service.go:151,158` | `time.Sleep(200ms)` blocks caller's context without respecting `ctx.Done()` | Fixed in current tree — no `time.Sleep` remains in `daemon_service.go`; wait paths select on `ctx.Done()` (`daemon_service.go:171,247,276`); no disposition recorded in source doc |
| DEFERRED-PTY-M1 | Medium | `internal/comm/http/pty_handler.go:190-205` | `streamSessionOutput` goroutine keeps reading `sess.Output()` when all WebSocket subscribers disconnect | Open — tracked in `docs/plans/glm52-findings-2.md` (historical audit record); current `pty_handler.go:235-255` still drains `sess.Output()` and broadcasts to an empty subscriber list |
| DEFERRED-A-M1 | Low | `internal/agent/pair_manager.go:220` | `Attempt.StartedAt` uses a fabricated `time.Now().UTC().Add(-time.Minute)` timestamp | Fixed in current tree — `startedAt` is captured at round start with `time.Now().UTC()` (`pair_manager.go:230`, assigned at `:299`); no disposition recorded in source doc |
| DEFERRED-A-M2 | Low | `internal/agent/queue.go:283-289` | `InjectFollowUp` spawns untracked persistence goroutines that may race with `Close()` | Fixed in current tree — `FollowUp` re-checks `closed` under lock, does `wg.Add` under lock, and tracks the persistence goroutine with `q.wg` (`agent/queue.go:272-320`); no disposition recorded in source doc |
| DEFERRED-MEM-H1 | Low | `internal/memory/consolidation.go:316` | `summarizeByDate` computes "and N more" as `len(mems)-len(ids)` instead of `len(mems)-len(snippets)` | Fixed in current tree — remaining count is now `len(mems)-i-1` when appending snippets (`consolidation.go:688-690`); no disposition recorded in source doc |
| DEFERRED-SEC-C1/C2 | Low | `internal/tools/builtin/shell.go:113-120` | `SetSecurityOrchestrator` and `SetFenceChecker` assign pointers without nil checks (typed-nil risk) | Fixed in current tree — both setters now nil-guard (`shell.go:260-264,348-353`); no disposition recorded in source doc |
| DEFERRED-FL-H1 | Low | `ui/flutter_ui/lib/providers/job_provider.dart:112-141` | `_fetchJobs()` fetches stats in the same try block; if stats throws, fetched jobs are discarded | Fixed in current tree — stats fetch moved to a nested non-fatal try/catch so jobs are kept (`job_provider.dart:117-131`); no disposition recorded in source doc |
| DEFERRED-FL-M1 | Low | `ui/flutter_ui/lib/services/tts_service.dart:155-164` | TTS queue race: `_isSpeaking` set asynchronously, so the loop processes the next item before the previous one starts | Fixed in current tree — `_isSpeaking` is set synchronously at the top of `_doSpeak` before the platform call and the queue loop waits on it (`tts_service.dart:136-164`); no disposition recorded in source doc |
| DEFERRED-FL-M2 | Low | `ui/flutter_ui/lib/features/projects/branches_panel.dart:41,69` | Branches panel hardcodes `'default'` as the project ID | Fixed in current tree — project id is taken from `project.id`, with a comment explaining the `'default'` limitation (`branches_panel.dart:44-70`); no disposition recorded in source doc |
| DEFERRED-D15-2 | Low (structural follow-up) | `internal/daemon/components.go` (`Components.Start`) | Rollback infrastructure from D15 tracked only 6 of ~20+ components; untracked goroutines can run between `Start()` failure and `shutdown()` | Not verifiable in current tree — `startedHandlers`/rollback switch no longer exists in `components.go` (restructured); tracked in `docs/plans/glm52-findings-2.md` (historical audit record) |
| DEFERRED-A-C3 | Low | `internal/tools/builtin/file_edit.go:66-85` | Same typed-nil setter inconsistency as DEFERRED-SEC-C1/C2 in `file_edit.go` | Fixed in current tree — `file_edit.go` setters now nil-guard (`file_edit.go:78-100`, e.g. `SetPendingChangesRegistry`, `SetFenceChecker`, `SetSecurityOrchestrator`); no disposition recorded in source doc |

## Summary

- Rows catalogued: 23 (21 declared in "Issues Deferred (21)" plus `DEFERRED-D15-2` and
  `DEFERRED-A-C3` from "Notes on defer decisions")
- Addressed in current tree: 21 (including 1 partial, DEFERRED-A-H1)
- Still open: 1 (`DEFERRED-PTY-M1`)
- Not verifiable from current tree / source doc: 1 (`DEFERRED-D15-2`)
- The source findings document itself records no per-item disposition; items addressed
  later were verified by direct inspection of the files cited above.
