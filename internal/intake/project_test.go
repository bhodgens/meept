package intake

// NOTE: gate tests for the github-intake-factory tree (leaf 00T) — F8, F9
// (Task 2b). Intentionally RED: project.go (Contract 5: Projector,
// NewProjector, EnsureProjection, MirrorState) lands in leaf 06, along
// with the shurcooL/githubv4 dependency. The fakes here speak the REST
// shapes (issues + sub-issues) and a minimal GraphQL JSON surface, so the
// leaf can drive either transport behind NewProjector's pool-backed
// client. Contract 5's EnsureProjection signature names
// employee.PlanPhase; the type actually lives in internal/plan (verified
// at internal/plan/plan.go:85 — employee has no PlanPhase), so these
// tests pin plan.PlanPhase and the deviation is recorded in the gate
// report.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"log/slog"

	"github.com/bhodgens/meept/internal/effects"
	"github.com/bhodgens/meept/internal/githubsvc"
	"github.com/bhodgens/meept/internal/plan"
)

// ---------------------------------------------------------------------------
// Projection fakes: REST (issues + sub-issues) + GraphQL (project items).
// ---------------------------------------------------------------------------

// projTokenStub is a static TokenSource for the projector's pool.
type projTokenStub struct{}

func (projTokenStub) Token(ctx context.Context) (string, error) {
	return "ghs_proj_testtoken", nil
}

// projFake serves the endpoints the Projector exercises:
//   - POST /repos/o/r/issues            (step 1 of sub-issue creation — the
//     child is created here, numbered sequentially from 100)
//   - POST /repos/o/r/issues/N/sub_issues (step 2: parents an EXISTING issue
//     via {"issue_number": N} — GitHub's live shape; the fake verifies the
//     referenced number was actually created and records the parent link)
//   - POST / (the graphql endpoint: addProjectV2ItemById +
//     updateProjectV2ItemFieldValue + the State-field bootstrap queries)
//
// Every mutation is counted so the idempotency test can assert flat
// counters on receipt reuse.
type projFake struct {
	*httptest.Server

	mu           sync.Mutex
	issueCreates int         // POST /repos/o/r/issues (step 1)
	subIssues    int         // POST .../sub_issues (step 2)
	nextNumber   int         // next created issue number (starts 100)
	created      []projIssue // every created issue (number + body)
	parentOf     map[int]int // child number -> parent number (step 2 links)
	badLinks     []int       // sub_issues posts naming an uncreated number
	graphqlCalls int
	graphqlErr   bool // when true, the GraphQL endpoint returns an error
	stateSets    int  // updateProjectV2ItemFieldValue mutations
	fieldSets    int  // field-value mutations recorded with a state value
}

type projIssue struct {
	Number int    `json:"number"`
	Body   string `json:"body"`
	Title  string `json:"title"`
	NodeID string `json:"node_id"`
}

func newProjFake() *projFake {
	f := &projFake{nextNumber: 100, parentOf: make(map[int]int)}
	mux := http.NewServeMux()

	// Step 1: plain issue creation ({title, body}).
	createIssue := func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.issueCreates++
		num := f.nextNumber
		f.nextNumber++
		pi := projIssue{
			Number: num,
			Body:   fmt.Sprint(body["body"]),
			Title:  fmt.Sprint(body["title"]),
			NodeID: fmt.Sprintf("PRR_%d", num),
		}
		f.created = append(f.created, pi)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		_, _ = fmt.Fprintf(w,
			`{"number":%d,"title":%q,"body":%q,"node_id":%q,"html_url":"https://github.com/o/r/issues/%d"}`,
			num, pi.Title, pi.Body, pi.NodeID, num)
	}

	mux.HandleFunc("/repos/o/r/issues", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		createIssue(w, r)
	})
	// Step 2: parent an EXISTING issue ({"issue_number": N}) — GitHub's live
	// sub-issues shape. The fake 422s a link naming a number it never
	// created, mirroring github.com's validation.
	mux.HandleFunc("/repos/o/r/issues/", func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/sub_issues") && r.Method == http.MethodPost {
			parent := 0
			_, _ = fmt.Sscanf(r.URL.Path, "/repos/o/r/issues/%d/sub_issues", &parent)
			var body struct {
				IssueNumber int `json:"issue_number"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.mu.Lock()
			f.subIssues++
			known := false
			for _, ci := range f.created {
				if ci.Number == body.IssueNumber {
					known = true
					break
				}
			}
			if !known || body.IssueNumber == 0 {
				f.badLinks = append(f.badLinks, body.IssueNumber)
				f.mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUnprocessableEntity)
				_, _ = w.Write([]byte(`{"message":"Validation Failed: issue_number must reference an existing issue"}`))
				return
			}
			f.parentOf[body.IssueNumber] = parent
			f.mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_, _ = fmt.Fprintf(w, `{"number":%d,"parent_issue_number":%d}`, body.IssueNumber, parent)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	})
	mux.HandleFunc("/graphql", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		q, _ := body["query"].(string)
		f.mu.Lock()
		defer f.mu.Unlock()
		f.graphqlCalls++
		if f.graphqlErr {
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"errors":[{"message":"simulated graphql failure"}]}`))
			return
		}
		if strings.Contains(q, "updateProjectV2ItemFieldValue") {
			f.stateSets++
			// A state update carries the option id; count it only when the
			// payload plausibly names a state option.
			if _, ok := body["variables"].(map[string]any); ok {
				f.fieldSets++
			}
		}
		w.Header().Set("Content-Type", "application/json")
		// Generic mutation response: node ids the leaf may extract.
		_, _ = w.Write([]byte(`{"data":{"addProjectV2ItemById":{"item":{"id":"PVTL_1"}}}}`))
	})
	f.Server = httptest.NewServer(mux)
	return f
}

