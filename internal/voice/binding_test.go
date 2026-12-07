package voice

// Leaf 12 T2/T3/T4/T6: binding - session resolve/reuse, brief injection
// once per call, turn persistence, progress events, transcript roundtrip.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
)

// fakeSessions records the session-store operations the binding makes.
type fakeSessions struct {
	mu       sync.Mutex
	created  []string
	renamed  map[string]string
	employee map[string]string
	// origin records SetOrigin stamps (session-origin-views leaf 02):
	// session id -> stamped origin value.
	origin   map[string]string
	sessions []NamedSession
	nextID   int
}

func newFakeSessions() *fakeSessions {
	return &fakeSessions{
		renamed:  make(map[string]string),
		employee: make(map[string]string),
		origin:   make(map[string]string),
	}
}

func (f *fakeSessions) Create(name string) (SessionHandle, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.nextID++
	id := "session-" + name + "-" + string(rune('a'+f.nextID)) //nolint:gosec // G115: test session id; nextID is a small bounded counter
	f.created = append(f.created, id)
	sess := NamedSession{ID: id, Name: name, ConversationID: "conv-" + id}
	f.sessions = append(f.sessions, sess)
	return SessionHandle{ID: sess.ID, ConversationID: sess.ConversationID}, nil
}

func (f *fakeSessions) List() ([]NamedSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]NamedSession, len(f.sessions))
	copy(out, f.sessions)
	return out, nil
}

func (f *fakeSessions) UpdateName(sessionID, name string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renamed[sessionID] = name
	for i := range f.sessions {
		if f.sessions[i].ID == sessionID {
			f.sessions[i].Name = name
		}
	}
	return nil
}

func (f *fakeSessions) SetEmployeeID(sessionID, employeeID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.employee[sessionID] = employeeID
	for i := range f.sessions {
		if f.sessions[i].ID == sessionID {
			f.sessions[i].EmployeeID = employeeID
		}
	}
	return nil
}

func (f *fakeSessions) SetOrigin(sessionID, origin string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.origin[sessionID] = origin
	return nil
}

// fakeTurns records prompts and returns a canned reply.
type fakeTurns struct {
	mu      sync.Mutex
	prompts []string
	reply   string
	fail    error
}

func (f *fakeTurns) Run(_ context.Context, _ SessionHandle, prompt string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return "", f.fail
	}
	f.prompts = append(f.prompts, prompt)
	return f.reply, nil
}

// captureProgress records published progress events.
type captureProgress struct {
	mu     sync.Mutex
	events []ProgressEvent
}

func (c *captureProgress) PublishProgress(ev ProgressEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.events = append(c.events, ev)
}

func (c *captureProgress) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.events)
}

// fakeCalls is a no-op CallStoreT so binding tests never touch sqlite.
type fakeCalls struct{}

func (fakeCalls) Start(_ context.Context, _ CallRecord) error                          { return nil }
func (fakeCalls) End(_ context.Context, _ string, _ string) error                      { return nil }
func (fakeCalls) AppendTranscript(_ context.Context, _ string, _ TranscriptLine) error { return nil }
func (fakeCalls) TodayTranscripts(_ context.Context, _ string) ([]CallTranscript, error) {
	return nil, nil
}
func (fakeCalls) SessionIDFor(_, _ string) (string, bool) { return "", false }

