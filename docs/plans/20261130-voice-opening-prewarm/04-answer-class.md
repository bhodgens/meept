# Answer Classification - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voice/answer_class_gate_test.go`). Your job: make them pass. Do
> NOT delete, skip, weaken, or rewrite any gate test. Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`.

## Meta

- **Parent:** ../master.md (Contract CP4)
- **Scope:** one pure classifier file in `internal/voice`
- **Dependencies:** none (this leaf adds a new file; the seam shape is pinned by CP4)
- **Estimated Context:** ~45K
- **Concurrency Group:** C

## Goal

Place the caller's first utterance into a small, deterministic class, so the
talk loop can choose a pre-rendered opening line instead of running a turn.
Anything the classifier cannot place returns `AnswerUncertain`, and the talk
loop treats that exactly like "no class": the live turn runs.

## Context

- This is a deliberate v1 gremlin catcher, not an NLU model. Rules are
  shallow, ordered, and visible. Extension is a later tree.
- The classifier runs once per call on the first final transcript. It must be
  cheap: no regex compilation at call time (package-level `var` compiled once),
  no allocation beyond the lowercased copy.
- Repo rule: table-driven tests; no panics; no I/O.

## Verified Anchors

- `internal/voice/talkloop.go` - the first-final dispatch point; leaf 03 calls this seam there.
- `internal/voice/AGENTS.md:1006-1023` - talk-loop clip gating; a miss falls through to live synth.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
package voice

const (
    AnswerYes       = "yes"
    AnswerNo        = "no"
    AnswerWhoIsThis = "who_is_this"
    AnswerVoicemail = "voicemail"
    AnswerUncertain = "uncertain"
)

// Classify maps one transcript to one class. AnswerUncertain covers
// everything else, including an empty transcript.
func Classify(transcript string) string
```

Rule order (first match wins, so order is part of the contract):

1. Normalise: lowercase, strip punctuation, collapse space runs.
2. Voicemail phrases: "leave a message", "voicemail", "not available",
   "record your message", "at the tone".
3. Identity questions: "who is this", "who's this", "who am i speaking",
   "may i ask who".
4. Negation first: "no", "nope", "nah", "wrong number", "not me",
   "not today", "isn't" -> `AnswerNo`.
5. Affirmation: "yes", "yeah", "yep", "yup", "sure", "correct",
   "that's right", "speaking", "this is he", "this is she" -> `AnswerYes`.
6. Otherwise `AnswerUncertain`.

A leading negation beats a later affirmation ("no, I'm not John" is `no`).
That is why rule 4 precedes rule 5.

### What This Leaf Consumes

- [Gate tests] `internal/voice/answer_class_gate_test.go`, committed by the orchestrator

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add the five constants and `Classify` with the ordered rules above. Compile phrase tables once at package level. | Create: internal/voice/answer_class.go | `go test ./internal/voice/ -run TestClassify` | symbol missing | GREEN |
| T2 | Document the ordering rationale in a comment (negation before affirmation), and the v1 scope limit. | Modify: internal/voice/answer_class.go | `go test ./internal/voice/ -run TestClassify` | n/a | GREEN |
| T3 | Verify no allocation growth on the reject path beyond the lowercase copy, and that an empty or all-punctuation transcript returns `AnswerUncertain`. | Verify only | `go test ./internal/voice/ -run TestClassify -count=1` | n/a | GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/ -run TestClassify` GREEN
- [ ] Case and punctuation insensitive ("Yes." and "  YES  " both classify yes)
- [ ] Negation ordering holds for mixed inputs
- [ ] Empty input returns `AnswerUncertain`
- [ ] No I/O, no goroutines, no regex compilation inside `Classify`
- [ ] gofmt clean; `go vet ./internal/voice/` clean; no TODOs

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files created:** internal/voice/answer_class.go
2. **Verify command + output:** the classifier run (last 20 lines)
3. **Deviations:** none / list

## Review Checklist (For Review Agent)

- [ ] Constant values match CP4 exactly (they travel as log fields)
- [ ] Rule order matches the contract; no rule silently pre-empts another
- [ ] `Classify` is pure: same input, same output, no state
- [ ] Gate tests untouched and GREEN
- [ ] No classifier call added anywhere else (leaf 03 owns the single call site)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT add an LLM classifier here. The whole point is that the decision is
  made in microseconds on the audio path.
- Do NOT log the transcript from this function. The caller logs the class only.
