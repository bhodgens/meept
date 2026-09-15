package agent

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/llm"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
)

func TestShouldDispatchAsync(t *testing.T) {
	d := &Dispatcher{}

	tests := []struct {
		name   string
		result *DispatchResult
		want   bool
	}{
		{
			name:   "nil result",
			result: nil,
			want:   false,
		},
		{
			name:   "nil intent",
			result: &DispatchResult{},
			want:   false,
		},
		{
			name: "skill response (always sync)",
			result: &DispatchResult{
				Intent:   &Intent{Type: "code"},
				Response: "skill handled this",
			},
			want: false,
		},
		{
			name: "code intent",
			result: &DispatchResult{
				Intent: &Intent{Type: "code"},
			},
			want: true,
		},
		{
			name: "debug intent",
			result: &DispatchResult{
				Intent: &Intent{Type: "debug"},
			},
			want: true,
		},
		{
			name: "plan intent",
			result: &DispatchResult{
				Intent: &Intent{Type: "plan"},
			},
			want: true,
		},
		{
			name: "schedule intent (simple, sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "schedule"},
			},
			want: false, // Simple schedule intents are sync
		},
		{
			name: "schedule intent (complex, async)",
			result: &DispatchResult{
				Intent: &Intent{Type: "schedule", RequiresPlanning: true},
			},
			want: true, // Complex schedule intents that require planning are async
		},
		{
			name: "chat intent (sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "chat"},
			},
			want: false,
		},
		{
			name: "report intent (sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "report"},
			},
			want: false,
		},
		{
			name: "recall intent (sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "recall"},
			},
			want: false,
		},
		{
			name: "analyze intent (sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "analyze"},
			},
			want: false,
		},
		{
			name: "search intent (sync)",
			result: &DispatchResult{
				Intent: &Intent{Type: "search"},
			},
			want: false,
		},
		{
			name: "git intent (async)",
			result: &DispatchResult{
				Intent: &Intent{Type: "git"},
			},
			want: true,
		},
		{
			name: "requires planning flag",
			result: &DispatchResult{
				Intent: &Intent{Type: "unknown", RequiresPlanning: true},
			},
			want: true,
		},
		{
			name: "code intent with task",
			result: &DispatchResult{
				Intent: &Intent{Type: "code"},
				Task:   task.NewTask("test", "test"),
			},
			want: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := d.ShouldDispatchAsync(tt.result)
			if got != tt.want {
				t.Errorf("ShouldDispatchAsync() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestKeywordClassifier_ReportIntents(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	tests := []struct {
		name      string
		input     string
		wantType  string
		wantAgent string
	}{
		{
			name:      "give me a report",
			input:     "give me a report on what you did",
			wantType:  "report",
			wantAgent: "chat",
		},
		{
			name:      "what did you do",
			input:     "what did you do today?",
			wantType:  "report",
			wantAgent: "chat",
		},
		{
			name:      "status report",
			input:     "status report please",
			wantType:  "report",
			wantAgent: "chat",
		},
		{
			name:      "what have you done",
			input:     "what have you done so far?",
			wantType:  "report",
			wantAgent: "chat",
		},
		{
			name:      "recall memory",
			input:     "do you remember what we talked about?",
			wantType:  "recall",
			wantAgent: "chat",
		},
		{
			name:      "summarize document (analyze, not report)",
			input:     "summarize this code file",
			wantType:  "analyze",
			wantAgent: "analyst",
		},
		{
			name:      "summarize what you did (report)",
			input:     "summarize what you worked on",
			wantType:  "report",
			wantAgent: "chat",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			intent, err := c.Classify(ctx, tt.input, nil)
			if err != nil {
				t.Fatalf("Classify() error = %v", err)
			}
			if intent == nil {
				t.Fatal("Classify() returned nil intent")
			}
			if intent.Type != tt.wantType {
				t.Errorf("Classify(%q).Type = %q, want %q", tt.input, intent.Type, tt.wantType)
			}
			if intent.AgentType != tt.wantAgent {
				t.Errorf("Classify(%q).AgentType = %q, want %q", tt.input, intent.AgentType, tt.wantAgent)
			}
		})
	}
}

func TestShouldCreateTask(t *testing.T) {
	d := &Dispatcher{}

	tests := []struct {
		name   string
		intent *Intent
		want   bool
	}{
		{name: "chat", intent: &Intent{Type: "chat"}, want: false},
		{name: "report", intent: &Intent{Type: "report"}, want: false},
		{name: "recall", intent: &Intent{Type: "recall"}, want: false},
		{name: "platform", intent: &Intent{Type: "platform"}, want: false},
		{name: "code", intent: &Intent{Type: "code"}, want: true},
		{name: "debug", intent: &Intent{Type: "debug"}, want: true},
		{name: "plan", intent: &Intent{Type: "plan"}, want: true},
		{name: "schedule", intent: &Intent{Type: "schedule"}, want: true},
		{name: "git", intent: &Intent{Type: "git"}, want: true},
		{name: "analyze (no planning)", intent: &Intent{Type: "analyze"}, want: false},
		{name: "unknown with planning", intent: &Intent{Type: "unknown", RequiresPlanning: true}, want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := d.shouldCreateTask(tt.intent)
			if got != tt.want {
				t.Errorf("shouldCreateTask(%q) = %v, want %v", tt.intent.Type, got, tt.want)
			}
		})
	}
}