func newTestBinding(t *testing.T) (*Binding, *fakeSessions, *fakeTurns, *captureProgress) {
	t.Helper()
	sessions := newFakeSessions()
	turns := &fakeTurns{reply: "canned reply"}
	progress := &captureProgress{}
	b, err := NewBinding(BindingDeps{
		Calls:    fakeCalls{},
		Sessions: sessions,
		Turns:    turns,
		Progress: progress,
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	return b, sessions, turns, progress
}

func TestBindingSessionResolveAndReuse(t *testing.T) {
	b, sessions, _, _ := newTestBinding(t)
	ctx := context.Background()

	sid1, err := b.OnCallStart(ctx, "cc-in", "+15551230004", "emp-b", DirectionIncoming, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart inbound: %v", err)
	}
	// A second call, opposite direction, same (number, employee): same
	// session must be reused (T2).
	sid2, err := b.OnCallStart(ctx, "cc-out", "+15551230004", "emp-b", DirectionOutgoing, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart outbound: %v", err)
	}
	if sid1 != sid2 {
		t.Fatalf("session ids differ across directions: %q vs %q", sid1, sid2)
	}
	if len(sessions.created) != 1 {
		t.Fatalf("created %d sessions; want 1", len(sessions.created))
	}
	wantName := SessionName("emp-b", "+15551230004")
	if sessions.renamed[sid1] != wantName {
		t.Errorf("session name = %q; want %q", sessions.renamed[sid1], wantName)
	}
	if sessions.employee[sid1] != "emp-b" {
		t.Errorf("employee_id = %q; want emp-b", sessions.employee[sid1])
	}
	// A different employee gets a different session.
	sid3, err := b.OnCallStart(ctx, "cc-x", "+15551230004", "emp-c", DirectionIncoming, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart other employee: %v", err)
	}
	if sid3 == sid1 {
		t.Fatal("different employee must not reuse the session")
	}
	// Concurrent calls for the same pair resolve to the same session.
	var wg sync.WaitGroup
	ids := make([]string, 4)
	for i := range ids {
		wg.Add(1)
		go func(k int) {
			defer wg.Done()
			id, err := b.OnCallStart(ctx, "cc-c-"+string(rune('0'+k)), "+15551230005", "emp-d", DirectionIncoming, DayBrief{}) //nolint:gosec // G115: test ccid; k is bounded by the loop count
			if err != nil {
				t.Errorf("concurrent OnCallStart: %v", err)
				return
			}
			ids[k] = id
		}(i)
	}
	wg.Wait()
	for k, id := range ids {
		if id != ids[0] {
			t.Errorf("concurrent resolve %d = %q; want %q", k, id, ids[0])
		}
	}
}

func TestBindingTurnBriefOnceAndProgress(t *testing.T) {
	b, _, turns, progress := newTestBinding(t)
	ctx := context.Background()

	brief := DayBrief{DurableMemory: "name: Sam", ActiveGoals: []string{"answer phones"}}
	if _, err := b.OnCallStart(ctx, "cc-t", "+15551230006", "emp-e", DirectionIncoming, brief); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}

	if _, err := b.RunTurn(ctx, "cc-t", "first utterance"); err != nil {
		t.Fatalf("RunTurn 1: %v", err)
	}
	if _, err := b.RunTurn(ctx, "cc-t", "second utterance"); err != nil {
		t.Fatalf("RunTurn 2: %v", err)
	}

	turns.mu.Lock()
	p1, p2 := turns.prompts[0], turns.prompts[1]
	turns.mu.Unlock()

	if want := "[durable memory]"; !strings.Contains(p1, want) {
		t.Errorf("first prompt missing brief section %q: %q", want, p1)
	}
	if !strings.Contains(p1, "first utterance") {
		t.Errorf("first prompt missing user text: %q", p1)
	}
	if strings.Contains(p2, "[durable memory]") {
		t.Errorf("second prompt must NOT re-inject the brief: %q", p2)
	}
	if !strings.Contains(p2, "second utterance") {
		t.Errorf("second prompt missing user text: %q", p2)
	}
	// T4: exactly one progress event per final prompt.
	if got := progress.count(); got != 2 {
		t.Fatalf("progress events = %d; want 2", got)
	}
	progress.mu.Lock()
	ev := progress.events[0]
	progress.mu.Unlock()
	if ev.Kind != ProgressKindPrompt || ev.CallID != "cc-t" || ev.EmployeeID != "emp-e" {
		t.Errorf("event = %+v", ev)
	}
	if ev.At.IsZero() {
		t.Error("event At must be set")
	}
	// Say + interrupt progress paths.
	b.PublishSay("cc-t")
	b.PublishInterrupt("cc-t")
	if got := progress.count(); got != 4 {
		t.Fatalf("progress after say+interrupt = %d; want 4", got)
	}
	// Unknown call say is dropped, not panicked.
	b.PublishSay("cc-none")
	if got := progress.count(); got != 4 {
		t.Fatalf("progress after unknown-call say = %d; want 4", got)
	}
}

func TestBindingTurnUnknownCall(t *testing.T) {
	b, _, _, _ := newTestBinding(t)
	if _, err := b.RunTurn(context.Background(), "cc-none", "hello"); err == nil {
		t.Fatal("RunTurn for unknown call must error")
	}
}

func TestBindingTurnRunnerError(t *testing.T) {
	b, _, turns, _ := newTestBinding(t)
	ctx := context.Background()
	turns.fail = errors.New("llm down")
	if _, err := b.OnCallStart(ctx, "cc-f", "+15551230007", "emp-f", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}
	if _, err := b.RunTurn(ctx, "cc-f", "hello"); err == nil {
		t.Fatal("RunTurn must surface runner error")
	}
}

func TestBindingOnCallEndIdempotent(t *testing.T) {
	b, _, _, _ := newTestBinding(t)
	ctx := context.Background()
	if _, err := b.OnCallStart(ctx, "cc-e", "+15551230008", "emp-g", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}
	if err := b.OnCallEnd(ctx, "cc-e", "hangup"); err != nil {
		t.Fatalf("OnCallEnd: %v", err)
	}
	// Second end for the same ccid: no-op, no error.
	if err := b.OnCallEnd(ctx, "cc-e", "hangup"); err != nil {
		t.Fatalf("second OnCallEnd: %v", err)
	}
	// Unknown ccid: no-op.
	if err := b.OnCallEnd(ctx, "cc-none", "failed"); err != nil {
		t.Fatalf("OnCallEnd unknown: %v", err)
	}
}

func TestSessionNameShape(t *testing.T) {
	if got := SessionName("emp-1", "+15551230009"); got != "voice:emp-1:+15551230009" {
		t.Fatalf("SessionName = %q", got)
	}
	if got := FreshSessionName("emp-1", "cc-9"); got != "voice emp-1 cc-9" {
		t.Fatalf("FreshSessionName = %q", got)
	}
}

// fresh-session plan leaf 02: with the per-call fresh flag the binding
// SKIPS the (employee,target) lookup and creates a NEW session even when
// the shared named session already exists.
func TestBindingFreshSessionPerCall(t *testing.T) {
	b, sessions, _, _ := newTestBinding(t)
	ctx := context.Background()

	// Shared call first: creates the (employee, number) session.
	shared, err := b.OnCallStart(ctx, "cc-1", "+155****0010", "emp-h", DirectionIncoming, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart shared: %v", err)
	}
	if len(sessions.created) != 1 {
		t.Fatalf("created %d sessions after shared start; want 1", len(sessions.created))
	}

	// Fresh call for the SAME pair: a NEW session, not the shared one.
	fresh1, err := b.OnCallStart(ctx, "cc-2", "+155****0010", "emp-h", DirectionIncoming, DayBrief{}, true)
	if err != nil {
		t.Fatalf("OnCallStart fresh: %v", err)
	}
	if fresh1 == shared {
		t.Fatal("fresh=true must not reuse the shared session")
	}
	if len(sessions.created) != 2 {
		t.Fatalf("created %d sessions after fresh start; want 2", len(sessions.created))
	}
	if got := sessions.renamed[fresh1]; got != FreshSessionName("emp-h", "cc-2") {
		t.Errorf("fresh session name = %q; want %q", got, FreshSessionName("emp-h", "cc-2"))
	}
	if sessions.employee[fresh1] != "emp-h" {
		t.Errorf("fresh session employee_id = %q; want emp-h", sessions.employee[fresh1])
	}

	// A second fresh call: ANOTHER new session (per-call, not per-pair).
	fresh2, err := b.OnCallStart(ctx, "cc-3", "+155****0010", "emp-h", DirectionIncoming, DayBrief{}, true)
	if err != nil {
		t.Fatalf("OnCallStart fresh 2: %v", err)
	}
	if fresh2 == fresh1 || fresh2 == shared {
		t.Fatalf("each fresh call must mint its own session (got fresh2=%q fresh1=%q shared=%q)", fresh2, fresh1, shared)
	}

	// A fresh name never satisfies the shared lookup: a later NON-fresh
	// call (flag omitted AND flag=false) still resolves the original
	// shared session — byte-identical behavior.
	reuse, err := b.OnCallStart(ctx, "cc-4", "+155****0010", "emp-h", DirectionOutgoing, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart omitted flag: %v", err)
	}
	if reuse != shared {
		t.Fatalf("omitted-flag call = %q; want the shared %q (fresh sessions must not hijack the shared lookup)", reuse, shared)
	}
	reuse2, err := b.OnCallStart(ctx, "cc-5", "+155****0010", "emp-h", DirectionOutgoing, DayBrief{}, false)
	if err != nil {
		t.Fatalf("OnCallStart flag=false: %v", err)
	}
	if reuse2 != shared {
		t.Fatalf("flag=false call = %q; want the shared %q", reuse2, shared)
	}
	if len(sessions.created) != 3 {
		t.Fatalf("created %d sessions total; want 3 (1 shared + 2 fresh)", len(sessions.created))
	}
}

// recordingCalls is the fakeCalls sibling that captures every appended
// transcript line (RecordSpokenLine seam test).
type recordingCalls struct {
	fakeCalls
	mu    sync.Mutex
	lines []TranscriptLine
}

func (r *recordingCalls) AppendTranscript(_ context.Context, _ string, line TranscriptLine) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = append(r.lines, line)
	return nil
}

