# Config Writer (`internal/configwrite`)

Comment-preserving JSON5 config editing for the meept home. This is the only
writer for setup-affecting config changes (setup engine C2); it replaced the
`ModelService.writeConfig` path that persisted expanded API keys (#573).

## API

```go
// Path resolves name inside $MEEPT_HOME (else ~/.meept) and creates the
// home directory at mode 0700 when missing.
func Path(name string) string

// Edit reads the raw file, applies fn to the hujson syntax tree, and writes
// the packed result atomically at mode 0600, saving the previous bytes to
// <path>.bak when the content changed.
func Edit(path string, fn func(*hujson.Value) error) error

// QuoteBareKeys double-quotes bare JSON5 object keys so hujson accepts
// documents that use unquoted member names (hujson is HuJSON, not JSON5).
func QuoteBareKeys(content string) string
```

## Guarantees

- The raw file is read and edited in place. The code never loads a merged or
  env-expanded struct and writes it back, so `${VAR}` references stay literal
  text and user comments survive.
- Writes are atomic: temp file in the same directory, mode 0600, rename.
- A `.bak` file holds the previous content of the first change.
- `Path` honors `$MEEPT_HOME`; callers that hold an explicit config path
  (for example `services.NewModelService(configPath, stateDir)`) pass it to
  `Edit` directly.

## Caveats

- Bare JSON5 keys are quoted on write. `hujson` rejects unquoted member
  names, so `Edit` (and `llm.LoadProvidersConfig`) preprocess the document
  with `QuoteBareKeys`. Comments and string values are untouched, but a file
  that used bare keys comes back with quoted keys after the first edit.
- `Edit` is for existing files. Creating a new file is the caller's job (copy
  the shipped template or write through the setup engine).

## Consumers

- `internal/services.ModelService.SetDefault` / `Remove` edit
  `$MEEPT_HOME/models.json5` through `Edit`.
- The setup engine (`internal/setup`) applies config steps through `Edit`.