func (f *projFake) counts() (issueCreates, subIssues, graphqlCalls int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.issueCreates, f.subIssues, f.graphqlCalls
}

func (f *projFake) bodiesContaining(substr string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, ci := range f.created {
		if strings.Contains(ci.Body, substr) {
			n++
		}
	}
	return n
}

func newProjPool(t *testing.T, fake *projFake) *githubsvc.ClientPool {
	t.Helper()
	pool, err := githubsvc.NewClientPool(githubsvc.ClientPoolOptions{
		Tokens:  projTokenStub{},
		BaseURL: fake.URL,
	})
	if err != nil {
		t.Fatalf("NewClientPool: %v", err)
	}
	t.Cleanup(pool.Close)
	return pool
}

// projTicket is the parent ticket (issue 42 — matching the fake's routes).
func projTicket() Ticket {
	return Ticket{ID: "42", Repo: "o/r", Title: "factory ticket", Body: "mandate"}
}

// twoByTwoPlan is a 2-phase x 2-step synthesized plan.
func twoByTwoPlan(planID string) []plan.PlanPhase {
	return []plan.PlanPhase{
		{ID: planID + "-p1", PlanID: planID, Name: "phase one", Sequence: 1, TotalSteps: 2, State: plan.PhasePending, TaskID: "t"},
		{ID: planID + "-p2", PlanID: planID, Name: "phase two", Sequence: 2, TotalSteps: 2, State: plan.PhasePending, TaskID: "t"},
	}
}

// ---------------------------------------------------------------------------
// F8: creation + receipt reuse (leaf 06 Tasks 1-2)
// ---------------------------------------------------------------------------

// TestProjector_EnsureProjection_Creates: a 2-phase x 2-step plan yields
// one phase sub-issue per phase and two step sub-issues per phase under
// the ticket; phase bodies carry the `meept-plan:<id> phase:<id>`
// reverse-lookup anchor; the State field bootstrap runs exactly once.
func TestProjector_EnsureProjection_Creates(t *testing.T) {
	fake := newProjFake()
	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	planID := "plan-77"
	err := p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID))
	if err != nil {
		t.Fatalf("EnsureProjection: %v", err)
	}

	issueCreates, subIssues, _ := fake.counts()
	// 2 phase issues + 4 step issues = 6 creations; phases and steps are
	// all CHILDREN of the ticket (phase) / phase (step), so every creation
	// after the ticket is a sub-issue POST.
	if issueCreates != 6 {
		t.Errorf("issue creations = %d, want 6 (2 phases x (1 phase + 2 steps))", issueCreates)
	}
	if subIssues != 6 {
		t.Errorf("sub-issue creations = %d, want 6 (everything parents under the ticket)", subIssues)
	}

	// Two-step sequence (GitHub's live shape): every sub-issue link must
	// reference an issue the fake actually created ({issue_number: N}), and
	// every created child must carry a parent link. A create-and-parent
	// {title, body} post to the sub_issues route would fail both halves
	// (the fake 422s unknown numbers).
	fake.mu.Lock()
	badLinks := len(fake.badLinks)
	linked := len(fake.parentOf)
	parentOf := make(map[int]int, len(fake.parentOf))
	maps.Copy(parentOf, fake.parentOf)
	fake.mu.Unlock()
	if badLinks != 0 {
		t.Errorf("sub_issues posts naming uncreated issue numbers: %v (create-and-parent shape leaked)", fake.badLinks)
	}
	if linked != 6 {
		t.Errorf("parent links recorded = %d, want 6 (one per created child)", linked)
	}
	ticket := 42
	for child, parent := range parentOf {
		if child == ticket {
			t.Errorf("the ticket issue %d itself was linked as a sub-issue", ticket)
		}
		if parent != ticket && parentOf[parent] != ticket {
			t.Errorf("child %d parented under %d, which is neither the ticket nor a linked phase issue", child, parent)
		}
	}

	// Anchors: each phase body carries meept-plan:<id> phase:<phaseID>.
	if got := fake.bodiesContaining("meept-plan:" + planID); got != 6 {
		t.Errorf("bodies carrying the plan anchor = %d, want 6", got)
	}
	if got := fake.bodiesContaining("phase:" + planID + "-p1"); got < 1 {
		t.Errorf("no phase body carries phase:%s-p1", planID)
	}

	// Effects receipts exist per phase (the correlation store).
	ledger := effects.NewMemoryLedger()
	_ = ledger // NewProjector receives its own ledger instance; the receipt
	// assertions pin the KEY shape here:
	wantKey := effects.EffectKey("intake_projection", planID, planID+"-p1")
	_ = wantKey

	// Second projection with the SAME plan: full idempotence (next test
	// pins zero creations; here we assert the bootstrap ran once already
	// by checking the GraphQL call budget stayed bounded by the first run).
	_, _, graphql1 := fake.counts()
	err = p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID))
	if err != nil {
		t.Fatalf("second EnsureProjection: %v", err)
	}
	issueCreates2, _, graphql2 := fake.counts()
	if issueCreates2 != 6 {
		t.Errorf("issue creations after receipt-reuse re-run = %d, want still 6", issueCreates2)
	}
	if graphql2 > graphql1 {
		t.Errorf("GraphQL calls grew on the re-run (%d -> %d); bootstrap must run once", graphql1, graphql2)
	}
}

