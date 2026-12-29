package services

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"

	"github.com/bhodgens/meept/internal/memory"
	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/session/archive"
	"github.com/bhodgens/meept/internal/task"
)

// SearchResult represents a single search result from any scope.
type SearchResult struct {
	Type      string  `json:"type"` // "session", "task", "memory", "plan", "message"
	ID        string  `json:"id"`
	Title     string  `json:"title"`
	Snippet   string  `json:"snippet"`
	Relevance float64 `json:"relevance"`
	// SessionID is set for "message" results so clients can navigate to
	// the containing session. Empty for other types.
	SessionID string `json:"session_id,omitempty"`
}

// SearchRequest contains parameters for a cross-scope search.
type SearchRequest struct {
	Query string `json:"query"`
	Scope string `json:"scope,omitempty"` // "sessions", "tasks", "memories", "plans", or "all" (default)
	Limit int    `json:"limit,omitempty"` // max results per scope before ranking (default 20 total)
	// Mode selects the message search index: "" (default word search) or
	// "substring" (FTS5 trigram substring search over session messages).
	Mode string `json:"mode,omitempty"`
	// IncludeArchives opts into archive fan-out for session metadata and
	// message search (session-fidelity C-H3). Nil means use the configured
	// session.aging.search_archives default (false = hot-only).
	IncludeArchives *bool `json:"include_archives,omitempty"`
}

// archiveMessageSearcher is the archive-aware search capability the
// ArchivedStore facade exposes (session-fidelity C-H2). Hot-only stores do not
// implement it and fall back to their normal Store methods.
type archiveMessageSearcher interface {
	SearchMessagesWithArchives(ctx context.Context, query string, limit int, sessionID string) ([]session.MessageSearchResult, error)
	SearchMessagesSubstringWithArchives(ctx context.Context, query string, limit int, sessionID string) ([]session.MessageSearchResult, error)
}

// archiveSessionLister is the archive-aware session list capability.
type archiveSessionLister interface {
	ListWithArchives(ctx context.Context, filter archive.SessionFilter) ([]session.Session, error)
}

// SearchService performs full-text search across sessions, tasks, memories, and plans.
type SearchService struct {
	sessionStore session.Store
	taskRegistry *task.Registry
	memoryMgr    *memory.Manager
	planStore    plan.PlanStore
	// searchArchives is the configured default for include_archives
	// (session.aging.search_archives; false = hot-only).
	searchArchives bool
}

// SetSearchArchivesDefault configures the default archive fan-out posture for
// requests that omit include_archives (session-fidelity C-H3). Nil-safe.
func (s *SearchService) SetSearchArchivesDefault(enabled bool) {
	if s != nil {
		s.searchArchives = enabled
	}
}

// shouldSearchArchives resolves an explicit include_archives override against
// the configured default.
func (s *SearchService) shouldSearchArchives(override *bool) bool {
	if override != nil {
		return *override
	}
	return s.searchArchives
}

// NewSearchService creates a search service. Nil dependencies are allowed;
// the corresponding scopes will simply return no results.
func NewSearchService(
	sessionStore session.Store,
	taskRegistry *task.Registry,
	memoryMgr *memory.Manager,
	planStore plan.PlanStore,
) *SearchService {
	return &SearchService{
		sessionStore: sessionStore,
		taskRegistry: taskRegistry,
		memoryMgr:    memoryMgr,
		planStore:    planStore,
	}
}

// Search searches across the requested scopes and returns combined results ranked by relevance.
func (s *SearchService) Search(ctx context.Context, req SearchRequest) ([]SearchResult, error) {
	if req.Query == "" {
		return nil, wrapError("search", "Search", ErrInvalidInput)
	}

	if req.Scope == "" {
		req.Scope = "all"
	}

	totalLimit := req.Limit
	if totalLimit <= 0 {
		totalLimit = 20
	}

	var allResults []SearchResult
	includeArchives := s.shouldSearchArchives(req.IncludeArchives)

	query := strings.ToLower(req.Query)

	if req.Scope == "all" || req.Scope == "sessions" {
		allResults = append(allResults, s.searchSessions(ctx, query, includeArchives)...)
	}
	// Substring mode adds a session-message lane backed by the FTS5 trigram
	// index; the default word-search behavior is unchanged.
	if req.Mode == "substring" && req.Scope != "tasks" && req.Scope != "memories" && req.Scope != "plans" && s.sessionStore != nil {
		var (
			ms  []session.MessageSearchResult
			err error
		)
		if searcher, ok := s.sessionStore.(archiveMessageSearcher); ok && includeArchives {
			ms, err = searcher.SearchMessagesSubstringWithArchives(ctx, req.Query, totalLimit, "")
		} else {
			ms, err = s.sessionStore.SearchMessagesSubstring(ctx, req.Query, totalLimit, "")
		}
		if err != nil {
			slog.Default().Warn("search.keyword: session substring search failed", "error", err)
		} else {
			allResults = append(allResults, sessionResultsToSearchResults(ms)...)
		}
	}
	if req.Scope == "all" || req.Scope == "tasks" {
		allResults = append(allResults, s.searchTasks(ctx, query)...)
	}
	if req.Scope == "all" || req.Scope == "memories" {
		allResults = append(allResults, s.searchMemories(ctx, query)...)
	}
	if req.Scope == "all" || req.Scope == "plans" {
		allResults = append(allResults, s.searchPlans(ctx, query)...)
	}

	// Sort by relevance descending, then by type for stable ordering
	sort.SliceStable(allResults, func(i, j int) bool {
		if allResults[i].Relevance != allResults[j].Relevance {
			return allResults[i].Relevance > allResults[j].Relevance
		}
		return allResults[i].Type < allResults[j].Type
	})

	if len(allResults) > totalLimit {
		allResults = allResults[:totalLimit]
	}

	return allResults, nil
}

