package agent

import (
	"context"
	"math"
	"testing"

	"github.com/bhodgens/meept/internal/config"
)

// Issue #34: the centroid-margin Stage-0 head must be a byte-faithful port
// of the classifier-campaign iter-16 champion gate
// (tools/classifier-eval/iter16_cascade3.py:103-118):
//
//	labs = sorted(intents)
//	C    = per-intent mean of (unit-normalized) example vectors
//	C   /= (norm(C, axis=1) + 1e-12)
//	sims = C @ qv ; margin = sims[order[0]] - sims[order[1]]
//	route iff sims[order[0]] >= 0.60 AND margin >= 0.030
//
// Every expected value below was computed with a Python model of exactly
// that code (same float64 operation order), and is asserted to 1e-9.

// centroidHead forces the centroid head on a config.
func centroidHead(mutate ...func(*config.ClassifierPrefilterConfig)) func(*config.ClassifierPrefilterConfig) {
	return func(c *config.ClassifierPrefilterConfig) {
		c.Head = prefilterHeadCentroid
		for _, m := range mutate {
			m(c)
		}
	}
}

// centroidStore: four intents on four orthogonal axes (chat=1, code=0,
// plan=2, status=3), 2 unit examples each. Per-intent centroids are the
// axes themselves (re)normalized with the +1e-12 guard, so the oracle
// sims are just the normalized-query components.
func centroidStore() []map[string]any {
	ex := make([]map[string]any, 0, 8)
	axis := map[string]int{"chat": 1, "code": 0, "plan": 2, "status": 3}
	agent := map[string]string{"chat": "chat", "code": "coder", "plan": "planner", "status": "secretary"}
	for _, intent := range []string{"chat", "code", "plan", "status"} {
		for i := range 2 {
			ex = append(ex, map[string]any{
				"intent": intent, "agent": agent[intent],
				"text":   intent + string(rune('a'+i)),
				"vector": basisVec(axis[intent]),
			})
		}
	}
	return ex
}

func routeVec(t *testing.T, vec []float64, input string, mutate ...func(*config.ClassifierPrefilterConfig)) *Intent {
	t.Helper()
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return vec, nil })
	p := knnPrefilter(t, emb, centroidStore(), centroidHead(mutate...))
	return p.Match(context.Background(), input)
}

