package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/bhodgens/meept/internal/errcls"
	"github.com/bhodgens/meept/internal/kanban"
	"github.com/bhodgens/meept/internal/strictjson"
)

// pinKanbanCall dispatches raw params through the C4 method table and returns
// the response's top-level JSON object (wire key -> raw value).
func pinKanbanCall(t *testing.T, h *KanbanHandler, method, raw string) map[string]json.RawMessage {
	t.Helper()
	res, err := h.dispatchForTest(context.Background(), method, json.RawMessage(raw))
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		t.Fatalf("%s: marshal response: %v", method, err)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &obj); err != nil || obj == nil {
		t.Fatalf("%s: response is not a JSON object: %v (%s)", method, err, encoded)
	}
	return obj
}

// pinKanbanObject unmarshals one JSON object field.
func pinKanbanObject(t *testing.T, field string, raw json.RawMessage) map[string]json.RawMessage {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		t.Fatalf("%s: not a JSON object: %v (%s)", field, err, raw)
	}
	return obj
}

// pinKanbanRows unmarshals a JSON array-of-objects field into its rows.
func pinKanbanRows(t *testing.T, field string, raw json.RawMessage) []map[string]json.RawMessage {
	t.Helper()
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rows); err != nil {
		t.Fatalf("%s: not a JSON array of objects: %v (%s)", field, err, raw)
	}
	return rows
}

// TestTypedPin_Kanban pins the wire key set of the rpc.kanban seam against the
// typed-seam conversion (leaf 01/03): the DTO structs and every handler
// envelope must reproduce exactly the keys the pre-conversion map literals
// emitted. A field that drops, renames, or adds a key fails here. Key sets
// only — the assertion is on wire keys, never Go types.
func TestTypedPin_Kanban(t *testing.T) {
	cardKeys := []string{
		"board_id", "column_id", "employee_id", "goal_id", "id", "labels",
		"order", "plan_id", "ref", "session_id", "title", "trigger_ref",
	}
	eventKeys := []string{"actor", "body", "card_id", "created_at", "id", "kind"}
	columnKeys := []string{"board_id", "id", "name", "position", "wip"}
	boardKeys := []string{"id", "name"}
	refKeys := []string{"id", "kind"}

	t.Run("dto_keys", func(t *testing.T) {
		cases := []struct {
			name string
			v    any
			want []string
		}{
			{"ok", kanbanOK(), []string{"ok"}},
			{"board", boardDTO(kanban.Board{ID: "b1", Name: "main"}), boardKeys},
			{"column", columnDTO(kanban.Column{ID: "c1", BoardID: "b1", Name: "todo", Position: 1, WIP: 2}), columnKeys},
			{"card", cardDTO(kanban.Card{ID: "k1", BoardID: "b1", ColumnID: "c1", Title: "t", Ref: kanban.WorkRef{Kind: "goal", ID: "g1"}}), cardKeys},
			{"card_ref", cardDTO(kanban.Card{}).Ref, refKeys},
			{"card_event", cardEventDTO(kanban.CardEvent{ID: "e1", CardID: "k1", Kind: "comment", Actor: "a", Body: "b"}), eventKeys},
			{"takeover_plain", kanbanTakeoverResult{OK: true}, []string{"ok"}},
			{"takeover_lease_blocked", kanbanTakeoverResult{OK: true, LeaseBlocked: true}, []string{"lease_blocked", "ok"}},
			{"reconcile", kanbanReconcileResult{OK: true}, []string{"created", "deleted", "fixed", "moved", "ok", "total"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				if got := pinKeys(t, tc.v); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s keys = %v, want %v", tc.name, got, tc.want)
				}
			})
		}
	})

	t.Run("handler_envelopes", func(t *testing.T) {
		h, _, _, rec, _ := newTestHandler(KanbanDeps{})
		rec.stats = kanban.ReconcileStats{Created: 4, Moved: 2, Fixed: 1}
		cases := []struct {
			name   string
			method string
			raw    string
			want   []string
		}{
			{"board.list", "kanban.board.list", ``, []string{"boards", "ok"}},
			{"board.create", "kanban.board.create", `{"name":"b"}`, []string{"board", "ok"}},
			{"column.list", "kanban.column.list", `{"board_id":"board-1"}`, []string{"columns", "ok"}},
			{"column.set_wip", "kanban.column.set_wip", `{"column_id":"col-1","wip":2}`, []string{"ok"}},
			{"card.list", "kanban.card.list", `{"column_id":"col-1"}`, []string{"cards", "ok"}},
			{"card.get", "kanban.card.get", `{"card_id":"card-1"}`, []string{"card", "ok"}},
			{"card.create", "kanban.card.create", `{"board_id":"board-1","column_id":"col-1","title":"t"}`, []string{"card", "ok"}},
			{"card.move", "kanban.card.move", `{"card_id":"card-1","column_id":"col-2"}`, []string{"ok"}},
			{"card.takeover.with_target", "kanban.card.takeover", `{"card_id":"card-1","column_id":"col-2"}`, []string{"lease_blocked", "ok"}},
			{"card.takeover.no_target", "kanban.card.takeover", `{"card_id":"card-1"}`, []string{"ok"}},
			{"card.assign", "kanban.card.assign", `{"card_id":"card-1","employee_id":"emp-1"}`, []string{"ok"}},
			{"card.comment", "kanban.card.comment", `{"card_id":"card-1","body":"hi"}`, []string{"event", "ok"}},
			{"card.timeline", "kanban.card.timeline", `{"card_id":"card-1"}`, []string{"events", "ok"}},
			{"reconcile.now", "kanban.reconcile.now", `{}`, []string{"created", "deleted", "fixed", "moved", "ok", "total"}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				env := pinKanbanCall(t, h, tc.method, tc.raw)
				if got := sortedMapKeys(env); !reflect.DeepEqual(got, tc.want) {
					t.Errorf("%s envelope keys = %v, want %v", tc.method, got, tc.want)
				}
			})
		}
	})

	t.Run("nested_rows", func(t *testing.T) {
		h, _, _, _, _ := newTestHandler(KanbanDeps{})

		boards := pinKanbanRows(t, "boards", pinKanbanCall(t, h, "kanban.board.list", "")["boards"])
		if len(boards) != 1 {
			t.Fatalf("boards rows = %d, want 1", len(boards))
		}
		if got := sortedMapKeys(boards[0]); !reflect.DeepEqual(got, boardKeys) {
			t.Errorf("board row keys = %v, want %v", got, boardKeys)
		}

		columns := pinKanbanRows(t, "columns", pinKanbanCall(t, h, "kanban.column.list", `{"board_id":"board-1"}`)["columns"])
		if len(columns) == 0 {
			t.Fatal("column.list returned no columns")
		}
		if got := sortedMapKeys(columns[0]); !reflect.DeepEqual(got, columnKeys) {
			t.Errorf("column row keys = %v, want %v", got, columnKeys)
		}

		cards := pinKanbanRows(t, "cards", pinKanbanCall(t, h, "kanban.card.list", `{"column_id":"col-1"}`)["cards"])
		if len(cards) != 1 {
			t.Fatalf("cards rows = %d, want 1", len(cards))
		}
		if got := sortedMapKeys(cards[0]); !reflect.DeepEqual(got, cardKeys) {
			t.Errorf("card row keys = %v, want %v", got, cardKeys)
		}
		ref := pinKanbanObject(t, "card.ref", cards[0]["ref"])
		if got := sortedMapKeys(ref); !reflect.DeepEqual(got, refKeys) {
			t.Errorf("card ref keys = %v, want %v", got, refKeys)
		}

		card := pinKanbanObject(t, "card.get card", pinKanbanCall(t, h, "kanban.card.get", `{"card_id":"card-1"}`)["card"])
		if got := sortedMapKeys(card); !reflect.DeepEqual(got, cardKeys) {
			t.Errorf("card.get card keys = %v, want %v", got, cardKeys)
		}

		ev := pinKanbanObject(t, "card.comment event", pinKanbanCall(t, h, "kanban.card.comment", `{"card_id":"card-1","body":"hi"}`)["event"])
		if got := sortedMapKeys(ev); !reflect.DeepEqual(got, eventKeys) {
			t.Errorf("card.comment event keys = %v, want %v", got, eventKeys)
		}

		events := pinKanbanRows(t, "events", pinKanbanCall(t, h, "kanban.card.timeline", `{"card_id":"card-1"}`)["events"])
		if len(events) == 0 {
			t.Fatal("card.timeline returned no events")
		}
		if got := sortedMapKeys(events[0]); !reflect.DeepEqual(got, eventKeys) {
			t.Errorf("timeline event keys = %v, want %v", got, eventKeys)
		}
	})
}