// searchSessions searches session names and descriptions by keyword.
// includeArchives fans the scan out over archive-resident session metadata
// through the facade's ListWithArchives capability (default hot-only).
func (s *SearchService) searchSessions(ctx context.Context, query string, includeArchives bool) []SearchResult {
	if s.sessionStore == nil {
		return nil
	}

	var sessions []*session.Session
	if includeArchives {
		if lister, ok := s.sessionStore.(archiveSessionLister); ok {
			if rows, err := lister.ListWithArchives(ctx, archive.SessionFilter{}); err == nil {
				sessions = make([]*session.Session, 0, len(rows))
				for i := range rows {
					sessions = append(sessions, &rows[i])
				}
			} else {
				slog.Default().Warn("search: ListWithArchives failed; falling back to hot list", "error", err)
			}
		}
	}
	if sessions == nil {
		var err error
		sessions, err = s.sessionStore.List()
		if err != nil {
			return nil
		}
	}

	var results []SearchResult
	for _, sess := range sessions {
		score := keywordRelevance(query, sess.Name, sess.Description)
		if score > 0 {
			snippet := sess.Description
			if snippet == "" {
				snippet = sess.Name
			}
			if len(snippet) > 200 {
				snippet = snippet[:200] + "..."
			}
			results = append(results, SearchResult{
				Type:      "session",
				ID:        sess.ID,
				Title:     sess.Name,
				Snippet:   snippet,
				Relevance: score,
			})
		}
	}
	return results
}

// searchTasks searches task names and descriptions by keyword.
func (s *SearchService) searchTasks(ctx context.Context, query string) []SearchResult {
	if s.taskRegistry == nil {
		return nil
	}

	tasks, err := s.taskRegistry.List(ctx, nil, 100)
	if err != nil {
		return nil
	}

	var results []SearchResult
	for _, t := range tasks {
		score := keywordRelevance(query, t.Name, t.Description)
		if score > 0 {
			snippet := t.Description
			if snippet == "" {
				snippet = t.Name
			}
			if len(snippet) > 200 {
				snippet = snippet[:200] + "..."
			}
			results = append(results, SearchResult{
				Type:      "task",
				ID:        t.ID,
				Title:     t.Name,
				Snippet:   snippet,
				Relevance: score,
			})
		}
	}
	return results
}

// searchMemories uses the memory manager's FTS5 search.
func (s *SearchService) searchMemories(ctx context.Context, query string) []SearchResult {
	if s.memoryMgr == nil {
		return nil
	}

	memResults, err := s.memoryMgr.Search(ctx, memory.MemoryQuery{
		Query: query,
		Limit: 20,
	})
	if err != nil {
		return nil
	}

	var results []SearchResult
	for _, mr := range memResults {
		snippet := mr.Memory.Content
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		title := mr.Memory.Category
		if title == "" {
			title = string(mr.Memory.Type)
		}
		results = append(results, SearchResult{
			Type:      "memory",
			ID:        mr.Memory.ID,
			Title:     title,
			Snippet:   snippet,
			Relevance: mr.RelevanceScore,
		})
	}
	return results
}

// searchPlans searches plan titles and descriptions by keyword.
func (s *SearchService) searchPlans(ctx context.Context, query string) []SearchResult {
	if s.planStore == nil {
		return nil
	}

	plans, err := s.planStore.ListPlans(ctx, "", 100)
	if err != nil {
		return nil
	}

	var results []SearchResult
	for _, p := range plans {
		score := keywordRelevance(query, p.Title, p.Description)
		if score > 0 {
			snippet := p.Description
			if snippet == "" {
				snippet = p.Title
			}
			if len(snippet) > 200 {
				snippet = snippet[:200] + "..."
			}
			results = append(results, SearchResult{
				Type:      "plan",
				ID:        p.ID,
				Title:     p.Title,
				Snippet:   snippet,
				Relevance: score,
			})
		}
	}
	return results
}

