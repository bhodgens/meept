package daemon

// Boot tests for kanban-board leaf 07/01-daemon-wiring: the [kanban]
// .enabled gate in both directions, driven through the REAL wiring
// functions. Case (g) of the e2e suite (leaf 06/02) covers the full
// daemon boot; these pin the wiring unit itself:
//
//   - disabled (the default): wireKanbanServices touches NOTHING — no
//     store file, no goroutine, no subscriber; registerKanbanRPC(nil)
//     registers nothing (kanban.* answers "method not found", exactly
//     like a pre-kanban daemon).
//   - enabled: store file created under $MEEPT_HOME/kanban, default
//     board + todo/doing/done columns + the full seeded ruleset exist,
//     the rule bootstrap is idempotent, and a StateEvent published on
//     the live bus lands as a canonical card through the REAL projector
//     (board == source), with reconcile seeing the same placement.

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/bhodgens/meept/internal/bus"
	commhttp "github.com/bhodgens/meept/internal/comm/http"
	"github.com/bhodgens/meept/internal/config"
	"github.com/bhodgens/meept/internal/kanban"
	"github.com/bhodgens/meept/internal/kanbansvc"
	"github.com/bhodgens/meept/internal/rpc"
	"github.com/bhodgens/meept/pkg/constants"
)

// newKanbanWiringHarness builds the minimal Components the wiring reads
// (Config only — the five machines are absent, the documented degraded
// posture: fetchers answer "source unresolvable", the projector falls
// back to "kind:id" titles, and reconcile skips kinds it cannot
// enumerate; the wiring itself must never panic).
func newKanbanWiringHarness(t *testing.T, enabled bool) (*Components, *bus.MessageBus) {
	t.Helper()
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)
	cfg := config.DefaultConfig()
	cfg.Kanban.Enabled = enabled
	logger := slog.New(slog.DiscardHandler)
	c := &Components{Config: cfg, Logger: logger}
	b := bus.New(nil, logger)
	t.Cleanup(b.Close)
	return c, b
}

func TestKanbanWiring_DisabledConstructsNothing(t *testing.T) {
	c, b := newKanbanWiringHarness(t, false)

	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("disabled wiring must return nil error, got %v", err)
	}
	if svc != nil {
		t.Fatal("disabled wiring must return a nil bundle")
	}
	// Byte-identical: not a single byte of the kanban dir exists.
	if _, err := os.Stat(filepath.Dir(kanbanStorePath())); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("disabled wiring must not create the store dir (stat err = %v)", err)
	}

	// RPC: a nil bundle registers NOTHING — the frozen C4 names must
	// answer "method not found", the pre-kanban daemon's exact shape.
	server := rpc.New(&rpc.Config{SocketPath: filepath.Join(t.TempDir(), "x.sock")}, b, nil)
	registerKanbanRPC(nil, server, nil)
	_, callErr := server.CallMethod(context.Background(), "kanban.board.list", nil)
	if callErr == nil {
		t.Fatal("disabled boot must not answer kanban.board.list")
	}
	if got := callErr.Error(); got != "method not found: kanban.board.list" {
		t.Fatalf("disabled call error = %q, want the byte-identical not-found text", got)
	}
	if _, callErr := server.CallMethod(context.Background(), "kanban.pair.mint", nil); callErr == nil {
		t.Fatal("disabled boot must not answer kanban.pair.mint")
	}
	if _, callErr := server.CallMethod(context.Background(), "kanban.token.mint", nil); callErr == nil {
		t.Fatal("disabled boot must not answer kanban.token.mint")
	}
}

func TestKanbanWiring_DefaultConfigIsEnabled(t *testing.T) {
	// Option B (plans/tui-gui-consistency-fixes): a config without the
	// [kanban] block ships with the board AND sidecar enabled — the
	// opt-in-defaults rule was deliberately overridden for this subsystem.
	// The opt-out posture (Enabled=false constructs nothing) stays pinned
	// by TestKanbanWiring_DisabledConstructsNothing.
	if !config.DefaultConfig().Kanban.Enabled {
		t.Fatal("[kanban].enabled default must be true (option B)")
	}
	if !config.DefaultConfig().Kanban.SidecarEnabled {
		t.Fatal("[kanban].sidecar_enabled default must be true (option B)")
	}
	if config.DefaultConfig().Kanban.WIPMode != "warn" {
		t.Fatal("[kanban].wip_mode default must be \"warn\"")
	}
	if config.DefaultConfig().Kanban.ReconcileInterval != "0s" {
		t.Fatal("[kanban].reconcile_interval default must be \"0s\"")
	}
}