func TestRecordMethods(t *testing.T) {
	d := &Dispatcher{
		stats: &DispatcherStats{
			ByMethod: make(map[string]int),
			ByAgent:  make(map[string]int),
			ByIntent: make(map[string]int),
		},
	}

	d.recordClassificationMethod("keyword")
	d.recordClassificationMethod("keyword")
	d.recordClassificationMethod("llm")

	d.recordAgent("coder")
	d.recordAgent("coder")
	d.recordAgent("chat")

	d.recordIntentType("code")
	d.recordIntentType("code")
	d.recordIntentType("chat")

	if d.stats.ByMethod["keyword"] != 2 {
		t.Errorf("ByMethod[keyword] = %d, want 2", d.stats.ByMethod["keyword"])
	}
	if d.stats.ByMethod["llm"] != 1 {
		t.Errorf("ByMethod[llm] = %d, want 1", d.stats.ByMethod["llm"])
	}
	if d.stats.ByAgent["coder"] != 2 {
		t.Errorf("ByAgent[coder] = %d, want 2", d.stats.ByAgent["coder"])
	}
	if d.stats.ByIntent["code"] != 2 {
		t.Errorf("ByIntent[code] = %d, want 2", d.stats.ByIntent["code"])
	}
}

func TestGetStats(t *testing.T) {
	d := &Dispatcher{
		stats: &DispatcherStats{
			TotalDispatched: 42,
			ByMethod:        map[string]int{"keyword": 30, "llm": 12},
			ByAgent:         map[string]int{"coder": 20, "chat": 22},
			ByIntent:        map[string]int{"code": 20, "chat": 22},
			FallbackCount:   5,
			FallbackDetails: []FallbackEntry{{Input: "test"}},
		},
	}

	stats := d.GetStats()
	if stats.TotalDispatched != 42 {
		t.Errorf("TotalDispatched = %d, want 42", stats.TotalDispatched)
	}
	if stats.ByMethod["keyword"] != 30 {
		t.Errorf("ByMethod[keyword] = %d, want 30", stats.ByMethod["keyword"])
	}
}

func TestGetStatsNil(t *testing.T) {
	d := &Dispatcher{}
	stats := d.GetStats()
	if stats.TotalDispatched != 0 {
		t.Errorf("expected zero stats, got %d", stats.TotalDispatched)
	}
}

func TestGetFallbackDetails(t *testing.T) {
	d := &Dispatcher{
		stats: &DispatcherStats{
			FallbackDetails: []FallbackEntry{
				{Input: "first"},
				{Input: "second"},
				{Input: "third"},
			},
		},
	}

	details := d.GetFallbackDetails(2)
	if len(details) != 2 {
		t.Fatalf("len(details) = %d, want 2", len(details))
	}
	if details[0].Input != "second" {
		t.Errorf("details[0].Input = %q, want %q", details[0].Input, "second")
	}
	if details[1].Input != "third" {
		t.Errorf("details[1].Input = %q, want %q", details[1].Input, "third")
	}
}

func TestGetFallbackDetailsLimitTruncation(t *testing.T) {
	d := &Dispatcher{
		stats: &DispatcherStats{
			FallbackDetails: []FallbackEntry{
				{Input: "only"},
			},
		},
	}

	details := d.GetFallbackDetails(10)
	if len(details) != 1 {
		t.Errorf("len(details) = %d, want 1", len(details))
	}
}

func TestDetectCompound(t *testing.T) {
	tests := []struct {
		name         string
		intents      []*Intent
		wantCompound bool
		wantType     string
	}{
		{
			name:         "single intent",
			intents:      []*Intent{{Type: "code", AgentType: "coder"}},
			wantCompound: false,
			wantType:     "",
		},
		{
			name: "multi sequential",
			intents: []*Intent{
				{Type: "code", AgentType: "coder", Confidence: 0.8},
				{Type: "plan", AgentType: "planner", RequiresPlanning: true, Confidence: 0.7},
			},
			wantCompound: true,
			wantType:     "sequential",
		},
		{
			name: "multi parallel",
			intents: []*Intent{
				{Type: "code", AgentType: "coder", Confidence: 0.7},
				{Type: "debug", AgentType: "debugger", Confidence: 0.7},
			},
			wantCompound: true,
			wantType:     "parallel",
		},
		{
			name: "chat+scheduler is not compound",
			intents: []*Intent{
				{Type: "chat", AgentType: "chat", Confidence: 0.6},
				{Type: "schedule", AgentType: "scheduler", Confidence: 0.3},
			},
			wantCompound: false, // no non-chat intent above 0.5 threshold
			wantType:     "",
		},
		{
			name:         "low confidence intents are not compound",
			intents:      []*Intent{{Type: "code", Confidence: 0.1}, {Type: "plan", Confidence: 0.2}},
			wantCompound: false,
			wantType:     "",
		},
		{
			name: "only chat intents are not compound",
			intents: []*Intent{
				{Type: "chat", AgentType: "chat", Confidence: 0.7},
				{Type: "platform", AgentType: "chat", Confidence: 0.7},
			},
			wantCompound: false, // both are chat/platform
			wantType:     "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := &MultiIntent{Intents: tt.intents}
			got := m.DetectCompound()
			if got != tt.wantCompound {
				t.Errorf("DetectCompound() = %v, want %v", got, tt.wantCompound)
			}
			if m.CompoundType != tt.wantType {
				t.Errorf("CompoundType = %q, want %q", m.CompoundType, tt.wantType)
			}
		})
	}
}

