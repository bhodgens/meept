package config

import (
	"github.com/bhodgens/meept/internal/strictjson"
)

// decodeConfigJSON decodes standardized JSON config bytes into v through the
// strictjson helper under the C2 seam id "config.load".
//
// The seam is tolerant by contract (issue #195): config loading must never
// reject unknown keys, because operators keep working configs across upgrades.
// Policy resolves "config.load" to Warn by default, and Lenient stays reachable
// with MEEPT_STRICT_DECODE=off (no warning, still a successful decode). Strict
// is NEVER enabled for this seam: even when MEEPT_STRICT_DECODE=strict asks for
// strict decoding globally, it is clamped to Warn here so a stale knob in an
// installed config loads cleanly and is only logged.
//
// Warn mode reports TOP-LEVEL unknown keys only (C1 limitation): an unknown key
// nested inside a sub-object, such as a removed projects.fence_enabled knob,
// stays silent — that is exactly the issue #195 tolerance expectation.
//
// Decode errors (JSON syntax/type mismatches) are returned unchanged so the
// caller keeps its existing wrapJSONUnmarshalError / fmt.Errorf rendering.
func decodeConfigJSON(stdJSON []byte, v any) error {
	mode := strictjson.Policy("config.load")
	if mode == strictjson.Strict {
		// config.load is never promoted to Strict: rejection would break
		// working configs. Report unknown top-level keys as warnings instead.
		mode = strictjson.Warn
	}
	_, err := strictjson.Decode(stdJSON, v, mode)
	return err
}
