package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/bhodgens/meept/internal/config"
)

// EmbeddingPrefilter implements STAGE-0 of ClassifyAndRoute
// (classifier-observability follow-up, HANDOFF-STAGE0.md §5/§9): embed the
// raw input, kNN-match against labeled example vectors, and return a
// direct-route Intent when the vote is unanimous. On any miss or error it
// returns nil and the existing analyzer + router LLM chain runs unchanged --
// the prefilter can only skip work, never degrade routing.
//
// User invariant (2026-09-07): a wrong answer with overstated confidence is
// worse than a low-confidence correct one. Everything here is tuned for
// precision-first: unanimous top-k vote, no vote -> nil, any failure -> nil.
//
// AssertOnly mode (config) inverts nothing in the gate -- it only changes
// what the CALLER does with the result. In assert mode the dispatcher logs
// the prefilter verdict and runs the LLM chain anyway, accumulating
// real-traffic agreement data with zero routing risk.
type EmbeddingPrefilter struct {
	embedder   PrefilterEmbedder
	threshold  float64
	k          int
	assertOnly bool
	timeout    time.Duration
	path       string
	dimension  int
	logger     *slog.Logger

	// head selects the Stage-0 decision algorithm (issue #34):
	// prefilterHeadKNN (shipped default, k=5 unanimity) or
	// prefilterHeadCentroid (campaign iter-16 champion: centroid
	// cosine gate, floor + top1-top2 margin). Normalized once at
	// construction; unknown values fall back to knn (fail safe).
	head string
	// centroidFloor / centroidMargin are the champion gate numbers
	// (iter16_cascade3.py:115: top >= 0.60 AND margin >= 0.030),
	// overridable via config. Only consulted in centroid head mode.
	centroidFloor  float64
	centroidMargin float64

	// verdictObserver, when non-nil, receives every Match verdict (routed,
	// abstain, suppressed, empty index) for Door-1 margin capture
	// (classifier-outcome-loop leaf 02). Register once via
	// SetVerdictObserver during construction, before Match runs;
	// not lock-protected (same wiring-order contract as SetPublisher).
	verdictObserver func(PrefilterVerdict)

	// veto is the tfidf agreement checker (outcome-loop follow-up,
	// acceptance-passing). Nil = disabled: Door 1 routes on the kNN vote
	// alone, exactly as before.
	veto *tfidfVeto

	// embedHealth is the embedding-pipeline health gate (issue #42).
	// Nil = disabled/inert: Match behaves exactly as before. When active,
	// the produced embedding is scored against the known-good reference
	// set and an unhealthy verdict skips the vote (falls through to the
	// LLM chain). Read-only after construction (reference matrix is
	// immutable), so Check needs no lock.
	embedHealth *EmbedHealthCheck

	// embeddingObserver, when non-nil, receives each healthy embedding
	// Match produces (issue #41 session drift): the dispatcher registers
	// an observer that feeds the per-session drift detector. Register
	// once via SetEmbeddingObserver during construction, before Match
	// runs; not lock-protected (same wiring-order contract as
	// SetVerdictObserver). Only embeddings that passed the health gate
	// are emitted — drift never observes degraded vectors.
	embeddingObserver func(sessionID string, vec []float64)

	mu       sync.RWMutex
	examples []prefilterExample
	// centroidIntents/centroidVecs are the parallel per-intent centroid
	// arrays rebuilt on every successful loadIndex (issue #34, centroid
	// head). Intent order is sorted ascending, mirroring the champion's
	// `labs = sorted(...)` (iter16_cascade3.py:98) so deterministic tie
	// behavior matches: numpy argsort(-sims) with the sorted-label order
	// resolves equal scores to the lower label index (Go tie-break:
	// first index wins, same direction).
	centroidIntents []string
	centroidVecs    [][]float64
	// centroidAgents maps intent -> first non-empty example agent,
	// mirroring the kNN head's agent pick (winner's own examples only).
	centroidAgents map[string]string
	storeDim       int
	staleErr       string // last load error, logged once until it changes
	loaded         bool
}

// PrefilterEmbedder produces one embedding vector per text. Satisfied by
// openAIEmbedClient (below); tests inject deterministic fakes.
type PrefilterEmbedder interface {
	Embed(ctx context.Context, text string) ([]float64, error)
}

