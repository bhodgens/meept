package voice

// Unit-test gate T5 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP4, Test Gate row F8). TESTS ONLY: leaf
// 04-answer-class.md lands internal/voice/answer_class.go. The build tag
// is lifted by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP4  The five class constants: AnswerYes "yes", AnswerNo "no",
//	     AnswerWhoIsThis "who_is_this", AnswerVoicemail "voicemail",
//	     AnswerUncertain "uncertain".
//	CP4  Classify(transcript) string is a PURE classifier: anything it
//	     cannot place returns AnswerUncertain, and the talk loop treats
//	     AnswerUncertain exactly like "" (live turn, CP3 step 1).
//	CP4  No I/O and no growth: Classify is callable with the zero value
//	     and repeated calls are stable (same input, same verdict).
//
// Q7 (open question) records that yes/no/who_is_this/voicemail is the v1
// set; the table below uses only unambiguous utterances so a future
// widening of the matcher cannot silently drift this pin.

import (
	"testing"
)

// TestClassifyTable pins F8/CP4.
func TestClassifyTable(t *testing.T) {
	if AnswerYes != "yes" || AnswerNo != "no" || AnswerWhoIsThis != "who_is_this" ||
		AnswerVoicemail != "voicemail" || AnswerUncertain != "uncertain" {
		t.Fatalf("CP4 class constants drifted: yes=%q no=%q who_is_this=%q voicemail=%q uncertain=%q",
			AnswerYes, AnswerNo, AnswerWhoIsThis, AnswerVoicemail, AnswerUncertain)
	}

	cases := []struct {
		name       string
		transcript string
		want       string
	}{
		{"affirmative", "yes", AnswerYes},
		{"affirmative sentence", "yes speaking", AnswerYes},
		{"negative", "no", AnswerNo},
		{"negative sentence", "no this is the wrong number", AnswerNo},
		{"identity question", "who is this", AnswerWhoIsThis},
		{"identity question polite", "sorry who is this please", AnswerWhoIsThis},
		{"voicemail greeting", "you have reached the voicemail of john smith", AnswerVoicemail},
		{"voicemail instruction", "please leave a message after the tone", AnswerVoicemail},
		{"empty", "", AnswerUncertain},
		{"whitespace only", "   ", AnswerUncertain},
		{"non-English noise", "je ne comprends pas du tout", AnswerUncertain},
		{"unrelated chatter", "what is the weather in lisbon tomorrow", AnswerUncertain},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Classify(c.transcript)
			if got != c.want {
				t.Errorf("Classify(%q) = %q, want %q (CP4)", c.transcript, got, c.want)
			}
			// Determinism: the classifier carries no state.
			if again := Classify(c.transcript); again != got {
				t.Errorf("Classify(%q) is unstable: %q then %q", c.transcript, got, again)
			}
		})
	}

	// Case/whitespace insensitivity is the minimum a transcript classifier
	// needs (ASR output casing is not stable): the verdict must not flip.
	for _, s := range []string{"Yes", "YES", "  yes  "} {
		if got := Classify(s); got != AnswerYes {
			t.Errorf("Classify(%q) = %q, want %q (CP4: casing must not flip the class)", s, got, AnswerYes)
		}
	}

	// The uncertain verdict is the sentinel the talk loop reads as a live
	// turn (CP3 step 1) — it must never be the empty string, or the loop
	// could not distinguish "no class" from "unclassified".
	if Classify("gibberish with no signal at all") == "" {
		t.Error("Classify fell through to \"\": CP4 says unplaceable input returns AnswerUncertain")
	}
}

// TestClassifyLivePickupAffirmations widens the v1 table with the shapes
// observed dropping to uncertain on a real call (2026-12-02 live check):
// answering "is this X?" with a bare pickup word is THE common yes.
func TestClassifyLivePickupAffirmations(t *testing.T) {
	cases := []struct{ in, want string }{
		{"Here.", AnswerYes},
		{"here", AnswerYes},
		{"Yeah, I'm here.", AnswerYes},
		{"Still here", AnswerYes},
		{"that's me", AnswerYes},
		{"yes but not today", AnswerNo}, // negation still precedes affirmation
	}
	for _, c := range cases {
		if got := Classify(c.in); got != c.want {
			t.Errorf("Classify(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
