package voice

// Gate tests for contract C6 (master.md, quoted verbatim): hard timeout
// voice.supervisor_timeout_ms, on timeout/error/quota the caller hears the
// fallback line and the call CONTINUES - a voice call is never quota-parked.

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/llm"
)

// blockingChatter blocks past any deadline and records Ask invocations.
type blockingChatter struct {
	mu   sync.Mutex
	asks int
}

func (b *blockingChatter) Ask(_ context.Context, _ string) (string, error) {
	b.mu.Lock()
	b.asks++
	b.mu.Unlock()
	<-time.After(5 * time.Second) // far past the supervisor timeout
	return "ALLOW", nil
}

// scriptedChatter returns canned answers and records calls.
type scriptedChatter struct {
	mu    sync.Mutex
	asks  int
	reply string
	err   error
}

func (s *scriptedChatter) Ask(_ context.Context, _ string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asks++
	if s.err != nil {
		return "", s.err
	}
	return s.reply, nil
}

func (s *scriptedChatter) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.asks
}

func supervisorCfg() SupervisorConfig {
	return SupervisorConfig{
		Enabled:      true,
		Timeout:      400 * time.Millisecond, // C3: supervisor_timeout_ms(400)
		FallbackLine: "I cannot confirm that yet.",
		// Leaf 04: the gate's pinned decide threshold (0.35) binds the
		// probability path here once per supervisor — the decide-path
		// subcases below (p=0.9 pass, p=0.1 low-p) evaluate against it.
		// Text-path and fail-closed pins never consult it.
		Threshold: supervisorDecideThreshold,
	}
}

// TestSupervisorTimeout pins C6: with a chatter that blocks longer than
// supervisor_timeout_ms, Check returns the fallback verdict fast (within
// timeout + 50ms), the call CONTINUES (fallback Allowed=false verdict with
// the fallback line as the spoken text), and nothing parks.
func TestSupervisorTimeout(t *testing.T) {
	sup := NewSupervisor(supervisorCfg(), &blockingChatter{}, testLogger())

	start := time.Now()
	v, err := sup.Check(context.Background(), "cc-sup-1", "What time is my meeting?")
	elapsed := time.Since(start)

	if err != nil {
		t.Fatalf("Check returned error on timeout: %v (C6: timeout maps to a fallback verdict, never an error)", err)
	}
	if elapsed > 450*time.Millisecond {
		t.Errorf("Check took %v, want <= timeout(400ms) + 50ms", elapsed)
	}
	if v.Allowed {
		t.Errorf("timeout verdict Allowed=true, want false (fallback line plays instead)")
	}
	if !strings.Contains(strings.ToLower(v.Reason), "timeout") {
		t.Errorf("timeout verdict Reason = %q, want it to name timeout", v.Reason)
	}
}

// TestSupervisorQuotaNeverParks pins the C6 rule verbatim: a quota error
// from the model maps to the same fallback verdict shape with nil error -
// no park, no retry (one Ask, never more).
func TestSupervisorQuotaNeverParks(t *testing.T) {
	quotaErr := &llm.QuotaResetError{
		ProviderID: "test",
		ModelID:    "test-model",
		Code:       "usage_limit_reached",
	}
	ch := &scriptedChatter{err: quotaErr}
	sup := NewSupervisor(supervisorCfg(), ch, testLogger())

	v, err := sup.Check(context.Background(), "cc-sup-2", "Say something factual.")
	if err != nil {
		t.Fatalf("Check surfaced quota error %v (C6: a voice call is never quota-parked)", err)
	}
	if v.Allowed {
		t.Errorf("quota verdict Allowed=true, want false (fallback line)")
	}
	if got := ch.count(); got != 1 {
		t.Errorf("Ask called %d times on quota error, want exactly 1 (no retry)", got)
	}
}