func TestKanbanWiring_EnabledWiresStoreRulesAndProjection(t *testing.T) {
	c, b := newKanbanWiringHarness(t, true)

	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("enabled wiring: %v", err)
	}
	if svc == nil {
		t.Fatal("enabled wiring must return the bundle")
	}
	kanban.RegisterDefaultReconciler(svc.store, svc.reconciler)
	t.Cleanup(func() {
		svc.projector.Stop()
		kanban.UnregisterDefaultReconciler(svc.store)
	})

	// Store file created at the documented location.
	dbPath := kanbanStorePath()
	if _, err := os.Stat(dbPath); err != nil {
		t.Fatalf("store file missing at %s: %v", dbPath, err)
	}

	ctx := context.Background()

	// Default board with the three columns.
	if svc.boardID == "" {
		t.Fatal("default board id empty")
	}
	cols, err := svc.store.ListColumns(ctx, svc.boardID)
	if err != nil {
		t.Fatalf("list columns: %v", err)
	}
	if len(cols) != 3 {
		t.Fatalf("columns = %d, want todo/doing/done", len(cols))
	}

	// Full seeded ruleset loaded in the projector's snapshot.
	rules, err := svc.store.LoadProjectionRules(ctx, svc.boardID)
	if err != nil {
		t.Fatalf("load rules: %v", err)
	}
	if want := len(kanbanDefaultRuleSeeds()); rules.Len() != want {
		t.Fatalf("rules = %d, want %d", rules.Len(), want)
	}
	if len(rules.Matches(kanban.EventKindTask, "pending")) == 0 {
		t.Fatal("seeded ruleset must map (task, pending)")
	}

	// A StateEvent on the live bus lands as a card through the REAL
	// projector: the wiring's own bus subscription is the live path.
	bus.PublishT(b, kanban.TopicTaskState, "task-registry", kanban.StateEvent{
		Kind: kanban.EventKindTask, ID: "t-live-1",
		From: "pending", To: "claimed", TS: time.Now().UTC(),
	})
	waitForKanbanCard(t, svc.store, kanban.EventKindTask, "t-live-1")

	card, err := svc.store.GetCardByRef(ctx, kanban.EventKindTask, "t-live-1")
	if err != nil {
		t.Fatalf("card after projection: %v", err)
	}
	todoID := colIDByName(t, cols, kanbanColTodo)
	if card.ColumnID != todoID {
		t.Fatalf("card landed in %s, want the todo column %s", card.ColumnID, todoID)
	}
	// The degraded machines answer "task registry not wired", so the
	// projector's documented fallback title applies.
	if card.Title != "task:t-live-1" {
		t.Fatalf("card title = %q, want the fetcher-fallback title", card.Title)
	}

	// RPC: the thirteen C4 methods (+ pairing) are live on the server.
	server := rpc.New(&rpc.Config{SocketPath: filepath.Join(t.TempDir(), "x.sock")}, b, nil)
	registerKanbanRPC(svc, server, nil)
	boards, callErr := server.CallMethod(ctx, "kanban.board.list", nil)
	if callErr != nil {
		t.Fatalf("enabled boot must answer kanban.board.list: %v", callErr)
	}
	if boards == nil {
		t.Fatal("kanban.board.list answered nil")
	}

	// Reconcile over the real fetchers with nil machines: every kind
	// errors -> skip-wholesale -> zero writes, never a wipe, never a
	// panic (reconcile.go posture pinned through the daemon's fetchers).
	stats, err := svc.reconciler.ReconcileNowStats(ctx)
	if err != nil {
		t.Fatalf("reconcile with unwired machines: %v", err)
	}
	if stats.Total() != 0 {
		t.Fatalf("unwired-machine reconcile changed %d rows, want 0 (skip-wholesale)", stats.Total())
	}
}

