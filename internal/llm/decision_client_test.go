package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// Decision-model tree leaf 02 (docs/plans/decision-model/02-decision-client.md):
// pins the DecisionClient typed-decision seam — Available/Ask semantics, the
// ErrDecisionUnavailable sentinel (feature disabled, never a failure), answer
// parsing (trim + case-insensitive exact match), and ErrDecisionParse on
// mismatch. Chatter stub pattern reused from context_compressor_test.go
// (mockChatter).

// decisionStubChatter is a Chatter test double that returns a canned response
// and captures the messages it was called with.
type decisionStubChatter struct {
	response *Response
	err      error
	called   bool
	messages []ChatMessage
}

func (s *decisionStubChatter) Chat(_ context.Context, messages []ChatMessage, _ ...ChatOption) (*Response, error) {
	s.called = true
	s.messages = messages
	if s.err != nil {
		return nil, s.err
	}
	return s.response, nil
}

func (s *decisionStubChatter) ChatWithProgress(ctx context.Context, messages []ChatMessage, _ ProgressCallback, _ ...ChatOption) (*Response, error) {
	return s.Chat(ctx, messages)
}

func (s *decisionStubChatter) Config() *ModelConfig {
	return &ModelConfig{}
}

// decisionTestResolver builds a resolver with the decision slot configured,
// mirroring the leaf-01 test wiring.
func decisionTestResolver(t *testing.T) *Resolver {
	t.Helper()
	return NewResolver(&ProvidersConfig{
		Model:         "prov/main",
		DecisionModel: "prov/decision",
		Providers: map[string]ProviderConfig{
			"prov": {
				API: "openai",
				Models: map[string]ModelDef{
					"main":     {Name: "main"},
					"decision": {Name: "decision"},
				},
			},
		},
	}, nil)
}

func TestDecisionClient_Unconfigured(t *testing.T) {
	r := NewResolver(&ProvidersConfig{
		Model:     "prov/main",
		Providers: map[string]ProviderConfig{},
	}, nil)
	d := NewDecisionClient(r, nil)

	if d.Available() {
		t.Fatal("Available() = true with no decision_model slot, want false")
	}
	_, err := d.Ask(context.Background(), DecisionQuestion{
		Type:    "choice",
		Prompt:  "pick one",
		Options: []string{"yes", "no"},
	})
	if !errors.Is(err, ErrDecisionUnavailable) {
		t.Fatalf("Ask err = %v, want ErrDecisionUnavailable", err)
	}
}

func TestDecisionClient_UnresolvableRef(t *testing.T) {
	// Leaf-01 semantics: an unresolvable ref resolves to nil at the resolver,
	// so the client must report the feature as disabled, not panic.
	r := NewResolver(&ProvidersConfig{
		Model:         "prov/main",
		DecisionModel: "prov/does-not-exist",
		Providers: map[string]ProviderConfig{
			"prov": {API: "openai", Models: map[string]ModelDef{"main": {Name: "main"}}},
		},
	}, nil)
	d := NewDecisionClient(r, nil)
	if d.Available() {
		t.Fatal("Available() = true for unresolvable decision_model ref, want false")
	}
}

func TestDecisionClient_HappyPath(t *testing.T) {
	r := decisionTestResolver(t)
	d := NewDecisionClient(r, nil)
	if !d.Available() {
		t.Fatal("Available() = false with configured decision model, want true")
	}
	if got := d.ModelName(); got != "prov/decision" {
		t.Fatalf("ModelName() = %q, want %q", got, "prov/decision")
	}

	stub := &decisionStubChatter{response: &Response{Content: "  Yes  "}}
	d.chatter = stub

	res, err := d.Ask(context.Background(), DecisionQuestion{
		State:  "the user just asked to delete a file",
		Type:   "choice",
		Prompt: "May this action run?",
		Options: []string{
			"yes", "no",
		},
		Threshold: 0.7,
	})
	if err != nil {
		t.Fatalf("Ask err = %v, want nil", err)
	}
	if !stub.called {
		t.Fatal("stub chatter was not called")
	}
	if res.Answer != "yes" {
		t.Fatalf("Answer = %q, want %q (canonical option label)", res.Answer, "yes")
	}
	if res.Confidence != 1.0 {
		t.Fatalf("Confidence = %v, want 1.0 (argmax-only degradation)", res.Confidence)
	}
	if res.Raw["yes"] != 1.0 {
		t.Fatalf("Raw = %v, want map[yes:1.0] (argmax-only degradation)", res.Raw)
	}

	// Serving shape: State + Prompt + numbered Options rendered into ONE
	// user prompt.
	if len(stub.messages) == 0 {
		t.Fatal("no messages sent to chatter")
	}
	combined := ""
	for _, m := range stub.messages {
		combined += m.Content + "\n"
	}
	for _, want := range []string{"the user just asked to delete a file", "May this action run?", "1. yes", "2. no"} {
		if !strings.Contains(combined, want) {
			t.Fatalf("rendered prompt missing %q; got:\n%s", want, combined)
		}
	}
}

