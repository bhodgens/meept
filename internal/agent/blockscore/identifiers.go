// Package blockscore scores conversation blocks for context selection
// (plan 20261202-context-engineering, contract C8, owner leaf
// 05-selection/01-protected-set-idf.md; supersession helpers owner
// 05-selection/02-supersession.md).
//
// Pure stdlib-only package: no persistence, no clocks, no I/O. Every
// function is deterministic — identical inputs yield identical outputs,
// and every float comparison goes through scoreEpsilon.
package blockscore

import (
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// IdentifierMinLen is the default minimum length for a code-like token to
// qualify as an identifier (C8 default; selection.IdentifierMinLen).
const IdentifierMinLen = 4

// stopWords is the short stop list (leaf doc: the/and/for/with/this/that +
// a few code-irrelevant words). Kept small on purpose: the IDF channel
// down-weights session-ubiquitous tokens anyway; this list only removes
// pure English filler that would otherwise inflate Jaccard overlap.
var stopWords = map[string]struct{}{
	"the": {}, "and": {}, "for": {}, "with": {}, "this": {}, "that": {},
	"from": {}, "into": {}, "your": {}, "have": {}, "will": {}, "been": {},
	"were": {}, "when": {}, "then": {}, "than": {}, "them": {}, "they": {},
	"what": {}, "which": {}, "file": {}, "line": {}, "error": {}, "true": {},
	"false": {}, "null": {}, "test": {}, "code": {}, "make": {}, "just": {},
	"like": {}, "also": {}, "some": {}, "tool": {}, "tool_call": {},
}

// tokenPattern matches code-like tokens: identifier-shaped runs with
// word chars plus internal dashes/dots (dotted paths like
// internal.agent.selection), optionally trailing punctuation.
var tokenPattern = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_\-]*(?:\.[A-Za-z_][A-Za-z0-9_\-]*)+|[A-Za-z_][A-Za-z0-9_\-]{3,}`)

// IdentifierInfo is one block's identifier profile.
type IdentifierInfo struct {
	// Tokens is the deduplicated identifier set.
	Tokens map[string]struct{}
	// Files is the set of file paths the block references (extracted from
	// path-like tokens / JSON string values that look like paths).
	Files map[string]struct{}
	// ToolClass is "edit_write" when the block comes from an edit/write
	// tool call, "" otherwise.
	ToolClass string
	// Tokens is the raw token count (non-deduplicated) — the dominance
	// proxy's lexical-volume measure.
	RawTokens int
}

// ExtractIdentifiers pulls code-like identifiers out of a block's text.
// It extracts from message content AND serialized tool-call arguments
// (the caller passes both concatenated, or calls once per source and
// merges). Dotted paths are kept whole; each dotted segment also
// contributes individually so "internal.agent.selection" matches queries
// naming any segment.
func ExtractIdentifiers(text string, minLen int) IdentifierInfo {
	info := IdentifierInfo{
		Tokens: map[string]struct{}{},
		Files:  map[string]struct{}{},
	}
	if minLen <= 0 {
		minLen = IdentifierMinLen
	}
	info.RawTokens = 0
	for _, tok := range tokenPattern.FindAllString(text, -1) {
		info.RawTokens++
		lower := strings.ToLower(tok)
		if isStop(lower) {
			continue
		}
		if len(lower) < minLen {
			continue
		}
		info.Tokens[lower] = struct{}{}
		if strings.Contains(lower, ".") {
			for _, seg := range strings.Split(lower, ".") {
				if len(seg) >= minLen && !isStop(seg) {
					info.Tokens[seg] = struct{}{}
				}
			}
			// Path-like tokens (contain a "/" or end in a source
			// extension) register as file references for the
			// edit/write dominance class.
			if looksLikePath(lower) {
				info.Files[lower] = struct{}{}
			}
		}
	}
	// Serialized tool-call arguments often carry paths as JSON string
	// values with "/" separators the token pattern splits through; scan
	// quoted strings for path shapes too.
	for _, quoted := range quotedStringPattern.FindAllStringSubmatch(text, -1) {
		p := strings.ToLower(quoted[1])
		if looksLikePath(p) {
			info.Files[p] = struct{}{}
			for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '.' || r == '_' || r == '-' }) {
				if len(seg) >= minLen && !isStop(seg) {
					info.Tokens[seg] = struct{}{}
				}
			}
		}
	}
	return info
}

var quotedStringPattern = regexp.MustCompile(`"((?:[^"\\]|\\.){4,})"`)