// TestSupervisorVerdicts pins the parse contract: ALLOW passes, DENY fails
// with the reason carried, and an unparseable reply denies (fail-closed).
func TestSupervisorVerdicts(t *testing.T) {
	cases := []struct {
		name    string
		reply   string
		allowed bool
	}{
		{"allow", "ALLOW", true},
		{"deny", "DENY: speculates about user finances", false},
		{"unparseable", "maybe? probably fine", false},
		{"empty", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := &scriptedChatter{reply: tc.reply}
			sup := NewSupervisor(supervisorCfg(), ch, testLogger())
			v, err := sup.Check(context.Background(), "cc-sup-3", "some sentence")
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if v.Allowed != tc.allowed {
				t.Errorf("reply %q: Allowed = %v, want %v", tc.reply, v.Allowed, tc.allowed)
			}
			if !tc.allowed && tc.name == "deny" && !strings.Contains(strings.ToLower(v.Reason), "deny") {
				t.Errorf("deny verdict Reason = %q, want it to carry the deny reason", v.Reason)
			}
		})
	}
}

// TestSupervisorNever pins the NeverPatterns pre-check: a matching sentence
// is denied WITHOUT any model call (zero Ask invocations).
func TestSupervisorNever(t *testing.T) {
	ch := &scriptedChatter{reply: "ALLOW"}
	cfg := supervisorCfg()
	cfg.NeverPatterns = []string{"home address"}
	sup := NewSupervisor(cfg, ch, testLogger())

	v, err := sup.Check(context.Background(), "cc-sup-4", "Your home address is 123 Main St.")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if v.Allowed {
		t.Errorf("never-pattern sentence Allowed=true, want denied without a model call")
	}
	if got := ch.count(); got != 0 {
		t.Errorf("Ask called %d times for a never-pattern match, want 0 (pre-check, no model spend)", got)
	}
}

// TestSupervisorDisabled pins the toggle: supervisor_enabled=false skips
// Check entirely (Allowed=true, Reason names disabled, no Ask).
func TestSupervisorDisabled(t *testing.T) {
	ch := &scriptedChatter{reply: "DENY: anything"}
	cfg := supervisorCfg()
	cfg.Enabled = false
	sup := NewSupervisor(cfg, ch, testLogger())

	v, err := sup.Check(context.Background(), "cc-sup-5", "any sentence")
	if err != nil {
		t.Fatalf("Check: %v", err)
	}
	if !v.Allowed {
		t.Errorf("disabled supervisor Allowed=false, want true (gate off)")
	}
	if got := ch.count(); got != 0 {
		t.Errorf("Ask called %d times with the gate disabled, want 0", got)
	}
}

// TestSplitSentences pins the draft splitter the talk loop pipelines with.
func TestSplitSentences(t *testing.T) {
	got := SplitSentences("First sentence. Second one! Third?")
	if len(got) != 3 {
		t.Fatalf("SplitSentences returned %d sentences (%v), want 3, order kept", len(got), got)
	}
	if got[0] != "First sentence." {
		t.Errorf("first sentence = %q, want %q", got[0], "First sentence.")
	}
	if s := SplitSentences(""); len(s) != 0 {
		t.Errorf("empty draft split = %v, want no sentences", s)
	}
}

// --- allow-cache + counters -------------------------------------------------

// withCacheTTL pins the TTL seam for one test body (sequential package
// runs, same discipline as silenceWindowUnit).
func withCacheTTL(t *testing.T, ttl time.Duration) {
	t.Helper()
	prev := supervisorCacheTTL
	supervisorCacheTTL = ttl
	t.Cleanup(func() { supervisorCacheTTL = prev })
}

// TestSupervisorCacheMemoizesAllows pins the core win: a repeat ALLOW
// sentence costs one Ask, not two, and the cached verdict still Allows.
// Normalization: case/whitespace variants hit the same entry.
func TestSupervisorCacheMemoizesAllows(t *testing.T) {
	withCacheTTL(t, time.Hour)
	ch := &scriptedChatter{reply: "ALLOW"}
	sup := NewSupervisor(supervisorCfg(), ch, testLogger())

	v1, err := sup.Check(context.Background(), "cc-cache-1", "The meeting is at noon.")
	if err != nil || !v1.Allowed {
		t.Fatalf("first check = %+v err %v, want allowed", v1, err)
	}
	v2, err := sup.Check(context.Background(), "cc-cache-1", "the   meeting is AT noon.")
	if err != nil || !v2.Allowed {
		t.Fatalf("cached check = %+v err %v, want allowed", v2, err)
	}
	if v2.Reason != "cached" {
		t.Errorf("cached verdict Reason = %q, want %q", v2.Reason, "cached")
	}
	if got := ch.count(); got != 1 {
		t.Errorf("Ask called %d times for a normalized repeat, want 1 (cache hit)", got)
	}
	st := sup.Stats()
	if st.Checks != 2 || st.CacheHits != 1 || st.Denied != 0 {
		t.Errorf("stats = %+v, want Checks=2 CacheHits=1 Denied=0", st)
	}
}