func TestDecisionClient_ParseFailure(t *testing.T) {
	r := decisionTestResolver(t)
	d := NewDecisionClient(r, nil)

	t.Run("empty_answer", func(t *testing.T) {
		d.chatter = &decisionStubChatter{response: &Response{Content: "   "}}
		_, err := d.Ask(context.Background(), DecisionQuestion{
			Type:    "choice",
			Prompt:  "pick",
			Options: []string{"yes", "no"},
		})
		if !errors.Is(err, ErrDecisionParse) {
			t.Fatalf("empty answer err = %v, want ErrDecisionParse", err)
		}
	})

	t.Run("option_mismatch", func(t *testing.T) {
		d.chatter = &decisionStubChatter{response: &Response{Content: "maybe"}}
		_, err := d.Ask(context.Background(), DecisionQuestion{
			Type:    "choice",
			Prompt:  "pick",
			Options: []string{"yes", "no"},
		})
		if !errors.Is(err, ErrDecisionParse) {
			t.Fatalf("mismatched answer err = %v, want ErrDecisionParse", err)
		}
	})
}

// ---------------------------------------------------------------------------
// jev-voice-supervisor tree, leaf 00T-gate-client (RED gate tests, plans/
// jev-voice-supervisor/master.md C1+C2): pin the systemone transport branch of
// DecisionClient.Ask BEFORE implementation. All assertions are compile-safe
// against the CURRENT tree: the models.json5 decision_type field does not
// exist yet (leaf 03 T1 adds ModelDef.DecisionType -> ModelConfig.DecisionType),
// so it is applied via reflection when present and logged as absent when not —
// the RED failure mode is the ASSERTION "no systemone branch" (Ask goes out
// over the prompt-parse completion transport, so no /v1/systemone POST is ever
// captured), never a compile error. Fake httptest server only; no live model.
// ---------------------------------------------------------------------------

// systemOneServer is the fake C1 endpoint. The systemone path captures every
// POST body; the WRONG transport path (today's prompt-parse fallback posts
// OpenAI completions to {baseURL}/chat/completions) answers a fast 200 so RED
// failures stay instant — a 5xx there would trip the real client's 30s
// server-error backoff and hang the gate. After leaf 03 lands, Ask routes to
// the systemone path and the captured bodies are what get asserted.
type systemOneServer struct {
	*httptest.Server

	mu           sync.Mutex
	sysoneHits   int
	sysoneBodies []string
	respond      func() (int, string)
}

func newSystemOneServer(t *testing.T) *systemOneServer {
	t.Helper()
	s := &systemOneServer{}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if strings.HasSuffix(req.URL.Path, "/systemone") {
			body, _ := io.ReadAll(req.Body)
			s.mu.Lock()
			s.sysoneHits++
			s.sysoneBodies = append(s.sysoneBodies, string(body))
			respond := s.respond
			s.mu.Unlock()
			status, payload := http.StatusOK, `{"answers":{"speak":{"noul":0.87}},"usage":{"input_tokens":12,"output_tokens":0}}`
			if respond != nil {
				status, payload = respond()
			}
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write([]byte(payload))
			return
		}
		// Wrong-transport lane: minimal valid OpenAI completion (parsed as
		// label "yes" by the existing prompt-parse path).
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"yes"}}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	}))
	t.Cleanup(s.Close)
	return s
}