func (r *recordingCalls) appended() []TranscriptLine {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]TranscriptLine(nil), r.lines...)
}

// TestBindingRecordSpokenLine pins the scripted-line transcript seam
// (call local-9b2b7e4bdcf29778: the stored transcript showed only the
// LLM turn rows while the caller had heard greeting + nudges): a
// live-call text appends one assistant row; an unknown call id and
// blank text append nothing.
func TestBindingRecordSpokenLine(t *testing.T) {
	calls := &recordingCalls{}
	sessions := newFakeSessions()
	b, err := NewBinding(BindingDeps{
		Calls:    calls,
		Sessions: sessions,
		Turns:    &fakeTurns{reply: "r"},
		Progress: &captureProgress{},
	})
	if err != nil {
		t.Fatalf("NewBinding: %v", err)
	}
	ctx := context.Background()
	if _, err := b.OnCallStart(ctx, "cc-spoken", "+155****0020", "emp-sp", DirectionIncoming, DayBrief{}); err != nil {
		t.Fatalf("OnCallStart: %v", err)
	}

	if err := b.RecordSpokenLine("cc-spoken", "Are you still there?"); err != nil {
		t.Fatalf("RecordSpokenLine: %v", err)
	}
	// Blank + whitespace: no row, no error.
	if err := b.RecordSpokenLine("cc-spoken", "   "); err != nil {
		t.Fatalf("RecordSpokenLine(blank): %v", err)
	}
	// Unknown call: ErrCallNotFound (the wiring logs it, never fatal).
	if err := b.RecordSpokenLine("cc-never-started", "hi"); !errors.Is(err, ErrCallNotFound) {
		t.Fatalf("RecordSpokenLine(unknown) = %v, want ErrCallNotFound", err)
	}

	lines := calls.appended()
	if len(lines) != 1 {
		t.Fatalf("appended %d lines, want exactly 1: %+v", len(lines), lines)
	}
	if lines[0].Role != "assistant" || lines[0].Text != "Are you still there?" || lines[0].At.IsZero() {
		t.Fatalf("line = %+v, want assistant/\"Are you still there?\"/non-zero At", lines[0])
	}

	// After OnCallEnd the call state is gone: the append must NOT be
	// attempted on a dead row (unknown -> ErrCallNotFound).
	if endErr := b.OnCallEnd(ctx, "cc-spoken", "hangup"); endErr != nil {
		t.Fatalf("OnCallEnd: %v", endErr)
	}
	if err := b.RecordSpokenLine("cc-spoken", "late"); !errors.Is(err, ErrCallNotFound) {
		t.Fatalf("RecordSpokenLine(after end) = %v, want ErrCallNotFound", err)
	}
}

