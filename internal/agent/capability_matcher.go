package agent

import (
	"log/slog"
	"strings"

	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/skills"
)

// MatchResult holds the result of a capability match.
type MatchResult struct {
	// AgentID is the matched agent.
	AgentID string `json:"agent_id"`
	// Confidence is the match confidence [0.0, 1.0].
	Confidence float64 `json:"confidence"`
	// MatchType indicates how the match was made.
	MatchType string `json:"match_type"`
	// IntentType is the detected intent type.
	IntentType string `json:"intent_type"`
	// MatchedKeywords are the keywords that contributed to the match.
	MatchedKeywords []string `json:"matched_keywords,omitempty"`
	// MatchedSkill is the skill that matched (if any).
	MatchedSkill string `json:"matched_skill,omitempty"`
}

// CapabilityMatcher provides fast routing using metadata-driven matching.
// Uses CapabilityIndex for skill-based matching and minimal platform patterns.
type CapabilityMatcher struct {
	capMap          *CapabilitiesMap
	capabilityIndex *skills.CapabilityIndex
	logger          *slog.Logger
}

// CapabilityMatcherConfig holds configuration for the matcher.
type CapabilityMatcherConfig struct {
	CapabilitiesMap *CapabilitiesMap
	CapabilityIndex *skills.CapabilityIndex
	Logger          *slog.Logger
}

// NewCapabilityMatcher creates a new capability matcher.
func NewCapabilityMatcher(cfg CapabilityMatcherConfig) *CapabilityMatcher {
	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}
	return &CapabilityMatcher{
		capMap:          cfg.CapabilitiesMap,
		capabilityIndex: cfg.CapabilityIndex,
		logger:          logger,
	}
}

// Match finds the best agent for an input without using LLM.
// Returns nil if no confident match is found.
func (m *CapabilityMatcher) Match(input string) *MatchResult {
	inputLower := strings.ToLower(input)

	// Step 1: Platform introspection patterns (minimal, kept for system-level queries)
	if result := m.matchPlatformPatterns(inputLower); result != nil {
		return result
	}

	// Step 2: Skill-based matching via CapabilityIndex (metadata-driven)
	if result := m.matchByCapabilityIndex(inputLower); result != nil {
		return result
	}

	// Step 3: Agent capabilities matching
	if result := m.matchByAgentCapabilities(inputLower); result != nil {
		return result
	}

	// No confident match - return nil to fall through to LLM
	return nil
}

// matchPlatformPatterns handles system-level queries that aren't skill-based.
// This is the ONLY hardcoded matching - for platform introspection.
func (m *CapabilityMatcher) matchPlatformPatterns(inputLower string) *MatchResult {
	platformPatterns := []string{
		"what can you do",
		"what are your capabilities",
		"what tools do you have",
		"what agents are available",
		"platform status",
		"system status",
		"help me understand",
		"what are you",
		"tell me about this project",
		"tell me about the project",
		"about this project",
		"about the project",
		"describe this project",
		"describe the project",
		"what is this project",
		"what's this project",
	}

	for _, pattern := range platformPatterns {
		if strings.Contains(inputLower, pattern) {
			return &MatchResult{
				AgentID:         config.AgentIDChat,
				Confidence:      0.9,
				MatchType:       string(IntentPlatform),
				IntentType:      string(IntentPlatform),
				MatchedKeywords: []string{pattern},
			}
		}
	}

	return nil
}

// matchByCapabilityIndex uses the skill capability index for matching.
func (m *CapabilityMatcher) matchByCapabilityIndex(inputLower string) *MatchResult {
	if m.capabilityIndex == nil {
		return nil
	}

	// Get top matches from capability index
	match := m.capabilityIndex.GetTopMatch(inputLower, 0.5)
	if match == nil {
		return nil
	}

	// Require a strong signal before letting keyword matching preempt the
	// LLM classifier. With 1000+ installed skills whose names/descriptions
	// are verb-dense, task-shaped prompts ("Create a file named answer.txt")
	// accumulate incidental whole-word hits ("file", "root", "containing")
	// on ordinary description prose — counting raw hits cannot distinguish
	// those from real skill references (meept-bench smoke run, 2026-08-24).
	// Weight the signal by keyword rarity instead: each match's Weight is
	// already source-weight × IDF, so rare distinctive terms dominate.
	// Accept if: exact skill-name mention, OR total IDF weight and at least
	// one distinctive (rare) keyword clear their floors.
	const (
		minTotalWeight   = 6.0 // sum of matched keyword weights
		minDistinctiveWt = 2.5 // single best keyword must be reasonably rare
	)
	hasExactNameHit := false
	totalWeight := 0.0
	bestWeight := 0.0
	for _, km := range match.Matches {
		if strings.EqualFold(strings.TrimSpace(km.Keyword), match.Entry.Name) {
			hasExactNameHit = true
		}
		totalWeight += km.Weight
		if km.Weight > bestWeight {
			bestWeight = km.Weight
		}
	}
	if !hasExactNameHit && (totalWeight < minTotalWeight || bestWeight < minDistinctiveWt) {
		m.logger.Debug("Capability index match rejected: weak signal",
			"skill", match.Entry.Name,
			"confidence", match.Confidence,
			"matches", len(match.Matches),
			"total_weight", totalWeight,
			"best_weight", bestWeight,
			"exact_name_hit", hasExactNameHit,
		)
		return nil
	}

	// Find which agent has this skill
	agentID := m.findAgentForSkill(match.Entry.Name)
	if agentID == "" {
		agentID = config.AgentIDChat // Fallback
	}

	// Extract matched keywords
	var matchedKeywords []string
	for _, km := range match.Matches {
		matchedKeywords = append(matchedKeywords, km.Keyword)
	}

	m.logger.Debug("Capability index match",
		"skill", match.Entry.Name,
		"agent", agentID,
		"confidence", match.Confidence,
		"keywords", matchedKeywords,
	)

	return &MatchResult{
		AgentID:         agentID,
		Confidence:      match.Confidence,
		MatchType:       string(IntentSkill),
		IntentType:      string(IntentSkill),
		MatchedSkill:    match.Entry.Name,
		MatchedKeywords: matchedKeywords,
	}
}