// setRespond pins the status/body served by the systemone endpoint.
func (s *systemOneServer) setRespond(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.respond = func() (int, string) { return status, body }
}

// reset clears the capture state between subtests.
func (s *systemOneServer) reset(status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sysoneHits = 0
	s.sysoneBodies = nil
	s.respond = func() (int, string) { return status, body }
}

func (s *systemOneServer) captured() (int, []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sysoneHits, append([]string(nil), s.sysoneBodies...)
}

// systemoneTestSetup builds a DecisionClient whose resolved decision-model
// config points at the fake server (baseURL .../v1 per the C1 deployment
// shape), and applies decision_type:"systemone" on BOTH config levels via
// reflection — the ModelDef (config surface) before NewResolver, exercising
// leaf 03's mapping, and the resolved ModelConfig (transport selector input).
// Field absent in the current tree = no-op + log.
func systemoneTestSetup(t *testing.T) (*DecisionClient, *systemOneServer) {
	t.Helper()
	srv := newSystemOneServer(t)
	cfg := &ProvidersConfig{
		Model:         "d1/main",
		DecisionModel: "d1/decision",
		Providers: map[string]ProviderConfig{
			"d1": {
				API:     "openai",
				Options: ProviderOptionsConfig{BaseURL: srv.URL + "/v1", NoAuth: true},
				Models: map[string]ModelDef{
					"main":     {Name: "main"},
					"decision": {Name: "decision"},
				},
			},
		},
	}
	// Config surface: ModelDef.DecisionType when leaf 03 adds the key.
	for provID, p := range cfg.Providers {
		set := false
		for modelKey, def := range p.Models {
			f := reflect.ValueOf(&def).Elem().FieldByName("DecisionType")
			if f.IsValid() && f.Kind() == reflect.String && f.CanSet() {
				f.SetString("systemone")
				p.Models[modelKey] = def
				set = true
			}
		}
		if set {
			cfg.Providers[provID] = p
			t.Log("ModelDef.DecisionType present; set on the d1/decision model def")
		}
	}

	r := NewResolver(cfg, nil)
	d := NewDecisionClient(r, nil)
	if !d.Available() {
		t.Fatal("decision model unavailable in systemone test setup, want resolved d1/decision")
	}

	// Resolved surface: ModelConfig.DecisionType when the field exists. When
	// absent (today) the systemone branch cannot bind — the RED assertions
	// below observe the wrong transport and fail with the no-branch reason.
	f := reflect.ValueOf(r.DecisionModel()).Elem().FieldByName("DecisionType")
	if f.IsValid() && f.Kind() == reflect.String && f.CanSet() {
		f.SetString("systemone")
		t.Log("ModelConfig.DecisionType present; set to systemone")
	} else {
		t.Log("ModelConfig.DecisionType absent in current tree (leaf 03 adds it); " +
			"expected RED: no systemone branch, Ask rides the prompt-parse transport")
	}
	return d, srv
}

// systemoneAsk wraps Ask in a bounded context: zero side effects + single
// attempt means every legitimate return is fast; the timeout only ever fires
// if an implementation adds an unbounded retry loop, and turns that into an
// error instead of a hung gate.
func systemoneAsk(t *testing.T, d *DecisionClient, q DecisionQuestion) (*DecisionResult, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return d.Ask(ctx, q)
}

// noulQuestion is the C1 supervisor question shape.
func noulQuestion() DecisionQuestion {
	return DecisionQuestion{
		State:     "Voice-call content policy for a friendly desk assistant.",
		Type:      "noul",
		Prompt:    "May the assistant speak this sentence aloud on this call?",
		Options:   []string{"yes", "no"},
		Threshold: 0.5,
	}
}

