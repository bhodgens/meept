# Wave-2 fix A — supervisor-lane LOWs (2026-12-04)

- Repo: `/Users/caimlas/git/meept` (branch `main`, SHARED tree)
- Verified at HEAD `0f56fbaa1` (= audit anchor `0f56fbaa181a98fc5a21ff3b54e40b2b11b25b4a`, `0f56fbaa1..HEAD` empty at start) against `.hermes/audits/2026-12-04-wave2-A-supervisor-residuals.md`.
- Fix commit: **`9fa6dcf35`** (`fix(supervisor): wave-2 A supervisor-lane LOWs (W2-A-1/2/4/6/7/8)`), explicit-path commit of the five owned files. Sibling-dirty `config/meept.json5` and `internal/config/schema.go` untouched.
- Gate: `go test -count=1 ./internal/agent/` — **ok** (run twice: pre-commit and post-commit at HEAD). Pre-commit hooks (23 checks incl. deadcode gate) pass; no `--no-verify`; no stash.

## Fixed (6 findings; 0 refuted)

### W2-A-1 (audit W2-1) — FIXED — typed refund key + third producer refund
- Re-verified at HEAD: `supervisor_hook.go:307-314` matched `strings.Contains(msg, "(posture)")/(resolve)"`; `supervisor_judge.go:375` ("not resolvable to an endpoint") carried no refund key.
- Root fix: new typed `supervisorJudgeSkipError{why}` + `supervisorJudgeSkipWhy(why)` constructor (`supervisor_judge.go`). `supervisorJudgeSkipsWithoutDial` now does `errors.As(judgeErr, &skip)` — no message substrings anywhere in the refund path.
- All FOUR no-dial producers now carry the typed marker: model-resolution failure (was `fmt.Errorf("...model resolution failed (%s)", why)` → `supervisorJudgeSkipWhy(why)`), posture gate, no-resolver-wired, and the previously UNKEYED unresolvable-endpoint producer (`dialSupervisorJudge`, `supervisor_judge.go:397-403`) — its silent budget leak is closed. The dialing producers (timeout/error/parse) deliberately do NOT carry the marker; their `fmt.Errorf` shapes are unchanged.
- Note: error TEXT changed slightly for the two previously-substring-keyed paths (posture now "supervisor judge skipped: posture", resolve paths likewise). The lane's own log lines (which carry the `why` field) are untouched; the advisory result-check classifier (`supResultCheckWhy`) classifies by absence → `supJudgeWhyError` for typed skips, but it never sees skip-class errors classified wrong: they contain the word "skipped" and, for resolve, "resolve" — checked, no behavior change. No test/e2e grep referenced the old literals.
- Red-proof (executed, verified): reverting `errors.As` to `return false` makes `TestSupervisorBudgetPostureSkipRefunds` FAIL ("must spend NO budget unit", got 1); restored afterwards, pin green.

### W2-A-2 (audit W2-2) — FIXED — hops_used carries the hop counter
- `loop_refusal.go:167` ("refusal fallback hop armed"): `hops_used` now logs `hops+1` (the true post-increment hop count, matching the `:139` give-up path convention); the epoch moved to its own key `stream_epoch`. The line's other keys (`agent_id`) unchanged.
- Same fix applied to the twin site the task's item 1 names by region (`supervisor_actions.go:267`, "supervisor one_hop: fallback retry served"): `hops_used` = `hops+1`, `stream_epoch` = epoch; all other keys (`category/source/from_model/to_model/fallback_ref`) byte-identical. All four `hops_used` sites now log the same quantity class.

