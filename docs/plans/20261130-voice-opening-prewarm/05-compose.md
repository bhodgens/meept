# Compose Seam - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voice/opening/compose_gate_test.go`). Your job: make them pass.
> Do NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back.

## Meta

- **Parent:** ../master.md (Contract CP5)
- **Scope:** the new `internal/voice/opening` package: one completion, tools off, normalized output
- **Dependencies:** 00T gate (committed)
- **Estimated Context:** ~65K
- **Concurrency Group:** B

## Goal

Turn a call's context into the opening lines that will be rendered before the
call. This is NOT a turn: no transcript rows, no tools, no turn machinery, no
metrics row, no session mutation. One non-streaming completion, then normalise
once, then hand the text to the caller.

## Context

- `internal/llm` exposes `Chatter` with `Chat(ctx, messages, opts...)`. Use the
  interface, never a concrete client type.
- `internal/llm/warm.go:146` - `Warm` is NOT usable here: it discards the
  completion and has a max_tokens of 1. Cite that in a comment so nobody
  "reuses" it later.
- Repo rule: no `time.Now().UnixNano()` or `math/rand`; if a nonce is ever
  needed, use `pkg/id.Generate()`.
- Package layout: `doc.go`, `compose.go`, `prompt.go`, `normalize.go`.

## Verified Anchors

- `internal/llm/warm.go:146` - `func (c *Client) Warm(ctx, messages, opts...) error`, completion discarded.
- `internal/voice/clipstore/key.go:51` - ClipKey hashes text verbatim.
- `internal/voice/AGENTS.md:993-1005` - TEXT stays the transcript source.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
package opening

type Caller struct {
    Name            string
    Known           bool
    LastCallSummary string
}
type Input struct {
    EmployeeID string
    Persona    string
    Goal       string
    Caller     Caller
    Variants   int
    MaxChars   int
}
type Composer interface {
    Compose(ctx context.Context, in Input) ([]string, error)
}
type LLMComposer struct{ Chatter llm.Chatter }
func (c *LLMComposer) Compose(ctx context.Context, in Input) ([]string, error)

func NormalizeLine(s string) string
```

Behaviour pinned by CP5:

- `Variants` is clamped to 1..5 (`0` means 1, anything above 5 means 5).
- `MaxChars` `0` means 160; a line is truncated at the last word boundary at
  or before the cap, never mid-word, and a truncated line gets no ellipsis.
- Exactly ONE `Chat` call per `Compose`, with an EMPTY tools list.
- Every returned line passes through `NormalizeLine`, which is idempotent.
- The returned text is the exact string the render path and the say path use.
  `NormalizeLine` trims outer whitespace, collapses internal runs of spaces to
  one, and strips a trailing newline. It does nothing else. Idempotence is
  required.

### What This Leaf Consumes

- [Gate tests] `internal/voice/opening/compose_gate_test.go`, committed by the orchestrator

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Create the package skeleton: `doc.go` stating the no-turn contract and the Warm rejection, `Caller`, `Input`, `Composer`. | Create: internal/voice/opening/doc.go | `go build ./internal/voice/opening/` | package missing | builds |
| T2 | Implement `NormalizeLine` (trim, collapse internal space runs, strip a trailing newline) and pin idempotence in a comment with the reason: ClipKey hashes the text verbatim. | Create: internal/voice/opening/normalize.go | `go test ./internal/voice/opening/ -run TestNormalizeLine` | symbol missing | GREEN |
| T3 | Implement the prompt builder in `prompt.go`: a system line stating the task and the output shape (one line per variant, no numbering), plus a user block carrying persona, goal, caller name, and the prior-call summary ONLY when `Caller.Known`. Persona text is never logged. | Create: internal/voice/opening/prompt.go | `go test ./internal/voice/opening/ -run TestCompose` | builder missing | GREEN |
| T4 | Implement `LLMComposer.Compose`: clamp variants, one `Chat` call with an empty tools slice, split the response into lines, normalise each, drop empties, truncate to MaxChars, cap to the clamped count. On a chatter error return the wrapped error with no partial lines. | Create: internal/voice/opening/compose.go | `go test ./internal/voice/opening/ -run 'TestCompose\|TestComposerNoTools'` | method missing | GREEN |
| T5 | Verify no side effects: confirm the package imports no agent/session/metrics package, and that the only llm use is the `Chatter` interface. | Verify only | `go list -deps ./internal/voice/opening/ \| grep -E 'internal/(agent\|session\|metrics)$'` | n/a | no matches |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/opening/` GREEN
- [ ] Exactly one `Chat` call per `Compose` (asserted by the gate test, confirm it is real)
- [ ] Tools list empty; no tool schema is ever built
- [ ] `NormalizeLine` idempotent for every gate-test case
- [ ] MaxChars truncation never splits a word and never adds characters
- [ ] Package has no side effects: no session writes, no metrics, no bus publish
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created:** internal/voice/opening/{doc.go,normalize.go,prompt.go,compose.go}
2. **Verify command + output:** the package run (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] CP5 signature-for-signature identical
- [ ] One completion, tools off, no streaming
- [ ] Errors wrapped with %w; no partial lines on error
- [ ] Normalize runs once, inside Compose, on the same bytes the caller will render
- [ ] No concurrency in the package; ctx honoured
- [ ] Gate tests untouched and GREEN

Output: APPROVED or specific gaps with file + line references.

## Notes

- The hidden failure this package prevents: text normalized in one place and
  not the other makes `ClipKey` miss forever. One normalize call site, inside
  Compose, is the fix.
- Do NOT add retries. One completion per call; the caller owns fallback to
  the configured `voice.opening.lines`.

## Dispatch Addendum (2026-12-01, orchestrator)

Phase-0 gate tests landed first and pin more precisely than this leaf text.
These rulings are binding and supersede the text above where they conflict.

1. A3: completion encoding is one variant per line, newline-separated.
2. A4: `llm.Chatter.Chat` has no tools parameter. Do NOT invent a tools API
   and do NOT assert on tool lists. "Tools off" is a property of the chatter
   you are given; the testable pin is exactly ONE Chat call per Compose.
3. `Variants`, `MaxChars`, `NormalizeLine` shapes are gate-pinned; keep them.