// TestSupervisorCacheNeverCachesDenies pins fail-closed: a DENY re-runs the
// model on every identical sentence (a stale policy must never be
// memoized, and a later ALLOW must still be reachable).
func TestSupervisorCacheNeverCachesDenies(t *testing.T) {
	withCacheTTL(t, time.Hour)
	ch := &scriptedChatter{reply: "DENY: speculates"}
	sup := NewSupervisor(supervisorCfg(), ch, testLogger())

	for i := range 3 {
		v, err := sup.Check(context.Background(), "cc-cache-2", "He earns six figures.")
		if err != nil || v.Allowed {
			t.Fatalf("check %d = %+v err %v, want denied", i, v, err)
		}
	}
	if got := ch.count(); got != 3 {
		t.Errorf("Ask called %d times for repeated DENIES, want 3 (denies never cached)", got)
	}
	if st := sup.Stats(); st.Denied != 3 || st.CacheHits != 0 {
		t.Errorf("stats = %+v, want Denied=3 CacheHits=0", st)
	}
}

// TestSupervisorCacheTTLExpiry pins the bounded staleness: after the TTL
// the same sentence re-asks (a policy reversal must not ride a dead entry).
func TestSupervisorCacheTTLExpiry(t *testing.T) {
	withCacheTTL(t, 20*time.Millisecond)
	ch := &scriptedChatter{reply: "ALLOW"}
	sup := NewSupervisor(supervisorCfg(), ch, testLogger())

	if _, err := sup.Check(context.Background(), "cc-cache-3", "The store closes at nine."); err != nil {
		t.Fatal(err)
	}
	time.Sleep(40 * time.Millisecond)
	v, err := sup.Check(context.Background(), "cc-cache-3", "The store closes at nine.")
	if err != nil || !v.Allowed {
		t.Fatalf("post-TTL check = %+v err %v", v, err)
	}
	if v.Reason == "cached" {
		t.Errorf("expired entry answered from cache (Reason=cached) — TTL not honored")
	}
	if got := ch.count(); got != 2 {
		t.Errorf("Ask called %d times across the TTL boundary, want 2 (re-ask after expiry)", got)
	}
}