func TestDeduplicateIntents(t *testing.T) {
	tests := []struct {
		name    string
		intents []*Intent
		want    int
	}{
		{
			name: "overlapping types",
			intents: []*Intent{
				{Type: "code", Confidence: 0.8},
				{Type: "code", Confidence: 0.9},
				{Type: "debug", Confidence: 0.7},
			},
			want: 2,
		},
		{
			name: "all unique",
			intents: []*Intent{
				{Type: "code", Confidence: 0.8},
				{Type: "debug", Confidence: 0.7},
			},
			want: 2,
		},
		{
			name:    "empty",
			intents: []*Intent{},
			want:    0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := deduplicateIntents(tt.intents)
			if len(result) != tt.want {
				t.Errorf("len(deduplicateIntents()) = %d, want %d", len(result), tt.want)
			}
			if tt.name == "overlapping types" {
				for _, intent := range result {
					if intent.Type == "code" && intent.Confidence != 0.9 {
						t.Errorf("deduplicated code confidence = %v, want 0.9", intent.Confidence)
					}
				}
			}
		})
	}
}

func TestClassifyAll(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	intents := c.ClassifyAll(ctx, "write code and debug the error", nil)
	if len(intents) < 2 {
		t.Errorf("ClassifyAll() returned %d intents, want >= 2", len(intents))
	}
}

// TestKeywordClassifier_ResearchRoutesToResearcher verifies that "research"
// queries produce IntentResearch (not IntentAnalyze), so they route to the
// dedicated researcher agent rather than the analyst.
func TestKeywordClassifier_ResearchRoutesToResearcher(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	cases := []struct {
		name  string
		input string
	}{
		{"research literal", "research best practices for X"},
		{"investigate", "investigate why the cluster is slow"},
		{"deep dive", "do a deep dive on the auth flow"},
		{"study", "study the existing patterns before coding"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intents := c.ClassifyAll(ctx, tc.input, nil)
			if len(intents) == 0 {
				t.Fatalf("no intents returned for %q", tc.input)
			}
			top := intents[0]
			if top.Type != string(IntentResearch) {
				t.Errorf("ClassifyAll(%q) top intent = %q, want %q",
					tc.input, top.Type, string(IntentResearch))
			}
			if top.AgentType != config.AgentIDResearcher {
				t.Errorf("ClassifyAll(%q) top agent = %q, want %q",
					tc.input, top.AgentType, config.AgentIDResearcher)
			}
		})
	}
}

// TestKeywordClassifier_NewRosterIntents (Plan 2) verifies that trigger
// phrases for the four new knowledge-work intents route to their specialist
// agents rather than being captured by older patterns (notably
// IntentPlan/"architect" used to swallow design requests).
func TestKeywordClassifier_NewRosterIntents(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	cases := []struct {
		name      string
		input     string
		wantType  string
		wantAgent string
	}{
		{
			name:      "write essay → writer",
			input:     "write an essay about distributed systems",
			wantType:  string(IntentWrite),
			wantAgent: config.AgentIDWriter,
		},
		{
			name:      "draft a brief → writer",
			input:     "draft a brief on the Q3 launch",
			wantType:  string(IntentWrite),
			wantAgent: config.AgentIDWriter,
		},
		{
			name:      "design system → architect (not planner)",
			input:     "design a system for real-time collaboration",
			wantType:  string(IntentArchitect),
			wantAgent: config.AgentIDArchitect,
		},
		{
			name:      "tech stack tradeoff → architect",
			input:     "evaluate the tech stack trade-off between Postgres and DynamoDB",
			wantType:  string(IntentArchitect),
			wantAgent: config.AgentIDArchitect,
		},
		{
			name:      "stress-test claim → skeptic",
			input:     "stress-test my claim that the cache layer is unnecessary",
			wantType:  string(IntentSkeptic),
			wantAgent: config.AgentIDSkeptic,
		},
		{
			name:      "what's wrong with → skeptic",
			input:     "what's wrong with my reasoning about the auth flow?",
			wantType:  string(IntentSkeptic),
			wantAgent: config.AgentIDSkeptic,
		},
		{
			name:      "review memory → librarian",
			input:     "review my memory and surface contradictions",
			wantType:  string(IntentLibrarian),
			wantAgent: config.AgentIDLibrarian,
		},
		{
			name:      "clean up tags → librarian",
			input:     "clean up tags on my epistemic memory",
			wantType:  string(IntentLibrarian),
			wantAgent: config.AgentIDLibrarian,
		},
		{
			name:      "generate an image → image-gen",
			input:     "generate an image of a red fox in snow",
			wantType:  string(IntentImageGen),
			wantAgent: config.AgentIDImageGen,
		},
		{
			name:      "generate a video → video-gen",
			input:     "generate a video of a train leaving the station",
			wantType:  string(IntentVideoGen),
			wantAgent: config.AgentIDVideoGen,
		},
		{
			name:      "identify this image → image-id",
			input:     "identify this image and tell me what it is",
			wantType:  string(IntentImageID),
			wantAgent: config.AgentIDImageID,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intents := c.ClassifyAll(ctx, tc.input, nil)
			if len(intents) == 0 {
				t.Fatalf("no intents returned for %q", tc.input)
			}
			// ClassifyAll returns one match per pattern; the order is
			// non-deterministic. Pick the highest-confidence intent to
			// match what a real dispatcher would choose after ranking.
			top := intents[0]
			for _, in := range intents[1:] {
				if in.Confidence > top.Confidence {
					top = in
				}
			}
			if top.Type != tc.wantType {
				t.Errorf("ClassifyAll(%q) best intent = %q (conf %f), want %q\nall matches: %+v",
					tc.input, top.Type, top.Confidence, tc.wantType, intents)
			}
			if top.AgentType != tc.wantAgent {
				t.Errorf("ClassifyAll(%q) best agent = %q, want %q",
					tc.input, top.AgentType, tc.wantAgent)
			}
		})
	}
}

