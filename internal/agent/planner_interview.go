package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/bhodgens/meept/internal/plan"
	"github.com/bhodgens/meept/internal/session"
	"github.com/bhodgens/meept/internal/task"
	"github.com/bhodgens/meept/pkg/models"
)

// coldInterviewScanLimit bounds the planning-task scan the restart-miss
// answer path runs per unmatched message (bughunt L8). Planning-state
// tasks are a handful in practice; the cap keeps the fallback query cost
// bounded on pathological stores.
const coldInterviewScanLimit = 200

// coldInterviewClaims guards the restart-miss cold-resume path against
// double delivery: the in-memory waiter map is empty after a restart, so
// the atomic consume that protects the hot path does not cover the cold
// path. Keyed by task id, valued at the claim time; claims older than the
// wait window are stale (a fresh interview re-arm after a second restart
// within the window falls through like the pre-fix shape — documented
// limitation of this LOW-finding fix, not a regression).
var coldInterviewClaims sync.Map

// coldInterviewArmed is the cheap precondition gating the restart-miss
// store scan (bughunt A-6/L2 fixwave 2026-11-27): DeliverInterviewAnswer
// runs on EVERY chat turn before classification, the waiter miss is the
// COMMON case, and the ungated shape paid a planning-task table scan plus
// N GetByID reads per ordinary turn. It counts interview blocks this
// process has successfully PERSISTED (incremented by StoreInterviewState
// on a successful write, decremented by ClearInterviewState on a
// successful delete): at zero, no persisted block can exist that this
// process wrote, so the scan cannot match and is skipped entirely. A
// daemon restart clears process memory by construction — the same event
// that makes the cold path reachable also disarms the gate — so the
// gate trades one documented window (a user's FIRST answer after a
// restart falls through as an ordinary turn; the L8 recovery stays live
// for interviews armed after boot, which the L8 pin arms through
// StoreInterviewState) for a zero-scan steady state. It is a counter, not
// a bool, so two concurrent interviews stay armed until BOTH resolve.
var coldInterviewArmed atomic.Int64

// Interview pause surfacing + answer seam (interactive-usability leaf 04,
// master contract C-3): the planner's design-interview pause becomes
// visible and answerable through the ordinary chat surfaces.
//
// Persisted shape (frozen; consumers may rely on the key): a
// session_messages row with role=assistant, content = the formatted
// questions, and metadata.planner_interview = task_id. The next user
// message in the same conversation is matched to the waiting planner and
// delivered as answers; the planner resumes decomposition through the
// EXISTING interview machinery (PlanningCtx.InterviewAnswers ->
// InterviewCompleted). No new bus topic; no WS schema change.
//
// State shape: the task's planning-state metadata gains a
// planner_interview block while the interview waits. TurnStateFunc
// (internal/agent/turn_watchdog.go C7 exemption) reads it so a waiting
// interview is exempt from staleness reaping; the handler's answer
// lookup reads the same block instead of scanning session messages.

// PlannerInterviewMetaKey is the session-message metadata key that marks
// an assistant message as a planner interview pause. The value is the
// owning task id.
const PlannerInterviewMetaKey = "planner_interview"

// interviewWaitWindow bounds how long a parked interview stays exempt
// from watchdog reaping before it degrades to a normal stale turn. There
// is deliberately NO config knob yet: the interview is a human-in-the
// loop pause and a long wait is correct behavior; the window only bounds
// an orphaned interview nobody will ever answer.
const interviewWaitWindow = 24 * time.Hour

// plannerInterviewState is the task-metadata block written at the pause
// point and cleared on answer delivery. It is the single source of truth
// for "is this task awaiting interview answers" — both the handler's
// answer seam and the watchdog's exemption consult it, so they can never
// disagree about which tasks wait.
type plannerInterviewState struct {
	TaskID     string   `json:"task_id"`
	SessionID  string   `json:"session_id,omitempty"`
	Questions  []string `json:"questions"`
	SentAt     string   `json:"sent_at"`
	AnsweredBy string   `json:"answered_by,omitempty"`
}