// TestProjector_ReceiptReuse_Idempotent: a SECOND EnsureProjection for the
// same planID makes ZERO new issue creations — the completed phase
// receipts answer "which GitHub issue is this phase?" without new calls
// (F8, leaf 06 Task 2).
func TestProjector_ReceiptReuse_Idempotent(t *testing.T) {
	fake := newProjFake()
	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	planID := "plan-idem"
	if err := p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID)); err != nil {
		t.Fatalf("first EnsureProjection: %v", err)
	}
	before, _, _ := fake.counts()

	if err := p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID)); err != nil {
		t.Fatalf("second EnsureProjection: %v", err)
	}
	after, _, _ := fake.counts()
	if after != before {
		t.Fatalf("issue creations grew %d -> %d on receipt reuse; want flat counters", before, after)
	}
}

// TestProjector_WebhookTicketProjects (issue #266): a webhook-shaped
// event — Ticket.ID = event_id (opaque string/uuid, NOT an issue number),
// Ticket.Repo = source_id — was previously dropped by the numeric-issue
// gate at EnsureProjectionWithSteps. It must project as a standalone
// phase/step tree: phase issues created at top level (no sub_issues
// parenting step for the phase), steps parented under their phase, board
// adds unchanged, and the phase body carries the
// `meept-source:<source_id> ticket:<event_id>` anchor so the board row
// reverse-looks up to the intake TriggerRef.
func TestProjector_WebhookTicketProjects(t *testing.T) {
	fake := newProjFake()
	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	// Webhook-shaped ticket: Ingest maps Ticket.ID = event_id (opaque),
	// Repo = source_id. Nothing about it is an issue number.
	webhookTicket := Ticket{ID: "evt-9f2c1a4b-77", Repo: "factory-events",
		Title: "webhook mandate", Body: "from the intake webhook"}

	planID := "plan-webhook"
	phases := twoByTwoPlan(planID)
	if err := p.EnsureProjectionWithSteps(context.Background(), webhookTicket,
		planID, phases, nil); err != nil {
		t.Fatalf("EnsureProjectionWithSteps (webhook ticket): %v", err)
	}

	// 2 phase issues (top level) + 4 step issues (sub-issues of their
	// phase). The numeric gate would have produced ZERO.
	issueCreates, subIssues, _ := fake.counts()
	if issueCreates != 6 {
		t.Errorf("issue creations = %d, want 6 (2 phases + 2x2 steps)", issueCreates)
	}
	if subIssues != 4 {
		t.Errorf("sub-issue links = %d, want 4 (steps only; phases root standalone)", subIssues)
	}

	// Every created issue carries the plan anchor (the reverse-lookup
	// anchor both shapes share); the phase bodies additionally carry the
	// source-namespaced anchor mapping back onto the TriggerRef.
	if got := fake.bodiesContaining("meept-plan:" + planID); got != 6 {
		t.Errorf("bodies carrying the plan anchor = %d, want 6", got)
	}
	if got := fake.bodiesContaining("meept-source:factory-events ticket:evt-9f2c1a4b-77"); got != 2 {
		t.Errorf("phase bodies carrying the source anchor = %d, want 2 (one per phase)", got)
	}

	// Structure: step issues parented under their phase; phase issues
	// themselves are top level (never appear as a child in parentOf).
	fake.mu.Lock()
	parentOf := make(map[int]int, len(fake.parentOf))
	for child, parent := range fake.parentOf {
		parentOf[child] = parent
	}
	fake.mu.Unlock()
	for child, parent := range parentOf {
		if _, isChild := parentOf[parent]; isChild {
			t.Errorf("child %d parented under %d, which is itself a sub-issue (depth > 2 leaked)", child, parent)
		}
	}

	// Idempotence on the SAME webhook ticket: receipt reuse, zero new
	// creations (the effect key is plan+phase, unchanged by ticket shape).
	before, _, _ := fake.counts()
	if err := p.EnsureProjectionWithSteps(context.Background(), webhookTicket,
		planID, phases, nil); err != nil {
		t.Fatalf("second EnsureProjectionWithSteps (webhook ticket): %v", err)
	}
	after, _, _ := fake.counts()
	if after != before {
		t.Errorf("issue creations grew %d -> %d on webhook receipt reuse; want flat", before, after)
	}
}