### W2-A-4 (audit W2-4) — FIXED — sanitize no longer pre-bumps on degrade
- Removed the `if action == SupActSanitize { l.bumpSupervisorRetryEpoch() }` pre-bump from `runSupervisorHook` (`supervisor_hook.go`); the sanitize executor now calls `l.bumpSupervisorRetryEpoch()` exactly once, post-serve (after `supervisorSanitizeDispatch` returns ok), mirroring the one_hop executor's post-serve ordering. All five degrade-to-disclose exits (config not armed, no sanitize_model, budget exhausted, sanitizer declined/failed, unresolvable target) now move the epoch ZERO times.
- Alternative shapes considered and rejected: sniffing the returned text for the disclose suffix (fragile — a sanitizer output can legitimately equal the suffix shape) and a defer/re-check (same fragility). Executor-owned post-serve is the exact mirror of the pinned one_hop shape and needs no output-shape coupling.
- Verified: full `./internal/agent/` gate green (the sanitize suite's budget/wire pins are unaffected — they pin budget/wire behavior, not the epoch), and the M1 one_hop pins (epoch ==+1 served, ==before degrade) stay green.

### W2-A-6 (audit W2-3) — DOCUMENTED (behavior unchanged, per instructions)
- Added the one-paragraph "Pin-without-staging (wave-2 A, verified BENIGN — do not 'fix' by adding l.pendingModelOverrideConfig here)" comment at the `applier(resolved)` arm site in `supervisorOneHop`, naming: the dedicated direct dial carries the model to the wire, no post-hook in-turn LLM dial exists, and the fresh-turn sweeps (ClearRefusalFallback, bughunt F4) nil the armed state before any next-turn consumer.
- Also corrected the drifting doc claim in the `supervisorOneHop` header ("arms the same pin shape handleRefusal arms") → now says "DELIBERATELY without the staged-config half" and points at the arm-site comment.

### W2-A-7 (audit W2-7, TEST-ONLY) — FIXED — direct credential pin added
- `TestSupervisorServedRetryClientConfig_CarriesCredentialSurface` in `supervisor_metadata_pin_test.go`, modeled on the judge pin (same `newJudgeMC()` fixture): asserts APIKey non-empty, OAuthProvider, ExtraHeaders per-key, identity fields, Timeout, MaxTokens. Plus twins `..._HeadersDeepCopied` and `..._NilMC`.
- Non-vacuous, red-proofed (executed, verified): reverting the shared builder body to the pre-M3 3-field reconstruction (`{BaseURL, ProviderID, ModelID}`) makes the pin FAIL ("APIKey is EMPTY … 401s every re-dispatch"); restored afterwards, pin green.

### W2-A-8 (audit W2-8) — FIXED — duplicates consolidated
- One helper `supervisorClientConfigCopy(mc *llm.ModelConfig) *llm.ModelConfig` in `supervisor_judge.go` (beside the judge lane), carrying the single credential-surface doc comment (M3 history + served-retry/sanitize scope + the consolidation note).
- Deleted BOTH byte-equivalent originals. All five production dial sites rewired: judge ×1 (`supervisor_judge.go:425`), served one_hop + sanitizer pass + "same"/"fallback" re-dispatch ×4 (`supervisor_actions.go`). All three existing judge pins (`TestSupervisorJudgeClientConfig_*`) rewired onto the shared body and stay green — one function, one body, both pin families guard it (this also closes the W2-7 vacuity exactly as the report's consolidation shape predicted).
- Process note: a transitional thin alias `supervisorJudgeClientConfig` was rejected by the deadcode gate (pre-commit, "unreachable func … A function whose only caller is its own test is not wired"). Resolved per the gate's own remedy — full deletion + mechanical pin rewiring; no rebaseline, no `--no-verify`. Post-deletion repo-wide grep: zero references to either old name outside the consolidation doc comment.

## Files changed (commit `9fa6dcf35`)
- `internal/agent/supervisor_judge.go` — typed skip error + constructor; four producers marked; `supervisorClientConfigCopy` added; judge builder deleted; judge dial rewired.
- `internal/agent/supervisor_hook.go` — `errors` import; `supervisorJudgeSkipsWithoutDial` → `errors.As`; sanitize pre-bump removed (comment block rewritten to document the post-serve ordering).
- `internal/agent/supervisor_actions.go` — served/sanitize builder deleted; 4 dials rewired; sanitize executor post-serve bump; one_hop arm-site pin-without-staging comment + header doc correction; `hops_used`/`stream_epoch` on the served log line.
- `internal/agent/loop_refusal.go` — `hops_used`/`stream_epoch` on the armed log line (hops_used region only).
- `internal/agent/supervisor_metadata_pin_test.go` — 3 existing judge pins rewired to the shared builder; 3 new served-retry credential pins.

## Not done / surfaced
- Audit items W2-5 (TUI haru whitelist) and W2-6 (recover() sweep, verified clean) are outside this fixer's lane and untouched.
- The typed-skip errors change two producer error strings; no consumer in-tree keyed on those exact strings (grepped tests + e2e). External log-scrapers matching "supervisor judge skipped: posture gate (posture)" verbatim would see the shorter typed text — flagging for the parent's awareness only; the lane's structured `why` log fields are unchanged.
