# Generated wire types (`internal/wiretypes`)

`internal/wiretypes` holds Go types generated from the checked-in OpenAPI
schema `docs/reference/http-api/openapi.yaml`. It exists so the daemon's wire
surface has one source of truth (the schema) and regeneration is a
deterministic, reviewable step instead of hand-copied structs.

## Generator

```
go run ./tools/gen-wiretypes            # rewrite internal/wiretypes/generated.go
go run ./tools/gen-wiretypes -check     # exit 1 + first differing line on drift
```

The generator reads the schema as a `yaml.Node` tree (document order kept),
emits one Go struct per schema component in `generated.go`, and writes a fixed
header. Shapes it cannot map emit `json.RawMessage` with a `// TODO-SHAPE`
marker; property-less objects emit `map[string]any`; malformed schema keys are
skipped with `// skipped: <Schema>.<key>` comments.

## Tests

`internal/wiretypes/wiretypes_test.go` pins the `PublishRequest` decode, the
generated file header/gofmt/tags, byte-identical regeneration plus `-check`
freshness, and the malformed-key skip rule (via a synthetic spec through the
`-spec`/`-out` flags).

## Rules

- Never hand-edit `generated.go`; regenerate on a schema change and commit the
  schema and the generated file together.
- A new component schema that the generator cannot map fails review: extend the
  generator rather than patching the generated file.
