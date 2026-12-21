package agent

import (
	"regexp"
	"strings"
)

// outcomeFromErr returns "failure" for non-nil errors, "success" otherwise.
// Used by the reflection trajectory builder to label turn outcomes.
func outcomeFromErr(err error) string {
	if err != nil {
		return "failure"
	}
	return "success"
}

// executionVerbRe matches any execution-action verb as a whole word.
var executionVerbRe = regexp.MustCompile(
	`\b(created|wrote|modified|updated|deleted|generated|saved|edited|changed)\b`)

// claimBoundarySuffixes are the tokens that may legitimately precede an
// execution verb at a clause start: line/JSON-string starts, list markers,
// and first-person subjects ("i", "i've", "we").
var claimBoundarySuffixes = []string{
	"", "[", "(", `"`, "'", ":", ",", ".", "-", "*", "•",
	"i", "i've", "i have", "ive", "we", "the agent",
}

// passiveFollowers mark passive-voice continuations — "created by the
// build" describes, it does not claim.
var passiveFollowers = map[string]bool{
	"by": true, "from": true, "with": true, "and": true,
	"when": true, "while": true, "during": true, "in": true,
}

// fileOperationToolNames are the tools whose EXECUTION would legitimately
// back a file side-effect claim. When any of these ran this turn, a file
// claim is presumed backed at the loop layer (execution-vs-outcome is the
// validator layer's job — internal/validator checks the artifact itself).
var fileOperationToolNames = []string{
	"file_write", "file_edit", "file_delete", "resolve", "shell",
}

// deliverableFileEffectRe matches a turn prompt whose DELIVERABLE is a file
// side-effect: create/write/update/save/delete/move a file, produce an
// artifact, fix code in place. When the prompt demands one, a final text
// claiming the file work happened WITHOUT any file tool execution is the
// run-7 fabrication shape and must fail the step honestly; when the
// deliverable is analysis/answer/report text, the same claim is narration
// over the model's own reply and is delivered labelled instead of killing
// the step (chain-stability phase-2, replay-01/47).
//
// Imperative-anchored: the verb must lead the prompt (optionally after a
// short preamble of 3 filler words: "please", "now", "first", "also",
// "then", "and") so a QUESTION about a previously created file ("how do I
// use the profile I asked you to create?") or an analysis request that
// merely MENTIONS files ("analyze the readings and update the json files,
// and report" — replay-01, whose deliverable was the report) does not
// classify the whole turn as a file-deliverable task.
var deliverableFileEffectRe = regexp.MustCompile(
	`(?i)^\s*(?:please\s+|now\s+|first\s+|also\s+|then\s+|and\s+){0,3}` +
		`(?:create|write|update|save|delete|remove|move|copy|rename|generate|produce|make|fix|patch|edit|modify|implement)\b[^.?!]{0,80}\b(?:file|files|document|doc|config|json|yaml|yml|toml|csv|md|markdown|txt|script|artifact)\b`)

// deliverableClaimsFileEffect reports whether the CURRENT turn's user
// prompt demands a file deliverable. Empty prompt (defensive: the guard
// runs after a response exists, so a prompt was seen) reports false —
// labelled delivery is the conservative default because it loses nothing.
func (l *AgentLoop) deliverableClaimsFileEffect() bool {
	l.mu.RLock()
	prompt := l.turnUserPrompt
	l.mu.RUnlock()
	if strings.TrimSpace(prompt) == "" {
		return false
	}
	return deliverableFileEffectRe.MatchString(strings.ToLower(prompt))
}

// turnExecutedFileTools reports whether any file-operation tool was
// emitted for execution during the current turn (per the turn tool
// ledger). False also when only non-file tools ran — their executions
// cannot back a file claim.
func (l *AgentLoop) turnExecutedFileTools() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	for _, name := range fileOperationToolNames {
		if l.turnToolCalls[name] > 0 {
			return true
		}
	}
	return false
}