// matchByAgentCapabilities matches against agent-level keywords from CapabilitiesMap.
func (m *CapabilityMatcher) matchByAgentCapabilities(inputLower string) *MatchResult {
	if m.capMap == nil {
		return nil
	}

	// Score each agent by keyword matches
	type agentScore struct {
		agentID         string
		score           int
		matchedKeywords []string
	}

	scores := make(map[string]*agentScore)

	for _, agentID := range m.capMap.AgentIDs() {
		caps := m.capMap.Get(agentID)
		if caps == nil {
			continue
		}

		var matched []string
		totalScore := 0

		for _, keyword := range caps.Keywords {
			kwLower := strings.ToLower(keyword)
			// Word-boundary match: substring matching let generic words
			// inside other words inflate scores ("art" in "start").
			if !strings.Contains(kwLower, " ") && wordBoundaryContains(inputLower, kwLower) {
				matched = append(matched, keyword)
				totalScore += len(keyword)
				if strings.HasPrefix(inputLower, kwLower) {
					totalScore += 10
				}
				continue
			}
			// Multi-word phrases keep substring containment.
			if strings.Contains(kwLower, " ") && strings.Contains(inputLower, kwLower) {
				matched = append(matched, keyword)
				totalScore += len(keyword)
				if strings.HasPrefix(inputLower, kwLower) {
					totalScore += 10
				}
			}
		}

		if totalScore > 0 {
			scores[agentID] = &agentScore{
				agentID:         agentID,
				score:           totalScore,
				matchedKeywords: matched,
			}
		}
	}

	if len(scores) == 0 {
		return nil
	}

	// Find best match
	var best *agentScore
	for _, s := range scores {
		if best == nil || s.score > best.score {
			best = s
		}
	}

	if best == nil || best.score < 5 {
		return nil
	}

	// Calculate confidence
	confidence := calculateKeywordConfidence(best.score, len(inputLower))

	// Get intent type
	intentType := m.getDefaultIntentType(best.agentID)

	m.logger.Debug("Agent capability match",
		"agent", best.agentID,
		"score", best.score,
		"confidence", confidence,
		"keywords", best.matchedKeywords,
	)

	return &MatchResult{
		AgentID:         best.agentID,
		Confidence:      confidence,
		MatchType:       "agent",
		IntentType:      intentType,
		MatchedKeywords: best.matchedKeywords,
	}
}

// findAgentForSkill returns the agent ID that has a skill available.
func (m *CapabilityMatcher) findAgentForSkill(skillName string) string {
	if m.capMap == nil {
		return ""
	}

	for _, agentID := range m.capMap.AgentIDs() {
		caps := m.capMap.Get(agentID)
		if caps == nil {
			continue
		}

		for _, sk := range caps.AvailableSkills {
			if strings.EqualFold(sk, skillName) {
				return agentID
			}
		}
	}
	return ""
}

// getDefaultIntentType returns the default intent type for an agent.
func (m *CapabilityMatcher) getDefaultIntentType(agentID string) string {
	// AUDIT FIX H8 (bughunt 2026-09-03): the capability builder seeds the
	// agent ID (and raw skill tags) into IntentTypes, so IntentTypes[0] was
	// usually the agent ID itself — the a13526d8 inverse mapping below was
	// unreachable in production and Intent.Type stayed polluted with agent
	// IDs (dispatch log + intent metrics corruption). Filter to entries
	// that are ACTUAL intent types and take the first real one.
	if m.capMap != nil {
		caps := m.capMap.Get(agentID)
		if caps != nil {
			for _, it := range caps.IntentTypes {
				if IsValidIntentType(it) {
					return it
				}
			}
		}
	}
	// No capability metadata (or metadata carries no valid intent type):
	// derive the intent type from the agent's natural mapping instead of
	// returning the agent id verbatim. Agent ids are not intent types —
	// leaking them into Intent.Type corrupted the dispatch log
	// (intent_type=coder/committer/video-gen) and any downstream
	// intent-type metrics.
	for _, it := range intentTypesForDefaultAgent {
		if it.DefaultAgent() == agentID {
			return string(it)
		}
	}
	return string(IntentChat)
}