func TestKanbanWiring_RuleBootstrapIdempotent(t *testing.T) {
	c, b := newKanbanWiringHarness(t, true)
	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("first wiring: %v", err)
	}
	defer func() {
		svc.projector.Stop()
		kanban.UnregisterDefaultReconciler(svc.store)
	}()
	before := svc.boardID

	svc2, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("second wiring: %v", err)
	}
	defer func() {
		svc2.projector.Stop()
		kanban.UnregisterDefaultReconciler(svc2.store)
	}()
	if svc2.boardID != before {
		t.Fatalf("second boot created a second board (%s != %s) — name idempotence broken", svc2.boardID, before)
	}
	rules, err := svc2.store.LoadProjectionRules(context.Background(), svc2.boardID)
	if err != nil {
		t.Fatalf("load rules: %v", err)
	}
	if rules.Len() != len(kanbanDefaultRuleSeeds()) {
		t.Fatalf("rules = %d after re-boot, want the seed count (upsert, no stacking)", rules.Len())
	}
}

func TestKanbanFromState_ReportsLastMappedFromState(t *testing.T) {
	// The CRITICAL semantic (reconcile.go WorkItemRef.State): every
	// mapping reports the from_state of the last MAPPED transition, so
	// the seeded ruleset + the projector event stream + the enumeration
	// lane resolve one column per item. Spot-check the contract edges
	// including the terminal ones pinned by TestReconcile_KilledProjector.
	cases := []struct {
		kind, state, want string
		ok                bool
	}{
		{kanban.EventKindJob, "completed", "processing", true},
		{kanban.EventKindJob, "processing", "claimed", true},
		{kanban.EventKindJob, "claimed", "pending", true},
		{kanban.EventKindJob, "pending", "pending", true},
		{kanban.EventKindJob, "dead", "", false},
		{kanban.EventKindTask, "completed", "testing", true},
		{kanban.EventKindTask, "pending", "pending", true},
		{kanban.EventKindTask, "blocked", "blocked", true}, // HI-4: classifies, seeded -> todo
		{kanban.EventKindPlan, "confirmed", "", false},     // parked posture
		{kanban.EventKindPlan, "executing", "synthesizing", true},
		{kanban.EventKindStep, "completed", "approved", true},
		{kanban.EventKindGoal, "active", "active", true},
		{kanban.EventKindGoal, "retired", "", false},
		{"mystery", "whatever", "", false},
	}
	for _, tc := range cases {
		got, ok := kanbanFromState(tc.kind, tc.state)
		if ok != tc.ok || got != tc.want {
			t.Errorf("kanbanFromState(%s,%s) = (%q,%v), want (%q,%v)", tc.kind, tc.state, got, ok, tc.want, tc.ok)
		}
	}

	// Closure property: EVERY enumerated from_state the map reports
	// exists in the seeded ruleset, so board == source cannot diverge
	// through a missing rule.
	seeded := map[string]bool{}
	for _, r := range kanbanDefaultRuleSeeds() {
		seeded[r.Kind+"\x00"+r.FromState] = true
	}
	for kind, states := range map[string][]string{
		kanban.EventKindJob:  {"pending", "claimed", "processing", "completed", "failed"},
		kanban.EventKindTask: {"pending", "planning", "awaiting_approval", "executing", "testing", "completed", "failed", "cancelled", "rejected", "blocked"},
		kanban.EventKindPlan: {"planning", "draft", "pending_approval", "approved", "synthesizing", "executing", "completed", "cancelled", "failed"},
		kanban.EventKindGoal: {"active", "paused", "blocked"},
	} {
		for _, st := range states {
			from, ok := kanbanFromState(kind, st)
			if !ok {
				t.Errorf("live state %s/%s must enumerate", kind, st)
				continue
			}
			if !seeded[kind+"\x00"+from] {
				t.Errorf("from_state %s/%s is not covered by the seeded ruleset (board would diverge from source)", kind, from)
			}
		}
	}
}

