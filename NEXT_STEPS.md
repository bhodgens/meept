# Next Steps

State as of 2026-12-02 (reconciliation close). Main @ `58c67fd0a` (+ the
reconciliation commits), stable and green. The 2026-11-30 bughunt
campaign and its fix waves are closed; the 2026-12-02 bughunt fix wave
is closed; the plan-tree reconciliation (R-A interactive-usability, R-B
old-trees) is closed. The four old root handoff docs are superseded by
this file.

## Campaign record (read these first)

- `.hermes/audits/2026-11-30-bughunt.md` + `2026-11-30-fixwave.md` — the
  2026-11-30 bughunt campaign over the prior 2 weeks of commits, with fix
  commits and gate log.
- `.hermes/audits/2026-12-02-fixwave.md` — the 2026-12-02 bughunt fix
  wave (rumble lazy-dial HIGH fix, mic wav validation), pins red-proven.
- `.hermes/audits/2026-12-02-reconcile-usability.md` (R-A) —
  interactive-usability tree reconciled as LANDED; 10/10 leaves on main.
- `.hermes/audits/2026-12-02-reconcile-oldtrees.md` (R-B) — 26/27
  old-era trees CLOSED-AS-LANDED; tamper-evident-audit-log leaf 03
  LANDED; coverage-completion identified as the one REAL-DEBT tree.
- `.hermes/audits/2026-12-02-incomplete-work-review.md` — the incomplete
  worktree/plan review, now closed out with an addendum.

## Open items (consolidated, 2026-12-02)

| # | Item | Where recorded | Size |
|---|------|----------------|------|
| 1 | **coverage-completion re-baseline decision** — branch 01's lint/gosec-zero gate unmet at HEAD (146 golangci issues, 85 G115/G123 gosec findings, mostly internal/voice, internal/voicechild, internal/signalleg). Owner decides: re-baseline (per-package allowlist + ratchet) vs waiver/cleanup leaf. | `docs/plans/2026-09-29-coverage-completion/master.md` header | owner decision + leaf |
| 2 | **H14c agent-bridge streaming** — first-sentence-early still not produced by internal/agent (agent-bridge early-commit). | 2026-11-30 fixwave disposition; 20261128-voice-turn-streaming tree | medium |
| 3 | **TUI HaruStatusToken wiring** — residual from the haru-voice-leg campaign. | 20261129-haru-voice-leg residuals; fixwave disposition | small |
| 4 | **RG1/RG2 MED findings** — medium findings from the 2026-12-01 regression reviews, dispositioned but not fixed. | regression close / fixwave dispositions | small-medium |
| 5 | ~~runtime-manager sweep isolation~~ **CLOSED 2026-12-03** — test-only isolation pins landed (`internal/llm/runtime_manager_isolation_test.go`, `runtime_sweep_env_isolation_test.go`); red-proof + green evidence in `.hermes/audits/2026-12-03-o4-runtime-manager-sweep-isolation.md`. No production code changed. | close-out report | done |
| 6 | **interactive-usability D-1** — author the four leaf-named e2e gate suites: completion-honesty, plan-visibility, planner-interview, degraded-signals (behavior covered by unit pins; policy debt). | `docs/plans/20261121-interactive-usability/master.md` Open Items | medium |
| 7 | **interactive-usability D-2** — sessions_detail GUI trace panel (route + bubble popover exist). | same | small |
| 8 | **interactive-usability D-3** — GUI plan bubbles render status only; approval affordance lives in plans_tab. Undocumented TUI/GUI parity deviation — document it or build the affordance. | same | small |
| 9 | **interactive-usability D-4 (optional)** — wire the paused session into a needs-attention list. | same | small, optional |
| 10 | **tamper-evident-audit-log OPEN-QUESTIONS** — 6 decisions awaiting the owner (Q1's UPDATE/DELETE-blocking trigger shipped convention-only; accepted risk). | `docs/plans/tamper-evident-audit-log/OPEN-QUESTIONS.md` | owner decisions |

## Housekeeping (safe, low priority)

- Delete the 5 verified-merged local branches (fix/gh-197-mode-badge,
  fix/gh-198-nano-sweep, fix/gh-ts-lexical,
  plan/20261128-voice-turn-streaming, plan/haru-duplex-spike).
- The superseded handoff docs (NEXT-STEPS-session-affinity.md,
  NEXT-STEPS-test-suite-and-repo-health.md,
  NEXT-STEPS-voice-audio-clarity.md) are historical; delete or archive
  at will.

## Constraints to keep

- GOTOOLCHAIN=go1.26.5 for build/test.
- Never `git add -A`. Stage exact paths; commit `--no-verify` only when
  the failure is a known unrelated gate.
- `go test -p 2` (port-exhaustion invariant on this host).
- macOS full sweeps must bound package parallelism (-p 2) — see AGENTS.md.
