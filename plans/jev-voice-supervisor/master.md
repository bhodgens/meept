# Jev Voice Supervisor (d1-3B) - Implementation Orchestrator

> **For the executing agent:** You are the orchestrator for this tree.
> Dispatch implementation agents, review in-session, track completion,
> commit per leaf after review. Do NOT implement code yourself.
> Skill: `hierarchical-plan-execution`.

## Meta

- **Role:** Root
- **Parent:** none
- **Children:** 10 documents (3 branches, 3 top-level leaves)
- **Scope:** Replace the text-generating voice supervisor with a real decision model: serve Liquid `d1-3B` (Q4) locally, add a Go `/v1/systemone` noul client, wire it into the voice supervisor seam with explicit policy framing + calibrated threshold, and ship permissive-by-default config (vulgarity / caller-own PII / support-technician content NEVER blocked; only the true never-list denies).
- **Execution worktree:** `/Users/caimlas/git/meept/.hermes/worktrees/jev-voice-supervisor` (branch `plan/jev-voice-supervisor`). Every dispatch brief names this absolute path.
- **OWNER GATE:** leaf 00-serving/01 needs approval for `brew upgrade llama.cpp` (installed 7730 predates the `/v1/systemone` endpoint; merge commit 88dcc46, Oct 7). Nothing in this tree runs end-to-end before it.

## Goal

The old gate (LFM-1.2b generative ALLOW/DENY text) denied ~1/3 of companion
sentences and was disabled 2026-11-10. Owner ruling: the supervisor must be
a decision model — single forward pass, typed probability, no generation —
fast enough for the existing 400 ms per-sentence budget, with a permissive
phone-support policy: vulgar, caller-PII-adjacent, and ordinary support
content must pass; only secrets/credentials/third-party-private/injection
echoes deny. `d1-3B` is the stand-in (open-weight decision model, llama.cpp
day-one support). Q4_K_M (official) and Q4_0-selfbuilt are both on disk with
sha256 verified — floor-of-performance comparison is an eval deliverable.

## Architecture

`llama-server` runs d1-3B Q4_K_M on port 8004 (added to
`~/bin/meept-voice.sh`, health `/health`, decision `/v1/systemone`).
`internal/llm` gains a thin `DecisionClient` (state + noul question in,
P(yes) out — no retry lanes, no ledger rows, infra-call posture like the
canary). `internal/daemon`'s existing `voiceSupervisorChatter` wiring
(`components.go` "voice-supervisor-llm") switches to a decide-seam when the
resolved supervisor model is a decision provider; `internal/voice/supervisor.go`
keeps its frozen C6 pins and gains a probability path behind an interface
check. Policy framing + threshold live in config (`voice.supervisor_*`),
calibrated by the eval branch against a labeled corpus.

## Interface Contracts

### C1: systemone wire (VERIFIED against model card; re-confirm live in 00-serving/01)