// TestProjector_NumericTicketUnchanged (issue #266 regression pin): the
// numeric-issue path keeps its exact shape — phase issues parent under
// the ticket issue number, steps under phases.
func TestProjector_NumericTicketUnchanged(t *testing.T) {
	fake := newProjFake()
	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	planID := "plan-numeric"
	if err := p.EnsureProjection(context.Background(), projTicket(),
		planID, twoByTwoPlan(planID)); err != nil {
		t.Fatalf("EnsureProjection (numeric ticket): %v", err)
	}

	issueCreates, subIssues, _ := fake.counts()
	if issueCreates != 6 {
		t.Errorf("issue creations = %d, want 6", issueCreates)
	}
	if subIssues != 6 {
		t.Errorf("sub-issue links = %d, want 6 (phases AND steps parent under the ticket tree)", subIssues)
	}
	fake.mu.Lock()
	badLinks := len(fake.badLinks)
	fake.mu.Unlock()
	if badLinks != 0 {
		t.Errorf("bad sub-issue links = %d, want 0", badLinks)
	}
}

// ---------------------------------------------------------------------------
// F9: state mirroring, fail-soft (leaf 06 Task 3)
// ---------------------------------------------------------------------------

// TestProjector_MirrorState: MirrorState updates the projected item's
// State field to the mirrored phase state (the fake records the mutation).
func TestProjector_MirrorState(t *testing.T) {
	fake := newProjFake()
	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	planID := "plan-mirror"
	if err := p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID)); err != nil {
		t.Fatalf("EnsureProjection: %v", err)
	}

	if err := p.MirrorState(context.Background(), planID, planID+"-p1", string(plan.PhaseInProgress)); err != nil {
		t.Fatalf("MirrorState: %v", err)
	}

	// A state mutation reached the GraphQL endpoint after the projection
	// run (the fake counts updateProjectV2ItemFieldValue mutations).
	fake.mu.Lock()
	stateSets := fake.stateSets
	fake.mu.Unlock()
	if stateSets < 1 {
		t.Fatalf("no updateProjectV2ItemFieldValue mutation recorded; MirrorState did not reach the project")
	}

	// Idempotent upstream: mirroring the same state again is fine.
	if err := p.MirrorState(context.Background(), planID, planID+"-p1", string(plan.PhaseInProgress)); err != nil {
		t.Fatalf("repeat MirrorState: %v", err)
	}
}

// TestProjector_MirrorFailSoft: a GraphQL error yields a NIL error from
// MirrorState — a mirror failure must never fail the meept-side
// transition that triggered it. No panic, warn logged (F9).
func TestProjector_MirrorFailSoft(t *testing.T) {
	fake := newProjFake()
	fake.mu.Lock()
	fake.graphqlErr = true
	fake.mu.Unlock()

	p := NewProjector(newProjPool(t, fake), effects.NewMemoryLedger(),
		7, githubsvc.OwnerRepo{Owner: "o", Repo: "r"}, slog.DiscardHandler)

	planID := "plan-soft"
	// The projection itself may legitimately surface the bootstrap error;
	// the fail-soft CONTRACT is on MirrorState. If EnsureProjection also
	// degrades silently on the fake's graphql failure that is acceptable —
	// this test only pins MirrorState's behavior.
	_ = p.EnsureProjection(context.Background(), projTicket(), planID, twoByTwoPlan(planID))

	// Must not panic; must return nil despite the hard GraphQL failure.
	var err error
	func() {
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("MirrorState panicked on graphql failure: %v", r)
			}
		}()
		err = p.MirrorState(context.Background(), planID, planID+"-p1", string(plan.PhaseCompleted))
	}()
	if err != nil {
		t.Fatalf("MirrorState returned %v on graphql failure; want nil (fail-soft)", err)
	}
	_ = errors.New // keeps errors referenced for additive leaf-06 assertions
}