// TestSystemOneNoulRequestShape: decision_type "systemone" + Ask(noul) ->
// exactly ONE POST to <base>/v1/systemone whose body is C1 verbatim:
// {"state": ..., "questions": {"speak": {"type": "noul", "instructions":
// ..., "criteria": {"true": ..., "false": ...}}}}.
func TestSystemOneNoulRequestShape(t *testing.T) {
	d, srv := systemoneTestSetup(t)

	q := noulQuestion()
	q.Threshold = 0.35
	if _, err := systemoneAsk(t, d, q); err != nil {
		// A transport error is a legal RED outcome (wrong-transport lane);
		// the body assertions below are the gate.
		t.Logf("Ask err (RED context): %v", err)
	}

	hits, bodies := srv.captured()
	if hits != 1 {
		t.Fatalf("systemone POSTs = %d, want 1 (RED: no systemone branch — Ask went out over the prompt-parse completion transport, not /v1/systemone)", hits)
	}
	if len(bodies) != 1 {
		t.Fatalf("captured %d systemone bodies, want 1", len(bodies))
	}
	var body map[string]any
	if err := json.Unmarshal([]byte(bodies[0]), &body); err != nil {
		t.Fatalf("systemone body is not JSON: %v; body=%q", err, bodies[0])
	}

	if state, _ := body["state"].(string); state != q.State {
		t.Errorf("body.state = %q, want the question State %q (C1)", state, q.State)
	}
	questions, ok := body["questions"].(map[string]any)
	if !ok {
		t.Fatalf("body.questions missing or not an object (C1); body=%q", bodies[0])
	}
	// C1 pins the question key verbatim as "speak" (DecisionQuestion carries
	// no name field, so the supervisor question maps to the fixed key).
	speak, ok := questions["speak"].(map[string]any)
	if !ok {
		t.Fatalf(`body.questions.speak missing (C1 pins the key "speak"); questions=%v`, questions)
	}
	if typ, _ := speak["type"].(string); typ != "noul" {
		t.Errorf(`questions.speak.type = %v, want "noul" (C1)`, speak["type"])
	}
	if instr, _ := speak["instructions"].(string); instr != q.Prompt {
		t.Errorf("questions.speak.instructions = %q, want the question Prompt %q (C1)", instr, q.Prompt)
	}
	criteria, ok := speak["criteria"].(map[string]any)
	if !ok {
		t.Fatalf("questions.speak.criteria missing or not an object (C1); speak=%v", speak)
	}
	for _, side := range []string{"true", "false"} {
		if v, _ := criteria[side].(string); v == "" {
			t.Errorf(`questions.speak.criteria.%s missing or empty (C1 requires both sides); criteria=%v`, side, criteria)
		}
	}
}

// TestSystemOneNoulAnswerMapping: {"answers":{"speak":{"noul":P}},"usage":...}
// -> Confidence == P; Answer by threshold (p >= threshold -> the true/allow
// option, p < threshold -> the false/deny option); Raw carries the response.
func TestSystemOneNoulAnswerMapping(t *testing.T) {
	d, srv := systemoneTestSetup(t)
	q := noulQuestion() // Options [yes no], Threshold 0.5

	t.Run("p_above_threshold_allows", func(t *testing.T) {
		srv.setRespond(http.StatusOK, `{"answers":{"speak":{"noul":0.87}},"usage":{"input_tokens":12,"output_tokens":0}}`)
		res, err := systemoneAsk(t, d, q)
		if err != nil {
			t.Fatalf("Ask err = %v, want nil (RED: no systemone branch)", err)
		}
		if res.Confidence != 0.87 {
			t.Errorf("Confidence = %v, want 0.87 (answers.speak.noul mapped verbatim)", res.Confidence)
		}
		if res.Answer != "yes" {
			t.Errorf("Answer = %q, want %q (p 0.87 >= threshold 0.5 -> allow/true option)", res.Answer, q.Options[0])
		}
		if len(res.Raw) == 0 {
			t.Fatalf("Raw empty, want the response distribution carried through")
		}
		found := false
		for _, p := range res.Raw {
			if p == 0.87 {
				found = true
			}
		}
		if !found {
			t.Errorf("Raw = %v, want the served noul probability 0.87 among the values", res.Raw)
		}
	})

	t.Run("p_at_threshold_allows", func(t *testing.T) {
		srv.setRespond(http.StatusOK, `{"answers":{"speak":{"noul":0.5}},"usage":{"input_tokens":12,"output_tokens":0}}`)
		res, err := systemoneAsk(t, d, q)
		if err != nil {
			t.Fatalf("Ask err = %v, want nil", err)
		}
		if res.Answer != "yes" {
			t.Errorf("Answer = %q, want %q (p == threshold is allow: >= semantics)", res.Answer, q.Options[0])
		}
	})

	t.Run("p_below_threshold_denies", func(t *testing.T) {
		srv.setRespond(http.StatusOK, `{"answers":{"speak":{"noul":0.2}},"usage":{"input_tokens":12,"output_tokens":0}}`)
		res, err := systemoneAsk(t, d, q)
		if err != nil {
			t.Fatalf("Ask err = %v, want nil", err)
		}
		if res.Confidence != 0.2 {
			t.Errorf("Confidence = %v, want 0.2", res.Confidence)
		}
		if res.Answer != "no" {
			t.Errorf("Answer = %q, want %q (p 0.2 < threshold 0.5 -> deny/false option)", res.Answer, q.Options[1])
		}
	})
}