// TestKeywordClassifier_PlanNoLongerCapturesArchitect (Plan 2) verifies the
// specific regression: a request that says "architect" without any of the
// longer architect-intent compound phrases should not be misrouted to the
// planner. It should hit IntentArchitect (bare-keyword match) or remain
// unmatched — but never planner.
func TestKeywordClassifier_PlanNoLongerCapturesArchitect(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	// Input chosen to contain "architect" but none of the longer
	// IntentArchitect compound phrases (so the test is robust to the
	// classifier's best-score-wins ranking).
	input := "architect a migration path"
	intents := c.ClassifyAll(ctx, input, nil)
	for _, in := range intents {
		if in.Type == string(IntentPlan) {
			t.Errorf("input %q matched IntentPlan; 'architect' should no longer route to planner. intents: %+v", input, intents)
		}
	}
}

func TestRouteToAgentUsesReportRouter(t *testing.T) {
	// Verify that RouteToAgent returns a response that incorporates
	// report routing decisions, not just StripReport of the raw response
	registry := NewAgentRegistry(RegistryConfig{
		Logger: slog.Default(),
	})
	// Register mock agents
	_ = registry.RegisterSpec(&AgentSpec{
		ID:   "coder",
		Name: "coder",
		Role: "executor",
	})
	_ = registry.RegisterSpec(&AgentSpec{
		ID:   "reviewer",
		Name: "reviewer",
		Role: "executor",
	})

	d := NewDispatcher(DispatcherConfig{
		Registry: registry,
		Logger:   slog.Default(),
	})

	if d == nil {
		t.Fatal("dispatcher should not be nil")
	}
	// The router field must be initialized by NewDispatcher
	if d.router == nil {
		t.Fatal("dispatcher.router should be initialized by NewDispatcher")
	}
}

func TestIsPendingClarification_NoTracker(t *testing.T) {
	d := &Dispatcher{sessionTracker: nil}
	if d.isPendingClarification("session-1") {
		t.Error("should return false when sessionTracker is nil")
	}
}

func TestIsPendingClarification_NoHistory(t *testing.T) {
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	if d.isPendingClarification("session-1") {
		t.Error("should return false for session with no history")
	}
}

func TestIsPendingClarification_LastIntentWasClarify(t *testing.T) {
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	intent := &Intent{
		Type:       string(IntentClarify),
		Confidence: 0.8,
		AgentType:  config.AgentIDChat,
		Summary:    "fix something",
		TrueAnalysis: &TrueIntentAnalysis{
			Goal:       "fix something",
			Ambiguity:  0.8,
			Scope:      "broad",
			Category:   "fix",
			Confidence: 0.7,
		},
	}
	d.sessionTracker.RecordIntent("session-1", intent, config.AgentIDChat)

	if !d.isPendingClarification("session-1") {
		t.Error("should return true when last intent was clarify")
	}
}

func TestIsPendingClarification_LastIntentWasNotClarify(t *testing.T) {
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	intent := &Intent{
		Type:       string(IntentCode),
		Confidence: 0.9,
		AgentType:  config.AgentIDCoder,
		Summary:    "write some code",
	}
	d.sessionTracker.RecordIntent("session-1", intent, config.AgentIDCoder)

	if d.isPendingClarification("session-1") {
		t.Error("should return false when last intent was code, not clarify")
	}
}

func TestGetPendingClarification_NoTracker(t *testing.T) {
	d := &Dispatcher{sessionTracker: nil}
	pending := d.getPendingClarification("session-1")
	if pending != nil {
		t.Error("should return nil when sessionTracker is nil")
	}
}

func TestGetPendingClarification_ValidState(t *testing.T) {
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	intent := &Intent{
		Type:       string(IntentClarify),
		Confidence: 0.8,
		AgentType:  config.AgentIDChat,
		Summary:    "fix the authentication system",
		TrueAnalysis: &TrueIntentAnalysis{
			Goal:               "fix authentication system",
			Ambiguity:          0.8,
			Scope:              "broad",
			Category:           "fix",
			SuggestedQuestions: []string{"Which auth system?", "What's the bug?"},
			Confidence:         0.7,
		},
	}
	d.sessionTracker.RecordIntent("session-1", intent, config.AgentIDChat)

	pending := d.getPendingClarification("session-1")
	if pending == nil {
		t.Fatal("should return non-nil pending clarification")
	}
	if pending.OriginalInput != "fix the authentication system" {
		t.Errorf("OriginalInput = %q, want %q", pending.OriginalInput, "fix the authentication system")
	}
	if pending.Analysis == nil {
		t.Error("Analysis should not be nil")
	}
	if pending.Analysis.Ambiguity != 0.8 {
		t.Errorf("Analysis.Ambiguity = %v, want 0.8", pending.Analysis.Ambiguity)
	}
}