// InterviewMessageSink is the session-persistence lane the planner uses
// to publish interview questions as chat-visible history: SaveMessages
// semantics over one assistant entry. Production wires the session store
// through SetInterviewMessageSink; tests capture the message.
type InterviewMessageSink func(sessionID string, msg session.Message) error

// SetInterviewMessageSink wires the session-store lane for interview
// question persistence. Nil-guarded per the setter convention; nil
// disables persistence (the pause still parks and answers still resume).
func (sp *StrategicPlanner) SetInterviewMessageSink(sink InterviewMessageSink) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	sp.interviewMessageSink = sink
	sp.mu.Unlock()
}

// interviewSink reads the sink nil-safely under the planner mutex.
func (sp *StrategicPlanner) interviewSink() InterviewMessageSink {
	if sp == nil {
		return nil
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	return sp.interviewMessageSink
}

// formatInterviewQuestions renders the questions as user-facing chat
// text. Numbered, plain (ASCII only per repo convention), with the
// reply-to-continue instruction so the surface teaches the answer path.
func formatInterviewQuestions(questions []string) string {
	var b strings.Builder
	b.WriteString("I need a few answers before I can plan this task:\n")
	for i, q := range questions {
		fmt.Fprintf(&b, "\n%d. %s", i+1, q)
	}
	b.WriteString("\n\nReply to continue with your answers.")
	return b.String()
}

// StoreInterviewState writes the waiting-interview block into the task's
// metadata and stamps the waiting-since time. Best-effort: persistence
// failures degrade to the in-memory waiter (logged, never fatal — the
// pause itself already happened). A SUCCESSFUL write arms the cold-scan
// gate (coldInterviewArmed): the persisted block is exactly what the
// restart-miss scan matches, so arming at the write keeps the gate and
// the store truthful together.
func (sp *StrategicPlanner) StoreInterviewState(t *task.Task, req PlanRequest, st *plannerInterviewState) {
	st.SentAt = time.Now().UTC().Format(time.RFC3339)
	if b, err := json.Marshal(st); err == nil && sp.taskStore != nil {
		meta := map[string]any{}
		if len(t.Metadata) > 0 {
			if err := json.Unmarshal(t.Metadata, &meta); err != nil {
				meta = map[string]any{}
			}
		}
		meta["planner_interview"] = json.RawMessage(b)
		if metaJSON, mErr := json.Marshal(meta); mErr == nil {
			prev := t.Metadata
			t.Metadata = json.RawMessage(metaJSON)
			if err := sp.taskStore.Update(t); err != nil {
				t.Metadata = prev
				sp.logger.Warn("Failed to persist interview wait state",
					"task_id", req.TaskID, "error", err)
			} else {
				coldInterviewArmed.Add(1)
			}
		}
	}
}

// ClearInterviewState removes the waiting block after answers arrive.
// A successful delete disarms this task's contribution to the cold-scan
// gate (both the hot consume and the cold delivery land here), keeping
// the counter aligned with the persisted blocks that remain.
func (sp *StrategicPlanner) ClearInterviewState(taskID string) {
	if sp == nil || sp.taskStore == nil || taskID == "" {
		return
	}
	t, err := sp.taskStore.GetByID(taskID)
	if err != nil || t == nil {
		return
	}
	meta := map[string]any{}
	if len(t.Metadata) > 0 {
		if err := json.Unmarshal(t.Metadata, &meta); err != nil {
			return
		}
	}
	if _, ok := meta["planner_interview"]; !ok {
		return
	}
	delete(meta, "planner_interview")
	if metaJSON, mErr := json.Marshal(meta); mErr == nil {
		prev := t.Metadata
		t.Metadata = json.RawMessage(metaJSON)
		if err := sp.taskStore.Update(t); err != nil {
			t.Metadata = prev
			sp.logger.Warn("Failed to clear interview wait state",
				"task_id", taskID, "error", err)
		} else {
			if coldInterviewArmed.Add(-1) < 0 {
				// Clamp a double clear (store-failure retry path) so the
				// gate cannot go permanently negative and disable later
				// interviews' arm.
				coldInterviewArmed.Store(0)
			}
		}
	}
}

// ReadInterviewState reads the waiting-interview block from a task's
// persisted metadata. Returns nil when the task carries none (or cannot
// be read) — callers treat nil as "no interview waits".
func ReadInterviewState(t *task.Task) *plannerInterviewState {
	if t == nil || len(t.Metadata) == 0 {
		return nil
	}
	meta := map[string]any{}
	if err := json.Unmarshal(t.Metadata, &meta); err != nil {
		return nil
	}
	raw, ok := meta["planner_interview"]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case string:
		var st plannerInterviewState
		if err := json.Unmarshal([]byte(v), &st); err != nil || st.TaskID == "" {
			return nil
		}
		return &st
	case json.RawMessage:
		var st plannerInterviewState
		if err := json.Unmarshal(v, &st); err != nil || st.TaskID == "" {
			return nil
		}
		return &st
	case map[string]any:
		// Bughunt L8: this is the shape that actually occurs — json
		// decoding a nested object into map[string]any yields
		// map[string]any, NOT json.RawMessage, so the RawMessage arm
		// above never fires for store-read metadata. Re-marshal through
		// the struct. (The hot answer path masked this by using the
		// in-memory waiter map; the cold-restart lane depends on it.)
		b, err := json.Marshal(v)
		if err != nil {
			return nil
		}
		var st plannerInterviewState
		if err := json.Unmarshal(b, &st); err != nil || st.TaskID == "" {
			return nil
		}
		return &st
	default:
		return nil
	}
}