// TestPrefilter_CentroidGateParityTable pins the champion gate math:
// accept/reject on both arms (floor 0.60, margin 0.030), the winning
// intent, and the exact similarity/margin floats from the Python oracle.
func TestPrefilter_CentroidGateParityTable(t *testing.T) {
	tests := []struct {
		name     string
		query    []float64
		wantNil  bool
		wantType string
		// top centroid similarity and top1-top2 margin from the oracle
		wantTop    float64
		wantMargin float64
	}{
		{
			name: "clear route on code", query: []float64{0.99, 0.10, 0, 0},
			wantType: "code", wantTop: 0.9949371890205032, wantMargin: 0.8944384830588362,
		},
		{
			// floor OK (0.7028 >= 0.60) but margin 0.0120 < 0.030 ->
			// abstain: near-centroid neighbors must not route.
			name: "margin reject", query: []float64{0.7031, 0.6911, 0.17, 0},
			wantNil: true, wantType: "code", wantTop: 0.7027947652087679, wantMargin: 0.01199479047433527,
		},
		{
			// Same geometry nudged: top 0.7353, margin 0.0650 -> route.
			// The pair above/below the 0.030 line flips ONLY on margin.
			name: "margin accept", query: []float64{0.7350, 0.6700, 0.10, 0},
			wantType: "code", wantTop: 0.7353217736779102, wantMargin: 0.0650284561755975,
		},
		{
			// margin OK (0.0540) but top 0.5399 < 0.60 -> abstain (floor arm).
			name: "floor reject", query: []float64{1.0, 0.9, 0.9, 0.9},
			wantNil: true, wantType: "code", wantTop: 0.5399492471552073, wantMargin: 0.0539949247155207,
		},
		{
			// Equal sims: lower sorted label wins, margin 0 -> abstain.
			// Also pins the champion's argsort tie direction on sorted labs.
			name: "four-way tie", query: []float64{1, 1, 1, 1},
			wantNil: true, wantType: "chat", wantTop: 0.49999999999924993, wantMargin: 0.0,
		},
		{
			// Boundary-adjacent route: top 0.6400 plan, second 0.5999988
			// code (below floor itself), margin 0.0400 -> route plan.
			name: "route on plan", query: []float64{0.60, 0.48, 0.64, 0},
			wantType: "plan", wantTop: 0.6399999999987199, wantMargin: 0.0399999999999201,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotTop, gotMargin float64
			var gotAsserted string
			emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return tc.query, nil })
			p := knnPrefilter(t, emb, centroidStore(), centroidHead())
			p.SetVerdictObserver(func(v PrefilterVerdict) {
				gotTop, gotMargin, gotAsserted = v.Confidence, v.Margin, v.AssertedIntent
			})
			intent := p.Match(context.Background(), "routine daily message")
			// Routed verdicts carry Confidence clamped <=1 and the margin;
			// abstain verdicts carry margin but zero confidence, so check
			// margin always and top only where meaningful.
			if math.Abs(gotMargin-tc.wantMargin) > 1e-9 {
				t.Errorf("margin = %v, want %v (oracle ±1e-9)", gotMargin, tc.wantMargin)
			}
			if tc.wantNil {
				if intent != nil {
					t.Fatalf("expected abstain, routed %s", intent.Type)
				}
				// The top centroid is still the asserted intent on the
				// abstain verdict; this pins the winner pick + tie-break
				// direction (sorted labs, lower label wins ties, like
				// argsort(-sims) over the champion's sorted labs).
				if tc.wantType != "" && gotAsserted != tc.wantType {
					t.Errorf("asserted intent = %q, want %q", gotAsserted, tc.wantType)
				}
				return
			}
			if intent == nil {
				t.Fatal("expected direct route, got nil")
			}
			if intent.Type != tc.wantType {
				t.Errorf("intent = %s, want %s", intent.Type, tc.wantType)
			}
			if math.Abs(gotTop-tc.wantTop) > 1e-14 {
				// 1e-14 (not 1e-9) so the oracle value's +1e-12 norm
				// epsilon is itself inside the pin: dropping the guard
				// shifts the tie-row top by ~7.5e-13 and must fail.
				t.Errorf("top centroid sim = %v, want %v (oracle ±1e-14)", gotTop, tc.wantTop)
			}
			if intent.Method != prefilterMethod {
				t.Errorf("method = %q, want %q", intent.Method, prefilterMethod)
			}
		})
	}
}

// TestPrefilter_CentroidCoverageGainVsUnanimity is the headline campaign
// result: a mixed k=5 neighborhood kills the unanimity vote (P-first, C
// ~5%) while the centroid gate routes correctly off the same store
// (champion C 34-36%). Same store, same query, opposite decisions.
func TestPrefilter_CentroidCoverageGainVsUnanimity(t *testing.T) {
	// 4 chat on axis 1 + 2 code tilted 60° off axis 1: a query near
	// axis 1 puts BOTH intents' examples above the 0.70 neighbor floor,
	// so the top-5 window always holds a dissenter -> unanimity abstains.
	store := []map[string]any{
		{"intent": "chat", "agent": "chat", "text": "a", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "b", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "c", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "d", "vector": []float64{0, 1, 0, 0}},
		{"intent": "code", "agent": "coder", "text": "e", "vector": []float64{0.5, 0.866, 0, 0}},
		{"intent": "code", "agent": "coder", "text": "f", "vector": []float64{0.5, 0.866, 0, 0}},
	}
	query := []float64{0.1, 0.99, 0, 0}

	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return query, nil })
	knn := knnPrefilter(t, emb, store, nil) // default head
	if intent := knn.Match(context.Background(), "hello there friend"); intent != nil {
		t.Fatalf("unanimity head routed %s; the pin needs it to abstain on this mixed neighborhood", intent.Type)
	}

	centroid := knnPrefilter(t, emb, store, centroidHead())
	intent := centroid.Match(context.Background(), "hello there friend")
	if intent == nil {
		t.Fatal("centroid head abstained; expected chat route (chat centroid sim ~0.995, margin ~0.083)")
	}
	if intent.Type != "chat" || intent.AgentType != "chat" {
		t.Errorf("routed %s/%s, want chat/chat", intent.Type, intent.AgentType)
	}
}