// prefilterExample is one labeled example vector (kNN index entry).
type prefilterExample struct {
	Intent string    `json:"intent"`
	Agent  string    `json:"agent"`
	Text   string    `json:"text,omitempty"`
	Vector []float64 `json:"vector"`
}

// prefilterStore is the on-disk kNN index produced by
// scripts/build_prefilter_centroids.py (which writes per-example vectors;
// legacy centroid-only stores load too -- each centroid then acts as one
// pseudo-example).
type prefilterStore struct {
	Model     string             `json:"model"`
	Dimension int                `json:"dimension"`
	BuiltAt   string             `json:"built_at"`
	Corpus    string             `json:"corpus"`
	Examples  []prefilterExample `json:"examples"`
	// Legacy centroid fields -- read only when Examples is empty.
	Centroids []prefilterExample `json:"centroids"`
}

// Default prefilter tuning. Threshold is overridable via config; k and
// margin are package constants to keep the config surface at the one knob
// the A/B sweep tunes.
const (
	// DefaultPrefilterThreshold is the minimum cosine for a neighbor to
	// count toward the vote. Cosine-neighborhood floors are sharper than
	// centroid scores (HANDOFF-STAGE0.md §9: flat margin distribution),
	// so this gates membership, not the final decision.
	DefaultPrefilterThreshold = 0.70
	// defaultPrefilterK is the vote size: ALL k nearest examples must
	// agree on one intent, else nil. Unanimity is the precision
	// instrument -- mixed neighborhoods are exactly the ambiguous inputs
	// the LLM chain should see.
	defaultPrefilterK       = 5
	defaultPrefilterTimeout = 2 * time.Second
	prefilterMethod         = "embedding_prefilter"

	// Stage-0 head selectors (issue #34).
	// prefilterHeadKNN is the shipped unanimity gate (legacy behavior,
	// and the config default). prefilterHeadCentroid is the campaign
	// iter-16 champion: per-intent centroid cosine similarity gated by
	// floor + top1-top2 margin — measured P 97.8–100% at C 34–36% vs
	// the unanimity head's measured P 90.9–91.7% / C ~5%
	// (docs/plans/classifier-iteration/master.md, ITERATION-LOG iter-16).
	prefilterHeadKNN      = "knn"
	prefilterHeadCentroid = "centroid"
	// centroidNormEpsilon mirrors the champion gate's normalisation
	// guard exactly: C /= (norm(C, axis=1) + 1e-12)
	// (tools/classifier-eval/iter16_cascade3.py:105). The epsilon keeps
	// a zero/cancelling centroid from dividing by zero (it maps to a
	// near-zero vector, scoring ~0 against everything — abstain).
	centroidNormEpsilon = 1e-12
	// DefaultCentroidFloor / DefaultCentroidMargin are the champion
	// gate numbers (iter16_cascade3.py:115):
	//   sims[order[0]] >= 0.60 and margin >= 0.030
	DefaultCentroidFloor  = 0.60
	DefaultCentroidMargin = 0.030
)

