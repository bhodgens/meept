// supervisor_gate_test_doubles.go — TEST HARNESS ONLY.
//
// The committed supervisor gate test (supervisor_gate_test.go, 00T)
// references supSecretScanner, a Scan-only secret-scanner double that
// implements llm.SecretScanner structurally (posture.go's narrow seam).
// The gate commit authored the reference but not the double (the gate
// dispatch predates the posture work's test helpers landing in this
// package); this file supplies it. Production code NEVER imports this.
//
// It is deliberately NOT under the supervisor_pending tag: it is inert
// in the untagged build (no production references) and keeps the gate
// file compilable the moment the tag lifts. If branch 03's e2e wave
// lands a richer scanner double, this one retires.
package agent

// supSecretScanner is a rule-name secret scanner double: it flags any
// text containing an AWS-key-shaped token (AKIA prefix) or the word
// "deploy key" — exactly the shapes TestSupervisorPosture feeds through
// the resolver's C4 posture gate. Returns RULE NAMES only, never
// matched text (the C4 log discipline).
type supSecretScanner struct{}

func (supSecretScanner) Scan(text string) []string {
	var rules []string
	if containsSupSecretShape(text, "AKIA") {
		rules = append(rules, "aws-access-key-id")
	}
	if containsSupSecretShape(text, "deploy key") {
		rules = append(rules, "deploy-key-mention")
	}
	return rules
}

// containsSupSecretShape is a case-insensitive substring check over the
// prompt text (ASCII lowercase fold — the doubles' corpus is ASCII).
func containsSupSecretShape(text, shape string) bool {
	n, m := len(text), len(shape)
	if m == 0 || n < m {
		return false
	}
	for i := 0; i+m <= n; i++ {
		match := true
		for j := 0; j < m; j++ {
			c, s := text[i+j], shape[j]
			if c >= 'A' && c <= 'Z' {
				c += 'a' - 'A'
			}
			if s >= 'A' && s <= 'Z' {
				s += 'a' - 'A'
			}
			if c != s {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
