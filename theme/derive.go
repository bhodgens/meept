package theme

import (
	"fmt"
	"math"
	"strconv"
)

// tierSource is the derivation rule for one derived neutral tier:
//
//	tier = mix(roleA, roleB, t) = per channel round(a*t + b*(1-t))
//
// clamped 0..255 and rendered as upper-case #RRGGBB.
type tierSource struct {
	roleA string
	roleB string
	t     float64
}

// derivedTiers is the closed set of derivable neutral tiers (master C3). Any
// role not in this map is not derivable — DeriveTier returns ("", false).
var derivedTiers = map[string]tierSource{
	"dim":        {roleA: "textMuted", roleB: "surface", t: 0.55},
	"ruleStrong": {roleA: "border", roleB: "surfaceAlt", t: 0.50},
}

// DeriveTier returns the derived neutral tier hex (#RRGGBB, upper-case) for
// role from tokens, mirroring the palette C ladder (master C3):
//
//	dim        = mix(textMuted, surface, 0.55)
//	ruleStrong = mix(border, surfaceAlt, 0.50)
//
// It returns ("", false) when role is not a derived tier, when either source
// role is missing, or when a source value is not a #RRGGBB hex string.
func DeriveTier(role string, tokens map[string]string) (string, bool) {
	src, ok := derivedTiers[role]
	if !ok {
		return "", false
	}
	aHex, ok := tokens[src.roleA]
	if !ok {
		return "", false
	}
	bHex, ok := tokens[src.roleB]
	if !ok {
		return "", false
	}
	a, ok := parseHexChannels(aHex)
	if !ok {
		return "", false
	}
	b, ok := parseHexChannels(bHex)
	if !ok {
		return "", false
	}
	r := mixChannel(a[0], b[0], src.t)
	g := mixChannel(a[1], b[1], src.t)
	bl := mixChannel(a[2], b[2], src.t)
	return fmt.Sprintf("#%02X%02X%02X", r, g, bl), true
}

// parseHexChannels splits a #RRGGBB string into its three 0..255 channels.
func parseHexChannels(hex string) ([3]int, bool) {
	var out [3]int
	if !hexRe.MatchString(hex) {
		return out, false
	}
	for i := 0; i < 3; i++ {
		v, err := strconv.ParseUint(hex[1+i*2:3+i*2], 16, 8)
		if err != nil {
			return out, false
		}
		out[i] = int(v)
	}
	return out, true
}

// mixChannel blends two channels at weight t for a and (1-t) for b using
// half-away-from-zero rounding, clamped to 0..255.
func mixChannel(a, b int, t float64) int {
	v := int(math.Round(float64(a)*t + float64(b)*(1-t)))
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return v
}
