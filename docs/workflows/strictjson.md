# Strict JSON decode (`internal/strictjson`)

`internal/strictjson` is a small decode helper for the daemon's typed data
seams (RPC params/responses, HTTP request bodies, config loading). It exists
so those seams can detect unknown JSON keys without changing the default
tolerant behavior of existing peers.

## Modes

| Mode | Unknown JSON key behavior |
|------|---------------------------|
| `Lenient` | ignored (plain `json.Unmarshal` semantics) |
| `Warn` | decode succeeds; unknown key names are returned to the caller |
| `Strict` | returns `*UnknownFieldsError`; the target value is not modified |

## Policy

`Policy(seam)` resolves the mode for a seam id. The `MEEPT_STRICT_DECODE`
environment variable overrides every seam: `off` => `Lenient`, `warn` =>
`Warn`, `strict` => `Strict`, empty or unset => the seam default (`Warn`).

Seam ids follow the CI typed-proof program's C2 list (`rpc.epistemic`,
`rpc.reasoning`, `rpc.kanban`, `rpc.skills`, `rpc.dev`, `rpc.attention`,
`rpc.queue`, `http.api`, `http.server`, `config.load`).

## API

```go
type Mode int

const (
	Lenient Mode = iota
	Warn
	Strict
)

func Policy(seam string) Mode
func Decode(data []byte, v any, mode Mode) (unknown []string, err error)

type UnknownFieldsError struct{ Fields []string }
```

`Decode` reports unknown JSON object keys sorted. Errors wrap the underlying
decode error; `Strict` never partially applies a decode to `v`.

## Adoption

Converted seams route their payload through `strictjson.Decode` under
`strictjson.Policy(<seam>)`. The default `Warn` mode keeps the wire contract
compatible; promotion to `Strict` is tracked in the program's rollout ledger
(`docs/plans/20261230-ci-typed-proof-program/05-program-tracking/`).

## Tests

- `internal/strictjson/strictjson_gate_test.go` (build tag `gate_pending`
  until the implementation lands) pins the mode matrix and env policy.
- `internal/rpc/strict_seam_gate_test.go` and
  `internal/config/strict_config_gate_test.go` pin the first two seams.
