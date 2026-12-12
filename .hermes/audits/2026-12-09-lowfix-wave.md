# Residual-LOW fix wave 2026-12-09 — disposition

Owner asked: "fix all of those issues using subagents" (the 14-item
residual list from the 2026-12-08 wave). Batch deleg_c7a323d3: 5 fixers +
1 read-only auditor, disjoint ownership. Base: ece8542d0 (CI-green tip).

## Item → commit map

| # | Item | Commit(s) | Verdict |
|---|---|---|---|
| 1 | Backup pool basename conflation | 9fb604e0b (EG content) | FIX-APPLIED: backupKey = basename-trunc-64 + sha256(full-path)[:16]; per-path 20-slot bound documented; distinctness pin red-proven (revert to basename FAIL). |
| 2 | Prune failure Debug-only | 9fb604e0b (EG content) | FIX-APPLIED: Warn carries path + dropped count; pinned with mutex-guarded slog capture. |
| 3 | file_delete backup read race | 9fb604e0b (EG content) | FIX-APPLIED: pre-image read feeds both backup and delete decision; vanished-between-stat-and-read aborts the delete (pin); residual concurrent-rewrite window documented in filesystem.go. |
| 8 | LSP re-verify second red-proof debt | 74a4beca4 | CLOSED: whole-block deletion neutralization executed twice; pin FAILS via reported[]; no behavior change. Disclosure ledger item retired. |
| 4 | Origin values unvalidated | 9fb604e0b (ORIG content) | FIX-APPLIED: session.ValidOrigin/ValidateOrigins/SplitOriginQuery; CLI usage error pre-dial, HTTP 400 naming valid set, RPC error (previously silent zero rows); AGENTS.md contract +1 sentence. |
| 6 | CLI --origin unpin | 9fb604e0b (ORIG content) | FIX-APPLIED: 3 pins (invalid never dials / passthrough / absent = no-filter), non-vacuous via dial-seam var. |
| 5 | Legacy web ignores ?origin= | 59bf5d68d | FIX-APPLIED: same validation + allow-set filterer; absent/blank = legacy identity; no-filterer manager answers explicit filter with 501 (never silent ignore). NOTE: production never wires a session manager into the web server today — 501/200-not-configured are the live paths until that wiring exists (disclosed). |
| 10 | A-MED-1 INFO on benign duplicates | 9fb604e0b (AG content) | FIX-APPLIED: classification via previously-relayed outcome record (not payload text — the fixer caught that payload comparison misclassifies the real MED-1 shape); duplicate → Debug, novel → Info; both pins non-vacuous; mapping behavior unchanged. |
| 12 | Dead exempt map | 9fb604e0b (AG content) | CONFIRMED + REMOVED (written loop_masking.go:380-383, never read); deadcode gate shrink 0; masked-fence pins green. |
| 9 | Echo-tail wall clock | ff7fa80b6 | FIX-APPLIED: p.echoNow seam, only the two echo-tail comparisons routed; production byte-identical; boundary pins drive injected clock; red-proof executed (seam-neutralized pin FAIL). Expired pin lost its 2.3s sleep (~4.4s wall saved). |
| 7 | C-MED pin file-list-keyed | 7f6152019 | FIX-APPLIED: widened to execution-observability/observability_test.go (the only hire+restart file outside the pin); widening surfaced 3 undocumented restart dances — now justified by comments, enforced by a new documentedRestartExemption body-marker check. Manifest gate green. |
| 11 | 00T doc voice-flavored drift | c0b35a376 | FIX-APPLIED: rewritten as-implemented; voice items marked not-implemented-at-e2e with unit-side re-homes. |
| 14 | Go-live levers undocumented | 1c80c1cc9 | FIX-APPLIED: docs/workflows/go-live-levers.md — all four levers with consequence + revert symbol + landing commit, verified by symbol greps at HEAD. |
| 13 | Unaudited neighbors | (audit only) | CLOSED by auditor N: all five commits CLEAN, 0 HIGH. Report: 2026-12-09-neighbor-audit.md (next wave's anchor evidence). New findings: 1 MED + 3 LOW, see below. |

## Auditor N findings (new, NOT in this wave's fix scope)

- MED: bus-topology.json/md stale at current main again — the jev
  merge (3017ebe80) shifted components.go lines after the audited regen
  (3b69f867e). make graphs-check red on the committed tree. DISPOSITION:
  fresh clean-worktree regen scheduled at the pre-push step of this
  wave (same mechanics as last time).
- LOW: unpinned components.go fail-fast branch (029f24c01 sibling
  commit); dead EmployeeListResponse in menubar; stale tui/app.go→rpc.go
  pointer in the hosted-portal spec. Carried to the next wave's residual
  list (below fix bar this wave; the merge itself is next wave's anchor).

## Commit-race ledger (3 races this batch, all disclosed by children)

- EG editguard hunks + AG internal/agent hunks swept into ORIG's commit
  9fb604e0b (shared staged index + HEAD movement mid-hook). Both children
  verified byte-parity at HEAD and re-ran pins post-landing. Message
  describes origin validation only; attribution recorded here. Not
  amended (history-rewrite prohibited).
- 74a4beca4 is an empty marker commit recording the executed second
  red-proof + the attribution note (its files list is empty by design).

## Sibling scratch found

- internal/daemon/~/.meept/employees/constitutions.db — stray scratch
  artifact inside the source tree (untracked). Left untouched; cleanup
  is consent-gated.

## Gate matrix

(PENDING — 2026-12-09-lowfix-gate.log at final HEAD; filled at close.)