// intentTypesForDefaultAgent backs getDefaultIntentType's inverse mapping
// from agent id to that agent's natural intent type.
var intentTypesForDefaultAgent = []IntentType{
	IntentCode, IntentReview, IntentDebug, IntentPlan,
	IntentAnalyze, IntentSearch, IntentExplore, IntentResearch,
	IntentGit, IntentSchedule, IntentWrite, IntentArchitect,
	IntentSkeptic, IntentLibrarian, IntentImageGen, IntentVideoGen,
	IntentImageID, IntentChat, IntentReport, IntentRecall,
}

// calculateKeywordConfidence converts a keyword score to confidence [0.0, 1.0].
func calculateKeywordConfidence(score, inputLen int) float64 {
	base := float64(score) / 50.0

	lengthFactor := 1.0 - (float64(inputLen) / 500.0)
	if lengthFactor < 0.5 {
		lengthFactor = 0.5
	}

	confidence := base * lengthFactor

	if confidence > 1.0 {
		confidence = 1.0
	}
	if confidence < 0.0 {
		confidence = 0.0
	}

	return confidence
}

// MatchWithFallback matches and provides a fallback if confidence is too low.
func (m *CapabilityMatcher) MatchWithFallback(input string, minConfidence float64) *MatchResult {
	result := m.Match(input)

	if result != nil && result.Confidence >= minConfidence {
		return result
	}

	return &MatchResult{
		AgentID:    config.AgentIDChat,
		Confidence: 0.3,
		MatchType:  "fallback",
		IntentType: string(IntentChat),
	}
}

// MatchAll returns all potential matches ranked by confidence.
func (m *CapabilityMatcher) MatchAll(input string) []*MatchResult {
	var results []*MatchResult

	inputLower := strings.ToLower(input)

	// Collect skill matches
	if m.capabilityIndex != nil {
		matches := m.capabilityIndex.Match(inputLower, 5)
		for _, match := range matches {
			agentID := m.findAgentForSkill(match.Entry.Name)
			if agentID == "" {
				agentID = config.AgentIDChat
			}

			var keywords []string
			for _, km := range match.Matches {
				keywords = append(keywords, km.Keyword)
			}

			results = append(results, &MatchResult{
				AgentID:         agentID,
				Confidence:      match.Confidence,
				MatchType:       string(IntentSkill),
				IntentType:      string(IntentSkill),
				MatchedSkill:    match.Entry.Name,
				MatchedKeywords: keywords,
			})
		}
	}

	// Collect agent capability matches
	if m.capMap != nil {
		for _, agentID := range m.capMap.AgentIDs() {
			caps := m.capMap.Get(agentID)
			if caps == nil {
				continue
			}

			var matched []string
			totalScore := 0

			for _, keyword := range caps.Keywords {
				kwLower := strings.ToLower(keyword)
				if strings.Contains(inputLower, kwLower) {
					matched = append(matched, keyword)
					totalScore += len(keyword)
				}
			}

			if totalScore > 0 {
				confidence := calculateKeywordConfidence(totalScore, len(inputLower))
				results = append(results, &MatchResult{
					AgentID:         agentID,
					Confidence:      confidence,
					MatchType:       "agent",
					IntentType:      m.getDefaultIntentType(agentID),
					MatchedKeywords: matched,
				})
			}
		}
	}

	// Sort by confidence descending (simple bubble sort for small lists)
	for i := range len(results) - 1 {
		for j := i + 1; j < len(results); j++ {
			if results[j].Confidence > results[i].Confidence {
				results[i], results[j] = results[j], results[i]
			}
		}
	}

	return results
}

// SetCapabilityIndex updates the capability index.
func (m *CapabilityMatcher) SetCapabilityIndex(ci *skills.CapabilityIndex) {
	if ci != nil {
		m.capabilityIndex = ci
	}
}

// CapabilityIndex returns the current capability index.
func (m *CapabilityMatcher) CapabilityIndex() *skills.CapabilityIndex {
	return m.capabilityIndex
}

// wordBoundaryContains reports whether word appears in s as a whole word.
// Multi-word phrases fall back to substring containment.
func wordBoundaryContains(s, word string) bool {
	if strings.Contains(word, " ") {
		return strings.Contains(s, word)
	}
	for i := 0; i+len(word) <= len(s); i++ {
		if s[i:i+len(word)] != word {
			continue
		}
		before := i == 0 || !isAlnumByte(s[i-1])
		after := i+len(word) == len(s) || !isAlnumByte(s[i+len(word)])
		if before && after {
			return true
		}
	}
	return false
}

func isAlnumByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80
}
