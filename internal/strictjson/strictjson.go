package strictjson

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"os"
	"reflect"
	"sort"
	"strconv"
	"strings"
)

// Mode selects how Decode treats JSON object keys that have no matching field
// on the target struct.
type Mode int

const (
	// Lenient ignores unknown JSON keys (the historical json.Unmarshal behavior).
	Lenient Mode = iota
	// Warn ignores unknown keys, reports their sorted names, and logs one
	// warning per unknown key.
	Warn
	// Strict rejects unknown keys with *UnknownFieldsError and leaves the
	// target untouched.
	Strict
)

// Mode values known to Policy. Kept unexported; callers switch on Mode.
const (
	envStrictDecode = "MEEPT_STRICT_DECODE"
	modeOff         = "off"
	modeWarn        = "warn"
	modeStrict      = "strict"
)

// seamModes is the C2 seam id table. Every seam defaults to Warn; promotion to
// Strict is a rollout gate recorded in the program ledger, not a code change.
var seamModes = map[string]Mode{
	"rpc.epistemic": Warn,
	"rpc.reasoning": Warn,
	"rpc.kanban":    Warn,
	"rpc.skills":    Warn,
	"rpc.dev":       Warn,
	"rpc.attention": Warn,
	"rpc.queue":     Warn,
	"http.api":      Warn,
	"http.server":   Warn,
	"config.load":   Warn,
}

// Policy resolves the decode mode for a seam id (C2). It reads
// MEEPT_STRICT_DECODE at call time: "off" => Lenient, "warn" => Warn,
// "strict" => Strict. Empty or unset falls back to the seam default, which is
// Warn for every known seam id; unknown seam ids also resolve to Warn.
func Policy(seam string) Mode {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(envStrictDecode))) {
	case modeOff:
		return Lenient
	case modeWarn:
		return Warn
	case modeStrict:
		return Strict
	}
	if mode, ok := seamModes[seam]; ok {
		return mode
	}
	return Warn
}

// UnknownFieldsError reports the first JSON object key rejected in Strict mode.
type UnknownFieldsError struct {
	Fields []string
}

// Error implements error. The text is "unknown fields: a, b".
func (e *UnknownFieldsError) Error() string {
	if e == nil {
		return "unknown fields:"
	}
	return "unknown fields: " + strings.Join(e.Fields, ", ")
}

// Decode decodes data into v under mode.
//
//   - Lenient: json.Unmarshal semantics; unknown is nil.
//   - Warn: decode succeeds; unknown lists the sorted unknown top-level JSON
//     object keys, and one slog.Warn line is emitted per unknown key. Only
//     top-level keys are reported: an unknown key nested inside a sub-object is
//     not detected. Non-object data or non-struct targets report no unknown
//     keys.
//   - Strict: unknown keys are rejected with *UnknownFieldsError naming the
//     first unknown key, and v is left untouched on error. Non-object data or
//     non-struct targets behave like Lenient.
//
// Data that is not valid JSON for v is reported as the underlying decode error
// and leaves v as encoding/json leaves it.
func Decode(data []byte, v any, mode Mode) (unknown []string, err error) {
	switch mode {
	case Warn:
		return decodeWarn(data, v)
	case Strict:
		return decodeStrict(data, v)
	default:
		// Lenient, and any unrecognized Mode value, ignore unknown keys.
		if err := json.Unmarshal(data, v); err != nil {
			return nil, err
		}
		return nil, nil
	}
}

func decodeWarn(data []byte, v any) ([]string, error) {
	if err := json.Unmarshal(data, v); err != nil {
		return nil, err
	}
	unknown, err := topLevelUnknownKeys(data, v)
	if err != nil || len(unknown) == 0 {
		return unknown, nil
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		slog.Warn("strictjson: unknown json field", "field", key)
	}
	return unknown, nil
}

// topLevelUnknownKeys returns the JSON object keys of data that do not match a
// known json field name of the struct pointed to by v. It returns nil when
// data is not a JSON object or v does not point to a struct.
func topLevelUnknownKeys(data []byte, v any) ([]string, error) {
	rv := reflect.ValueOf(v)
	if !rv.IsValid() || rv.Kind() != reflect.Ptr || rv.IsNil() {
		return nil, nil
	}
	if rv.Elem().Kind() != reflect.Struct {
		return nil, nil
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		// Not a JSON object (array, scalar, null): nothing to compare.
		return nil, nil
	}
	if raw == nil {
		return nil, nil
	}
	known := jsonFieldNames(rv.Elem().Type())
	knownFold := make(map[string]struct{}, len(known))
	for name := range known {
		knownFold[strings.ToLower(name)] = struct{}{}
	}
	var unknown []string
	for key := range raw {
		if _, ok := known[key]; ok {
			continue
		}
		// encoding/json matches keys to field names case-insensitively; a
		// folded match is a known key, not an unknown one.
		if _, ok := knownFold[strings.ToLower(key)]; ok {
			continue
		}
		unknown = append(unknown, key)
	}
	return unknown, nil
}

// jsonFieldNames collects the JSON object keys a struct accepts, honoring
// json tags, embedded structs (field promotion), and json:"-".
func jsonFieldNames(t reflect.Type) map[string]struct{} {
	names := make(map[string]struct{})
	collectFieldNames(t, names, make(map[reflect.Type]bool))
	return names
}

func collectFieldNames(t reflect.Type, out map[string]struct{}, seen map[reflect.Type]bool) {
	for t.Kind() == reflect.Ptr {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	if seen[t] {
		return
	}
	seen[t] = true
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if tag == "-" {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if name == "-" {
			continue
		}
		embedded := f.Anonymous && name == ""
		exported := f.PkgPath == ""
		if embedded {
			// Embedded structs without an explicit json name promote their
			// exported fields, including unexported embedded struct types.
			ft := f.Type
			for ft.Kind() == reflect.Ptr {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				collectFieldNames(ft, out, seen)
				continue
			}
			if !exported {
				continue
			}
		} else if !exported {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = struct{}{}
	}
}

func decodeStrict(data []byte, v any) ([]string, error) {
	rv := reflect.ValueOf(v)
	target := rv.IsValid() && rv.Kind() == reflect.Ptr && !rv.IsNil() && rv.Elem().Kind() == reflect.Struct
	if !target || !isJSONObject(data) {
		if err := json.Unmarshal(data, v); err != nil {
			return nil, err
		}
		return nil, nil
	}
	// Decode into a copy and only assign on success, so a rejected unknown
	// field leaves the caller's value untouched.
	fresh := reflect.New(rv.Elem().Type())
	fresh.Elem().Set(rv.Elem())
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(fresh.Interface()); err != nil {
		if name, ok := unknownFieldName(err); ok {
			return nil, &UnknownFieldsError{Fields: []string{name}}
		}
		return nil, err
	}
	rv.Elem().Set(fresh.Elem())
	return nil, nil
}

const unknownFieldPrefix = "json: unknown field "

// unknownFieldName extracts the field name from encoding/json's
// `json: unknown field "name"` error.
func unknownFieldName(err error) (string, bool) {
	msg := err.Error()
	if !strings.HasPrefix(msg, unknownFieldPrefix) {
		return "", false
	}
	raw := strings.TrimPrefix(msg, unknownFieldPrefix)
	name, uerr := strconv.Unquote(raw)
	if uerr != nil {
		name = raw
	}
	return name, true
}

func isJSONObject(data []byte) bool {
	trimmed := bytes.TrimLeft(data, " \t\r\n")
	return len(trimmed) > 0 && trimmed[0] == '{'
}
