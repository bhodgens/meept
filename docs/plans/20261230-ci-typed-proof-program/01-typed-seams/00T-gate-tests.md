# Typed Seams Test Gate - Implementation Leaf (Test Gate)

> **For the implementing agent:** You are the test implementer for this leaf.
> Write tests ONLY - do NOT write or modify implementation files. Tests will
> fail (RED) or stay build-tagged - that is the expected end state. Run them
> once to confirm they fail for the RIGHT reason. Do NOT commit. Do NOT run git
> add. Do NOT use read_file on existing source; explore with search_files /
> terminal cat. After writing a file, do NOT read it back - write once and stop.

## Meta

- **Parent:** ../orchestrator.md
- **Scope:** Author the branch-01 test gate: the `internal/strictjson` API tests
  (build-tagged `gate_pending`), the `internal/rpc` strict-decode behavior pin,
  and the `internal/config` unknown-key Warn pin, plus the package scaffold.
- **Dependencies:** none (first leaf of branch 01; implementation leaves 01-08
  are gated on this leaf reaching TESTS_VALIDATED)
- **Estimated Context:** 55K
- **Budget:** wall [20m] | tool calls [70] | thinking [low]
- **Budget exceptions:** none
- **Concurrency Group:** A

## Goal

Pin the C1 `internal/strictjson` contract and the two behavior seams the first
implementation leaves must satisfy, BEFORE any implementation runs. Test files
that reference not-yet-existing symbols carry `//go:build gate_pending` on line
1 so HEAD still compiles; tests that exercise existing entrypoints compile today
and must fail RED for missing behavior.

## Context

- Repo: meept (Go daemon), main @ `6e4853d32`.
- Existing RPC test seam: `internal/rpc/epistemic_review_test.go:20-27` shows
  `dispatchReviewQueue` — `New(&Config{SocketPath: ...}, nil, slog.Default())`,
  `h.RegisterEpistemicHandlers(srv)`, then
  `srv.CallMethod(ctx, "<method>", params)`. Handler constructor helper:
  `internal/rpc/epistemic_purge_test.go:15` `newPurgeTestHandler(t)`.
- Existing config log-capture seam: `internal/config/workflow_knob_test.go:46-47`
  (`slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))` + cleanup);
  config loading uses bare `slog.Warn` (`:21-24` comment there).
- Config loader entrypoints: `internal/config/json5_loader.go:16 LoadJSON5`,
  `:563 LoadJSON5Bytes`, `:56 json.Unmarshal`.

## Verified Anchors

- `internal/rpc/server.go:84` - `type Handler func(ctx context.Context, params json.RawMessage) (any, error)` - the signature every converted handler keeps.
- `internal/rpc/epistemic.go:55-61` - `retainClaimParams` - params struct the gate sends an EXTRA unknown key alongside.
- `internal/rpc/epistemic.go:36-52` - `RegisterEpistemicHandlers` - registers `memory.retainClaim`.
- `internal/rpc/epistemic_purge_test.go:15` - `newPurgeTestHandler(t *testing.T) *EpistemicHandler`.
- `internal/config/json5_loader.go:16` - `func LoadJSON5(path string, v any) error`.
- `internal/config/workflow_knob_test.go:40-50` - slog capture pattern used for config warnings.
- `internal/config/config_test.go:473-481` - issue #195 pin: unknown/removed knobs must keep loading without error.

## Interface Contracts (From Parent)

### What This Leaf Exposes

- `internal/strictjson/doc.go` — package `strictjson` scaffold (package clause +
  package doc). Keeps `go build ./...` valid before `strictjson.go` exists.
- `internal/strictjson/strictjson_gate_test.go` — `//go:build gate_pending`
- `internal/rpc/strict_seam_gate_test.go` — compiles now, RED now
- `internal/config/strict_config_gate_test.go` — compiles now, RED now

### What This Leaf Consumes

- [C1 strictjson] — `Mode` (`Lenient`, `Warn`, `Strict`), `Policy(seam string) Mode`,
  `Decode(data []byte, v any, mode Mode) (unknown []string, err error)`,
  `UnknownFieldsError{Fields []string}`, env `MEEPT_STRICT_DECODE` (`off|warn|strict`).
- [C2 seam ids] — `rpc.epistemic`, `config.load`.
- [B1-1 gate convention] — `//go:build gate_pending` line 1; each impl leaf
  deletes only its own tag line.

## Tasks

