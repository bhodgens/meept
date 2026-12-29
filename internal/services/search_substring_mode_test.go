package services

import (
	"testing"

	"github.com/bhodgens/meept/internal/session"
)

// Focused coverage for the mode=substring search plumbing (C-G3) through the
// search service: substring mode returns mid-word hits and default remains the
// existing word-search path.
func TestSearchSubstringModePlumbing(t *testing.T) {
	t.Parallel()

	store := session.NewMemoryStore(nil)
	svc := NewSearchService(store, nil, nil, nil)

	sess, err := store.Create("substring mode session")
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := store.SaveMessages(sess.ID, []session.Message{
		{Role: "user", Content: "prefix sessionMessagesFTS suffix"},
	}); err != nil {
		t.Fatalf("SaveMessages: %v", err)
	}

	// Substring mode via SearchSemantic finds the mid-word identifier.
	resp, err := svc.SearchSemantic(t.Context(), SemanticSearchRequest{
		Query: "sessionMessages",
		Mode:  "substring",
	})
	if err != nil {
		t.Fatalf("SearchSemantic(substring): %v", err)
	}
	if resp.Mode != "substring" {
		t.Errorf("Mode = %q, want substring", resp.Mode)
	}
	found := false
	for _, r := range resp.Results {
		if r.Type == "message" && r.SessionID == sess.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("substring search returned no message hit: %+v", resp.Results)
	}

	// Substring mode via Search (keyword path) also returns the hit.
	results, err := svc.Search(t.Context(), SearchRequest{
		Query: "sessionMessages",
		Mode:  "substring",
	})
	if err != nil {
		t.Fatalf("Search(substring): %v", err)
	}
	found = false
	for _, r := range results {
		if r.Type == "message" && r.SessionID == sess.ID {
			found = true
		}
	}
	if !found {
		t.Errorf("keyword substring search returned no message hit: %+v", results)
	}

	// Default mode does not use the substring lane.
	results, err = svc.Search(t.Context(), SearchRequest{Query: "sessionMessages"})
	if err != nil {
		t.Fatalf("Search(default): %v", err)
	}
	for _, r := range results {
		if r.Type == "message" {
			t.Errorf("default mode returned substring-only message hit: %+v", r)
		}
	}
}