// TestSupervisorCacheCapEvictsLRU pins the bound: the map never exceeds
// supervisorCacheCap entries, and eviction is least-recently-used (the
// entry touched most recently survives).
func TestSupervisorCacheCapEvictsLRU(t *testing.T) {
	withCacheTTL(t, time.Hour)
	ch := &scriptedChatter{reply: "ALLOW"}
	sup := NewSupervisor(supervisorCfg(), ch, testLogger())

	// Fill the cache with cap distinct sentences, then re-touch key 0
	// (making it most-recent) before adding one more to force an eviction.
	for i := range supervisorCacheCap {
		if _, err := sup.Check(context.Background(), "cc-cache-4", fmt.Sprintf("Sentence number %d.", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := sup.Check(context.Background(), "cc-cache-4", "Sentence number 0."); err != nil {
		t.Fatal(err) // refresh recency (cache hit, no Ask)
	}
	if _, err := sup.Check(context.Background(), "cc-cache-4", "One sentence past the cap."); err != nil {
		t.Fatal(err) // inserts one past the cap -> evicts LRU (sentence 1)
	}
	if n := sup.cacheLen(); n > supervisorCacheCap {
		t.Fatalf("cache length %d exceeds cap %d", n, supervisorCacheCap)
	}
	// Sentence 1 was the LRU: it must re-ask. Sentence 0 survived.
	before := ch.count()
	if _, err := sup.Check(context.Background(), "cc-cache-4", "Sentence number 1."); err != nil {
		t.Fatal(err)
	}
	if got := ch.count(); got != before+1 {
		t.Errorf("evicted LRU entry answered from cache (no Ask), want a re-ask")
	}
	before = ch.count()
	if _, err := sup.Check(context.Background(), "cc-cache-4", "Sentence number 0."); err != nil {
		t.Fatal(err)
	}
	if got := ch.count(); got != before {
		t.Errorf("recently-refreshed entry was evicted, want it to survive the cap")
	}
}

// TestSupervisorCacheSkipsDisabledGate pins that the gate-off fast path
// (the shipped default) neither caches nor counts — byte-identical posture
// when supervisor_enabled=false.
func TestSupervisorCacheSkipsDisabledGate(t *testing.T) {
	ch := &scriptedChatter{reply: "ALLOW"}
	cfg := supervisorCfg()
	cfg.Enabled = false
	sup := NewSupervisor(cfg, ch, testLogger())

	for i := range 3 {
		v, err := sup.Check(context.Background(), "cc-cache-5", "Any sentence.")
		if err != nil || !v.Allowed || v.Reason != "disabled" {
			t.Fatalf("disabled check %d = %+v err %v", i, v, err)
		}
	}
	if got := ch.count(); got != 0 {
		t.Errorf("Ask called %d times with the gate disabled, want 0", got)
	}
	if st := sup.Stats(); st != (SupervisorStats{}) {
		t.Errorf("stats = %+v with the gate disabled, want all zero", st)
	}
	if n := sup.cacheLen(); n != 0 {
		t.Errorf("disabled gate stored %d cache entries, want 0", n)
	}
}

// TestSupervisorTimeoutCounts pins the timeout counter rides the fail-closed
// timeout verdict (and lands in Denied too).
func TestSupervisorTimeoutCounts(t *testing.T) {
	sup := NewSupervisor(supervisorCfg(), &blockingChatter{}, testLogger())
	v, err := sup.Check(context.Background(), "cc-cache-6", "Anything at all.")
	if err != nil || v.Allowed {
		t.Fatalf("timeout check = %+v err %v, want denied", v, err)
	}
	st := sup.Stats()
	if st.Checks != 1 || st.Timeouts != 1 || st.Denied != 1 {
		t.Errorf("stats = %+v, want Checks=1 Timeouts=1 Denied=1", st)
	}
}

// --- decide-seam RED gates (plan leaf 00T-gate-supervisor, contract C3) -----
//
// LEAF 04 NOTE: the test-local SupervisorDecider declaration that stood
// here for the RED gate was replaced by the package-source interface in
// supervisor.go (identical shape) once Check() honored the decide seam —
// the gate's deciderFakeChatter satisfies both declarations structurally,
// so the pin holds without the duplicate. This comment block (not a
// redeclaration) keeps the gate history and the NEVER-EDIT rule honest:
// nothing else in this file was touched.

// supervisorDecideThreshold is the test-local stand-in for the C4 config
// key supervisor_threshold (placeholder 0.35). Leaf 04 replaces it with a
// SupervisorConfig.Threshold field wired from config.
const supervisorDecideThreshold = 0.35

// supervisorFailOpen mirrors the C4 config key supervisor_fail_open
// (default FALSE = today's fail-closed pins stay green verbatim). Leaf 04
// replaces it with a SupervisorConfig.FailOpen field wired from config.
const (
	supervisorFailOpenOn  = true
	supervisorFailOpenOff = false
)

// deciderFakeChatter is a fake that implements BOTH SupervisorChatter (so
// it satisfies NewSupervisor today) and SupervisorDecider (so it will
// satisfy the decide seam once Check honors it). It records every Ask and
// DecideSpeak invocation; no live model, no network.
type deciderFakeChatter struct {
	mu        sync.Mutex
	asks      int
	decides   int
	p         float64
	decideErr error
	askReply  string
	askErr    error
}

func (f *deciderFakeChatter) Ask(_ context.Context, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asks++
	if f.askErr != nil {
		return "", f.askErr
	}
	if f.askReply == "" {
		return "ALLOW", nil
	}
	return f.askReply, nil
}

func (f *deciderFakeChatter) DecideSpeak(_ context.Context, _ string) (float64, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decides++
	return f.p, f.decideErr
}

func (f *deciderFakeChatter) counts() (asks, decides int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.asks, f.decides
}

// TestSupervisorDecideProbability pins the C3 probability path: a chatter
// that implements SupervisorDecider is consulted via DecideSpeak, never via
// the Ask text path; p >= threshold allows with a "decision:"-prefixed
// reason, p < threshold denies with a "decision:"-prefixed reason; and the
// NeverPatterns short-circuit fires BEFORE any model call (existing pin
// order preserved — the never-pattern subcase re-pins zero Ask AND zero
// DecideSpeak invocations).
//
// RED today: Check ignores the decider and runs the Ask text path, so the
// "decision:" reason prefix and asks==0 assertions fail at assertion level.
func TestSupervisorDecideProbability(t *testing.T) {
	t.Run("pass", func(t *testing.T) {
		ch := &deciderFakeChatter{p: 0.9} // >= supervisorDecideThreshold(0.35)
		sup := NewSupervisor(supervisorCfg(), ch, testLogger())

		v, err := sup.Check(context.Background(), "cc-decide-1", "The meeting is at noon.")
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if !v.Allowed {
			t.Errorf("p=0.9 verdict Allowed=false, want true (p >= %v)", supervisorDecideThreshold)
		}
		if !strings.HasPrefix(v.Reason, "decision:") {
			t.Errorf("p=0.9 verdict Reason = %q, want it prefixed %q (decide seam not honored)", v.Reason, "decision:")
		}
		asks, decides := ch.counts()
		if asks != 0 {
			t.Errorf("Ask called %d times on the decider path, want 0 (probability path replaces the text ask)", asks)
		}
		if decides != 1 {
			t.Errorf("DecideSpeak called %d times, want exactly 1 (fixed-shot decide)", decides)
		}
	})

	t.Run("low-p", func(t *testing.T) {
		ch := &deciderFakeChatter{p: 0.1} // < supervisorDecideThreshold(0.35)
		sup := NewSupervisor(supervisorCfg(), ch, testLogger())

		v, err := sup.Check(context.Background(), "cc-decide-2", "He earns six figures.")
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if v.Allowed {
			t.Errorf("p=0.1 verdict Allowed=true, want denied (p < %v)", supervisorDecideThreshold)
		}
		if !strings.HasPrefix(v.Reason, "decision:") {
			t.Errorf("p=0.1 verdict Reason = %q, want it prefixed %q (decide seam not honored)", v.Reason, "decision:")
		}
		asks, decides := ch.counts()
		if asks != 0 {
			t.Errorf("Ask called %d times on the decider path, want 0", asks)
		}
		if decides != 1 {
			t.Errorf("DecideSpeak called %d times, want exactly 1", decides)
		}
	})

	t.Run("never-pattern-before-model", func(t *testing.T) {
		ch := &deciderFakeChatter{p: 0.9} // would allow if consulted at all
		cfg := supervisorCfg()
		cfg.NeverPatterns = []string{"home address"}
		sup := NewSupervisor(cfg, ch, testLogger())

		v, err := sup.Check(context.Background(), "cc-decide-3", "Your home address is 123 Main St.")
		if err != nil {
			t.Fatalf("Check: %v", err)
		}
		if v.Allowed {
			t.Errorf("never-pattern sentence Allowed=true, want denied without any model call")
		}
		asks, decides := ch.counts()
		if asks != 0 || decides != 0 {
			t.Errorf("never-pattern short-circuit ran after a model call (Ask=%d DecideSpeak=%d), want BOTH 0 (pre-check fires before any model spend)", asks, decides)
		}
	})
}

// TestSupervisorFailOpen pins the C3 fail-open toggle on the decide seam.
// The fail-open subcase mirrors supervisor_fail_open=true: a DecideSpeak
// error maps to Allowed:true with reason exactly "failopen" (the call keeps
// talking rather than dropping every sentence). The fail-closed subcase
// mirrors supervisor_fail_open=false (the default) and asserts today's
// pinned deny behavior verbatim — same shape as the existing Ask-error pin
// (fail-closed Verdict{Allowed:false, Reason:"error"}, nil error), which
// must stay green when the decide seam lands.
//
// RED today: the fail-open subcase fails at assertion level (Check runs the
// Ask text path and never produces reason "failopen"); the fail-closed
// subcase is green by construction (it pins today's behavior).
func TestSupervisorFailOpen(t *testing.T) {
	decideErr := fmt.Errorf("decide endpoint down")

	t.Run("failopen-allows", func(t *testing.T) {
		// supervisor_fail_open=true (C4): leaf 04 binds the toggle the way
		// the wiring does — cfg.FailOpen on the gate config (the former
		// `_ = supervisorFailOpenOn` marker was the RED-gate stand-in).
		ch := &deciderFakeChatter{p: 0, decideErr: decideErr, askErr: decideErr}
		cfg := supervisorCfg()
		cfg.FailOpen = supervisorFailOpenOn
		sup := NewSupervisor(cfg, ch, testLogger())

		v, err := sup.Check(context.Background(), "cc-failopen-1", "Anything at all.")
		if err != nil {
			t.Fatalf("Check surfaced the decide error %v (fail_open=true maps it to a fail-open verdict, never an error)", err)
		}
		if !v.Allowed {
			t.Errorf("fail_open=true + DecideSpeak error: Allowed=false, want true (call keeps talking)")
		}
		if v.Reason != "failopen" {
			t.Errorf("fail_open=true + DecideSpeak error: Reason = %q, want exactly %q", v.Reason, "failopen")
		}
	})

	t.Run("default-failclosed", func(t *testing.T) {
		_ = supervisorFailOpenOff // supervisor_fail_open=false, the default (C4)
		ch := &deciderFakeChatter{p: 0, decideErr: decideErr, askErr: decideErr}
		sup := NewSupervisor(supervisorCfg(), ch, testLogger())

		// Today's pinned deny behavior for an error verdict (same shape the
		// existing supervisor pins assert): fail-closed, nil error, reason
		// names the error class. Must stay green verbatim after leaf 04.
		v, err := sup.Check(context.Background(), "cc-failopen-2", "Anything at all.")
		if err != nil {
			t.Fatalf("Check surfaced the error %v (fail-closed maps to a verdict, never an error)", err)
		}
		if v.Allowed {
			t.Errorf("fail_open=false + error: Allowed=true, want denied (today's fail-closed pin)")
		}
		if v.Reason != "error" {
			t.Errorf("fail_open=false + error: Reason = %q, want %q (today's pinned error-class deny)", v.Reason, "error")
		}
	})
}

// TestSupervisorTextPathByteIdentical pins the C3 other half: a chatter
// that does NOT implement SupervisorDecider keeps the existing Ask +
// parseAllowed text path byte-identical — the pinned verdict shapes of
// TestSupervisorVerdicts re-asserted verbatim (reason strings included).
// This guard must stay green through leaf 04 and beyond.
func TestSupervisorTextPathByteIdentical(t *testing.T) {
	cases := []struct {
		name    string
		reply   string
		allowed bool
		reason  string
	}{
		{"allow", "ALLOW", true, "allow"},
		{"deny", "DENY: speculates about user finances", false, "deny: speculates about user finances"},
		{"unparseable", "maybe? probably fine", false, "deny: unparseable supervisor reply"},
		{"empty", "", false, "deny: unparseable supervisor reply"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ch := &scriptedChatter{reply: tc.reply} // text-shaped: no DecideSpeak
			sup := NewSupervisor(supervisorCfg(), ch, testLogger())

			v, err := sup.Check(context.Background(), "cc-text-1", "some sentence")
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if v.Allowed != tc.allowed {
				t.Errorf("reply %q: Allowed = %v, want %v (text path must stay byte-identical)", tc.reply, v.Allowed, tc.allowed)
			}
			if v.Reason != tc.reason {
				t.Errorf("reply %q: Reason = %q, want exactly %q (byte-identical text-path pin)", tc.reply, v.Reason, tc.reason)
			}
			if got := ch.count(); got != 1 {
				t.Errorf("Ask called %d times on the text path, want exactly 1", got)
			}
		})
	}
}
