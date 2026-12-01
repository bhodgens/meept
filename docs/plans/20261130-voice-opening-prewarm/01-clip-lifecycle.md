# Clip Lifecycle (classes + sweeper) - Implementation Leaf

> **For the implementing agent:** You are the implementer for this leaf. The
> gate tests ALREADY EXIST and are committed
> (`internal/voice/clipstore/sweeper_gate_test.go`). Your job: make them pass.
> Do NOT delete, skip, weaken, or rewrite any gate test (report a
> suspected-wrong gate test to the orchestrator instead). Do NOT commit - the
> orchestrator handles all git operations after review. Do NOT use read_file on
> existing source files; explore with `search_files` or `grep`. After writing a
> file, do NOT read it back. Report what you built, files touched, and any
> deviations.

## Meta

- **Parent:** ../master.md (Contracts CP0, CP1)
- **Scope:** clip metadata classes plus store eviction, in `internal/voice/clipstore`
- **Dependencies:** 00T gate (committed)
- **Estimated Context:** ~65K
- **Concurrency Group:** B

## Goal

Give every cached clip a lifecycle class and give the store a bounded size.
Today the store is content-addressed with no expiry and no eviction
(`internal/voice/clipstore/store.go:70,87,150,223` - Has, Get, Put, ListKeys
only), so a per-caller personalized line grows the directory without limit.

## Context

- `internal/voice/clipstore/meta.go` - the sidecar metadata struct. Fields are
  `{key, text, vendor, model, voice, sample_rate, bytes, created_at}` per
  `internal/voice/AGENTS.md:982-992`. Add fields; do not rename or re-tag
  existing ones.
- `internal/voice/clipstore/store.go` - `NewStore`, `NewStoreAt`, `Dir`,
  `Has`, `Get`, `Put`, `ListKeys`, plus internals `loadMeta`, `pcmSize`,
  `removePair`, `ensureDir`, `validKey`.
- `internal/voice/clipstore/key.go:51` - `ClipKey`. FROZEN. Do not touch this
  file at all.
- Existing tests to keep green: `store_test.go`, `meta_test.go`,
  `key_test.go`, `clipstore_contract_test.go`, `clipkey_contract_test.go`.

## Verified Anchors

- `internal/voice/clipstore/key.go:51` - ClipKey formula; class is never a key component.
- `internal/voice/clipstore/store.go:70` - `Has` requires meta plus matching pcm length.
- `internal/voice/clipstore/store.go:150` - `Put(key string, meta Meta, pcm io.Reader) error`.
- `internal/voice/AGENTS.md:982-992` - store layout and the single cache-hit condition.

## Interface Contracts (From Parent)

### What This Leaf Exposes

```go
// meta.go - additive, both omitempty
const (
    ClassPersistent = "persistent"
    ClassKeyed      = "keyed"
    ClassEphemeral  = "ephemeral"
)
// Meta gains:
//   Class string `json:"class,omitempty"`
//   Ref   string `json:"ref,omitempty"`
func (m Meta) EffectiveClass() string // "" -> ClassKeyed; unknown -> ClassKeyed

// sweeper.go
type SweepPolicy struct {
    MaxKeyed     int                    // 0 -> 500
    EphemeralTTL time.Duration          // 0 -> 1h
    Protect      func(text string) bool // true = never delete; nil = no protection
}
type SweepStats struct {
    Scanned, DeletedKeyed, DeletedEphemeral, Protected, Kept int
}
func (s *Store) Sweep(ctx context.Context, p SweepPolicy) (SweepStats, error)

// store.go - one method added on Store
func (s *Store) Touch(key string) error // os.Chtimes(now) on <key>.pcm; ErrNotExist on a miss
```

### What This Leaf Consumes

- [Gate tests] `internal/voice/clipstore/sweeper_gate_test.go`, committed by the orchestrator
- CP2 config values are NOT read here. The caller resolves `MaxKeyed` and
  `EphemeralTTL`; this package takes plain values.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state |
|---------|-----------|-------|----------------|------------|------------|
| T1 | Add `Class` and `Ref` to `Meta` (omitempty, appended after existing fields) and `EffectiveClass()`. Empty and unknown values resolve to ClassKeyed. Existing meta JSON must still decode. | Modify: internal/voice/clipstore/meta.go | `go test ./internal/voice/clipstore/ -run 'TestMetaClassDefault\|TestMeta'` | fields undefined | GREEN |
| T2 | Add `Touch(key)` using `os.Chtimes` on the `.pcm`. Invalid key or missing file returns `os.ErrNotExist` (wrapped); never creates anything. | Modify: internal/voice/clipstore/store.go | `go test ./internal/voice/clipstore/ -run TestStoreTouch` | method undefined | GREEN |
| T3 | Add `sweeper.go` with `Sweep`: walk `ListKeys`, load meta, delete ONLY ClassKeyed (LRU beyond MaxKeyed, ordered by `.pcm` mtime ascending) and ClassEphemeral (mtime older than TTL). NEVER delete ClassPersistent. Skip any key whose meta Text satisfies `Protect`. Corrupt or unreadable meta: count as Kept, do not delete. Honour ctx cancellation between entries. | Create: internal/voice/clipstore/sweeper.go | `go test ./internal/voice/clipstore/ -run TestSweep` | symbol undefined | GREEN |
| T4 | Verify the frozen key: run the key and contract suites and confirm the ClipKey value for the fixed input in the gate test is unchanged. This task changes no file. | Verify only | `go test ./internal/voice/clipstore/` | n/a | full package GREEN |

## Self-Verification Checklist

- [ ] `go test ./internal/voice/clipstore/` GREEN, including the pre-existing suites
- [ ] `key.go` untouched (`git diff --stat` does not list it)
- [ ] Gate tests untouched (`git diff --stat` lists only meta.go, store.go, sweeper.go)
- [ ] Sweeper never removes a persistent entry under any policy, including
  `MaxKeyed = 0` and a zero TTL
- [ ] No I/O under a mutex; no goroutines started by Sweep
- [ ] gofmt clean; `go build ./...` GREEN; no TODOs or debug artifacts

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** internal/voice/clipstore/{meta.go,store.go,sweeper.go}
2. **Verify command + output:** the package run (last 20 lines)
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] CP1 signature-for-signature identical (names, JSON tags, defaults)
- [ ] Class is never part of the key; `key.go` byte-identical to base
- [ ] Persistent survival is tested with a hostile policy, not only the default
- [ ] LRU ordering reads mtime, and `Touch` is what moves it
- [ ] Corrupt meta is a Kept, not a Deleted
- [ ] No unused exported symbol without a caller plan (leaf 07 wires Protect, leaf 06 wires class+Touch)

Output: APPROVED or specific gaps with file + line references.

## Notes

- Do NOT wire the sweeper to a timer or the daemon. Leaf 07 owns the call site.
- Do NOT add a config import to this package; policy values arrive as arguments.
- `ListKeys` returns every `.json`/`.pcm` key; treat a lone `.pcm` with no meta
  as Kept in v1 (removal is a separate decision, so nothing surprising happens
  to a half-written file during a render).
1. Accepted deviation (phase-1 review): protected keyed entries are excluded
   from `MaxKeyed` cap accounting, i.e. Protect behaves like class persistent
   for the count. The gate test forces this shape (`TestSweepProtected` with
   MaxKeyed=1 and a protected LRU victim asserts DeletedKeyed == 0).