// TestKanban_UnknownKeyStrict pins the rpc.kanban C1/C2 strictjson contract for
// decodeParams. With MEEPT_STRICT_DECODE=strict an unknown params key is
// rejected with *strictjson.UnknownFieldsError that stays reachable through
// errors.As and is wrapped by the InvalidParams sentinel (errcls still maps it
// to -32602). With the env unset the seam default is Warn: the unknown key is
// ignored and the call succeeds.
func TestKanban_UnknownKeyStrict(t *testing.T) {
	ctx := context.Background()
	const payload = `{"card_id":"k1","column_id":"c2","future_lane_field":{"nested":true}}`

	t.Run("strict", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "strict")
		h, _, hu, _, _ := newTestHandler(KanbanDeps{})
		res, err := h.handleCardMove(ctx, json.RawMessage(payload))
		if err == nil {
			t.Fatalf("unknown key under MEEPT_STRICT_DECODE=strict must be rejected, got result %v", res)
		}
		if _, ok := errors.AsType[*strictjson.UnknownFieldsError](err); !ok {
			t.Fatalf("error must carry *strictjson.UnknownFieldsError, got %v", err)
		}
		if !errors.Is(err, ErrKanbanInvalidParams) {
			t.Errorf("strict decode error must still carry ErrKanbanInvalidParams (-32602 mapping): %v", err)
		}
		if !errcls.IsParameterError(err) {
			t.Errorf("server.dispatch must classify the error as InvalidParams: %v", err)
		}
		if !strings.Contains(err.Error(), "unknown fields") {
			t.Errorf("error text must name the unknown fields, got %v", err)
		}
		if hu.moveCalls != 0 {
			t.Errorf("a rejected params object must not reach the human lane (moveCalls=%d)", hu.moveCalls)
		}
	})

	t.Run("warn_default_ignores_unknown", func(t *testing.T) {
		t.Setenv("MEEPT_STRICT_DECODE", "")
		h, _, hu, _, _ := newTestHandler(KanbanDeps{})
		res, err := h.handleCardMove(ctx, json.RawMessage(payload))
		if err != nil {
			t.Fatalf("default Warn seam mode must ignore unknown keys, got %v", err)
		}
		if hu.moveCalls != 1 {
			t.Errorf("move delegation must happen under default mode (moveCalls=%d)", hu.moveCalls)
		}
		if _, err := json.Marshal(res); err != nil {
			t.Fatalf("marshal result: %v", err)
		}
	})
}
