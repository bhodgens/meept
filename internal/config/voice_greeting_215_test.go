package config

// Issue #215: the shipped greeting default must carry no words a caller
// would reuse as an answer. The child's echo window records every say
// frame's text, so a greeting containing the affirmative vocabulary
// ("Hello, I'm here. What can I do for you?") made the guard fuzzy-match
// and drop the caller's "Yeah, I'm here." — the exact input the opening
// branch (plan 20261130-voice-opening-prewarm) waits for. Measured:
// ContainsRatio("yeah here", old greeting) = 0.625 >= the 0.6 echo
// threshold; against the new default the same final scores 0 (below the
// provenance floor alone).

import (
	"strings"
	"testing"
)

// answerVocabulary215 are the tokens an affirmative/negative answer is
// commonly built from — a greeting may not contain them as WORDS.
var answerVocabulary215 = []string{
	"here", "yes", "no", "yeah", "yep", "correct", "speaking",
	"present", "sure", "right",
}

func TestDefaultVoiceGreetingCollisionFree(t *testing.T) {
	if DefaultConfig().Voice.GreetingLine != DefaultVoiceGreeting {
		t.Fatalf("DefaultConfig greeting = %q, want DefaultVoiceGreeting %q",
			DefaultConfig().Voice.GreetingLine, DefaultVoiceGreeting)
	}
	if DefaultVoiceGreeting == "" {
		t.Fatal("DefaultVoiceGreeting empty: the greeting would rule to filler[0] and the reword pin is vacuous")
	}
	lower := strings.ToLower(DefaultVoiceGreeting)
	for _, tok := range strings.FieldsFunc(lower, func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	}) {
		for _, bad := range answerVocabulary215 {
			if tok == bad {
				t.Errorf("shipped greeting %q reuses answer vocabulary %q (issue #215 collision class)",
					DefaultVoiceGreeting, bad)
			}
		}
	}
}

// TestMeeptTemplate_GreetingMatchesDefault keeps the shipped template and
// the Go default honest to each other (the LoadJSON5-over-defaults shape
// of the sibling template pins): a template that still ships "" would
// silently rule the greeting to filler[0] on every synced home,
// reintroducing the #215 collision through the filler line.
func TestMeeptTemplate_GreetingMatchesDefault(t *testing.T) {
	c := DefaultConfig()
	if err := LoadJSON5("../../config/meept.json5", c); err != nil {
		t.Fatalf("template meept.json5 failed to parse: %v", err)
	}
	if c.Voice.GreetingLine != DefaultVoiceGreeting {
		t.Errorf("template greeting = %q, want the Go default %q",
			c.Voice.GreetingLine, DefaultVoiceGreeting)
	}
}