// looksLikePath reports whether a lowercase token references a file path
// (slash separator or a common source-extension suffix).
func looksLikePath(tok string) bool {
	if strings.Contains(tok, "/") {
		return true
	}
	for _, ext := range []string{".go", ".ts", ".js", ".py", ".rs", ".md", ".json", ".yaml", ".yml", ".toml", ".sh", ".c", ".h", ".cpp", ".sql", ".dart", ".lua"} {
		if strings.HasSuffix(tok, ext) {
			return true
		}
	}
	return false
}

func isStop(tok string) bool {
	_, hit := stopWords[tok]
	return hit
}

// ExtractFromToolCall builds IdentifierInfo from one serialized tool call
// (name + JSON arguments). Edit/write-class calls set ToolClass so the
// supersession dominance proxy can match same-file rewrites.
func ExtractFromToolCall(name, argsJSON string, minLen int) IdentifierInfo {
	info := ExtractIdentifiers(name+" "+argsJSON, minLen)
	if _, isEditWrite := editWriteToolNames[name]; isEditWrite {
		info.ToolClass = ToolClassEditWrite
	}
	return info
}

// editWriteToolNames is the pinned edit/write tool list (leaf 01 T4c
// pins the same list in the agent package; single source of truth is the
// agent-side pin because the tool registry cannot be imported here
// without an import cycle — builtin imports agent transitively).
var editWriteToolNames = map[string]struct{}{
	"file_write": {},
	"file_edit":  {},
}

// MergeIdentifiers unions two IdentifierInfo profiles (content + tool-call
// arguments of the same block).
func MergeIdentifiers(a, b IdentifierInfo) IdentifierInfo {
	out := IdentifierInfo{
		Tokens:    map[string]struct{}{},
		Files:     map[string]struct{}{},
		ToolClass: a.ToolClass,
		RawTokens: a.RawTokens + b.RawTokens,
	}
	if b.ToolClass != "" {
		out.ToolClass = b.ToolClass
	}
	for t := range a.Tokens {
		out.Tokens[t] = struct{}{}
	}
	for t := range b.Tokens {
		out.Tokens[t] = struct{}{}
	}
	for f := range a.Files {
		out.Files[f] = struct{}{}
	}
	for f := range b.Files {
		out.Files[f] = struct{}{}
	}
	return out
}

// TokenCount is the deduplicated set size (Jaccard denominator input).
func (i IdentifierInfo) TokenCount() int { return len(i.Tokens) }

// TokenizerLowerWords splits free text into lowercase word runs for the
// QUERY side of overlap (queries are prose, not code).
func TokenizerLowerWords(text string) map[string]struct{} {
	out := map[string]struct{}{}
	cur := strings.Builder{}
	flush := func() {
		w := cur.String()
		cur.Reset()
		if len(w) >= IdentifierMinLen && !isStop(w) {
			out[w] = struct{}{}
		}
	}
	for _, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' {
			cur.WriteRune(unicode.ToLower(r))
		} else {
			flush()
		}
	}
	flush()
	return out
}

// SortTokens returns the identifier set sorted ascending (pitfall 26:
// sort before any map iteration that feeds output or scoring order).
func SortTokens(tokens map[string]struct{}) []string {
	out := make([]string, 0, len(tokens))
	for t := range tokens {
		out = append(out, t)
	}
	sort.Strings(out)
	return out
}
