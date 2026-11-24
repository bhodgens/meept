package agent

import (
	"log/slog"
	"slices"
	"strings"
	"sync"

	"github.com/bhodgens/meept/internal/session"
)

// TopicDetector identifies conversation topics from user input using
// keyword-scoring heuristics. It is safe for concurrent use.
type TopicDetector struct {
	mu           sync.RWMutex
	keywords     map[string][]string // topic -> keywords
	topicOrder   []string            // declaration order: the tie-break priority
	defaultTopic string
	logger       *slog.Logger
}

// TopicDetectorOption configures a TopicDetector.
type TopicDetectorOption func(*TopicDetector)

// WithTopicKeywords adds keywords for the given topic.
func WithTopicKeywords(topic string, keywords []string) TopicDetectorOption {
	return func(td *TopicDetector) {
		if _, seen := td.keywords[topic]; !seen {
			td.topicOrder = append(td.topicOrder, topic)
		}
		td.keywords[topic] = append(td.keywords[topic], keywords...)
	}
}

// WithDefaultTopic sets the default topic returned when no keywords match.
func WithDefaultTopic(topic string) TopicDetectorOption {
	return func(td *TopicDetector) {
		td.defaultTopic = topic
	}
}

// WithLogger sets the logger used for debug-level topic scoring output.
func WithLogger(l *slog.Logger) TopicDetectorOption {
	return func(td *TopicDetector) {
		if l != nil {
			td.logger = l
		}
	}
}

// NewTopicDetector creates a TopicDetector with the default keyword
// categories used by the thread-based context partitioning system.
//
// The default categories are:
//
//	"work"      – task, feature, bug, code, build, deploy, api
//	"code"      – debug, error, panic, compile, test
//	"food"      – lunch, dinner, food, eat, recipe, restaurant
//	"personal"  – weekend, vacation, hobby, shopping
//	"health"    – workout, gym, exercise, running, diet, sleep
//
// The default fallback topic is "general".
func NewTopicDetector(opts ...TopicDetectorOption) *TopicDetector {
	td := &TopicDetector{
		keywords: map[string][]string{
			"work":     {"task", "feature", "bug", "code", "build", "deploy", "api", "function", "method", "endpoint"},
			"code":     {"debug", "error", "panic", "stack trace", "compile", "test", "lint"},
			"food":     {"lunch", "dinner", "breakfast", "food", "eat", "recipe", "restaurant", "cook", "hungry"},
			"personal": {"weekend", "vacation", "hobby", "shopping", "family", "friend", "party", "travel"},
			"health":   {"workout", "gym", "exercise", "running", "diet", "sleep", "doctor", "medicine"},
		},
		// Declaration order doubles as the tie-break priority in Detect
		// (work > code > food > personal > health). Map iteration order is
		// deliberately NOT consulted: a tied input used to resolve to a
		// random topic per call, so two consecutive turns of one session
		// could land on different threads (different Conversation objects),
		// silently splitting the transcript and starving the DSH-1 fork
		// seed (Linux-only e2e flake, TestT8_ForkSeedGate).
		topicOrder:   []string{"work", "code", "food", "personal", "health"},
		defaultTopic: "general",
		logger:       slog.Default(),
	}

	for _, opt := range opts {
		opt(td)
	}

	return td
}

// Detect returns the topic label that best matches the given input.
// It scores every topic by the number of keyword matches (after
// lower-casing the input) and returns the topic with the highest score.
// When two topics tie, the earlier topic in declaration order wins -
// deterministically, never by map iteration order, so the same input
// always routes to the same thread. The default topic is returned when
// all scores are zero.
//
// Detect is safe for concurrent use.
func (td *TopicDetector) Detect(input string) string {
	td.mu.RLock()
	defer td.mu.RUnlock()

	lowerInput := strings.ToLower(input)

	bestTopic := td.defaultTopic
	bestScore := 0

	// Iterate in stable declaration order so a tied score resolves the
	// same way on every call (the previous map-iteration scan made the
	// winner random per call on tied inputs). Topics added straight to
	// the keywords map (test seams, late configuration) are scanned
	// after the declared ones, in alphabetical order - still deterministic.
	order := td.topicOrder
	if len(td.keywords) > len(order) {
		extra := make([]string, 0, len(td.keywords)-len(order))
		for topic := range td.keywords {
			if !slices.Contains(order, topic) {
				extra = append(extra, topic)
			}
		}
		slices.Sort(extra)
		order = append(append([]string(nil), order...), extra...)
	}
	for _, topic := range order {
		keywords := td.keywords[topic]
		score := 0
		for _, kw := range keywords {
			// Word-boundary match: substring matching made "create" hit the
			// food keyword "eat" (meept-bench smoke run, 2026-08-24),
			// misrouting threads by topic.
			if containsWordBoundary(lowerInput, kw) {
				score++
			}
		}
		if td.logger != nil && score > 0 {
			td.logger.Debug("topic detector score", "topic", topic, "score", score)
		}
		if score > bestScore {
			bestScore = score
			bestTopic = topic
		}
	}

	return bestTopic
}

// GenerateThreadID creates a deterministic thread ID from a session ID
// and topic label, using the last 4 runes of sessionID (or the full
// string if shorter than 4 characters).
//
// The topic is slug-sanitized (session.ThreadSlug) so a label carrying
// "-thread-", a '.' or a path separator cannot mint a thread id whose
// unwrapped base (see session.ResolveThreadConversationID) is not a real
// conversation id. Determinism is preserved: the same topic always yields
// the same slug.
func (td *TopicDetector) GenerateThreadID(sessionID, topic string) string {
	suffix := sessionID
	if len(suffix) > 4 {
		suffix = suffix[len(suffix)-4:]
	}
	return "thread-" + session.ThreadSlug(topic) + "-" + suffix
}

// containsWordBoundary reports whether keyword appears in s as a whole
// word (multi-word phrases fall back to substring containment).
func containsWordBoundary(s, keyword string) bool {
	if strings.Contains(keyword, " ") {
		return strings.Contains(s, keyword)
	}
	for i := 0; i+len(keyword) <= len(s); i++ {
		if s[i:i+len(keyword)] != keyword {
			continue
		}
		before := i == 0 || !isAlnum(s[i-1])
		after := i+len(keyword) == len(s) || !isAlnum(s[i+len(keyword)])
		if before && after {
			return true
		}
	}
	return false
}

func isAlnum(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80
}