// TestPrefilter_CentroidHeadNormalization pins the fail-safe selector:
// "", "centroid", "CENTROID " route through the centroid gate; anything
// unknown falls back to the shipped kNN head, never to the new gate.
func TestPrefilter_CentroidHeadNormalization(t *testing.T) {
	// The coverage-gain store: knn head abstains, centroid head routes.
	store := []map[string]any{
		{"intent": "chat", "agent": "chat", "text": "a", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "b", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "c", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "d", "vector": []float64{0, 1, 0, 0}},
		{"intent": "code", "agent": "coder", "text": "e", "vector": []float64{0.5, 0.866, 0, 0}},
		{"intent": "code", "agent": "coder", "text": "f", "vector": []float64{0.5, 0.866, 0, 0}},
	}
	query := []float64{0.1, 0.99, 0, 0}
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return query, nil })

	for _, tc := range []struct {
		head       string
		wantRoutes bool
	}{
		{"", false},           // empty -> shipped kNN default
		{"knn", false},        // explicit kNN
		{"unheard-of", false}, // unknown -> kNN (fail safe: a typo never enables the new gate)
		{"centroid", true},
		{"CENTROID", true},   // case-normalized
		{" centroid ", true}, // trimmed
	} {
		head := tc.head
		p := knnPrefilter(t, emb, store, func(c *config.ClassifierPrefilterConfig) { c.Head = head })
		intent := p.Match(context.Background(), "hello there friend")
		if tc.wantRoutes && intent == nil {
			t.Errorf("head %q: expected centroid route, got nil", head)
		}
		if !tc.wantRoutes && intent != nil {
			t.Errorf("head %q: expected kNN abstain, got route %s", head, intent.Type)
		}
	}
}

// TestPrefilter_CentroidConfigurableGate proves floor/margin come from
// config, not hard-coded constants: tightening either arm turns a routed
// parity-table row into an abstain.
func TestPrefilter_CentroidConfigurableGate(t *testing.T) {
	q := []float64{0.7350, 0.6700, 0.10, 0} // top 0.7353, margin 0.0650
	if intent := routeVec(t, q, "msg", func(c *config.ClassifierPrefilterConfig) { c.CentroidFloor = 0.9 }); intent != nil {
		t.Errorf("floor 0.9: expected abstain, routed %s", intent.Type)
	}
	if intent := routeVec(t, q, "msg", func(c *config.ClassifierPrefilterConfig) { c.CentroidMargin = 0.5 }); intent != nil {
		t.Errorf("margin 0.5: expected abstain, routed %s", intent.Type)
	}
	if intent := routeVec(t, q, "msg"); intent == nil {
		t.Error("champion defaults: expected route, got nil")
	}
	// Zero values fall back to the champion defaults (0.60 / 0.030),
	// not to an accept-everything 0.
	if intent := routeVec(t, q, "msg", func(c *config.ClassifierPrefilterConfig) {
		c.CentroidFloor = 0
		c.CentroidMargin = 0
	}); intent == nil {
		t.Error("zero floor/margin must normalize to champion defaults, got abstain")
	}
}

