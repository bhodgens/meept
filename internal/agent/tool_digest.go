package agent

import (
	"fmt"
	"strings"
)

// Tool digest constants (plan 20261202-context-engineering leaf 03-03,
// paper MX rules). All are package-internal; no exported symbols.
const (
	// digestHeadChars / digestTailChars bound the head+tail byte window of
	// the original content preserved in the digest.
	digestHeadChars = 1400
	digestTailChars = 400
	// digestMaxChars caps the whole digest body (~600 tokens at 3
	// chars/token). Beyond the head/tail window the digest degrades to
	// head/tail only.
	digestMaxChars = 1800
	// digestVerbatimChars is the paper verbatim rule: outputs at or under
	// this many chars are never digested (kept verbatim by the caller).
	digestVerbatimChars = 300
	// digestCharsPerToken mirrors the repo's 3-chars-per-token heuristic
	// (HeuristicTokenizer, ToCompressedJSON) for the threshold check.
	digestCharsPerToken = 3
)

// digestDefinitionPrefixes are the definition-line shapes kept verbatim in a
// digest (paper MX: "kept definition lines"). A line whose trimmed form
// starts with one of these tokens, or that matches a func/def/class signature
// anywhere in the line, is a definition line.
var digestDefinitionMarkers = []string{
	"func ", "func(", "def ", "class ", "interface ", "type ", "struct ",
	"impl ", "fn ", "pub fn ", "public ", "private ", "export ",
}

// digestTestOutcomeMarkers are the test-outcome line shapes (go test, pytest,
// jest-style) kept in a digest.
var digestTestOutcomeMarkers = []string{
	"PASS", "FAIL", "ok  ", "--- PASS", "--- FAIL", "=== RUN", "passed", "failed",
}

// isDigestDefinitionLine reports whether a line looks like a function/class
// definition (Go func, Python def/class, C-style signatures).
func isDigestDefinitionLine(trimmed string) bool {
	for _, m := range digestDefinitionMarkers {
		if strings.HasPrefix(trimmed, m) {
			return true
		}
	}
	// Signature shapes anywhere in the line: `foo(args) {`, `def foo(`,
	// `func (r *T) Name(`, method declarations, `class Foo:`.
	if strings.Contains(trimmed, "func ") || strings.Contains(trimmed, "def ") ||
		strings.Contains(trimmed, "class ") || strings.Contains(trimmed, "fn ") {
		return true
	}
	return false
}

// isDigestGrepHitLine reports whether a line carries grep -n output shape:
// "<path>:<linenum>:<text>" or "<path>-<linenum>-<text>" (context dashes).
func isDigestGrepHitLine(trimmed string) bool {
	colon := strings.Index(trimmed, ":")
	if colon <= 0 {
		return false
	}
	rest := trimmed[colon+1:]
	digits := 0
	i := 0
	for i < len(rest) && rest[i] >= '0' && rest[i] <= '9' {
		digits++
		i++
	}
	return digits > 0 && i < len(rest) && (rest[i] == ':' || rest[i] == '-')
}

// isDigestTestOutcomeLine reports whether a line is a test result line
// (PASS/FAIL/ok). Matching is on whole-word prefixes so "FAILED_TO_X" or a
// path containing "pass" does not classify.
func isDigestTestOutcomeLine(trimmed string) bool {
	for _, m := range digestTestOutcomeMarkers {
		if strings.HasPrefix(trimmed, m) {
			return true
		}
	}
	return false
}

// classifyDigestLines splits content into lines and buckets them:
// definitions, search hits, test outcomes. Ordering follows the original
// content; callers sort when they merge buckets.
func classifyDigestLines(content string) (defs, hits, outcomes []string) {
	lines := strings.Split(content, "\n")
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		switch {
		case isDigestDefinitionLine(trimmed):
			defs = append(defs, trimmed)
		case isDigestGrepHitLine(trimmed):
			hits = append(hits, trimmed)
		case isDigestTestOutcomeLine(trimmed):
			outcomes = append(outcomes, trimmed)
		}
	}
	return defs, hits, outcomes
}