| Task ID | Objective | Files | Verify command | RED reason | PASS state | Given/When/Then |
|---------|-----------|-------|----------------|------------|------------|-----------------|
| T1 | Create the `strictjson` package scaffold | Create: `internal/strictjson/doc.go` | `go build ./internal/strictjson/` | n/a (scaffold) | `go build ./...` accepts the dir | Given the dir exists; When `go build ./...` runs; Then no "no Go files" error |
| T2 | Author strictjson mode + policy gate tests (tagged) | Create: `internal/strictjson/strictjson_gate_test.go` (line 1 `//go:build gate_pending`) | `go vet -tags gate_pending ./internal/strictjson/ 2>&1 \| head` | With the tag removed the package fails to build (`undefined: strictjson.Mode`); with the tag it is excluded | Valid Go source; tag present; tests cover the matrix | Given `{"a":1,"extra":true}` into `struct{A int \`json:"a"\`}`; When `Decode` runs in each mode; Then Lenient: err nil/unknown nil; Warn: err nil/unknown `["extra"]`; Strict: `*UnknownFieldsError` with `Fields ["extra"]` and `A==0`; `Policy("rpc.epistemic")` follows env `off|warn|strict|empty` => Lenient/Warn/Strict/Warn |
| T3 | Author rpc strict-decode behavior pin (compiles now) | Create: `internal/rpc/strict_seam_gate_test.go` | `go test ./internal/rpc/ -run TestStrictSeam_RetainClaimUnknownKey -p 2` | Today: with `t.Setenv("MEEPT_STRICT_DECODE","strict")` the handler ignores the unknown key and returns an id, so the expected error assertion FAILS | Test passes only after 01/02 routes params through `strictjson.Policy("rpc.epistemic")` | Given a live `newPurgeTestHandler(t)` server via `srv.CallMethod(ctx,"memory.retainClaim", params)` with params `{"text":"t","extra_key":1}`; When `MEEPT_STRICT_DECODE=strict`; Then error non-nil and mentions `unknown fields`; When env unset; Then no error (Warn default ignores the key) |
| T4 | Author config unknown-key Warn pin (compiles now) | Create: `internal/config/strict_config_gate_test.go` | `go test ./internal/config/ -run TestUnknownKeysWarn -p 2` | Today: loading a config with an unknown key emits no `slog` warning line, so the expected warn assertion FAILS | Passes only after 01/07 logs the unknown key(s) in Warn mode | Given temp `meept.json5` containing `"projects":{"fence_enabled":true}, "bogus_knob":1`; When `LoadJSON5` runs with slog captured in a buffer; Then error nil (tolerant load, issue #195) AND buffer contains a warning naming `bogus_knob` |

**T2 expansion (write these tests exactly):**

```go
//go:build gate_pending

package strictjson_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/bhodgens/meept/internal/strictjson"
)

func TestStrictjson_Modes(t *testing.T) {
	type doc struct {
		A int `json:"a"`
	}
	in := []byte(`{"a":1,"extra":true}`)
	t.Run("lenient", func(t *testing.T) {
		var d doc
		unknown, err := strictjson.Decode(in, &d, strictjson.Lenient)
		if err != nil || unknown != nil || d.A != 1 {
			t.Fatalf("got d=%+v unknown=%v err=%v", d, unknown, err)
		}
	})
	t.Run("warn", func(t *testing.T) {
		var d doc
		unknown, err := strictjson.Decode(in, &d, strictjson.Warn)
		if err != nil || len(unknown) != 1 || unknown[0] != "extra" || d.A != 1 {
			t.Fatalf("got d=%+v unknown=%v err=%v", d, unknown, err)
		}
	})
	t.Run("strict", func(t *testing.T) {
		var d doc
		_, err := strictjson.Decode(in, &d, strictjson.Strict)
		var uf *strictjson.UnknownFieldsError
		if !errors.As(err, &uf) || len(uf.Fields) != 1 || uf.Fields[0] != "extra" {
			t.Fatalf("want UnknownFieldsError[extra], got %v", err)
		}
		if d.A != 0 {
			t.Fatalf("strict decode must not partially apply: %+v", d)
		}
	})
}

func TestStrictjson_PolicyEnv(t *testing.T) {
	cases := []struct {
		env  string
		want strictjson.Mode
	}{
		{"", strictjson.Warn},
		{"off", strictjson.Lenient},
		{"warn", strictjson.Warn},
		{"strict", strictjson.Strict},
	}
	for _, c := range cases {
		t.Setenv("MEEPT_STRICT_DECODE", c.env)
		if got := strictjson.Policy("rpc.epistemic"); got != c.want {
			t.Fatalf("env %q: got %v want %v", c.env, got, c.want)
		}
	}
}
```

**T3/T4 expansion:** follow the existing helpers verbatim (do not invent new
managers): rpc uses `newPurgeTestHandler(t)` + `New(&Config{...}, nil, slog.Default())`
+ `RegisterEpistemicHandlers` + `srv.CallMethod`; config captures slog as in
`workflow_knob_test.go:46`. Keep assertions on behavior (error text contains
`unknown fields`, buffer contains the unknown key name), not on internals.

1. Write each test; run its verify command and record the exact RED output.
2. Do NOT implement anything to make them pass. Do NOT remove the
   `gate_pending` tag.

## Self-Verification Checklist

- [ ] `internal/strictjson/doc.go` exists; `go build ./...` has no "no Go files" error for that dir
- [ ] `//go:build gate_pending` is line 1 of `strictjson_gate_test.go`
- [ ] T3 and T4 compile and FAIL for the documented missing-behavior reason
- [ ] No implementation files created or modified (only the 4 files above)
- [ ] No deviations (or documented in the report)

**DO NOT COMMIT.** The orchestrator handles all git operations after review.

## Completion Report Format

1. **Files touched:** every created path
2. **Verify command + output:** the three verify commands; last 20 lines each
3. **Deviations:** none / list with rationale

## Review Checklist (For Review Agent)

- [ ] Test files match the C1/C2 contracts exactly (names, modes, env values)
- [ ] Tagged test file is syntactically valid and only references C1 symbols
- [ ] T3/T4 use existing helpers and fail RED for missing implementation only
- [ ] No implementation written; no git commit / git add run

Output: APPROVED or specific gaps with file:line.

## Notes

- The `doc.go` scaffold stays permanently; the 01/01 leaf adds
  `internal/strictjson/strictjson.go` beside it.
- 01/01 owns deleting T2's tag line; 01/02 owns T3's passing; 01/07 owns T4's
  passing. Implementation leaves must NOT edit assertions.