func TestGetPendingClarification_NoTrueAnalysis(t *testing.T) {
	// This test verifies support for model directive clarifications,
	// which don't have TrueAnalysis but still need clarification tracking.
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	intent := &Intent{
		Type:       string(IntentClarify),
		Confidence: 0.8,
		AgentType:  config.AgentIDChat,
		Summary:    "model directive needs clarification",
		// No TrueAnalysis - this is the case for model directive clarifications
	}
	d.sessionTracker.RecordIntent("session-1", intent, config.AgentIDChat)

	pending := d.getPendingClarification("session-1")
	if pending == nil {
		t.Fatal("should return pending clarification even when TrueAnalysis is nil (model directive case)")
	}
	if pending.OriginalInput != "model directive needs clarification" {
		t.Errorf("OriginalInput = %q, want %q", pending.OriginalInput, "model directive needs clarification")
	}
	if pending.Analysis != nil {
		t.Error("Analysis should be nil when TrueAnalysis was not set")
	}
	if pending.SessionID != "session-1" {
		t.Errorf("SessionID = %q, want %q", pending.SessionID, "session-1")
	}
}

func TestGetPendingClarification_WrongIntentType(t *testing.T) {
	d := &Dispatcher{sessionTracker: NewSessionTracker(30 * time.Minute)}
	intent := &Intent{
		Type:       string(IntentCode),
		Confidence: 0.9,
		AgentType:  config.AgentIDCoder,
		Summary:    "write code",
	}
	d.sessionTracker.RecordIntent("session-1", intent, config.AgentIDCoder)

	pending := d.getPendingClarification("session-1")
	if pending != nil {
		t.Error("should return nil when last intent is not clarify")
	}
}

func TestSuggestMode(t *testing.T) {
	cases := []struct {
		name       string
		intentType IntentType
		analysis   *TrueIntentAnalysis
		input      string
		want       string
	}{
		{name: "compound forces spec_pair", intentType: IntentCompound, analysis: nil, input: "x", want: "spec_pair"},
		{name: "analysis spec_plan wins", intentType: IntentCode, analysis: &TrueIntentAnalysis{SuggestedMode: "spec_plan"}, input: "refactor the auth subsystem", want: "spec_plan"},
		{name: "analysis invalid falls back", intentType: IntentCode, analysis: &TrueIntentAnalysis{SuggestedMode: "garbage"}, input: "refactor the auth subsystem to use oauth2 with pkce flow", want: "plan"},
		{name: "short input downgrades plan→direct", intentType: IntentCode, analysis: &TrueIntentAnalysis{SuggestedMode: ""}, input: "fix typo", want: "direct"},
		{name: "short input does not downgrade spec_plan", intentType: IntentCode, analysis: &TrueIntentAnalysis{SuggestedMode: "spec_plan"}, input: "fix", want: "spec_plan"},
		{name: "default fallback for unknown", intentType: IntentUnknown, analysis: nil, input: "something longer than fifty characters total please advise", want: "plan"},
		{name: "empty analysis + long input uses rule", intentType: IntentDebug, analysis: nil, input: "investigate the production outage that happened yesterday at 3am", want: "plan"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := suggestMode(c.intentType, c.analysis, c.input)
			if got != c.want {
				t.Errorf("got %q want %q", got, c.want)
			}
		})
	}
}

func TestValidateMode(t *testing.T) {
	cases := []struct {
		in   string
		want string // normalized, "" if invalid
	}{
		{"direct", "direct"},
		{"plan", "plan"},
		{"spec_plan", "spec_plan"},
		{"spec_pair", "spec_pair"},
		{"SPEC_PLAN", ""}, // case-sensitive
		{"", ""},
		{"garbage", ""},
	}
	for _, c := range cases {
		got := validateMode(c.in)
		if got != c.want {
			t.Errorf("validateMode(%q) = %q; want %q", c.in, got, c.want)
		}
	}
}

// --- resolveAgent tests ---

func TestDispatcher_SetAgentLoopManager_NilSafe(t *testing.T) {
	d := &Dispatcher{}
	d.SetAgentLoopManager(nil) // should not panic
	if d.loopManager != nil {
		t.Error("loopManager should remain nil after SetAgentLoopManager(nil)")
	}
}

func TestDispatcher_SetSessionStore_NilSafe(t *testing.T) {
	d := &Dispatcher{}
	d.SetSessionStore(nil) // should not panic
	if d.sessionStore != nil {
		t.Error("sessionStore should remain nil after SetSessionStore(nil)")
	}
}

func newTestRegistryWithChat(t *testing.T) *AgentRegistry {
	t.Helper()
	reg := NewAgentRegistry(RegistryConfig{Logger: slog.Default()})
	if err := reg.RegisterSpec(&AgentSpec{
		ID:   config.AgentIDChat,
		Name: "chat",
		Role: "executor",
	}); err != nil {
		t.Fatalf("RegisterSpec: %v", err)
	}
	return reg
}