func TestKanbanWiring_ReconcileTickerGatedByInterval(t *testing.T) {
	c, b := newKanbanWiringHarness(t, true)
	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("wiring: %v", err)
	}
	defer func() {
		svc.projector.Stop()
		kanban.UnregisterDefaultReconciler(svc.store)
	}()

	d := &Daemon{
		fullConfig: c.Config,
		kanban:     svc,
		logger:     c.Logger,
	}

	// C9 default "0s": no goroutine, no ticker, nothing to cancel.
	ctx, cancel := context.WithCancel(context.Background())
	d.startKanbanReconcile(ctx)
	cancel() // must be a clean no-op join

	// A real interval arms the loop; cancellation ends it.
	svc.cfg.ReconcileInterval = "50ms"
	ctx2, cancel2 := context.WithCancel(context.Background())
	d.startKanbanReconcile(ctx2)
	// One tick lands against the unwired fetchers (skip-wholesale,
	// zero rows) without panicking; cancel joins the loop.
	time.Sleep(120 * time.Millisecond)
	cancel2()
}

func waitForKanbanCard(t *testing.T, store *kanban.Store, kind, id string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := store.GetCardByRef(context.Background(), kind, id); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("no card projected for %s/%s within 5s", kind, id)
}

func colIDByName(t *testing.T, cols []kanban.Column, name string) string {
	t.Helper()
	for _, c := range cols {
		if c.Name == name {
			return c.ID
		}
	}
	t.Fatalf("column %q missing", name)
	return ""
}

// guard: the wiring's store path is $MEEPT_HOME-relative (documented
// choice); pin it so a refactor that silently moves the DB fails loud.
func TestKanbanWiring_StorePathUnderMeeptHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv(config.EnvMeeptHome, home)
	want := filepath.Join(home, "kanban", "board.db")
	if got := kanbanStorePath(); got != want {
		t.Fatalf("kanbanStorePath = %s, want %s", got, want)
	}
	// tokens.json lives beside it (one directory for the subsystem).
	if filepath.Dir(kanbanStorePath()) != filepath.Dir(filepath.Join(home, "kanban", "tokens.json")) {
		t.Fatal("board.db must live in the same directory as the C7 token store")
	}
}

// TestKanbanWiring_StopDrainsAndClosesStore pins the shutdown order:
// stopKanban stops the projector, unbinds the reconciler, and THEN
// closes the store handle (the MaxOpenConns(1) drain-then-close
// invariant). After it returns, the board.db file must be readable by a
// fresh handle (clean WAL shutdown) and a second stopKanban must be a
// no-op (byte-identical disabled-subsystem posture).
func TestKanbanWiring_StopDrainsAndClosesStore(t *testing.T) {
	c, b := newKanbanWiringHarness(t, true)
	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("enabled wiring: %v", err)
	}
	kanban.RegisterDefaultReconciler(svc.store, svc.reconciler)

	d := &Daemon{kanban: svc, logger: slog.Default()}
	d.stopKanban()

	if d.kanban != nil {
		t.Fatal("stopKanban must release the bundle")
	}
	// The handle closed: reopen works (WAL checkpointed) and the store
	// itself refuses further queries.
	reopened, err := kanban.NewStore(kanbanStorePath(), slog.Default())
	if err != nil {
		t.Fatalf("reopen board.db after stopKanban: %v (handle was not closed cleanly)", err)
	}
	defer func() { _ = reopened.Close() }()
	if _, err := svc.store.ListBoards(context.Background()); err == nil {
		t.Fatal("store survived stopKanban: the handle was never closed")
	}
	// Idempotent: a second stop (nil bundle) is a no-op, not a panic.
	d.stopKanban()
}

