package memory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
)

// AmbientCandidate is a single claim/decision/prediction extracted from
// conversation by the ambient extractor.
type AmbientCandidate struct {
	Type       string   // "claim", "decision", "prediction"
	Text       string   // the extracted assertion
	Source     string   // origin tag, typically "conversation"
	Confidence float64  // 0.0-1.0
	Premises   []string // supporting premises
	Category   string   // classifier-detected category
}

// AmbientClassifierLLM is the interface the ambient extractor uses to run
// its extraction prompt. Defined locally to avoid an import cycle on
// internal/llm.
type AmbientClassifierLLM interface {
	// ExtractCandidates calls the LLM with the configured prompt and returns
	// the raw JSON body.
	ExtractCandidates(ctx context.Context, prompt string) ([]byte, error)
}

// AmbientExtractorConfig holds construction parameters for AmbientExtractor.
type AmbientExtractorConfig struct {
	Manager    *Manager
	Classifier AmbientClassifierLLM
	Logger     *slog.Logger
	// RawResponseHook, when non-nil, receives (prompt, rawBody) for every
	// classifier call — the calibration/training pair. Raw conversation
	// text: write only to gitignored paths. Nil = disabled.
	RawResponseHook func(prompt, rawBody string)

	// Claim gates (mirrors of the retired loop-level EpistemicHook gates).
	// Every consumer of Extract+WriteCandidates — the loop hook AND the
	// turn-terminal capture subscriber — gets identical filtering, so the
	// gates can no longer be skipped by a caller that forgets them
	// (bughunt 2026-10-14: the capture subscriber stored raw, unfiltered
	// candidates). Zero values match the hook's spec defaults.
	// RejectBelow hard-drops candidates under this confidence ("reject
	// band"); 0 = disabled (legacy binary behavior).
	RejectBelow float64
	// MaxPerTurn caps stored candidates per Extract window; <= 0 resolves
	// to the spec default (3).
	MaxPerTurn int
	// ExcludeCategories drops candidates in these categories.
	ExcludeCategories []string
}

// DefaultAmbientMaxPerTurn mirrors the retired hook's spec default.
const DefaultAmbientMaxPerTurn = 3

// FilterCandidates applies the configured claim gates: reject-band drop,
// category exclusion, and the per-turn cap. Returns the survivors and the
// rejected remainder (candidate + reason) for calibration logging.
func (ex *AmbientExtractor) FilterCandidates(in []AmbientCandidate) (passed []AmbientCandidate, rejected []AmbientCandidate, reasons []string) {
	maxPerTurn := ex.maxPerTurn
	if maxPerTurn <= 0 {
		maxPerTurn = DefaultAmbientMaxPerTurn
	}
	excluded := make(map[string]struct{}, len(ex.excludeCategories))
	for _, c := range ex.excludeCategories {
		excluded[c] = struct{}{}
	}
	for _, c := range in {
		switch {
		case c.Confidence < ex.rejectBelow:
			rejected = append(rejected, c)
			reasons = append(reasons, "reject_band")
		case isExcludedCategory(c.Category, excluded):
			rejected = append(rejected, c)
			reasons = append(reasons, "category")
		case len(passed) >= maxPerTurn:
			rejected = append(rejected, c)
			reasons = append(reasons, "max_per_turn")
		default:
			passed = append(passed, c)
		}
	}
	return passed, rejected, reasons
}

func isExcludedCategory(cat string, excluded map[string]struct{}) bool {
	_, ok := excluded[cat]
	return ok
}

// AmbientExtractor runs the ambient-extraction LLM prompt over a conversation
// window and persists the resulting claim candidates as auto claims.
type AmbientExtractor struct {
	manager           *Manager
	classifier        AmbientClassifierLLM
	logger            *slog.Logger
	rawHook           func(prompt, rawBody string)
	rejectBelow       float64
	maxPerTurn        int
	excludeCategories []string
}

// NewAmbientExtractor constructs an extractor from the given configuration.
func NewAmbientExtractor(cfg AmbientExtractorConfig) *AmbientExtractor {
	ex := &AmbientExtractor{
		manager:           cfg.Manager,
		classifier:        cfg.Classifier,
		logger:            cfg.Logger,
		rawHook:           cfg.RawResponseHook,
		rejectBelow:       cfg.RejectBelow,
		maxPerTurn:        cfg.MaxPerTurn,
		excludeCategories: cfg.ExcludeCategories,
	}
	if ex.logger == nil {
		ex.logger = slog.Default()
	}
	return ex
}

// ambientExtractionPromptTemplate is the LLM prompt template per spec
// section "Path B: Ambient extraction / LLM prompt template".
// SYNC REQUIREMENT: the eval harness mirrors this template verbatim as
// ambientPrompt in tools/memory-eval/grade.go — any wording change here MUST
// be applied identically there (guarded by
// TestAmbientExtractionPromptMatchesEvalHarness).
const ambientExtractionPromptTemplate = `You are an epistemic extractor. Read the following conversation segment and
extract assertions of belief (claims), forward-looking commitments (decisions),
and forecasts (predictions). For each candidate:

- Extract only assertions the USER commits to. An assistant's restatement,
  summary, or confirmation of what the user said is NOT a new candidate —
  skip it.
- Never split one assertion into fragments; each candidate must be a complete,
  self-contained assertion.
- Only extract statements the speaker is committing to, not hypotheticals,
  questions, sarcasm, jokes, or quotations of others' views.
- Skip pleasantries, agreements without content, and meta-conversation.

Return JSON array. Each element:
{
  "type": "claim" | "decision" | "prediction",
  "text": "<the assertion>",
  "source": "conversation",
  "confidence": 0.0-1.0,
  "premises": [],
  "category": "<one of: architecture, business, technical, prediction, opinion, methodology>"
}

If no candidates, return [].

Conversation:
%s`