// NewEmbeddingPrefilter builds the Stage-0 gate. Index load is lazy
// (first Match) so daemon startup never blocks on the store, and a missing
// or corrupt store leaves the prefilter permanently inert rather than
// failing turns.
func NewEmbeddingPrefilter(emb PrefilterEmbedder, cfg config.ClassifierPrefilterConfig, logger *slog.Logger) *EmbeddingPrefilter {
	if logger == nil {
		logger = slog.Default()
	}
	threshold := cfg.Threshold
	if threshold <= 0 {
		threshold = DefaultPrefilterThreshold
	}
	// Head selector normalization (issue #34): empty or unknown values
	// select the shipped kNN unanimity head, so the default config stays
	// byte-identical to pre-centroid behavior (fail safe: an operator
	// typo must never silently change routing semantics to the newer,
	// less battle-tested gate).
	head := strings.ToLower(strings.TrimSpace(cfg.Head))
	if head != prefilterHeadCentroid {
		head = prefilterHeadKNN
	}
	centroidFloor := cfg.CentroidFloor
	if centroidFloor <= 0 {
		centroidFloor = DefaultCentroidFloor
	}
	centroidMargin := cfg.CentroidMargin
	if centroidMargin <= 0 {
		centroidMargin = DefaultCentroidMargin
	}
	timeout := defaultPrefilterTimeout
	if cfg.TimeoutSeconds > 0 {
		timeout = time.Duration(cfg.TimeoutSeconds) * time.Second
	}
	path := cfg.CentroidsPath
	if path == "" {
		path = config.MeeptPath("classifier_prefilter_centroids.json")
	}
	// tfidf-veto model (acceptance-passing Door-1 precision upgrade,
	// tools/classifier-eval/results/m4-gold-acceptance.md). Loaded ONLY
	// when cfg.VetoPath is set — an empty path disables the veto so Door
	// 1 routes on the kNN vote alone (legacy behavior, and unit tests
	// stay decoupled from whatever model sits in ~/.meept).
	vetoPath := cfg.VetoPath
	var veto *tfidfVeto
	if vetoPath != "" {
		v, vetoErr := loadTfidfVeto(vetoPath)
		switch {
		case vetoErr != nil:
			logger.Warn("tfidf veto model unreadable; veto disabled", "error", vetoErr)
		case v == nil:
			// F3 (2026-09-17 bughunt): loadTfidfVeto returns (nil, nil)
			// for a MISSING model file ("not built") — not an error, but
			// dereferencing v for the enabled-log below was a guaranteed
			// nil-pointer panic at construction whenever cfg.VetoPath
			// pointed at a file that does not exist. Log the disabled
			// state and leave veto nil: Door 1 routes on the kNN vote
			// alone (legacy behavior).
			logger.Info("tfidf veto model not built; veto disabled", "path", vetoPath)
		default:
			veto = v
			logger.Info("tfidf veto enabled",
				"train_docs", veto.trainDocs,
				"train_accuracy", veto.trainAcc,
				"built_at", veto.builtAt)
		}
	}
	// Embed-pipeline health gate (issue #42). Loaded eagerly at
	// construction (unlike the kNN index) so the "reference missing →
	// check inert" warning fires exactly once at startup, not per turn.
	// A missing reference leaves the check nil — Match is unchanged —
	// which is the shipped default until the operator runs
	// tools/build_embed_health_ref.py. A CORRUPT reference also disables
	// the gate (fail-safe: an untrustworthy reference must not gate
	// anything), logged at warn so the operator can fix the file.
	var health *EmbedHealthCheck
	if cfg.EmbedHealthCheck.Enabled {
		refPath := cfg.EmbedHealthCheck.ReferencePath
		if refPath == "" {
			refPath = config.MeeptPath("embed_health_reference.json")
		}
		hc, hcErr := NewEmbedHealthCheck(refPath, logger)
		if hcErr != nil {
			embedHealthRefLogWarn(logger, refPath, hcErr)
		} else {
			health = hc
		}
	}
	return &EmbeddingPrefilter{
		embedder:       emb,
		embedHealth:    health,
		threshold:      threshold,
		k:              defaultPrefilterK,
		head:           head,
		centroidFloor:  centroidFloor,
		centroidMargin: centroidMargin,
		assertOnly:     cfg.AssertOnly,
		timeout:        timeout,
		path:           path,
		dimension:      cfg.Dimension,
		logger:         logger.With("component", "classifier_prefilter"),
		veto:           veto,
	}
}

