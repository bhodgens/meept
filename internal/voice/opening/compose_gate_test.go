//go:build opening_pending

package opening

// Unit-test gate T6 for plan tree 20261130-voice-opening-prewarm
// (master.md Contract CP5, Test Gate rows F9). TESTS ONLY: leaf
// 05-compose.md lands this package's implementation. The build tag is
// lifted by that leaf; this file is never edited afterwards.
//
// Contract pins exercised here:
//
//	CP5  Input{EmployeeID, Persona, Goal, Caller, Variants, MaxChars} and
//	     Caller{Name, Known, LastCallSummary}.
//	CP5  LLMComposer{Chatter llm.Chatter} performs ONE non-streaming
//	     completion per Compose. The leaf note is explicit: a two-call
//	     composer doubles cost silently and nothing else catches it, so
//	     the call count is asserted, not inferred.
//	CP5  Variants is capped at 5 by the caller; MaxChars caps each line
//	     (0 -> 160) at a WORD boundary.
//	CP5  NormalizeLine is applied ONCE inside the composer: the returned
//	     text is already normalized (idempotent), so the render path and
//	     the say path hash the same bytes through clipstore.ClipKey — a
//	     normalize mismatch is a permanent cache miss.
//
// Ambiguities reported in the completion report:
//  1. CP5 does not pin the completion -> []string encoding. This gate
//     assumes newline-separated lines (the natural rendering of []string)
//     and keeps every other assertion encoding-agnostic.
//  2. "tools OFF" is not observable through llm.Chatter: ChatOption is
//     func(*chatOptions) over an unexported type, so a fake cannot read
//     the tools list. The gate pins the observable half (exactly one
//     non-streaming completion per Compose) and names the gap.

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/bhodgens/meept/internal/llm"
)

// composeGateChatter is a fake llm.Chatter: it counts completions, records
// the messages it saw, and returns the canned lines joined with newlines.
type composeGateChatter struct {
	mu       sync.Mutex
	calls    int
	progress int
	prompts  []string
	lines    []string
	err      error
}

func (c *composeGateChatter) reply() (string, error) {
	if c.err != nil {
		return "", c.err
	}
	return strings.Join(c.lines, "\n"), nil
}

func (c *composeGateChatter) record(msgs []llm.ChatMessage) []string {
	out := make([]string, 0, len(msgs))
	for _, m := range msgs {
		out = append(out, m.Content)
	}
	return out
}

func (c *composeGateChatter) Chat(_ context.Context, msgs []llm.ChatMessage, _ ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	c.calls++
	c.prompts = c.record(msgs)
	c.mu.Unlock()
	text, err := c.reply()
	if err != nil {
		return nil, err
	}
	return &llm.Response{Content: text}, nil
}

func (c *composeGateChatter) ChatWithProgress(ctx context.Context, msgs []llm.ChatMessage, progress llm.ProgressCallback,
	opts ...llm.ChatOption) (*llm.Response, error) {
	c.mu.Lock()
	c.progress++
	c.mu.Unlock()
	return c.Chat(ctx, msgs, opts...)
}

func (c *composeGateChatter) Config() *llm.ModelConfig { return nil }

func (c *composeGateChatter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

func (c *composeGateChatter) sawProgress() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.progress
}

// composeGateInput is a fully-populated CP5 Input.
func composeGateInput() Input {
	return Input{
		EmployeeID: "emp-1",
		Persona:    "Ava, a calm dispatcher for Acme Plumbing.",
		Goal:       "confirm the caller's identity and book a visit",
		Caller:     Caller{Name: "Dana", Known: true, LastCallSummary: "asked about a leaking boiler"},
		Variants:   3,
		MaxChars:   160,
	}
}

// TestComposeVariants pins F9/CP5: the variant count is capped at 5 and is
// never padded past what the model returned.
func TestComposeVariants(t *testing.T) {
	nine := []string{
		"Hi Dana, Ava at Acme.",
		"Thanks for calling Acme.",
		"Dana, it's Ava.",
		"Acme Plumbing, this is Ava.",
		"Hello, you've reached Ava.",
		"Hi there, Ava speaking.",
		"Acme, Ava here.",
		"Dana? Ava from Acme.",
		"Good morning, this is Ava.",
	}
	fake := &composeGateChatter{lines: nine}
	c := &LLMComposer{Chatter: fake}

	in := composeGateInput()
	in.Variants = 9
	got, err := c.Compose(context.Background(), in)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if len(got) > 5 {
		t.Errorf("compose returned %d variants, want <= 5 (CP5: capped at 5)", len(got))
	}
	if len(got) == 0 {
		t.Fatal("compose returned no variants")
	}

	// A single variant is not padded.
	one := &composeGateChatter{lines: nine}
	c1 := &LLMComposer{Chatter: one}
	in1 := composeGateInput()
	in1.Variants = 1
	got1, err := c1.Compose(context.Background(), in1)
	if err != nil {
		t.Fatalf("compose one: %v", err)
	}
	if len(got1) != 1 {
		t.Errorf("Variants=1 returned %d lines, want exactly 1", len(got1))
	}

	// Zero variants falls back to a usable default rather than zero lines.
	zero := &composeGateChatter{lines: nine}
	cz := &LLMComposer{Chatter: zero}
	inz := composeGateInput()
	inz.Variants = 0
	gotz, err := cz.Compose(context.Background(), inz)
	if err != nil {
		t.Fatalf("compose zero variants: %v", err)
	}
	if len(gotz) == 0 || len(gotz) > 5 {
		t.Errorf("Variants=0 returned %d lines, want 1..5 (CP5: default 3, cap 5)", len(gotz))
	}
}