// InterviewWaitingSince reports when the task's interview was sent (zero
// when no interview waits). Exported for the watchdog exemption's age
// bound.
func InterviewWaitingSince(t *task.Task) time.Time {
	st := ReadInterviewState(t)
	if st == nil {
		return time.Time{}
	}
	at, err := time.Parse(time.RFC3339, st.SentAt)
	if err != nil {
		return time.Time{}
	}
	return at
}

// interviewWaiter is one parked interview: the resume path plus the
// conversation it is parked on.
type interviewWaiter struct {
	resume    func(answers []string)
	sessionID string
	sentAt    time.Time
}

// beginInterviewWait parks the planning task on an in-memory waiter and
// spawns nothing: DeliverInterviewAnswer drives the resume goroutine.
// taskID keys the map; sessionID keys the handler lookup.
func (sp *StrategicPlanner) beginInterviewWait(taskID, sessionID string, resume func([]string)) {
	if sp == nil {
		return
	}
	sp.mu.Lock()
	if sp.interviewWaiters == nil {
		sp.interviewWaiters = make(map[string]*interviewWaiter)
	}
	sp.interviewWaiters[taskID] = &interviewWaiter{
		resume:    resume,
		sessionID: sessionID,
		sentAt:    time.Now(),
	}
	sp.mu.Unlock()

	// Watchdog liveness (leaf 04): touch the tracked turn at the pause
	// point AND on a slow ticker for as long as the interview waits, so
	// a healthy human think-time never reads as staleness. The ticker
	// exits when the waiter is resolved or the wait window elapses (an
	// orphaned interview then ages into normal reap semantics).
	if sp.turnLivenessTouch != nil {
		sp.touchTurnLiveness(taskID)
	}
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		deadline := time.Now().Add(interviewWaitWindow)
		for {
			<-ticker.C
			if !sp.interviewWaitIsLive(taskID) {
				return
			}
			if time.Now().After(deadline) {
				return
			}
			sp.touchTurnLiveness(taskID)
		}
	}()
}