// digestComponentLine caps one classified line at 200 chars (a single huge
// minified line must not eat the digest budget).
func digestComponentLine(s string) string {
	if len(s) > 200 {
		return s[:200] + "…"
	}
	return s
}

// dedupConsecutiveBlanks collapses runs of consecutive blank lines into a
// single blank line (pure text operation, deterministic).
func dedupConsecutiveBlanks(s string) string {
	lines := strings.Split(s, "\n")
	var b strings.Builder
	prevBlank := false
	for _, line := range lines {
		blank := strings.TrimSpace(line) == ""
		if blank && prevBlank {
			continue
		}
		b.WriteString(line)
		b.WriteString("\n")
		prevBlank = blank
	}
	return strings.TrimRight(b.String(), "\n")
}

// DigestToolOutput is the PURE digest function (plan 20261202-context-
// engineering leaf 03-03 T2): a deterministic function of content alone —
// no timestamps, no durations, no map iteration order. It keeps classified
// lines (definitions, grep -n hits, test outcomes), then the first 1400 +
// last 400 chars of the remaining content, dedups consecutive blank lines,
// and caps the digest at ~1800 chars. The caller decides when to apply it
// (threshold gate) and what to do with the original (spill).
func DigestToolOutput(content string) string {
	if len(content) <= digestVerbatimChars {
		return content // paper verbatim rule (caller gates on it too; pinned)
	}

	var sections []string

	defs, hits, outcomes := classifyDigestLines(content)
	if len(defs)+len(hits)+len(outcomes) > 0 {
		var b strings.Builder
		first := true
		emit := func(label string, lines []string) {
			if len(lines) == 0 {
				return
			}
			if !first {
				b.WriteString("\n")
			}
			first = false
			b.WriteString(label)
			b.WriteString(":\n")
			for _, l := range lines {
				b.WriteString(digestComponentLine(l))
				b.WriteString("\n")
			}
		}
		emit("Definitions", defs)
		emit("Search hits", hits)
		emit("Test outcomes", outcomes)
		if s := strings.TrimRight(b.String(), "\n"); s != "" {
			sections = append(sections, s)
		}
	}

	// Head+tail window over the raw content (always; the classified lines
	// may not cover the whole shape).
	if len(content) > digestHeadChars+digestTailChars {
		head := content[:digestHeadChars]
		tail := content[len(content)-digestTailChars:]
		sections = append(sections,
			"...[elided]...",
			strings.TrimRight(head, "\n"),
			"...[elided]...",
			strings.TrimRight(tail, "\n"),
		)
	} else {
		sections = append(sections, strings.TrimRight(content, "\n"))
	}

	digest := dedupConsecutiveBlanks(strings.Join(sections, "\n"))

	// Final cap: degrade to head/tail only if the classified sections blew
	// the budget (deterministic: fixed head/tail offsets).
	if len(digest) > digestMaxChars {
		head := digest[:digestHeadChars]
		tail := digest[len(digest)-digestTailChars:]
		digest = head + "\n...[elided]...\n" + tail
	}
	return digest
}

// ShouldDigestToolOutput reports whether the loop should digest+spill this
// output: over the token threshold (3 chars/token, matching
// ToCompressedJSON) and above the verbatim char rule. Pure function.
func ShouldDigestToolOutput(content string, thresholdTokens int) bool {
	if thresholdTokens <= 0 {
		return false
	}
	if len(content) <= digestVerbatimChars {
		return false
	}
	return len(content) > thresholdTokens*digestCharsPerToken
}

// RenderDigestWithPointer renders the digest + recall pointer as the fence
// content that AddToolResult wraps (digest lives INSIDE the fence, leaf
// 03-03). The pointer line is the exact spill.go spillPointerFormat line.
func RenderDigestWithPointer(digest, pointerLine string) string {
	return fmt.Sprintf("%s\n%s", digest, pointerLine)
}