// TestBindingOriginStamp pins the session-origin-views leaf 02 C1 stamp
// over the e2e-unreachable voice path: a shared-session create and a
// fresh-session create both stamp origin "voice" on the minted row, and a
// REUSE of an existing session writes no new stamp (no stray overwrite of
// an EXISTING row's origin — the leaf review checklist's hard line).
func TestBindingOriginStamp(t *testing.T) {
	b, sessions, _, _ := newTestBinding(t)
	ctx := context.Background()

	// Shared resolve: creates + stamps.
	sid1, err := b.OnCallStart(ctx, "cc-o1", "+155****0030", "emp-o", DirectionIncoming, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart shared: %v", err)
	}
	if got := sessions.origin[sid1]; got != "voice" {
		t.Errorf("shared create origin = %q; want %q (C1)", got, "voice")
	}

	// Fresh resolve: a second mint, also stamped.
	sid2, err := b.OnCallStart(ctx, "cc-o2", "+155****0030", "emp-o", DirectionIncoming, DayBrief{}, true)
	if err != nil {
		t.Fatalf("OnCallStart fresh: %v", err)
	}
	if got := sessions.origin[sid2]; got != "voice" {
		t.Errorf("fresh create origin = %q; want %q (C1)", got, "voice")
	}

	// Reuse of the shared row: no new stamp call, and the recorded stamp
	// must be untouched (the reuse branch returns before any stamp).
	stampCalls := len(sessions.origin)
	sid3, err := b.OnCallStart(ctx, "cc-o3", "+155****0030", "emp-o", DirectionIncoming, DayBrief{})
	if err != nil {
		t.Fatalf("OnCallStart reuse: %v", err)
	}
	if sid3 != sid1 {
		t.Fatalf("reuse resolved %q; want %q", sid3, sid1)
	}
	if len(sessions.origin) != stampCalls {
		t.Errorf("reuse wrote %d extra origin stamps; want 0 (existing rows never restamped)",
			len(sessions.origin)-stampCalls)
	}
	if got := sessions.origin[sid1]; got != "voice" {
		t.Errorf("reused row origin = %q; want the original %q", got, "voice")
	}
}