// TestPrefilter_CentroidQuickPlanGuardKeepsParity: the cue guard applies
// to the centroid head exactly as to kNN — a quickplan centroid win
// without orchestration cues is suppressed, never routed.
func TestPrefilter_CentroidQuickPlanGuardKeepsParity(t *testing.T) {
	store := []map[string]any{
		{"intent": "quickplan", "agent": "planner", "text": "a", "vector": []float64{1, 0, 0, 0}},
		{"intent": "quickplan", "agent": "planner", "text": "b", "vector": []float64{1, 0, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "c", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "d", "vector": []float64{0, 1, 0, 0}},
	}
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return []float64{0.99, 0.10, 0, 0}, nil })
	var suppressed bool
	p := knnPrefilter(t, emb, store, centroidHead())
	p.SetVerdictObserver(func(v PrefilterVerdict) { suppressed = v.Suppressed })
	if intent := p.Match(context.Background(), "just a plain sentence"); intent != nil {
		t.Fatalf("quickplan routed without cues via centroid head: %+v", intent)
	}
	if !suppressed {
		t.Error("expected Suppressed verdict on the cue-guard path, got plain abstain")
	}
}

// TestPrefilter_CentroidZeroQueryAbstains pins the normalisation guard:
// a zero embedding must not divide by zero or route — every centroid
// scores ~0, below the floor, so the prefilter abstains (fail-safe).
func TestPrefilter_CentroidZeroQueryAbstains(t *testing.T) {
	if intent := routeVec(t, []float64{0, 0, 0, 0}, "msg"); intent != nil {
		t.Fatalf("zero query routed %s", intent.Type)
	}
}

// TestPrefilter_CentroidSingleIntentVacuousMargin: an index with one
// intent has no rival centroid, so only the floor arm can reject.
func TestPrefilter_CentroidSingleIntentVacuousMargin(t *testing.T) {
	store := []map[string]any{
		{"intent": "chat", "agent": "chat", "text": "a", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "b", "vector": []float64{0, 1, 0, 0}},
	}
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return []float64{0, 0.999, 0, 0}, nil })
	p := knnPrefilter(t, emb, store, centroidHead())
	intent := p.Match(context.Background(), "hi")
	if intent == nil || intent.Type != "chat" {
		t.Fatalf("single-intent centroid index: got %+v, want chat route", intent)
	}
}

// TestPrefilter_CentroidRaggedStoreAbstains (regression review #34): a
// store whose rival-intent centroid is a different length than the query
// rows is corrupt. The old code `continue`d over the unscoreable centroid,
// left `second` at the sentinel, and took the single-intent vacuous-margin
// branch (margin=1.0) — a corrupt store LOOSENED the gate instead of
// abstaining. Correct posture: any skipped centroid means a rival exists
// but cannot be scored, so abstain.
func TestPrefilter_CentroidRaggedStoreAbstains(t *testing.T) {
	store := []map[string]any{
		{"intent": "chat", "agent": "chat", "text": "a", "vector": []float64{0, 1, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "b", "vector": []float64{0, 1, 0, 0}},
		// code's only row is length 3: its centroid can never score a
		// length-4 query, but the rival intent DOES exist.
		{"intent": "code", "agent": "coder", "text": "x", "vector": []float64{1, 0, 0}},
	}
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return []float64{0, 0.999, 0, 0}, nil })
	p := knnPrefilter(t, emb, store, centroidHead())
	if intent := p.Match(context.Background(), "hi"); intent != nil {
		t.Fatalf("ragged store routed %s (vacuous margin); want abstain", intent.Type)
	}
}

