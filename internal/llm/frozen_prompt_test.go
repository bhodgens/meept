//go:build !js

package llm

import "testing"

// TestWithFrozenPromptStampsField pins the C2 option's contract: the option
// stamps chatOptions.frozenPrompt (the field processMessages' bypass keys
// on). Cross-package pins assert the dispatch BEHAVIOR; this one asserts the
// stamp itself (the field is unexported, so the introspection lives here).
func TestWithFrozenPromptStampsField(t *testing.T) {
	if WithFrozenPrompt(true) == nil || WithFrozenPrompt(false) == nil {
		t.Fatal("WithFrozenPrompt returned nil ChatOption")
	}
	o := &chatOptions{}
	WithFrozenPrompt(true)(o)
	if !o.frozenPrompt {
		t.Fatal("WithFrozenPrompt(true) did not stamp frozenPrompt")
	}
	o2 := &chatOptions{}
	WithFrozenPrompt(false)(o2)
	if o2.frozenPrompt {
		t.Fatal("WithFrozenPrompt(false) must leave frozenPrompt false (default)")
	}
	o3 := &chatOptions{}
	if o3.frozenPrompt {
		t.Fatal("chatOptions.frozenPrompt must default false")
	}
}