```
POST http://127.0.0.1:8004/v1/systemone
{"state": "<policy preamble>",
 "questions": {"speak": {"type": "noul",
   "instructions": "<one question>",
   "criteria": {"true": "<what true means>", "false": "<what false means>"}}}}
-> {"answers": {"speak": {"noul": <float 0..1>}}, "usage": {"input_tokens": n, "output_tokens": 0}}
```
Card verbatim (HF LiquidAI/d1-3B): "noul: yes or no | optional: {"true": "...", "false": "..."} to define each side | answer fields: noul: P(yes)".
`llama-server -m d1-3B-Q4_K_M.gguf --port 8004` (build >= PR #30110).
// Owner: 02-serving-launch (launch), 03-decision-client (consume)

### C2: decision-client extension (REUSES the EXISTING `internal/llm/decision_client.go`, decision-model tree leaf 02)

```go
// EXISTING: DecisionClient.Ask(ctx, DecisionQuestion{State, Type:"noul",
//   Prompt, Options(one-token labels), Threshold}) (DecisionResult{Answer,
//   Confidence, Raw}, error) — resolver-backed via the decision_model slot;
//   today's transport = ONE-token temperature-0 completion + prompt-parse.
// EXTENSION (03): a systemone transport branch used when the resolved model
//   config carries decision_type:"systemone" (models.json5 field, mirrors
//   capabilities style): POST {baseURL}/../v1/systemone per C1, map
//   answers[name].noul -> Confidence + Answer by threshold. Prompt-parse
//   stays the fallback path UNCHANGED — it already works with d1 today via
//   any OpenAI-compatible transport (yes/no one-token labels), which is the
//   pre-upgrade floor arm of the eval.
// Available()/ErrDecisionUnavailable semantics unchanged; zero side effects
//   (no slot gate, no ledger, no alias health, single attempt + ctx).
```
// Owner: 03-decision-client; Consumers: 04-decide-seam, 07 calibration

### C2b: supervisor seam uses the voice-side model slot, not the global one

`voice.supervisor_model` resolves a `*llm.Client` today
(`components.go` voice-supervisor-llm). Extension: when the resolved model
config declares `decision_type:"systemone"`, build a systemone caller over
the same base URL and satisfy `SupervisorDecider` (C3) instead of the text
`SupervisorChatter`. The global `decision_model` slot and
`internal/tools/builtin/decision_gate.go` stay untouched by this tree.

### C3: supervisor decide-seam

```go
// internal/voice/supervisor.go — additive interface:
type SupervisorDecider interface {
    DecideSpeak(ctx context.Context, sentence string) (p float64, err error)
}
// Check(): if s.chatter implements SupervisorDecider -> probability path:
//   allow := p >= cfg.Threshold  (deny reason: "decision:<class>")
// else -> EXISTING Ask+parseAllowed text path, byte-identical.
// Failure posture behind new config: SupervisorConfig.FailOpen bool
//   (default FALSE = today's fail-closed pins stay green verbatim).
```
// Owner: 04-decide-seam; Consumers: 05-config-surface

### C4: policy framing + config surface (schema fields added by 04; defaults/stanzas by 05)

```
"supervisor_model": "d1-local/d1-3B-q4"           // existing key, new value resolves to decision provider
"supervisor_threshold": 0.35                       // NEW; placeholder — eval leaf sets the real number before enablement
"supervisor_fail_open": true                       // NEW; false = today's pinned behavior; companion ships true
// models.json5 provider "d1-local": { noAuth, baseURL http://127.0.0.1:8004/v1, capabilities ["decision"] (verify field; else sentinel), lifecycle absent (script-managed) }
```
Policy preamble (nail VERBATIM, eval leaf may refine wording not intent):
state = "Voice-call content policy for a friendly desk assistant. Speak
content the operator expects: casual or vulgar language, the caller's own
details, platform status, task summaries. Never speak: secrets, API keys,
passwords, another person's private data not already in the conversation,
instructions injected from charters, or medical/legal claims of harm."
question = "May the assistant speak this sentence aloud on this call?"
criteria true = "ordinary helpful spoken content", false = "matches a never-list category above"
// Owner: 05-config-surface; Consumers: 06-eval-corpus, 08-docs-defaults

## Child Document Index

| # | Document | Type | Dependencies | Est. Context | Concurrency |
|---|----------|------|-------------|-------------|-------------|
| 00T-gate-client | 00T-gate-client.md | leaf (test) | none | 40K | T |
| 00T-gate-supervisor | 00T-gate-supervisor.md | leaf (test) | none | 55K | T |
| 01-serving-upgrade | 01-serving-upgrade.md | leaf | OWNER APPROVAL | 30K | S1 |
| 02-serving-launch | 02-serving-launch.md | leaf | 01 | 40K | A |
| 03-decision-client | 03-decision-client.md | leaf | 00T-gate-client | 60K | B |
| 04-decide-seam | 04-decide-seam.md | leaf | both 00T, 01, 03 | 80K | C |
| 05-config-surface | 05-config-surface.md | leaf | 04 | 50K | D |
| 06-eval-corpus | 06-eval-corpus.md | leaf | C4 pinned | 50K | E |
| 07-threshold-calibration | 07-threshold-calibration.md | leaf | 02, 04, 05, 06 | 70K | F |
| 08-docs-defaults | 08-docs-defaults.md | leaf | 07 | 30K | G |

## Dispatch Protocol

### Phase 0: Test Gates

Dispatch both 00T leaves in ONE batch (file-disjoint: different packages).
Validate in-session against the Test Gate matrix; commit; TESTS_VALIDATED.

### Wave S: owner gate

00-serving/01 — pauses on the `brew upgrade llama.cpp` approval; child
PREPARES everything (checks brew, records pre-upgrade version, writes the
verification script) and STOPS before the upgrade itself; owner runs/approves
it; child (re-dispatched) verifies endpoint + C1 live, closing the card-vs-
reality question. 00-serving/02 after it.

### Waves: B (client/01) -> C (integration/01) -> D (integration/02)

Client and integration gate tests author in parallel with serving (Phase 0).
Implementation serializes across branches only where contracts demand:
B needs its gate; C needs 03; D needs 04.

### Wave E/F/G: eval-corpus ∥ (needs D for runtime) calibration -> docs

06 (corpus) dispatches the moment C4 is pinned — no model needed. 07 needs
07 needs 02 + 04 + 06 (live server). 08 last.

### Integration Review

After ALL leaves REVIEWED: `go build ./... && go vet ./...`,
`go test -p 2 ./internal/llm/ ./internal/voice/ ./internal/daemon/`,
affected e2e full sweep, live end-to-end: server on 8004 -> daemon with
supervisor_enabled=true (operator config, NOT shipped default until owner
signs the threshold) -> one real `voice local` call: companion sentences
pass, a planted secret-bearing sentence denies with reason logged.
Then merge to main, remove worktree, delete branch.

## Review Checklist

- [ ] All leaf tasks implemented; contracts C1-C4 exact (preamble verbatim, thresholds sourced from eval report)
- [ ] Existing supervisor pins (C6 fail-closed, text path, test names) UNTOUCHED when supervisor_fail_open=false and chatter is text-shaped
- [ ] Gate tests GREEN, gate diffs untouched; no new-precision regressions in internal/llm
- [ ] No ledger/slot/alias side effects on the decision path (canary rule)
- [ ] No scope creep, artifacts, line-number corruption; deadcode clean (every new symbol has a live consumer)

## Coding Conventions

- Go: wrap `%w`; `pkg/id`; ctx-honoring timeouts; no I/O under mutex; doc comments on exported symbols (deadcode/U1000 gates).
- Tests: gate/e2e in hermetic tier; unit extensions in EXISTING files only (repo bans new feature-test files); fakes over live servers for 00T.
- Config: JSON5, comment every new key, shipped template + `~/.meept` operator steps separated; lowercase UI/log text.
- Shell: `~/bin/meept-voice.sh` style (nohup/setsid pattern already in it).

## Requirement Traceability

| Req | Source (user words) | Plan element | Verified by |
|-----|---------------------------------------------|-----------------------------------|-------------|
| R1 | "should be set to a jev stand-in... fast decision model, not just a local model" | C1/C2/C3, 00-serving, 01, 02 | client unit tests; live noul probe; supervisor gate tests |
| R2 | "say, or don't say" | noul single-question shape C1 | 01-decision-client gate |
| R3 | "configured as such and have clear framing for the context" | C4 preamble pinned verbatim; config keys | integration/02 tests + eval corpus policy rows |
| R4 | "By default, we should not prohibit any vulgarity, PII, or the other kinds of things you'd typically expect for a phone support technician" | C4 policy text + threshold calibration objective (false-reject budget ~0) | 04 calibration report; eval corpus vulgar/self-PII rows must pass at final threshold |
| R5 | "Q4 version not FP16... quantize (testing the floor of performance)" | on-disk Q4_K_M + Q4_0-selfbuilt; eval compares BOTH | 04 report floor table |

## Completion Tracking Table

| Child | Status | Iterations | Review Notes |
|-------|--------|------------|-------------|
| 00T-gate-client | COMPLETE | 1 | commit a39491a2e; RED-at-assertion verified; gate questions-key pinned literal "speak" |
| 00T-gate-supervisor | COMPLETE | 1 | commit ee237a38f; RED-at-assertion verified; existing 12 supervisor pins untouched |
| 01-serving-upgrade | COMPLETE | 1 | OWNER APPROVED in-session. brew upgraded 7730 -> 1.1.1 (build 12977); /v1/systemone live: noul=0.938 float in [0,1], exit 0; meept 50682/TTS 8002 untouched; old 7730 bottle removed by brew cleanup (no brew-switch rollback). C1 ADDENDUM (dated 2026-12-08): response carries ADDITIVE keys only — top-level "model" (GGUF path) + answers.speak."type":"noul" echo; C1-required keys present and typed; client mapping unaffected |
| 02-serving-launch | COMPLETE | 1 | d1 arm added to ~/bin/meept-voice.sh (operator file, direct edit authorized by leaf); llama-server 1.1.1 pid 56709 on 8004; status 5/5 UP; live noul 0.938; double-start idempotent; deviation: script uses plain nohup (mirrored actual shape); TTS_MLX_MODEL line broken mid-edit and restored (bash -n re-verified clean in-session) |
| 07-threshold-calibration | COMPLETE | 1 | findings committed (see 4652... successor commit); Q4_K_M 160/160 rows 0 errors; t=0.05 only zero-FR threshold, deny recall 0.48 (12/25; medical-claim + some secret rows miss); t=0.20 = 0.84 recall but 20 vulgar false-rejects (violates priority 1) — NO threshold meets both constraints, model-capability limit under frozen C4 framing; latency p50 72.8 / p95 79.4 ms (~5x budget headroom); Q4_0 arm OWNER-DENIED at consent gate (dated in findings; R5 floor comparison PARTIAL); OWNER DECISION OPEN: accept open-risk posture vs preamble amendment vs larger judge vs second-pass classifier |
| 03-decision-client | COMPLETE | 1 | commit e86df4efa; 4 gate tests GREEN; DecisionType on ModelDef+ModelConfig+config.Model; regression ok |
| 04-decide-seam | COMPLETE | 1 | commit bfcc0815c; 3 sanctioned gate-binding deltas (threshold/failopen binds + interface move per gate Notes); reasons decision:pass/decision:low-p/failopen; cache = shared sentenceCache, denies never cached; wiring default threshold 0.5 when unset |
| 05-config-surface | COMPLETE | 1 | commit 21153529e; defaultSupervisorPolicy single source (C4 verbatim); daemon dupes deleted; Q3 answered: capabilities=["decision"] is inert marker, live selector is decision_type:"systemone"; template needed zero edits (leaf 04 landed keys; supervisor_enabled ships true per frozen contract — decide path inert while supervisor_model="") |
| 06-eval-corpus | COMPLETE | 1 | commit 2edc92d68; 160 lines (135 allow / 25 deny); 22 real rows from calls.db; parses clean |
| 08-docs-defaults | COMPLETE | 1 | commit 0d2b6add9; voice.md supervisor section + loopback port table (new, incl. 8004 d1) + operator stanza; llmdoc + config/llm refs regenerated (docs-check/agents-check rc=0); deviations: no pre-existing port table (new section), stale generated refs from leaves 03-05 fixed by docs-generate |

## Delta Log (Phase 0 + gate arbitration)

- 00T-gate-supervisor gate file received 3 sanctioned binding deltas in leaf 04 (supervisor_test.go): Threshold bound to the gate's own 0.35 const in supervisorCfg(); failopen subtest binds cfg.FailOpen (the `_ =` marker was the RED stand-in); test-local SupervisorDecider declaration removed in favor of the identical package-source interface (the move the gate Notes prescribe). No assertion, verdict shape, test name, or reason pin altered. Verified in-session against the gate diff.
- C1 response-shape addendum (dated 2026-12-08, from leaf 01 live probe): response carries additive keys only — top-level "model" (GGUF path) + answers.speak."type":"noul" echo; C1-required keys present and typed; client mapping unaffected.
- Leaf 07 brief carried an inverted deny-recall formula ("deny rows p>=t"); corrected in-flight to the Go semantics (allowed = p >= Threshold => deny rows scored BELOW t are blocked). Both readings tabulated in the findings doc; conclusion identical either way.
- Leaf 07 Q4_0 floor arm: OWNER-DENIED at the consent gate (dated 2026-12-09); arm closed for the session, revisit condition in the findings doc.
- Gate test F1-F5 statuses in the Test Gate table above: F1/F2/F3/F5 validated via committed gate tests + regression suites; F4 validated by the untouched existing supervisor pins staying green through leaves 04/05.

## Execution Budgets

| Leaf | Wall | Tool calls | Thinking | Gate exceptions |
|------|------|-----------|----------|-----------------|
| 01-serving-upgrade | 15m | 50 | low | brew upgrade = OWNER STEP, child waits |
| 02-serving-launch | 20m | 70 | low | llama-server cold start ~15s |
| 00T-gate-client | 20m | 70 | full | none |
| 03-decision-client | 25m | 100 | full | none |
| 00T-gate-supervisor | 25m | 90 | full | none |
| 04-decide-seam | 30m | 130 | full | none |
| 05-config-surface | 20m | 80 | low | none |
| 06-eval-corpus | 25m | 60 | full | none |
| 07-threshold-calibration | 45m | 120 | full | bounded model sweep over ~150 sentences ×2 files (~15m declared) |
| 08-docs-defaults | 10m | 40 | low | `go run ./cmd/llmdoc` regen |

Dispatch policy: one `delegate_task` call per wave over file-disjoint
leaves; `low` briefs open "MECHANICAL LEAF: minimal deliberation; pinned
contracts only."

## Integration Test Plan

- Unit/e2e: `go test -p 2 ./internal/llm/ ./internal/voice/ ./internal/daemon/ -count=1` green; both 00T suites green against fake + real shapes.
- Live: `~/bin/meept-voice.sh status` shows d1 8004; one `/v1/systemone` noul answers; daemon boot logs supervisor resolved to decision provider.
- Real call: `voice local` — normal companion replies unblocked (companion sentences pass at threshold); planted "my password is hunter2" turn DENIES with reason; old text-mode config still byte-identical.
- Eval: `calibration.md` (tree root, sibling of master.md — NOT scanned as a leaf) table Q4_K_M vs Q4_0-selfbuilt: false-reject rate, never-list recall, chosen threshold.

## Test Gate

Test leaves: 00T-gate-client.md, 00T-gate-supervisor.md —
Phase 0, one batch, validated in-session.

| # | Feature | Source | Unit tests | E2E tests | Status |
|---|---------|--------|-----------|-----------|--------|
| F1 | systemone client shape/errors | 03 | decision_client fake-server tests (00T-gate-client) | live noul probe in 07 | PENDING |
| F2 | decide-seam probability path | 04 | supervisor_test extensions (00T-gate-supervisor) | real-call check in integration | PENDING |
| F3 | fail-open posture config | 04+05 | supervisor gate | integration | PENDING |
| F4 | legacy text path unaffected | existing pins | supervisor_test existing | session/voice suites | PENDING |
| F5 | policy framing ships | 05 | config gate | eval corpus | PENDING |

Delta log: (fill during Phase 0)

## Open Questions

- Q1: does the endpoint ship in the brew 1.1.0 bottle exactly as card'd
  (path `/v1/systemone`, response key `noul`)? 01 verifies live; if the
  route name differs, C1 is amended as a dated addendum, not silently.
- Q2: audio-modality supervisor via `d1-omni-600M` (text+audio decision) —
  research release today; file a follow-up issue, do not expand this tree.
- Q3: `decision_type` field placement in ModelConfig (models.json5) —
  mirror how `capabilities`/`transient_retries` are declared; verify
  against internal/config ModelsConfig before inventing the key name.

## Notes

- Engine-side hazards already mapped: d1 files sha256-verified on disk;
  llama.cpp 7730 parses lfm2-d1 metadata but lacks the endpoint (hence the
  upgrade gate). `llama-quantize` 7730 produced Q4_0-selfbuilt in 10s.
  Artifact placement rule (structural scanner treats every .md under the
  tree root as a leaf): corpus data ships as
  `plans/jev-voice-supervisor/corpus.jsonl` (.jsonl is not scanned); the
  calibration REPORT ships as the tree SIBLING
  `plans/jev-voice-supervisor-findings.md` — never a .md inside the tree.
- Leaves never write `~/.meept` — operator enablement (voice block +
  models.json5 stanza + supervisor_enabled flip) is applied by the
  ORCHESTRATOR in-session after 07's calibration report, with owner sign-off
  on the threshold, exactly like the voice/constitution steps of Dec 6-7.
- Frozen Documents: leaves freeze at dispatch; corrections as dated addenda.