// TestKanbanWiring_MintBoardTokenRequiresAuthAndIsBoardOnly pins the S-04
// daemon-side contract for the GUI board token:
//   - minting is refused without the daemon's HTTP auth marker (bare socket/
//     background context is NOT an authenticated channel);
//   - minted through the legacy API-key middleware it returns a fresh token
//     with exactly the three C5 board grants and a future RFC3339 expiry
//     within kanbanBoardTokenTTL;
//   - the token is valid in the shared token store the sidecar reads;
//   - the installation dev key is not the token and is NOT granted;
//   - a non-board grant request is rejected (board-only is enforced).
func TestKanbanWiring_MintBoardTokenRequiresAuthAndIsBoardOnly(t *testing.T) {
	c, b := newKanbanWiringHarness(t, true)
	svc, err := wireKanbanServices(c, nil, b, nil)
	if err != nil {
		t.Fatalf("enabled wiring: %v", err)
	}
	if svc == nil || svc.pairing == nil {
		t.Fatal("enabled wiring must build the pairing bundle")
	}
	kanban.RegisterDefaultReconciler(svc.store, svc.reconciler)
	t.Cleanup(func() {
		svc.projector.Stop()
		kanban.UnregisterDefaultReconciler(svc.store)
	})

	server := rpc.New(&rpc.Config{SocketPath: filepath.Join(t.TempDir(), "x.sock")}, b, nil)
	registerKanbanRPC(svc, server, nil)

	// 1. Bare context (no HTTP auth marker): refused.
	if _, err := server.CallMethod(context.Background(), "kanban.token.mint", nil); err == nil ||
		!strings.Contains(err.Error(), "authenticated daemon client required") {
		t.Fatalf("unauthenticated mint err = %v, want authenticated daemon client required", err)
	}

	// 2. Authenticated through the daemon's HTTP middleware chain.
	auth := commhttp.NewAPIKeyAuth([]string{"daemon-key"})
	callThroughAuth := func(params json.RawMessage) (any, error) {
		var out any
		var callErr error
		h := auth.Middleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			out, callErr = server.CallMethod(r.Context(), "kanban.token.mint", params)
		}))
		req := httptest.NewRequest(http.MethodPost, "/api/v1/bus/call", nil)
		req.Header.Set("Authorization", "Bearer daemon-key")
		h.ServeHTTP(httptest.NewRecorder(), req)
		return out, callErr
	}

	before := time.Now()
	out, err := callThroughAuth(nil)
	if err != nil {
		t.Fatalf("authenticated mint: %v", err)
	}
	reply, ok := out.(map[string]any)
	if !ok {
		t.Fatalf("mint reply shape = %T, want map", out)
	}
	token, _ := reply["token"].(string)
	if token == "" || len(token) != 64 {
		t.Fatalf("minted token length = %d, want 64 hex chars", len(token))
	}
	gotGrants, _ := reply["grants"].([]string)
	want := map[string]bool{
		kanban.GrantBoardRead:     true,
		kanban.GrantBoardMutate:   true,
		kanban.GrantBoardTakeover: true,
	}
	for _, g := range gotGrants {
		delete(want, g)
	}
	if len(want) != 0 {
		t.Fatalf("minted grants missing %v (got %v)", want, gotGrants)
	}
	expRaw, _ := reply["expires_at"].(string)
	expiresAt, err := time.Parse(time.RFC3339, expRaw)
	if err != nil {
		t.Fatalf("expires_at %q: %v", expRaw, err)
	}
	if !expiresAt.After(before) || expiresAt.After(time.Now().Add(kanbanBoardTokenTTL+time.Minute)) {
		t.Fatalf("expires_at %v outside (now, now+TTL]", expiresAt)
	}

	// 3. Shared store (the sidecar's view) authorizes the minted token; the
	// dev key is neither the token nor a granted credential.
	store, err := kanbansvc.NewTokenStore("")
	if err != nil {
		t.Fatalf("open shared token store: %v", err)
	}
	held, known := store.Grants(token)
	if !known || len(held) != 3 {
		t.Fatalf("shared store Grants(minted) = %v,%v", held, known)
	}
	devKey := constants.DevAPIKey()
	if devKey != "" && token == devKey {
		t.Fatal("minted board token must not be the installation dev key")
	}
	if devKey != "" {
		if _, devKnown := store.Grants(devKey); devKnown {
			t.Fatal("installation dev key must not be a valid sidecar credential")
		}
	}

	// 4. Non-board grants are refused (board-only contract).
	if _, err := callThroughAuth(json.RawMessage(`{"grants":["board.read","daemon.admin"]}`)); err == nil ||
		!strings.Contains(err.Error(), "unknown grant") {
		t.Fatalf("mint with non-board grant err = %v, want unknown grant", err)
	}
}