// interviewWaitIsLive reports whether taskID still has an unresolved
// waiter.
func (sp *StrategicPlanner) interviewWaitIsLive(taskID string) bool {
	if sp == nil {
		return false
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	_, ok := sp.interviewWaiters[taskID]
	return ok
}

// DeliverInterviewAnswer routes one user message to the interview parked
// on sessionID's conversation. Returns (ack, true) when delivered (and
// the waiter consumed — duplicate answers are refused by construction),
// ("", false) when no interview waits for that conversation.
//
// Restart-miss recovery (bughunt L8): the waiter map is in-memory, so a
// daemon restart drops it while the task's persisted interview state says
// an interview is still open. Before falling through — which silently
// swallowed the answer as an ordinary chat turn and left the task parked
// in planning until the watchdog window — consult the store: a fresh
// open interview on this conversation is resumed through the same Plan
// re-entry the hot waiter uses (the planning context is persisted at the
// pause point, so the answer has a real consumer again). The fallback is
// loud: Warn naming the abandoned interview on every non-silent branch.
func (sp *StrategicPlanner) DeliverInterviewAnswer(sessionID, answer string) (string, bool) {
	if sp == nil || sessionID == "" {
		return "", false
	}
	sp.mu.Lock()
	var taskID string
	var waiter *interviewWaiter
	for tid, w := range sp.interviewWaiters {
		if w.sessionID == sessionID {
			taskID, waiter = tid, w
			break
		}
	}
	if waiter == nil {
		sp.mu.Unlock()
		// Cold-scan gate (bughunt A-6): with no interview block persisted
		// by this process, the scan cannot match — skip it so the common
		// no-interview turn pays no store traffic.
		if coldInterviewArmed.Load() == 0 {
			return "", false
		}
		return sp.deliverColdInterviewAnswer(sessionID, answer)
	}
	delete(sp.interviewWaiters, taskID)
	sp.mu.Unlock()

	sp.ClearInterviewState(taskID)

	ack := "Thanks — resuming the plan with your answers."
	go waiter.resume([]string{answer})
	return ack, true
}

// deliverColdInterviewAnswer is the restart-miss half of the answer seam
// (bughunt L8): no in-memory waiter matched sessionID, so scan the
// persisted interview state for an open interview on this conversation.
// Returns (ack, true) when the answer was routed into the task-resume
// path; ("", false) when nothing waits (normal chat fallthrough, the
// pre-fix behavior for genuinely-absent interviews). Duplicate-answer
// protection on this lane is the coldInterviewClaims map, since there is
// no waiter to consume atomically.
func (sp *StrategicPlanner) deliverColdInterviewAnswer(sessionID, answer string) (string, bool) {
	if sp == nil || sp.taskStore == nil {
		return "", false
	}
	t, st, ok := sp.findOpenInterviewTask(sessionID)
	if !ok {
		return "", false
	}
	// Claim the task before delivering: the consume-delete that makes the
	// hot path duplicate-safe does not exist here, so two answer turns
	// hitting the cold path in the same window must not double-resume.
	if prev, loaded := coldInterviewClaims.LoadOrStore(t.ID, time.Now()); loaded {
		if age, isTime := prev.(time.Time); isTime && time.Since(age) < interviewWaitWindow {
			sp.logger.Warn("Interview answer dropped: already delivered after restart",
				"task_id", t.ID, "session_id", sessionID)
			return "", false
		}
		coldInterviewClaims.Store(t.ID, time.Now())
	}
	sp.logger.Warn("Resuming interview answer through the cold restart path (in-memory waiter lost to a daemon restart)",
		"task_id", t.ID, "session_id", sessionID)

	sp.ClearInterviewState(t.ID)
	// Drop the claim: the interview resolved, so the duplicate-guard
	// entry would leak for the process lifetime (bughunt A-6 pruning
	// leg). Keeping it until Plan SUCCEEDS is useless — a failed resume
	// fails the task outright (failTaskWithReason), there is no second
	// chance for this task id.
	coldInterviewClaims.Delete(t.ID)
	go sp.resumeColdInterview(t, st, answer)
	return "Thanks — resuming the plan with your answers.", true
}

// findOpenInterviewTask locates a task with a persisted, not-yet-expired
// interview block whose conversation matches sessionID. List(planning) is
// the indexed lane (idx_tasks_state); each candidate is re-read so the
// decision uses the freshest row rather than the scan snapshot.
func (sp *StrategicPlanner) findOpenInterviewTask(sessionID string) (*task.Task, *plannerInterviewState, bool) {
	planning := task.StatePlanning
	tasks, err := sp.taskStore.List(&planning, coldInterviewScanLimit)
	if err != nil {
		sp.logger.Warn("Interview answer miss: planning-task scan failed",
			"session_id", sessionID, "error", err)
		return nil, nil, false
	}
	for _, cand := range tasks {
		if cand == nil {
			continue
		}
		fresh, err := sp.taskStore.GetByID(cand.ID)
		if err != nil || fresh == nil {
			continue
		}
		st := ReadInterviewState(fresh)
		if st == nil {
			continue
		}
		if sentAt, perr := time.Parse(time.RFC3339, st.SentAt); perr != nil || time.Since(sentAt) >= interviewWaitWindow {
			// Expired wait: leave it to the watchdog semantics (the
			// exemption already lapsed); the message is an ordinary turn.
			continue
		}
		if st.SessionID == sessionID || slices.Contains(fresh.LinkedSessions, sessionID) {
			return fresh, st, true
		}
	}
	return nil, nil, false
}

// resumeColdInterview rebuilds the resume request from the persisted row
// after a restart (no in-memory PlanRequest survived). The pause point
// wrote the PlanningContext fields at the TOP level of the task metadata
// (awaitInterviewAnswers) and then merged the planner_interview block via
// StoreInterviewState, so questions/distillation fields are recovered from
// either the interview block or the top-level pctx shape. Answers ride
// the same PlanningCtx.InterviewAnswers channel as the hot resume, and
// because that channel renders only distillation fields (not the raw
// answer text), the cold path also appends the paired question/answer
// block to the task input so the planner LLM actually sees the answers.
func (sp *StrategicPlanner) resumeColdInterview(t *task.Task, st *plannerInterviewState, answer string) {
	questions := st.Questions
	resumeCtx := &plan.PlanningContext{InterviewQuestions: questions}
	if len(t.Metadata) > 0 {
		// The metadata doubles as the serialized PlanningContext at the
		// pause point (awaitInterviewAnswers marshals pctx whole, then
		// StoreInterviewState merges the planner_interview block on top);
		// unmarshal directly — the extra key is ignored.
		var persisted plan.PlanningContext
		if json.Unmarshal(t.Metadata, &persisted) == nil {
			resumeCtx = &persisted
			if len(resumeCtx.InterviewQuestions) > 0 {
				questions = resumeCtx.InterviewQuestions
			}
		}
	}
	if len(questions) == 0 {
		questions = st.Questions
	}
	resumeCtx.InterviewQuestions = questions
	resumeCtx.InterviewAnswers = splitInterviewAnswer([]string{answer}, len(questions))
	resumeCtx.InterviewCompleted = true

	req := PlanRequest{
		TaskID:        t.ID,
		SessionID:     st.SessionID,
		Input:         t.Description,
		AssignedAgent: t.AssignedAgent,
		// Intent/Mode are not persisted on the task row; leaving them
		// empty lets Plan fall through inferLegacyMode (input-length
		// heuristic) — the same degradation any legacy caller gets.
	}

	// Make the answers visible to the planner prompt: pair them with the
	// questions positionally (blank entries are "(no answer)").
	var qa strings.Builder
	qa.WriteString(req.Input)
	qa.WriteString("\n\n## Interview answers\n")
	for i, q := range questions {
		a := ""
		if i < len(resumeCtx.InterviewAnswers) {
			a = strings.TrimSpace(resumeCtx.InterviewAnswers[i])
		}
		if a == "" {
			a = "(no answer)"
		}
		fmt.Fprintf(&qa, "Q%d: %s\nA%d: %s\n", i+1, q, i+1, a)
	}
	req.Input = qa.String()
	req.PlanningCtx = resumeCtx

	if err := sp.Plan(context.Background(), req); err != nil {
		sp.logger.Error("Cold interview resume planning failed",
			"task_id", t.ID, "error", err)
		sp.failTaskWithReason(t.ID, "planning failed after restart interview answers: "+err.Error())
		return
	}
	sp.logger.Info("Cold interview resume planning succeeded", "task_id", t.ID)
}

// reqAmbiguities recovers the original ambiguity list for the resume
// PlanningContext: the prior planning context's ambiguities, else the
// TrueAnalysis suggestions, else the questions themselves.
func reqAmbiguities(req PlanRequest) []string {
	if req.PlanningCtx != nil && len(req.PlanningCtx.Ambiguities) > 0 {
		return req.PlanningCtx.Ambiguities
	}
	if req.TrueAnalysis != nil && len(req.TrueAnalysis.SuggestedQuestions) > 0 {
		return req.TrueAnalysis.SuggestedQuestions
	}
	return nil
}

// resumeInterview resumes a parked interview with the delivered answers:
// it re-invokes the planner's Plan through the EXISTING interview
// machinery — PlanningCtx.InterviewAnswers marks the interview completed
// (ConductInterview) and decomposition proceeds with the verified
// context. Async: the answer path must not block the chat turn.
func (sp *StrategicPlanner) resumeInterview(taskID string, req PlanRequest, questions []string) func([]string) {
	return func(answers []string) {
		if sp.taskStore != nil {
			if t, err := sp.taskStore.GetByID(taskID); err == nil && t != nil {
				t.SetState(task.StatePlanning)
				if err := sp.taskStore.Update(t); err != nil {
					sp.logger.Warn("interview resume: task state re-stamp failed", "task_id", taskID, "error", err)
				}
			}
		}
		// Split one free-text reply across the question count: a single
		// reply answering N questions lands as N entries so the resume
		// prompt preserves question↔answer pairing.
		split := splitInterviewAnswer(answers, len(questions))
		resumeReq := req
		resumeReq.PlanningCtx = &plan.PlanningContext{
			InterviewQuestions: questions,
			InterviewAnswers:   split,
			InterviewCompleted: true,
			Ambiguities:        reqAmbiguities(req),
		}
		resumeReq.SessionContext = ""
		if err := sp.Plan(context.Background(), resumeReq); err != nil {
			sp.logger.Error("Interview resume planning failed",
				"task_id", taskID, "error", err)
			sp.failTaskWithReason(taskID, "planning failed after interview answers: "+err.Error())
			return
		}
		sp.logger.Info("Interview resume planning succeeded", "task_id", taskID)
	}
}

// splitInterviewAnswer distributes a free-text reply over the question
// count: one reply line per question when the counts line up, otherwise
// the whole text rides as the single first answer (the resume prompt
// carries both slices, so the pairing survives either way).
//
// Bughunt L8: blank lines are POSITIONAL markers ("no answer to that
// question"), not noise to drop. The old filter-then-truncate skewed a
// skipped-middle reply onto the wrong question (user answers Q3 on line 3
// with Q2 blank -> Q2 received Q3's text). Lines are now kept in place;
// only trailing blanks are stripped, so answer[i] stays aligned with
// question[i]. All-lines-filled replies behave byte-identically to before.
func splitInterviewAnswer(answers []string, questionCount int) []string {
	joined := strings.Join(answers, "\n")
	if len(answers) >= questionCount && questionCount > 0 {
		return answers
	}
	if questionCount <= 1 {
		return []string{joined}
	}
	// Positional lines: every reply line (blank lines kept as markers).
	var pos []string
	nonEmpty := 0
	for _, a := range answers {
		for _, line := range strings.Split(a, "\n") {
			t := strings.TrimSpace(line)
			pos = append(pos, t)
			if t != "" {
				nonEmpty++
			}
		}
	}
	if nonEmpty == 0 {
		// Whitespace-only reply: the whole text rides as one answer.
		return []string{joined}
	}
	if len(pos) >= questionCount {
		out := append([]string{}, pos[:questionCount]...)
		for len(out) > 1 && out[len(out)-1] == "" {
			out = out[:len(out)-1]
		}
		return out
	}
	// Fewer reply lines than questions: positional lines (trailing
	// blanks stripped), then the whole text so nothing is lost —
	// today's fallback shape.
	out := append([]string{}, pos...)
	for len(out) > 1 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return append(out, joined)
}

// deliverPlannerInterview is the pause-point entry called from
// awaitInterviewAnswers: persists the questions as a chat-visible
// session message, stamps the task metadata, parks the answer waiter,
// and Touches the tracked turn so the watchdog sees a live human wait.
// Best-effort persistence: a missing sink (unit tests, CLI evals) or a
// store failure never fails the pause itself. The cold-scan gate arms
// INSIDE StoreInterviewState on a successful write.
func (sp *StrategicPlanner) deliverPlannerInterview(t *task.Task, req PlanRequest, pctx *plan.PlanningContext) {
	questions := pctx.InterviewQuestions
	if len(questions) == 0 {
		return
	}

	// 1. Persist the questions as an assistant session message (same
	// lane as formatTaskCompletedMessage) with metadata
	// planner_interview = task_id. Send on session id first, then the
	// conversation id: session_messages keys on the session row id.
	if sink := sp.interviewSink(); sink != nil {
		msg := session.Message{
			SessionID: req.SessionID,
			Role:      "assistant",
			Content:   formatInterviewQuestions(questions),
			Timestamp: time.Now().UTC(),
			EntryType: "message",
			BranchID:  "main",
			AgentID:   "orchestrator",
			Metadata: map[string]string{
				PlannerInterviewMetaKey: req.TaskID,
			},
		}
		if err := sink(req.SessionID, msg); err != nil {
			sp.logger.Warn("Failed to persist interview questions as session message",
				"task_id", req.TaskID, "session_id", req.SessionID, "error", err)
		}
	}

	// 2. Stamp the task's waiting-interview state (watchdog exemption +
	// handler answer lookup). The cold-scan gate arms inside the store
	// write on success.
	sp.StoreInterviewState(t, req, &plannerInterviewState{
		TaskID:    req.TaskID,
		SessionID: req.SessionID,
		Questions: questions,
	})

	// 3. Park the answer waiter; resume re-enters Plan with the answers.
	sp.beginInterviewWait(req.TaskID, req.SessionID, sp.resumeInterview(req.TaskID, req, questions))

	sp.recordMetric("strategic_planner.interview_persisted", 1, map[string]string{
		"intent": req.Intent, "mode": req.Mode,
	})
}

// handleTaskInterview consumes the planner's task.interview pause event
// and terminalizes the SUBMITTED turn with the questions text: status
// completed, handler_case interview_pause. A one-shot CLI waiting on
// turn.terminal gets the questions as the turn result and exits 0 (leaf
// task 4, one-shot honesty) instead of waiting out its liveness window
// and dying with "turn stalled". The registry edge survives: the
// task->turn link stays so the later answer path can still correlate.
// Untracked (legacy) turns have no registry row and no-op.
func (h *ChatHandler) handleTaskInterview(msg *models.BusMessage) {
	var payload struct {
		TaskID    string   `json:"task_id"`
		SessionID string   `json:"session_id"`
		Questions []string `json:"questions"`
	}
	if err := json.Unmarshal(msg.Payload, &payload); err != nil || payload.TaskID == "" {
		h.logger.Debug("task.interview payload unparsable; skipped",
			"error", err)
		return
	}
	if len(payload.Questions) == 0 {
		return
	}
	turnID := h.turnIDForTask(payload.TaskID)
	if turnID == "" {
		// Headless task or legacy untracked turn: nothing to terminalize;
		// the questions still reached the session history via the sink.
		return
	}
	// Attach the task id so the terminal event carries it (reap events
	// do the same), then emit WITHOUT completing the registry row.
	h.attachTask(turnID, payload.TaskID)
	h.publishTurnTerminal(TurnTerminalEvent{
		ConversationID: payload.SessionID,
		TurnID:         turnID,
		TaskID:         payload.TaskID,
		HandlerCase:    "interview_pause",
		Status:         "completed",
		Reply:          formatInterviewQuestions(payload.Questions),
	})
	h.logger.Info("Interview pause terminalized submitted turn with questions",
		"task_id", payload.TaskID,
		"turn_id", turnID,
		"question_count", len(payload.Questions),
	)
}

// TurnStateFunc adapts a task store into the watchdog's C7 exemption
// accessor, extended for the interview pause: planning AND any task
// carrying a fresh waiting-interview block are exempt (a human wait is
// not a stalled turn). A nil store keeps the handler-less nil behavior.
// Pure store read per call — the watchdog calls it only for turns that
// are already stale, so the per-tick cost is bounded by the stale set.
func TurnStateFunc(store *task.Store) func(taskID string) task.TaskState {
	if store == nil {
		return nil
	}
	return func(taskID string) task.TaskState {
		t, err := store.GetByID(taskID)
		if err != nil || t == nil {
			return ""
		}
		if InterviewWaitingSince(t) != (time.Time{}) {
			if sentAt := InterviewWaitingSince(t); time.Since(sentAt) < interviewWaitWindow {
				return "awaiting_interview"
			}
		}
		return t.State
	}
}