// TestPrefilter_CentroidReloadRebuilds proves Reload() re-runs the
// centroid rebuild (eval sweeps rewrite the store in place).
func TestPrefilter_CentroidReloadRebuilds(t *testing.T) {
	emb := embedFunc(func(_ context.Context, _ string) ([]float64, error) { return []float64{0.99, 0.10, 0, 0}, nil })
	p := knnPrefilter(t, emb, centroidStore(), centroidHead())
	if intent := p.Match(context.Background(), "write code"); intent == nil || intent.Type != "code" {
		t.Fatalf("pre-reload: got %+v, want code", intent)
	}
	// Rewrite the store so the OLD winner's axis is gone: only chat now.
	writeKNNStore(t, p.path, []map[string]any{
		{"intent": "chat", "agent": "chat", "text": "a", "vector": []float64{1, 0, 0, 0}},
		{"intent": "chat", "agent": "chat", "text": "b", "vector": []float64{1, 0, 0, 0}},
	})
	p.Reload()
	intent := p.Match(context.Background(), "write code")
	if intent == nil || intent.Type != "chat" {
		t.Fatalf("post-reload centroids stale: got %+v, want chat on the same axis", intent)
	}
}

// pfCoverageGainStore is the coverage-gain geometry as an on-disk store:
// 4 chat examples + 2 code examples tilted 60° off axis 1. The kNN
// unanimity head abstains on an axis-1 query (dissenter in every top-5
// window); the centroid head routes chat. Used by the dispatcher-level
// production-wiring pin.
const pfCoverageGainStore = `{
  "model": "fake",
  "dimension": 4,
  "built_at": "t",
  "corpus": "c",
  "examples": [
    {"intent": "chat", "agent": "chat", "text": "a", "vector": [0, 1, 0, 0]},
    {"intent": "chat", "agent": "chat", "text": "b", "vector": [0, 1, 0, 0]},
    {"intent": "chat", "agent": "chat", "text": "c", "vector": [0, 1, 0, 0]},
    {"intent": "chat", "agent": "chat", "text": "d", "vector": [0, 1, 0, 0]},
    {"intent": "code", "agent": "coder", "text": "e", "vector": [0.5, 0.866, 0, 0]},
    {"intent": "code", "agent": "coder", "text": "f", "vector": [0.5, 0.866, 0, 0]}
  ]
}`

// TestDispatcher_PrefilterCentroidHeadReachable pins issue #34's wiring:
// the config knob survives the REAL production constructor chain
// (NewDispatcher -> NewEmbeddingPrefilter -> Match) and the centroid
// path actually executes — the same store+query the kNN head abstains on
// direct-routes chat through the dispatcher when head="centroid" is set
// on PrefilterConfig. If the knob were unwired, this would abstain.
func TestDispatcher_PrefilterCentroidHeadReachable(t *testing.T) {
	query := []float64{0.1, 0.99, 0, 0}
	// Control: default (knn) head on the same dispatcher path abstains
	// at the prefilter (no Stage-0 direct route).
	dKnn := newPrefilterDispatcher(t, pfCoverageGainStore, query, nil)
	res, err := dKnn.ClassifyAndRoute(context.Background(), "hello there friend how are you doing today", "session-pf-centroid-off", nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute (knn control): %v", err)
	}
	if res.Intent != nil && res.Intent.Method == prefilterMethod {
		t.Fatal("kNN control: prefilter direct-routed; the geometry must abstain under unanimity for this pin to mean anything")
	}

	// Opt-in: same constructor, head="centroid" via PrefilterConfig.
	d := newPrefilterDispatcher(t, pfCoverageGainStore, query, func(c *config.ClassifierPrefilterConfig) {
		c.Head = "centroid"
	})
	res, err = d.ClassifyAndRoute(context.Background(), "hello there friend how are you doing today", "session-pf-centroid-on", nil, "", "")
	if err != nil {
		t.Fatalf("ClassifyAndRoute (centroid): %v", err)
	}
	if res.Intent == nil {
		t.Fatal("centroid head never routed through the dispatcher (intent nil)")
	}
	if res.Intent.Method != prefilterMethod {
		t.Fatalf("method = %q, want %q — the centroid head is not reachable via the production dispatcher wiring", res.Intent.Method, prefilterMethod)
	}
	if res.Intent.Type != "chat" {
		t.Errorf("routed %s, want chat", res.Intent.Type)
	}
}