// keywordRelevance computes a simple relevance score [0,1] for a query against
// title and description fields. It checks for exact substring matches and
// weights title matches higher than description matches.
func keywordRelevance(query, title, desc string) float64 {
	lowerTitle := strings.ToLower(title)
	lowerDesc := strings.ToLower(desc)

	if lowerTitle == "" && lowerDesc == "" {
		return 0
	}

	var score float64

	// Title match (higher weight)
	if strings.Contains(lowerTitle, query) {
		score += 0.8
		// Exact title match gets the highest score
		if lowerTitle == query {
			score += 0.2
		}
		// Word boundary match bonus
		if strings.Contains(" "+lowerTitle+" ", " "+query+" ") {
			score += 0.1
		}
	}

	// Description match (lower weight)
	if strings.Contains(lowerDesc, query) {
		score += 0.4
	}

	return score
}

// SemanticSearchRequest contains parameters for a semantic+keyword search.
type SemanticSearchRequest struct {
	Query string `json:"query"`
	Scope string `json:"scope,omitempty"` // "all", "sessions", "messages", "memories", "tasks", "plans"
	Limit int    `json:"limit,omitempty"`
	// Mode selects the message search index: "" (default word search) or
	// "substring" (FTS5 trigram substring search over session messages).
	Mode string `json:"mode,omitempty"`
	// IncludeArchives opts into archive fan-out for session metadata and
	// message keyword search (session-fidelity C-H3). Nil means use the
	// configured session.aging.search_archives default (false = hot-only).
	IncludeArchives *bool `json:"include_archives,omitempty"`
}

// SemanticSearchResponse is the result of a SearchSemantic call.
type SemanticSearchResponse struct {
	Results []SearchResult `json:"results"`
	Mode    string         `json:"mode"` // "semantic" or "keyword" (fallback)
	Err     string         `json:"err,omitempty"`
}