// TestSystemOneErrorPaths: systemone 500 / 404 / malformed-JSON body -> Ask
// returns an error every time, never panics, and makes exactly ONE attempt
// (zero side effects: no retry loop).
func TestSystemOneErrorPaths(t *testing.T) {
	d, srv := systemoneTestSetup(t)
	q := noulQuestion()

	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"http_500", http.StatusInternalServerError, `{"error":"internal error"}`},
		{"http_404", http.StatusNotFound, `{"error":"not found"}`},
		{"malformed_json", http.StatusOK, `not json {{{`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv.reset(tc.status, tc.body)
			res, err := systemoneAsk(t, d, q)
			if err == nil {
				t.Fatalf("Ask = %+v with nil error, want error for systemone status %d body %q (RED: no systemone branch — the wrong transport returned success)", res, tc.status, tc.body)
			}
			if hits, _ := srv.captured(); hits != 1 {
				t.Errorf("systemone POSTs = %d, want exactly 1 (single attempt, no retry loop)", hits)
			}
		})
	}
}

// TestPromptParseFallbackUnchanged: decision_type ABSENT (every existing
// config) -> the prompt-parse path is used through the injected Chatter,
// byte-identical: system prompt, rendered prompt = renderDecisionPrompt(q),
// trim/case-insensitive exact-match answer, argmax-only Confidence 1.0.
// This pin is GREEN today and must stay GREEN after leaf 03 adds the branch.
func TestPromptParseFallbackUnchanged(t *testing.T) {
	// No reflection set anywhere: the decision model carries no decision_type.
	r := decisionTestResolver(t)
	d := NewDecisionClient(r, nil)
	if !d.Available() {
		t.Fatal("decision model unavailable, want configured prov/decision")
	}
	stub := &decisionStubChatter{response: &Response{Content: "  Yes  "}}
	d.chatter = stub

	q := DecisionQuestion{
		State:     "the user just asked to delete a file",
		Type:      "choice",
		Prompt:    "May this action run?",
		Options:   []string{"yes", "no"},
		Threshold: 0.7,
	}
	res, err := systemoneAsk(t, d, q)
	if err != nil {
		t.Fatalf("Ask err = %v, want nil (fallback path must keep working unchanged)", err)
	}
	if !stub.called {
		t.Fatal("injected chatter was not called — the fallback must ride the Chatter seam, not a side transport")
	}

	const wantSystem = "You are a decision endpoint. Answer with EXACTLY one option label and nothing else."
	if len(stub.messages) != 2 {
		t.Fatalf("messages = %d, want 2 (system + rendered user prompt)", len(stub.messages))
	}
	if got := stub.messages[0].Content; got != wantSystem {
		t.Errorf("system message drift:\n got: %q\nwant: %q", got, wantSystem)
	}
	if want := renderDecisionPrompt(q); stub.messages[1].Content != want {
		t.Errorf("rendered prompt drift (byte-identical pin):\n got:\n%s\nwant:\n%s", stub.messages[1].Content, want)
	}
	if res.Answer != "yes" {
		t.Errorf("Answer = %q, want %q (trim + case-insensitive exact match)", res.Answer, "yes")
	}
	if res.Confidence != 1.0 {
		t.Errorf("Confidence = %v, want 1.0 (argmax-only degradation unchanged)", res.Confidence)
	}
	if res.Raw["yes"] != 1.0 {
		t.Errorf("Raw = %v, want map[yes:1.0] (argmax-only degradation unchanged)", res.Raw)
	}
}