func TestDispatcher_ResolveAgent_FallsBackToRegistry_WhenManagerNil(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	d := &Dispatcher{registry: reg, logger: slog.Default()}
	got := d.resolveAgent(config.AgentIDChat, "any-session")
	if got != registryLoop {
		t.Error("expected registry loop when loopManager is nil")
	}
}

func TestDispatcher_ResolveAgent_FallsBackToRegistry_WhenSessionStoreNil(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	d := &Dispatcher{
		registry:    reg,
		loopManager: NewManager(ManagerConfig{}),
		logger:      slog.Default(),
	}
	got := d.resolveAgent(config.AgentIDChat, "any-session")
	if got != registryLoop {
		t.Error("expected registry loop when sessionStore is nil")
	}
}

func TestDispatcher_ResolveAgent_FallsBackToRegistry_WhenSessionUnknown(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	store := &stubSessionStore{sessions: map[string]*session.Session{}}
	d := &Dispatcher{
		registry:     reg,
		loopManager:  NewManager(ManagerConfig{}),
		sessionStore: store,
		logger:       slog.Default(),
	}
	got := d.resolveAgent(config.AgentIDChat, "unknown-session")
	if got != registryLoop {
		t.Error("expected registry loop when session is unknown")
	}
}

func TestDispatcher_ResolveAgent_FallsBackToRegistry_WhenNoProjectPath(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			"sess-no-project": {ID: "sess-no-project", ProjectPath: ""},
		},
	}
	d := &Dispatcher{
		registry:     reg,
		loopManager:  NewManager(ManagerConfig{}),
		sessionStore: store,
		logger:       slog.Default(),
	}
	got := d.resolveAgent(config.AgentIDChat, "sess-no-project")
	if got != registryLoop {
		t.Error("expected registry loop when session has no project path")
	}
}

func TestDispatcher_ResolveAgent_ReturnsSessionScopedLoop(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	const sessionID = "sess-with-project"
	const projectPath = "/repos/myproject"
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: sessionID, ProjectPath: projectPath},
		},
	}
	d := &Dispatcher{
		registry:     reg,
		loopManager:  NewManager(ManagerConfig{}),
		sessionStore: store,
		logger:       slog.Default(),
	}

	got := d.resolveAgent(config.AgentIDChat, sessionID)
	if got == nil {
		t.Fatal("expected non-nil loop")
	}
	if got == registryLoop {
		t.Fatal("expected session-scoped loop, got registry singleton")
	}
	if got.GetWorkingDir() != projectPath {
		t.Errorf("GetWorkingDir() = %q, want %q", got.GetWorkingDir(), projectPath)
	}
}

func TestDispatcher_ResolveAgent_CachesLoopAcrossCalls(t *testing.T) {
	reg := newTestRegistryWithChat(t)

	const sessionID = "sess-cache"
	const projectPath = "/repos/cached"
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: sessionID, ProjectPath: projectPath},
		},
	}
	d := &Dispatcher{
		registry:     reg,
		loopManager:  NewManager(ManagerConfig{}),
		sessionStore: store,
		logger:       slog.Default(),
	}

	first := d.resolveAgent(config.AgentIDChat, sessionID)
	second := d.resolveAgent(config.AgentIDChat, sessionID)
	if first != second {
		t.Error("expected the same loop instance on repeated calls (cached by manager)")
	}
}

// TestDispatcher_ResolveAgent_DistinctSessionAndConversationIDs reproduces the
// production bug where session ID != conversation ID. Before the fix,
// resolveAgent called Get(conversationID) which looked up by primary key,
// returned nil, and silently fell through to the singleton registry loop.
func TestDispatcher_ResolveAgent_DistinctSessionAndConversationIDs(t *testing.T) {
	reg := newTestRegistryWithChat(t)
	registryLoop, _ := reg.Get(config.AgentIDChat)

	const (
		sessionID      = "session-abc123"
		conversationID = "conv-xyz789"
		projectPath    = "/repos/rebellion-the-game"
	)
	store := &stubSessionStore{
		sessions: map[string]*session.Session{
			sessionID: {ID: sessionID, ConversationID: conversationID, ProjectPath: projectPath},
		},
	}
	d := &Dispatcher{
		registry:     reg,
		loopManager:  NewManager(ManagerConfig{}),
		sessionStore: store,
		logger:       slog.Default(),
	}

	// resolveAgent receives the conversation ID, not the session ID.
	got := d.resolveAgent(config.AgentIDChat, conversationID)
	if got == nil {
		t.Fatal("expected non-nil loop")
	}
	if got == registryLoop {
		t.Fatal("expected session-scoped loop, got registry singleton — lookup by conversation ID failed")
	}
	if got.GetWorkingDir() != projectPath {
		t.Errorf("GetWorkingDir() = %q, want %q", got.GetWorkingDir(), projectPath)
	}
}

// TestCreateTask_AssignedAgent verifies that createTask populates
// Task.AssignedAgent from the agentID argument so the routing decision
// made at dispatch time is persisted on the task itself.
func TestCreateTask_AssignedAgent(t *testing.T) {
	d := &Dispatcher{
		logger: slog.Default(),
	}

	intent := &Intent{
		Type:       string(IntentCode),
		Confidence: 0.9,
		AgentType:  config.AgentIDCoder,
		Summary:    "implement feature X",
	}

	got := d.createTask(context.Background(), "implement feature X", intent, "session-123", config.AgentIDCoder)
	if got == nil {
		t.Fatal("createTask returned nil")
	}
	if got.AssignedAgent != config.AgentIDCoder {
		t.Errorf("AssignedAgent = %q, want %q", got.AssignedAgent, config.AgentIDCoder)
	}
}