// SearchSemantic performs a semantic search across the requested scopes.
// If no embedding provider is available or the embedding call fails, it
// falls back to keyword search and sets Mode = "keyword" in the response.
func (s *SearchService) SearchSemantic(ctx context.Context, req SemanticSearchRequest) (SemanticSearchResponse, error) {
	if req.Query == "" {
		return SemanticSearchResponse{}, wrapError("search", "SearchSemantic", ErrInvalidInput)
	}
	if req.Scope == "" {
		req.Scope = "all"
	}
	// "sessions" and "messages" both map to the session message store;
	// accept either alias. Keep the original scope so the session
	// title/description lane below still fires for "sessions".
	origScope := req.Scope
	scope := req.Scope
	if scope == "sessions" {
		scope = "messages"
	}
	totalLimit := req.Limit
	if totalLimit <= 0 {
		totalLimit = 20
	}

	// Determine whether semantic mode is available.
	var queryEmb []float32
	mode := "semantic"
	semanticOK := true
	substringMode := req.Mode == "substring"
	if substringMode {
		semanticOK = false
		mode = "substring"
	} else if s.memoryMgr == nil {
		semanticOK = false
	} else if embedder := s.memoryMgr.Embedder(); embedder == nil {
		semanticOK = false
	} else {
		emb, err := embedder.GenerateEmbedding(ctx, req.Query)
		if err != nil || len(emb) == 0 {
			semanticOK = false
		} else {
			queryEmb = emb
		}
	}
	if !semanticOK && !substringMode {
		mode = "keyword"
	}

	var allResults []SearchResult
	var errs []string // collected non-fatal error messages
	lowerQuery := strings.ToLower(req.Query)
	includeArchives := s.shouldSearchArchives(req.IncludeArchives)

	// messages scope: session message content
	if scope == "all" || scope == "messages" {
		if semanticOK {
			ms, err := s.sessionStore.SearchMessagesSemantic(ctx, queryEmb, totalLimit)
			if err == nil {
				allResults = append(allResults, sessionResultsToSearchResults(ms)...)
			} else if !errors.Is(err, session.ErrSemanticUnavailable) {
				// Unexpected error — log and record, then fall through to keyword.
				slog.Default().Warn("search.semantic: session semantic search failed",
					"scope", "messages", "error", err)
				errs = append(errs, err.Error())
			}
		}
		// Always also run keyword on messages: FTS covers everything and
		// complements vector hits with exact-match boosts. In substring mode
		// the trigram index replaces the porter word index.
		if s.sessionStore != nil {
			var ms []session.MessageSearchResult
			var err error
			searcher, hasArchiveSearch := s.sessionStore.(archiveMessageSearcher)
			switch {
			case substringMode && includeArchives && hasArchiveSearch:
				ms, err = searcher.SearchMessagesSubstringWithArchives(ctx, req.Query, totalLimit, "")
			case substringMode:
				ms, err = s.sessionStore.SearchMessagesSubstring(ctx, req.Query, totalLimit, "")
			case includeArchives && hasArchiveSearch:
				ms, err = searcher.SearchMessagesWithArchives(ctx, req.Query, totalLimit, "")
			default:
				ms, err = s.sessionStore.SearchMessages(ctx, req.Query, totalLimit)
			}
			if err != nil {
				slog.Default().Warn("search.semantic: session keyword search failed",
					"scope", "messages", "error", err)
				errs = append(errs, err.Error())
			} else {
				allResults = append(allResults, sessionResultsToSearchResults(ms)...)
			}
		}
		// Also include session name/description keyword matches for the
		// "all"/"sessions" scope so users can find a session by title.
		if (origScope == "all" || origScope == "sessions") && s.sessionStore != nil {
			allResults = append(allResults, s.searchSessions(ctx, lowerQuery, includeArchives)...)
		}
	}

	if scope == "all" || scope == "memories" {
		if semanticOK && s.memoryMgr != nil {
			mem, err := s.memoryMgr.SearchSemantic(ctx, req.Query, totalLimit)
			if err != nil {
				slog.Default().Warn("search.semantic: memory semantic search failed",
					"scope", "memories", "error", err)
				errs = append(errs, err.Error())
			} else {
				allResults = append(allResults, memoryResultsToSearchResults(mem)...)
			}
		} else if s.memoryMgr != nil {
			allResults = append(allResults, s.searchMemories(ctx, lowerQuery)...)
		}
	}

	if scope == "all" || scope == "tasks" {
		allResults = append(allResults, s.searchTasks(ctx, lowerQuery)...)
	}

	if scope == "all" || scope == "plans" {
		allResults = append(allResults, s.searchPlans(ctx, lowerQuery)...)
	}

	// De-duplicate by (Type, ID) keeping the highest relevance.
	allResults = dedupeAndSort(allResults)
	if len(allResults) > totalLimit {
		allResults = allResults[:totalLimit]
	}

	resp := SemanticSearchResponse{
		Results: allResults,
		Mode:    mode,
	}
	if len(errs) > 0 {
		resp.Err = strings.Join(errs, "; ")
	}
	return resp, nil
}

func sessionResultsToSearchResults(ms []session.MessageSearchResult) []SearchResult {
	if len(ms) == 0 {
		return nil
	}
	out := make([]SearchResult, 0, len(ms))
	for _, m := range ms {
		title := m.Role
		if title == "" {
			title = "message"
		}
		snippet := m.Snippet
		if snippet == "" {
			snippet = m.Content
		}
		out = append(out, SearchResult{
			Type:      "message",
			ID:        fmt.Sprintf("%s:%d", m.SessionID, m.MessageID),
			Title:     title,
			Snippet:   snippet,
			Relevance: clampRelevance(m.Relevance),
			SessionID: m.SessionID,
		})
	}
	return out
}

func memoryResultsToSearchResults(mem []memory.MemoryResult) []SearchResult {
	if len(mem) == 0 {
		return nil
	}
	out := make([]SearchResult, 0, len(mem))
	for _, mr := range mem {
		snippet := mr.Memory.Content
		if len(snippet) > 200 {
			snippet = snippet[:200] + "..."
		}
		title := mr.Memory.Category
		if title == "" {
			title = string(mr.Memory.Type)
		}
		out = append(out, SearchResult{
			Type:      "memory",
			ID:        mr.Memory.ID,
			Title:     title,
			Snippet:   snippet,
			Relevance: clampRelevance(mr.RelevanceScore),
		})
	}
	return out
}

func clampRelevance(r float64) float64 {
	if r < 0 {
		return 0
	}
	if r > 1 {
		return 1
	}
	return r
}

func dedupeAndSort(results []SearchResult) []SearchResult {
	if len(results) == 0 {
		return results
	}
	byKey := make(map[string]int, len(results))
	out := make([]SearchResult, 0, len(results))
	for _, r := range results {
		key := r.Type + ":" + r.ID
		if idx, ok := byKey[key]; ok {
			if r.Relevance > out[idx].Relevance {
				out[idx] = r
			}
		} else {
			byKey[key] = len(out)
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Relevance != out[j].Relevance {
			return out[i].Relevance > out[j].Relevance
		}
		return out[i].Type < out[j].Type
	})
	return out
}