// loadIndex reads and validates the example store if not yet loaded.
// Safe to call on every Match: after the first successful load it is a
// no-op; Reload forces a re-read (eval sweeps rewrite the store).
// I/O happens OUTSIDE the lock (collect-then-operate): read + parse the
// file first, then publish under the lock.
func (p *EmbeddingPrefilter) loadIndex(force bool) bool {
	p.mu.RLock()
	loaded := p.loaded
	p.mu.RUnlock()
	if loaded && !force {
		return true
	}

	// File I/O under no lock (mutexio rule). Concurrent loads of the same
	// file are benign -- last writer wins with identical content.
	data, err := os.ReadFile(p.path)
	if err != nil {
		p.failLoad("prefilter index unreadable; prefilter inert", err.Error())
		return false
	}
	var store prefilterStore
	if err := json.Unmarshal(data, &store); err != nil {
		p.failLoad("prefilter index corrupt; prefilter inert", err.Error())
		return false
	}
	examples := store.Examples
	if len(examples) == 0 {
		// Legacy centroid-only store: each centroid becomes one
		// pseudo-example so old files keep working after upgrade.
		examples = store.Centroids
	}
	if len(examples) == 0 || len(examples[0].Vector) == 0 {
		p.failLoad("prefilter index empty; prefilter inert", p.path)
		return false
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.loaded && !force {
		return true // raced with a successful load; keep it
	}
	p.examples = examples
	p.storeDim = store.Dimension
	p.staleErr = ""
	p.loaded = true
	// Centroid head (issue #34): rebuild the per-intent centroid table
	// on every successful load so Reload picks up store rewrites. Built
	// only in centroid mode — the default kNN path stays byte-identical
	// (zero extra work, zero new state touched).
	if p.head == prefilterHeadCentroid {
		p.rebuildCentroidsLocked()
	}
	p.logger.Info("classifier prefilter loaded",
		"path", p.path,
		"examples", len(p.examples),
		"intents", p.countIntentsLocked(),
		"dimension", p.storeDim,
		"model", store.Model,
		"threshold", p.threshold,
		"k", p.k,
	)
	return true
}

// countIntentsLocked counts distinct intents in the loaded index. Caller
// holds p.mu.
func (p *EmbeddingPrefilter) countIntentsLocked() int {
	seen := make(map[string]struct{}, len(p.examples))
	for _, e := range p.examples {
		seen[e.Intent] = struct{}{}
	}
	return len(seen)
}

// rebuildCentroidsLocked builds the per-intent centroid table for the
// centroid head (issue #34). Caller holds p.mu (write). Ports
// iter16_cascade3.py:103-106 exactly:
//
//	C = np.stack([QV[idx(l)].mean(axis=0) for l in labs])
//	C /= (np.linalg.norm(C, axis=1, keepdims=True) + 1e-12)
//
// labs = sorted intents (iter16_cascade3.py:98); mean over the RAW
// example vectors (no per-example pre-normalization — the champion's QV
// rows arrive unit-norm from the embedding pipeline; the store is built
// by the same pipeline, and the query re-normalisation below makes the
// gate invariant to residual scaling either way); the +1e-12 guard
// matches numpy's division, so a zero/cancelling centroid maps to a
// near-zero vector and scores ~0 against everything (abstain, fail-safe).
func (p *EmbeddingPrefilter) rebuildCentroidsLocked() {
	type acc struct {
		sum   []float64
		n     int
		agent string
	}
	groups := make(map[string]*acc, len(p.examples))
	var labels []string
	for _, e := range p.examples {
		a := groups[e.Intent]
		if a == nil {
			a = &acc{sum: make([]float64, len(e.Vector))}
			groups[e.Intent] = a
			labels = append(labels, e.Intent)
		}
		if len(e.Vector) != len(a.sum) {
			continue // ragged store row: cannot join the mean; skip
		}
		// L2-normalise each example row before the mean, mirroring the
		// champion's unit-norm QV cache rows (eval_harness.py:670-672
		// stores v/n when n>0, keeps a zero row raw). Production stores
		// are already unit (scripts/build_prefilter_centroids.py
		// L2-normalizes), so this is exact parity; hand-built or
		// legacy-magnitude stores no longer skew the centroid direction.
		var n float64
		for _, v := range e.Vector {
			n += v * v
		}
		n = sqrtOr0(n)
		if n == 0 {
			continue // harness keeps raw zero row: mean contribution 0
		}
		for i, v := range e.Vector {
			a.sum[i] += v / n
		}
		a.n++
		if a.agent == "" && e.Agent != "" {
			a.agent = e.Agent // first non-empty agent, cf. kNN agent pick
		}
	}
	sort.Strings(labels)
	intents := labels
	vecs := make([][]float64, 0, len(intents))
	centroidAgents := make(map[string]string, len(intents))
	for _, lab := range intents {
		a := groups[lab]
		c := make([]float64, len(a.sum))
		if a.n > 0 { // all-zero-row intents keep the zero centroid (scores ~0)
			for i, s := range a.sum {
				c[i] = s / float64(a.n) // mean(axis=0)
			}
		}
		var norm float64
		for _, v := range c {
			norm += v * v
		}
		norm = sqrtOr0(norm)
		denom := norm + centroidNormEpsilon // C /= (norm + 1e-12)
		for i := range c {
			c[i] /= denom
		}
		vecs = append(vecs, c)
		centroidAgents[lab] = a.agent
	}
	p.centroidIntents = intents
	p.centroidVecs = vecs
	p.centroidAgents = centroidAgents
}

// sqrtOr0 guards NaN from a negative sum-of-squares (impossible for real
// vectors, cheap belt for corrupt JSON).
func sqrtOr0(x float64) float64 {
	if x <= 0 {
		return 0
	}
	return math.Sqrt(x)
}

// centroidVote is the Stage-0 centroid head (issue #34, campaign iter-16
// champion Stage A, iter16_cascade3.py:111-118):
//
//	sims   = C @ QV[qi]
//	order  = argsort(-sims)
//	margin = sims[order[0]] - sims[order[1]]
//	route iff sims[order[0]] >= 0.60 and margin >= 0.030
//
// C rows and the query are unit-normalised (centroid at build time; the
// query here with the same 1e-12 guard), so the dot product equals the
// cosine similarity the champion computed over its pre-normalised QV
// matrix. Intent order is the sorted label order, so equal top scores
// break toward the lower label index, matching numpy's behavior for the
// champion's sorted labs. Returns ok=false on any gate miss (abstain ->
// LLM chain). Caller holds p.mu (read).
func (p *EmbeddingPrefilter) centroidVote(vec []float64, input string) (kNNVote, bool) {
	if len(p.centroidVecs) == 0 {
		return kNNVote{}, false
	}
	// Normalise the query exactly like the champion centroids were
	// normalised (unit + 1e-12 guard); zero query -> all sims ~0 -> abstain.
	q := make([]float64, len(vec))
	copy(q, vec)
	var qnorm float64
	for _, v := range q {
		qnorm += v * v
	}
	qnorm = sqrtOr0(qnorm)
	denom := qnorm + centroidNormEpsilon
	for i := range q {
		q[i] /= denom
	}
	// sims over sorted-label centroids; find top1/top2 with first-index
	// (lower-label) tie-break, mirroring argsort(-sims) on the champion's
	// sorted labs.
	best, second := -2.0, -2.0
	bestIdx := -1
	skippedRagged := false
	for i, c := range p.centroidVecs {
		if len(c) != len(q) {
			// Ragged store: a short centroid can't score. Abstain (see
			// the flag check below) rather than fabricate a vacuous
			// single-intent margin for a rival that exists but was
			// unscoreable (#34 regression review).
			skippedRagged = true
			continue
		}
		var dot float64
		for j := range q {
			dot += q[j] * c[j]
		}
		if dot > best {
			second = best
			best = dot
			bestIdx = i
		} else if dot > second {
			second = dot
		}
	}
	if bestIdx < 0 || skippedRagged {
		// No scoreable centroid, or a rival centroid existed but was
		// unscoreable (ragged store): fail safe by abstaining.
		return kNNVote{}, false
	}
	margin := best
	if second > -2 {
		margin = best - second
	} else {
		// Single-intent index: no rival centroid exists, so the margin
		// gate is vacuously satisfied (there is nothing to displace).
		margin = 1.0
	}
	intent := p.centroidIntents[bestIdx]
	// QuickPlan cue guard (parity with the kNN head): quickplan is not
	// decidable from message text, so a centroid win on quickplan without
	// orchestration cues is suppressed, not routed.
	if intent == string(IntentQuickPlan) && !QuickPlanCuePattern.MatchString(input) {
		return kNNVote{Intent: intent, Margin: margin, Suppressed: true}, false
	}
	if best < p.centroidFloor || margin < p.centroidMargin {
		return kNNVote{Intent: intent, Margin: margin}, false
	}
	return kNNVote{
		Intent:     intent,
		Agent:      p.centroidAgents[intent],
		Confidence: best,
		Margin:     margin,
	}, true
}

// failLoad records a load failure without holding the lock (log-once per
// distinct detail, avoiding per-turn warn spam when the store is
// intentionally absent).
func (p *EmbeddingPrefilter) failLoad(msg, detail string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.staleErr != detail {
		p.staleErr = detail
		p.logger.Warn(msg, "path", p.path, "detail", detail)
	}
}

// Reload forces a re-read of the example store on the next Match. Used
// after rebuilding the index without a daemon restart.
func (p *EmbeddingPrefilter) Reload() {
	p.mu.Lock()
	p.loaded = false
	p.mu.Unlock()
}

// kNNVote is the internal match result: winning intent (empty when no
// unanimous vote), its unanimity confidence, and the margin over the best
// non-winning neighbor score.
type kNNVote struct {
	Intent     string
	Agent      string
	Confidence float64 // min cosine among the k winners (unanimity floor)
	Margin     float64 // winner-floor minus best losing neighbor score
	// Suppressed marks a vote rejected by the QuickPlan cue guard (vs an
	// ordinary abstain). Only ever set on the guard's failure return, so
	// Match can observe the suppression without re-running the guard.
	Suppressed bool
}

// PrefilterVerdict is the Door-1 outcome of one Match call, forwarded to
// the dispatcher so the kNN margin survives on routed, suppressed, AND
// abstained dispatches (classifier-outcome-loop leaf 02; design.md S3(b)
// -- abstentions discard the vote today, exactly the rows the near-miss
// harvest needs). Value type: the observer callback stays allocation-light.
type PrefilterVerdict struct {
	Routed         bool
	AssertedIntent string  // winning intent; "" when index empty
	Confidence     float64 // winning similarity (unanimity floor)
	Margin         float64 // kNNVote margin (top1 - top2)
	Suppressed     bool    // H6 gate or quickplan cue-guard suppression
}

// SetVerdictObserver wires the Door-1 verdict consumer. Nil-guarded
// (project invariant, cf. SetPublisher): a nil fn -- including a typed-nil
// func -- is ignored so a wiring-order bug cannot strip a live observer.
// Not lock-protected: register once during construction, before Match runs.
func (p *EmbeddingPrefilter) SetVerdictObserver(fn func(PrefilterVerdict)) {
	if fn != nil {
		p.verdictObserver = fn
	}
}

// SetEmbeddingObserver wires the healthy-embedding consumer (issue #41
// session drift). Nil-guarded per project invariant (cf.
// SetVerdictObserver). Not lock-protected: register once during
// construction, before Match runs. The observer receives (sessionID,
// embedding) for every embedding that passed the health gate.
func (p *EmbeddingPrefilter) SetEmbeddingObserver(fn func(sessionID string, vec []float64)) {
	if fn != nil {
		p.embeddingObserver = fn
	}
}

// emitVerdict invokes the observer when one is wired. Called synchronously
// on every Match return path; observer panics are NOT caught (the observer
// is in-process and trusted).
func (p *EmbeddingPrefilter) emitVerdict(v PrefilterVerdict) {
	if p.verdictObserver != nil {
		p.verdictObserver(v)
	}
}

// selfMatchCutoff: neighbors at or above this cosine are exact/near-exact
// duplicates of the query itself (e.g. verbatim corpus repeats). They occupy
// a vote slot while carrying no independent class evidence, so they are
// excluded from the vote. Without this, verbatim repeats abstain (self
// crowds out a real neighbor) -- the daemon behaves worse than the LOO
// sweep predicts.
const selfMatchCutoff = 0.999

// vote runs the kNN unanimity scan on vec against the loaded index.
// Caller holds p.mu (read). Returns ok=false when no unanimous vote.
func (p *EmbeddingPrefilter) vote(vec []float64, input string) (kNNVote, bool) {
	type scored struct {
		idx   int
		score float64
	}
	neighbors := make([]scored, 0, len(p.examples))
	for i, e := range p.examples {
		s := CosineSimilarity(vec, e.Vector)
		if s >= selfMatchCutoff {
			continue // self/near-self match: not evidence, skip
		}
		if s >= p.threshold {
			neighbors = append(neighbors, scored{i, s})
		}
	}
	if len(neighbors) < p.k {
		return kNNVote{}, false
	}
	sort.Slice(neighbors, func(a, b int) bool { return neighbors[a].score > neighbors[b].score })
	neighbors = neighbors[:p.k]

	first := p.examples[neighbors[0].idx].Intent
	// topGap is the rank-1 vs rank-2 score gap -- the best margin available
	// on a FAILED vote (leaf 02: abstained rows keep an informative margin
	// for the near-miss harvest). neighbors is sorted desc, and the guard
	// requires k >= 2 for neighbors[1] to exist; with k == 1 there is no
	// rank-2 and the gap stays 0.
	topGap := 0.0
	if len(neighbors) > 1 {
		topGap = neighbors[0].score - neighbors[1].score
	}
	// QuickPlan cue guard: quickplan-vs-code/git is not decidable from
	// message text (session-state signal -- adjudication record
	// 2026-09-09). A quickplan vote without orchestration cues falls
	// through to the LLM chain, which has conversation context.
	// Suppressed (not abstained) so the observer can distinguish the two;
	// the guard logic itself is unchanged -- only observed.
	if first == string(IntentQuickPlan) && !QuickPlanCuePattern.MatchString(input) {
		return kNNVote{Intent: first, Margin: topGap, Suppressed: true}, false
	}
	floor := neighbors[0].score
	for _, nb := range neighbors {
		if p.examples[nb.idx].Intent != first {
			// Any dissenter kills the vote -- but the top-1/top-2 gap is
			// exactly the near-miss signal the outcome loop harvests, so
			// carry it out on the failed vote instead of discarding it.
			return kNNVote{Intent: first, Margin: topGap}, false
		}
		if nb.score < floor {
			floor = nb.score
		}
	}
	// Best score among examples OUTSIDE the winning k (for margin): the
	// highest-scoring example whose intent disagrees with the vote.
	// Agreeing outsiders don't threaten the vote.
	topKSet := make(map[int]struct{}, p.k)
	for _, nb := range neighbors {
		topKSet[nb.idx] = struct{}{}
	}
	// Initialize to -1: with no dissenters scored above floor, bestLosing
	// must stay BELOW the winner floor so the margin isn't understated (a
	// 0.0 init overstates the losing score when all dissenters are <0).
	bestLosing := -1.0
	for i, e := range p.examples {
		if _, inTop := topKSet[i]; inTop {
			continue
		}
		if e.Intent == first {
			continue
		}
		s := CosineSimilarity(vec, e.Vector)
		if s > bestLosing {
			bestLosing = s
		}
	}
	var agent string
	for _, nb := range neighbors {
		if e := p.examples[nb.idx]; e.Agent != "" {
			agent = e.Agent
			break
		}
	}
	return kNNVote{
		Intent:     first,
		Agent:      agent,
		Confidence: floor,
		Margin:     floor - bestLosing,
	}, true
}

// Match embeds the input and returns a direct-route Intent when the k
// nearest examples vote unanimously for one intent. nil means "no opinion"
// -- caller falls through to the LLM chain.
func (p *EmbeddingPrefilter) Match(ctx context.Context, input string) *Intent {
	return p.MatchForSession(ctx, input, "")
}

// MatchForSession is Match with session attribution (issue #41 session
// drift): when an embedding observer is wired, each healthy embedding is
// emitted with the session id so the drift detector can track the
// per-session embedding sequence. sessionID may be empty (legacy Match
// path and tests) — the observer simply receives an empty session key
// and can drop it.
func (p *EmbeddingPrefilter) MatchForSession(ctx context.Context, input, sessionID string) *Intent {
	input = strings.TrimSpace(input)
	if input == "" || !p.loadIndex(false) {
		// Empty index (or blank input): nothing to assert, nothing to
		// score -- AssertedIntent "" and zero margin (leaf 02).
		p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
		return nil
	}

	embCtx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	vec, err := p.embedder.Embed(embCtx, input)
	if err != nil {
		// Absorb the ctx error when the caller is already cancelling.
		if ctx.Err() != nil {
			p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
			return nil
		}
		p.logger.Warn("prefilter embed failed; falling through to LLM chain", "error", err)
		p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
		return nil
	}
	if p.dimension > 0 && len(vec) != p.dimension {
		p.logger.Warn("prefilter dimension mismatch; falling through",
			"got", len(vec), "want", p.dimension)
		p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
		return nil
	}

	// Embedding-pipeline health gate (issue #42): score the embedding
	// against the known-good reference set BEFORE any vote. Unhealthy =
	// degraded or unfamiliar embedding pipeline output → skip the vote
	// entirely and let the LLM chain decide (fail safe: the gate can only
	// skip prefilter work, never enable a confident route on garbage).
	// Nil check = disabled/inert (no reference file): zero overhead path.
	if p.embedHealth != nil {
		if ok, dist := p.embedHealth.Check(vec); !ok {
			p.logger.Warn("embed health check failed; falling through to LLM chain",
				"distance", dist,
				"threshold", p.embedHealth.Threshold(),
			)
			p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
			return nil
		}
	}

	// Session drift feed (issue #41): after the health gate, hand each
	// healthy embedding to the drift observer with the session id. The
	// observer is registered once at construction; an empty sessionID
	// (legacy Match path) is forwarded as-is — the drift call site drops
	// it. Never on the error/degraded paths above: drift observes only
	// embeddings that the health check accepted.
	if p.embeddingObserver != nil {
		p.embeddingObserver(sessionID, vec)
	}

	p.mu.RLock()
	defer p.mu.RUnlock()

	if p.storeDim > 0 && len(vec) != p.storeDim {
		p.logger.Warn("prefilter embedding dimension differs from index; rebuild index",
			"embedding", len(vec), "store", p.storeDim)
		p.emitVerdict(PrefilterVerdict{AssertedIntent: ""})
		return nil
	}

	// Stage-0 head dispatch (issue #34): default knn = shipped unanimity
	// vote (byte-identical legacy path); centroid = iter-16 champion
	// floor+margin gate. The verdict/veto/route tail below is shared.
	var v kNNVote
	var ok bool
	if p.head == prefilterHeadCentroid {
		v, ok = p.centroidVote(vec, input)
	} else {
		v, ok = p.vote(vec, input)
	}
	if !ok {
		if p.head == prefilterHeadCentroid {
			p.logger.Debug("prefilter centroid gate miss",
				"head", p.head,
				"floor", p.centroidFloor,
				"margin_gate", p.centroidMargin,
				"margin", v.Margin,
			)
		} else {
			p.logger.Debug("prefilter no unanimous vote",
				"k", p.k,
				"threshold", p.threshold,
				"margin", v.Margin,
			)
		}
		// Abstain (or cue-guard suppression): the margin is exactly what
		// this path used to discard -- forward it either way (leaf 02).
		// kNNVote is zero-valued here whenever no vote was even attempted
		// (sparse neighborhood), so Margin is 0 rather than garbage.
		p.emitVerdict(PrefilterVerdict{
			AssertedIntent: v.Intent,
			Suppressed:     v.Suppressed,
			Margin:         v.Margin,
		})
		return nil
	}
	confidence := v.Confidence
	if confidence > 1 {
		confidence = 1
	}
	// tfidf-veto agreement check (acceptance-passing Door-1 precision
	// upgrade): when the veto model disagrees with the kNN winner, the
	// classification falls through to the LLM chain. Disabled veto or
	// disabled model = agreement assumed (legacy behavior).
	if !p.veto.agrees(input, v.Intent) {
		p.logger.Info("prefilter veto disagreement; falling through to LLM chain",
			"knn_intent", v.Intent)
		p.emitVerdict(PrefilterVerdict{
			AssertedIntent: v.Intent,
			Suppressed:     true, // veto suppression: distinguish from abstain
			Margin:         v.Margin,
		})
		return nil
	}
	p.logger.Info("prefilter direct route",
		"intent", v.Intent,
		"agent", v.Agent,
		"k", p.k,
		"unanimity_floor", v.Confidence,
		"margin", v.Margin,
	)
	p.emitVerdict(PrefilterVerdict{
		Routed:         true,
		AssertedIntent: v.Intent,
		Confidence:     confidence,
		Margin:         v.Margin,
	})
	return &Intent{
		Type:       v.Intent,
		Confidence: confidence,
		AgentType:  v.Agent,
		Summary:    extractSummary(input),
		Method:     prefilterMethod,
	}
}

// openAIEmbedClient calls an OpenAI-compatible /v1/embeddings endpoint
// (e.g. scripts/embed_server.py serving the Qwen3-Embedding weights).
type openAIEmbedClient struct {
	baseURL string
	model   string
	http    *http.Client
}

// NewOpenAIEmbedClient targets an OpenAI-compatible embeddings API rooted
// at baseURL (e.g. "http://127.0.0.1:8090/v1").
func NewOpenAIEmbedClient(baseURL, model string, timeout time.Duration) *openAIEmbedClient {
	return &openAIEmbedClient{
		baseURL: strings.TrimRight(baseURL, "/"),
		model:   model,
		http:    &http.Client{Timeout: timeout},
	}
}

type openAIEmbedRequest struct {
	Input string `json:"input"`
	Model string `json:"model"`
}

type openAIEmbedResponse struct {
	Data []struct {
		Embedding []float64 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
}

func (c *openAIEmbedClient) Embed(ctx context.Context, text string) ([]float64, error) {
	body, err := json.Marshal(openAIEmbedRequest{Input: text, Model: c.model})
	if err != nil {
		return nil, fmt.Errorf("marshal embed request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/embeddings", bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("build embed request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("embed call: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("embed endpoint status %d: %s", resp.StatusCode, string(b))
	}
	var out openAIEmbedResponse
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return nil, fmt.Errorf("decode embed response: %w", err)
	}
	if len(out.Data) == 0 || len(out.Data[0].Embedding) == 0 {
		return nil, fmt.Errorf("embed endpoint returned no vectors")
	}
	return out.Data[0].Embedding, nil
}