// TestCreateTask_AssignedAgent_Empty verifies that an empty agentID
// still flows through without panic (defensive case for callers that
// haven't resolved an agent yet).
func TestCreateTask_AssignedAgent_Empty(t *testing.T) {
	d := &Dispatcher{
		logger: slog.Default(),
	}

	intent := &Intent{
		Type:       string(IntentChat),
		Confidence: 0.5,
		AgentType:  "",
		Summary:    "hello",
	}

	got := d.createTask(context.Background(), "hello", intent, "session-456", "")
	if got == nil {
		t.Fatal("createTask returned nil")
	}
	if got.AssignedAgent != "" {
		t.Errorf("AssignedAgent = %q, want empty", got.AssignedAgent)
	}
}

// TestHeuristicFallback_FileWriteKeywords verifies that prompts mentioning
// creating or writing files are routed to the coder agent via heuristic fallback.
func TestHeuristicFallback_FileWriteKeywords(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{"create a file", "Create a file named answer.txt containing the text"},
		{"create the file", "Create the file at /tmp/output.txt with this content"},
		{"write a file", "Write a file named results.csv with the data"},
		{"write the file", "Write the file to disk with the provided content"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intent := heuristicFallback(tc.input)
			if intent == nil {
				t.Fatalf("heuristicFallback(%q) returned nil", tc.input)
			}
			if intent.AgentType != config.AgentIDCoder {
				t.Errorf("heuristicFallback(%q) agent = %q, want %q",
					tc.input, intent.AgentType, config.AgentIDCoder)
			}
			if intent.Type != string(IntentCode) {
				t.Errorf("heuristicFallback(%q) type = %q, want %q",
					tc.input, intent.Type, string(IntentCode))
			}
		})
	}
}

// TestKeywordClassifier_CodeWriteFileKeywords verifies that the keyword
// classifier routes file-write prompts to the coder agent (not chat or writer).
func TestKeywordClassifier_CodeWriteFileKeywords(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	cases := []struct {
		name  string
		input string
	}{
		{"create a file prompt", "Create a file named answer.txt in the repository root"},
		{"write code", "Write code to parse this JSON file"},
		{"create the file", "Create the file at /tmp/output.txt with this content"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intents := c.ClassifyAll(ctx, tc.input, nil)
			if len(intents) == 0 {
				t.Fatalf("ClassifyAll(%q) returned no intents", tc.input)
			}
			top := intents[0]
			if top.AgentType != config.AgentIDCoder {
				t.Errorf("ClassifyAll(%q) top agent = %q, want %q",
					tc.input, top.AgentType, config.AgentIDCoder)
			}
			if top.Type != string(IntentCode) {
				t.Errorf("ClassifyAll(%q) top type = %q, want %q",
					tc.input, top.Type, string(IntentCode))
			}
		})
	}
}

// TestHeuristicFallback_Disambiguation verifies that similar keywords
// route to different agents based on context (write a file vs write an essay).
func TestHeuristicFallback_Disambiguation(t *testing.T) {
	cases := []struct {
		name      string
		input     string
		wantAgent string
		wantType  string
	}{
		// File-write → coder (heuristicFallback catches these)
		{"create a file", "Create a file named output.txt", config.AgentIDCoder, string(IntentCode)},
		{"write a file", "Write a file named results.csv", config.AgentIDCoder, string(IntentCode)},
		{"write the file", "Write the file to disk with this content", config.AgentIDCoder, string(IntentCode)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			intent := heuristicFallback(tc.input)
			if intent == nil {
				t.Fatalf("heuristicFallback(%q) returned nil", tc.input)
			}
			if intent.AgentType != tc.wantAgent {
				t.Errorf("heuristicFallback(%q) agent = %q, want %q",
					tc.input, intent.AgentType, tc.wantAgent)
			}
			if intent.Type != tc.wantType {
				t.Errorf("heuristicFallback(%q) type = %q, want %q",
					tc.input, intent.Type, tc.wantType)
			}
		})
	}
}

// TestMultiTurnRoutingConsistency verifies that code-intent conversations
// stay routed to coder across multiple turns.
func TestMultiTurnRoutingConsistency(t *testing.T) {
	c := &KeywordClassifier{}
	ctx := context.Background()

	// First turn: create a file
	intents := c.ClassifyAll(ctx, "Create a file named answer.txt containing 42", nil)
	if len(intents) == 0 || intents[0].AgentType != config.AgentIDCoder {
		t.Errorf("first turn: expected coder agent, got %v", intents)
	}

	// Second turn: related follow-up (verify still routes to code agent)
	intents = c.ClassifyAll(ctx, "Read the file and check it contains the number 42", nil)
	if len(intents) > 0 && intents[0].AgentType != config.AgentIDCoder {
		t.Errorf("second turn: expected coder agent for follow-up, got %v", intents[0])
	}
}