// Extract runs the ambient extraction prompt over the given messages and
// returns filtered candidates. Returns nil, nil when the classifier is nil
// (graceful zero-value behaviour).
func (ex *AmbientExtractor) Extract(ctx context.Context, messages []string) ([]AmbientCandidate, error) {
	if ex == nil || ex.classifier == nil {
		return nil, nil
	}
	if len(messages) == 0 {
		return nil, nil
	}
	prompt := fmt.Sprintf(ambientExtractionPromptTemplate, strings.Join(messages, "\n"))
	raw, err := ex.classifier.ExtractCandidates(ctx, prompt)
	if err != nil {
		return nil, fmt.Errorf("ambient classifier call: %w", err)
	}
	if ex.rawHook != nil {
		ex.rawHook(prompt, string(raw))
	}
	candidates, err := ParseAmbientCandidates(raw)
	if err != nil {
		return nil, fmt.Errorf("parse ambient candidates: %w", err)
	}
	return candidates, nil
}

// WriteCandidates filters candidates through the configured claim gates
// (FilterCandidates) and persists each survivor as an auto-claim, returning
// the resulting memory IDs. Filtering lives HERE — not at the callers — so
// every consumer (loop hook, turn-terminal capture subscriber) gets the same
// gates (bughunt 2026-10-14: the capture subscriber stored raw candidates).
// Rejected candidates are logged at debug with their reason.
func (ex *AmbientExtractor) WriteCandidates(ctx context.Context, candidates []AmbientCandidate) ([]string, error) {
	if ex == nil || ex.manager == nil {
		return nil, errors.New("ambient extractor not configured")
	}
	passed, rejected, reasons := ex.FilterCandidates(candidates)
	for i, c := range rejected {
		reason := "unknown"
		if i < len(reasons) {
			reason = reasons[i]
		}
		ex.logger.Debug("ambient candidate rejected",
			"reason", reason, "confidence", c.Confidence, "category", c.Category)
	}
	ids := make([]string, 0, len(passed))
	for _, c := range passed {
		id, err := ex.manager.StoreClaim(ctx, Claim{
			Text:       c.Text,
			Premises:   c.Premises,
			Source:     c.Source,
			Confidence: c.Confidence,
			Status:     ClaimStatusAuto,
		})
		if err != nil {
			ex.logger.Warn("ambient write candidate failed", "error", err)
			continue
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// ErrNoAmbientArray is returned when a genuinely non-array ambient-classifier
// response is seen. A non-array response is an expected degraded shape (an
// unconstrained endpoint's prose, a chatty wrapper model) — not a system
// fault — so callers log it at DEBUG and skip any retry (issue #237).
var ErrNoAmbientArray = errors.New("no JSON array in ambient classifier response")

// ParseAmbientCandidates parses the raw JSON body returned by the LLM into
// AmbientCandidate values.
//
// Tolerated shapes (defense in depth — the grammar-constrained wire path in
// internal/llm forces the bare-array shape, but unconstrained endpoints do
// not, see tools/memory-eval findings):
//
//  1. bare JSON array (the contract shape),
//  2. an object wrapping the array under "candidates", "results", or "items",
//  3. markdown code fences around either of the above,
//  4. arbitrary prose surrounding a top-level JSON array (the first
//     bracket-balanced [...] block that unmarshals wins).
//
// Anything else is an error.
func ParseAmbientCandidates(raw []byte) ([]AmbientCandidate, error) {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" {
		return nil, errors.New("empty ambient classifier response")
	}
	trimmed = stripCodeFences(trimmed)
	// Shape 1: bare JSON array. Byte-identical to the original behavior.
	var out []AmbientCandidate
	if err := json.Unmarshal([]byte(trimmed), &out); err == nil {
		return out, nil
	}
	// Shape 2: object wrapping the array under a known key.
	var wrapper struct {
		Candidates []AmbientCandidate `json:"candidates"`
		Results    []AmbientCandidate `json:"results"`
		Items      []AmbientCandidate `json:"items"`
	}
	if err := json.Unmarshal([]byte(trimmed), &wrapper); err == nil {
		switch {
		case wrapper.Candidates != nil:
			return wrapper.Candidates, nil
		case wrapper.Results != nil:
			return wrapper.Results, nil
		case wrapper.Items != nil:
			return wrapper.Items, nil
		}
	}
	// Shape 3: prose around a JSON array (bracket-balanced scan from
	// consolidation.go — string/escape aware).
	if block := extractJSONArray(trimmed); block != "" {
		var out []AmbientCandidate
		if err := json.Unmarshal([]byte(block), &out); err == nil {
			return out, nil
		}
	}
	return nil, fmt.Errorf("unmarshal candidates: %w", ErrNoAmbientArray)
}
