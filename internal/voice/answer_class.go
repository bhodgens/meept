package voice

import "strings"

// Answer classes for the caller's first utterance (plan
// 20261130-voice-opening-prewarm, Contract CP4). The values are part of
// the contract: they travel as log fields and as opening-clip map keys,
// so they must never be reworded.
const (
	AnswerYes       = "yes"
	AnswerNo        = "no"
	AnswerWhoIsThis = "who_is_this"
	AnswerVoicemail = "voicemail"
	AnswerUncertain = "uncertain"
)

// Classify maps one first-utterance transcript to one answer class.
//
// It is a deliberately shallow v1 gremlin catcher, not an NLU model: the
// rules below are ordered, visible and cheap so the decision costs
// microseconds on the audio path. Anything it cannot place returns
// AnswerUncertain, which the talk loop treats exactly like "no class":
// the live turn runs. Empty or all-punctuation input is AnswerUncertain
// too, never "" — the loop must be able to tell "unclassified" from
// "classifier never ran".
//
// Rule order is part of the contract (first match wins):
//  1. normalise: lowercase, drop apostrophes, punctuation/whitespace to
//     single spaces;
//  2. voicemail phrases;
//  3. identity questions;
//  4. negation;
//  5. affirmation;
//  6. otherwise AnswerUncertain.
//
// Negation precedes affirmation on purpose: a leading negation beats a
// later affirmation, so "no, i'm not john" is AnswerNo even though it
// also contains no affirmative token. Widening the rule set (Q7: v1 is
// yes/no/who_is_this/voicemail only) is a later tree.
func Classify(transcript string) string {
	tokens := answerTokens(transcript)
	if len(tokens) == 0 {
		return AnswerUncertain
	}
	if containsAnyPhrase(tokens, answerVoicemailPhrases) {
		return AnswerVoicemail
	}
	if containsAnyPhrase(tokens, answerIdentityPhrases) {
		return AnswerWhoIsThis
	}
	if containsAnyPhrase(tokens, answerNegationPhrases) {
		return AnswerNo
	}
	if containsAnyPhrase(tokens, answerAffirmationPhrases) {
		return AnswerYes
	}
	return AnswerUncertain
}

// Phrase tables are split ONCE at package init; Classify never compiles,
// parses or allocates them. Entries are already normalised (lowercase,
// apostrophes removed: "who's this" -> "whos this", "isn't" -> "isnt").
var (
	answerVoicemailPhrases = answerSplitPhrases(
		"leave a message",
		"voicemail",
		"not available",
		"record your message",
		"at the tone",
	)
	answerIdentityPhrases = answerSplitPhrases(
		"who is this",
		"whos this",
		"who am i speaking",
		"may i ask who",
	)
	answerNegationPhrases = answerSplitPhrases(
		"no",
		"nope",
		"nah",
		"wrong number",
		"not me",
		"not today",
		"isnt",
	)
	answerAffirmationPhrases = answerSplitPhrases(
		"yes",
		"yeah",
		"yep",
		"yup",
		"sure",
		"correct",
		"thats right",
		"speaking",
		"this is he",
		"this is she",
		// 2026-12-02 live-verification widening: answering "is this
		// X?" with a bare "here" / "I'm here" is THE most common
		// affirmative on a phone pickup, and the narrow v1 set
		// classified it uncertain (observed live).
		"here",
		"im here",
		"still here",
		"present",
		"thats me",
		"its me",
	)
)

// answerSplitPhrases splits each phrase into its token sequence once, at
// package init.
func answerSplitPhrases(phrases ...string) [][]string {
	out := make([][]string, len(phrases))
	for i, p := range phrases {
		out[i] = strings.Split(p, " ")
	}
	return out
}

// answerTokens normalises a transcript and splits it into words. The
// apostrophe is deleted (not spaced) so contractions keep the shape the
// phrase tables use; every other non-alphanumeric rune is a word break.
// Pure: no I/O, no state, no logging (the caller logs the class only,
// never the transcript).
func answerTokens(transcript string) []string {
	if transcript == "" {
		return nil
	}
	var b strings.Builder
	b.Grow(len(transcript))
	prevSpace := true // suppresses a leading space
	for _, r := range transcript {
		if r >= 'A' && r <= 'Z' {
			r += 'a' - 'A'
		}
		switch {
		case r == '\'' || r == '\u2019':
			// deleted: "isn't" -> "isnt", "who's" -> "whos"
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			prevSpace = false
		default:
			if !prevSpace {
				b.WriteByte(' ')
				prevSpace = true
			}
		}
	}
	return strings.Fields(b.String())
}

// containsAnyPhrase reports whether any phrase table entry occurs as a
// contiguous run of tokens (word-boundary matching, not substring: "no"
// must not match "known").
func containsAnyPhrase(tokens []string, phrases [][]string) bool {
	for _, phrase := range phrases {
		if containsPhrase(tokens, phrase) {
			return true
		}
	}
	return false
}

func containsPhrase(tokens, phrase []string) bool {
	if len(phrase) == 0 || len(phrase) > len(tokens) {
		return false
	}
	for i := 0; i+len(phrase) <= len(tokens); i++ {
		match := true
		for j, want := range phrase {
			if tokens[i+j] != want {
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