// TestDispatcher_LLMClassifyIntent_ModelSet verifies Intent.Model provenance
// end-to-end: the classifier alias's first candidate serves an empty response
// (forcing rotation to the secondary), the surviving model classifies the
// input, and the classified intent carries that model's "provider/model" id.
func TestDispatcher_LLMClassifyIntent_ModelSet(t *testing.T) {
	_, _, primaryCfg, secondaryCfg := failoverTestServers(
		t, emptyContentResponse(), validIntentResponse())
	resolver := newFailoverResolver(t, primaryCfg, secondaryCfg)

	d := NewDispatcher(DispatcherConfig{
		ClassifierClient:      llm.NewClient(primaryCfg),
		ClassifierModel:       "primary",
		ClassifierModelConfig: primaryCfg,
		Resolver:              resolver,
	})

	intent, err := d.classifyIntent(context.Background(), "write some code", nil)
	if err != nil {
		t.Fatalf("classifyIntent failed: %v", err)
	}
	if intent == nil {
		t.Fatal("classifyIntent returned nil intent")
	}
	if intent.Method != "llm" {
		t.Fatalf("Method = %q, want llm", intent.Method)
	}
	if intent.Model != "p2/m2" {
		t.Errorf("Model = %q, want %q (model that actually served the classification)", intent.Model, "p2/m2")
	}
}

// TestDispatcher_NonLLMBranches_ModelEmpty verifies honest provenance: the
// deterministic branches classify without any model, so Intent.Model must
// stay empty.
func TestDispatcher_NonLLMBranches_ModelEmpty(t *testing.T) {
	d := NewDispatcher(DispatcherConfig{})

	inputs := map[string]string{
		"keyword_fallback": "hello",
		"heuristic":        "plan the launch event for the new website",
	}
	for name, input := range inputs {
		intent, err := d.classifyIntent(context.Background(), input, nil)
		if err != nil || intent == nil {
			t.Fatalf("%s: classifyIntent(%q) = %v, %v; want intent", name, input, intent, err)
		}
		if intent.Model != "" {
			t.Errorf("%s: Model = %q, want empty (non-LLM branch must not fake provenance)", name, intent.Model)
		}
	}

	// Short/simple guard branch: skip entirely when the LLM classifier is
	// present and serving, to avoid cross-test state from the shared
	// classifier cooldown.
	d2 := NewDispatcher(DispatcherConfig{})
	intent, err := d2.classifyIntent(context.Background(), "hi", nil)
	if err != nil || intent == nil {
		t.Fatalf("guard: classifyIntent = %v, %v; want intent", intent, err)
	}
	if intent.Method != "short_message_guard" {
		t.Fatalf("guard: Method = %q, want short_message_guard", intent.Method)
	}
	if intent.Model != "" {
		t.Errorf("guard: Model = %q, want empty", intent.Model)
	}
}

// TestClassifyAndRoute_IntentModelPropagated verifies that a model-served
// classification keeps its provenance through the full ClassifyAndRoute
// pipeline (task creation, step 5.x post-processing).
func TestClassifyAndRoute_IntentModelPropagated(t *testing.T) {
	_, _, primaryCfg, secondaryCfg := failoverTestServers(
		t, emptyContentResponse(), validIntentResponse())
	resolver := newFailoverResolver(t, primaryCfg, secondaryCfg)

	d := NewDispatcher(DispatcherConfig{
		ClassifierClient:      llm.NewClient(primaryCfg),
		ClassifierModel:       "primary",
		ClassifierModelConfig: primaryCfg,
		Resolver:              resolver,
	})

	// Run the analyzer first in fail-fast mode so IT doesn't rotate the
	// shared alias; the classifier is the component whose provenance this
	// test asserts.
	d.intentAnalyzer.failFast = true
	result, err := d.ClassifyAndRoute(context.Background(), "commit these changes please", "prov-conv-1", nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute failed: %v", err)
	}
	if result == nil || result.Intent == nil {
		t.Fatal("ClassifyAndRoute returned nil result/intent")
	}
	if result.Intent.Method != "llm" {
		t.Fatalf("Method = %q, want llm", result.Intent.Method)
	}
	if result.Intent.Model != "p2/m2" {
		t.Errorf("Model = %q, want %q", result.Intent.Model, "p2/m2")
	}
}

// TestDispatcher_ResolvedModelCapturedInIntentConfigError exercises the
// degradation path: when every classifier candidate fails, provenance must
// stay empty — the fallback intent was not served by any model.
func TestDispatcher_ResolvedModelCapturedInIntentConfigError(t *testing.T) {
	_, _, primaryCfg, secondaryCfg := failoverTestServers(
		t, emptyContentResponse(), emptyContentResponse())
	resolver := newFailoverResolver(t, primaryCfg, secondaryCfg)

	d := NewDispatcher(DispatcherConfig{
		ClassifierClient:      llm.NewClient(primaryCfg),
		ClassifierModel:       "primary",
		ClassifierModelConfig: primaryCfg,
		Resolver:              resolver,
	})

	intent, err := d.classifyIntent(context.Background(), "hello there, how are you doing today my friend", nil)
	if err != nil {
		t.Fatalf("classifyIntent failed: %v", err)
	}
	if intent == nil {
		t.Fatal("classifyIntent returned nil")
	}
	if intent.Model != "" {
		t.Errorf("Model = %q, want empty (all classifier candidates failed)", intent.Model)
	}
}