// TestComposeMaxChars pins F9/CP5: MaxChars truncates at a WORD boundary,
// and 0 means the 160-character default.
func TestComposeMaxChars(t *testing.T) {
	fake := &composeGateChatter{lines: []string{"alpha beta gamma delta"}}
	c := &LLMComposer{Chatter: fake}

	in := composeGateInput()
	in.Variants = 1
	in.MaxChars = 12
	got, err := c.Compose(context.Background(), in)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("compose returned %d lines, want 1", len(got))
	}
	line := got[0]
	if len([]rune(line)) > 12 {
		t.Errorf("line %q is %d chars, want <= 12 (CP5 MaxChars)", line, len([]rune(line)))
	}
	if line != "alpha beta" {
		t.Errorf("truncation = %q, want \"alpha beta\" (CP5: cut at a word boundary, not mid-word)", line)
	}
	if strings.HasSuffix(line, " ") {
		t.Errorf("truncated line kept a trailing space: %q", line)
	}
	if !strings.HasPrefix("alpha beta gamma delta", line) {
		t.Errorf("truncated line %q is not a prefix of the source line", line)
	}

	// 0 -> the 160-char default.
	long := strings.TrimSpace(strings.Repeat("word ", 60)) // 299 chars
	fakeLong := &composeGateChatter{lines: []string{long}}
	cl := &LLMComposer{Chatter: fakeLong}
	inl := composeGateInput()
	inl.Variants = 1
	inl.MaxChars = 0
	gotl, err := cl.Compose(context.Background(), inl)
	if err != nil {
		t.Fatalf("compose default cap: %v", err)
	}
	if len(gotl) != 1 {
		t.Fatalf("compose default cap returned %d lines, want 1", len(gotl))
	}
	if n := len([]rune(gotl[0])); n > 160 {
		t.Errorf("MaxChars 0 produced a %d-char line, want <= 160 (CP5: 0 -> 160)", n)
	}
}

// TestNormalizeLineStable pins F9/CP5: NormalizeLine is idempotent, and the
// composer returns text that is ALREADY normalized so the render path and
// the say path hash identical bytes.
func TestNormalizeLineStable(t *testing.T) {
	inputs := []string{
		"  Hi Dana, Ava at Acme.  ",
		"Hi   Dana,\tAva at Acme.",
		"Hi Dana, Ava at Acme.\n",
		"",
		"   ",
		"Dana, it's   Ava.",
	}
	for _, s := range inputs {
		once := NormalizeLine(s)
		twice := NormalizeLine(once)
		if once != twice {
			t.Errorf("NormalizeLine not idempotent for %q: %q -> %q", s, once, twice)
		}
		if once != strings.TrimSpace(once) {
			t.Errorf("NormalizeLine left surrounding whitespace on %q: %q", s, once)
		}
	}

	// The composer's output is normalized once (CP5: inside the composer).
	fake := &composeGateChatter{lines: []string{"  Hi   Dana, Ava at Acme.  "}}
	c := &LLMComposer{Chatter: fake}
	in := composeGateInput()
	in.Variants = 1
	got, err := c.Compose(context.Background(), in)
	if err != nil {
		t.Fatalf("compose: %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("compose returned %d lines, want 1", len(got))
	}
	if got[0] != NormalizeLine(got[0]) {
		t.Errorf("compose returned un-normalized text %q: ClipKey would hash different bytes than the render path", got[0])
	}
	if strings.Contains(got[0], "  ") {
		t.Errorf("compose kept a double space: %q (CP5: normalize once, before render and say)", got[0])
	}
}

// TestComposerNoTools pins F9/CP5's cost contract: exactly ONE completion
// per Compose, non-streaming.
func TestComposerNoTools(t *testing.T) {
	fake := &composeGateChatter{lines: []string{"Hi Dana, Ava at Acme."}}
	c := &LLMComposer{Chatter: fake}

	in := composeGateInput()
	in.Variants = 3
	if _, err := c.Compose(context.Background(), in); err != nil {
		t.Fatalf("compose: %v", err)
	}
	if n := fake.count(); n != 1 {
		t.Fatalf("Compose made %d completions, want exactly 1 (CP5: a two-call composer doubles cost silently)", n)
	}
	if n := fake.sawProgress(); n != 0 {
		t.Errorf("Compose used the streaming/progress path %d times, want 0 (CP5: non-streaming completion)", n)
	}

	// Two Compose calls are two completions — no hidden cache/short-circuit
	// that would make the count meaningless across calls.
	if _, err := c.Compose(context.Background(), in); err != nil {
		t.Fatalf("second compose: %v", err)
	}
	if n := fake.count(); n != 2 {
		t.Errorf("after two Compose calls the completion count = %d, want 2 (one per Compose)", n)
	}
}

// TestComposeErrorSurfaces pins CP5's failure posture: a Chatter error is
// returned to the caller (the dispatcher degrades to a live turn), never
// swallowed into an empty, cacheable line set.
func TestComposeErrorSurfaces(t *testing.T) {
	fake := &composeGateChatter{err: context.DeadlineExceeded}
	c := &LLMComposer{Chatter: fake}
	in := composeGateInput()
	got, err := c.Compose(context.Background(), in)
	if err == nil {
		t.Fatalf("Compose swallowed a chatter error and returned %v", got)
	}
	if len(got) != 0 {
		t.Errorf("Compose returned %d lines alongside an error, want none", len(got))
	}
}