// turnExecutedAnyTools reports whether ANY tool was emitted for execution
// this turn. Used by the announced-action termination guard: a turn whose
// model executed real tools and then narrated is in a different class from
// a turn that ends on a promise ("Let me examine…") with nothing behind it.
func (l *AgentLoop) turnExecutedAnyTools() bool {
	l.mu.RLock()
	defer l.mu.RUnlock()
	return len(l.turnToolCalls) > 0
}

// announcedActionRe matches FORWARD-LOOKING action narration: first-person
// statements that promise work about to happen ("Let me examine the
// project structure.", "I'll read the file now.", "I need to first check
// what's in the current project directory."). Every alternative is
// verb-anchored so courtesy phrases ("let me know") and topic questions
// ("let me explain why X fails" is an answer) pass through. The live
// failure shape (routing-smoke rig, 2026-09-18): the model terminated its
// turn on such a promise and the step approved as completed on narration
// alone — the INVERSE of the run-7 completed-effect fabrication. This is
// a shape test for the loop's final-text guard only; it never gates
// content by topic.
var announcedActionRe = regexp.MustCompile(
	`(?i)\blet me (?:just |first |quickly )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|see|review|trace|verify|test|grab|fetch|pull|dig|investigate|explore|walk)\b|` +
		`\bi(?:'ll| will) (?:first |just |now )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|review|verify|test|start|begin|investigate|explore)\b|` +
		`\bi need to (?:first |just )?(?:check|read|look|examine|inspect|analyze|search|find|open|run|verify|review|investigate)\b|` +
		`\bfirst,? (?:i|let me)\b`)

// terminatesOnAnnouncedAction reports whether text ends the turn on an
// announced-but-not-yet-executed action. Clause-anchored: hypotheticals
// about the user ("let me know"), past-tense completions ("I examined…
// and found"), and plain answers contain no first-person future promise,
// so they pass through. Used together with turnExecutedAnyTools: the
// nudge fires only when the turn ends on a promise AND no tool ran —
// a promise backed by prior executions is the model narrating its own
// work, which is the reviewer's job, not the loop's.
func (l *AgentLoop) terminatesOnAnnouncedAction(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	return announcedActionRe.MatchString(strings.ToLower(text))
}

// unbackedSideEffectClaims reports whether text claims COMPLETED file
// side-effects ("Created file hello.txt", "I've updated the config") —
// the exact narration shape the quantized LFM2.5 hallucinated in e2e run
// 7 (rkl3Th): a polished JSON report with fabricated file_exists evidence
// and zero tool executions. Clause-anchored matching keeps hypotheticals
// ("I will create…"), past participles ("the file created by the previous
// step"), and read-back reports out. Used by the reasoningCycle
// final-text anti-hallucination guard together with turnExecutedFileTools.
func (l *AgentLoop) unbackedSideEffectClaims(text string) bool {
	if strings.TrimSpace(text) == "" {
		return false
	}
	lower := strings.ToLower(text)
	for _, loc := range executionVerbRe.FindAllStringIndex(lower, -1) {
		// Clause-start check: the token immediately before the verb must
		// be a boundary (JSON punctuation, list marker, line start) or a
		// first-person subject. Mid-clause verbs ("the file created by…")
		// are descriptions, not claims.
		before := strings.TrimRight(lower[:loc[0]], " ")
		bounded := false
		for _, suf := range claimBoundarySuffixes {
			if strings.HasSuffix(before, suf) {
				bounded = true
				break
			}
		}
		if !bounded {
			continue
		}
		// Passive-voice check: "created by/from/with…" is attribution.
		after := strings.TrimSpace(lower[loc[1]:])
		first := after
		if sp := strings.IndexAny(after, " 	\n"); sp >= 0 {
			first = after[:sp]
		}
		first = strings.Trim(first, ",.;:!?)\"'")
		if passiveFollowers[first] {
			continue
		}
		return true
	}
	return false
}
