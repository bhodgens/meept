package tui

// TUI rail gate — plans/20261231-rail-shell-theme-parity/02-tui-shell/00T-tui-gate.md (T1).
//
// Pins master C5 + the 2026-12-31 owner directive: the TUI rail carries six
// rows in GUI section order without the GUI-only automations row: chat
// (labelled sessions, key s), plans, tasks, agents, overwatch, queue. The
// separate sessions row is retired; collections is a lane inside the
// sessions view, not a rail row.

import "testing"

// TestRailSections pins the six-row rail contract (C5).
func TestRailSections(t *testing.T) {
	t.Run("defaults are six rows in gui order", func(t *testing.T) {
		sections := railSections(DefaultClientConfig())
		if len(sections) != 6 {
			t.Fatalf("rail sections = %d, want 6 (C5: chat, plans, tasks, agents, overwatch, queue)", len(sections))
		}

		wants := []struct {
			action string
			label  string
			key    string
			view   ViewType
		}{
			{"view_chat", "sessions", "s", ViewChat},
			{"view_plans", "plans", "l", ViewPlans},
			{"view_tasks", "tasks", "t", ViewTasks},
			{"view_agents", "agents", "e", ViewAgents},
			{"view_overwatch", "overwatch", "o", ViewOverwatch},
			{"view_queue", "queue", "q", ViewQueue},
		}
		for i, w := range wants {
			s := sections[i]
			if s.Action != w.action {
				t.Errorf("rail[%d].Action = %q, want %q (C5 order)", i, s.Action, w.action)
			}
			if s.Label != w.label {
				t.Errorf("rail[%d] (%s).Label = %q, want %q (C5)", i, s.Action, s.Label, w.label)
			}
			if s.Key != w.key {
				t.Errorf("rail[%d] (%s).Key = %q, want %q (C5: c l t e o q)", i, s.Action, s.Key, w.key)
			}
			if s.View != w.view {
				t.Errorf("rail[%d] (%s).View = %v, want %v", i, s.Action, s.View, w.view)
			}
			if s.Glyph == "" {
				t.Errorf("rail[%d] (%s).Glyph is empty, want a section glyph", i, s.Action)
			}
		}
	})

	t.Run("no separate sessions row", func(t *testing.T) {
		sections := railSections(DefaultClientConfig())
		labelCount := 0
		for i, s := range sections {
			if s.Label == "sessions" {
				labelCount++
				if i != 0 {
					t.Errorf("rail[%d] (%s) is labelled sessions; the label belongs only to the chat row (C5)", i, s.Action)
				}
			}
			if s.Action == "view_sessions" {
				t.Errorf("rail[%d] still carries the retired view_sessions action (C5)", i)
			}
			if s.Action == "view_chat" && s.Key != "s" {
				t.Errorf("rail[%d] (%s) key = %q, want \"s\" (2026-12-31 owner directive: ctrl+x s opens sessions)", i, s.Action, s.Key)
			}
		}
		if labelCount != 1 {
			t.Errorf("rows labelled sessions = %d, want 1 (the chat row, C5)", labelCount)
		}
	})

	t.Run("custom bindings drive the six rows", func(t *testing.T) {
		cfg := DefaultClientConfig()
		cp := &cfg.Keybindings.CommandPalette
		cp.ViewChat = "1"
		cp.ViewPlans = "2"
		cp.ViewTasks = "3"
		cp.ViewAgents = "4"
		cp.ViewOverwatch = "5"
		cp.ViewQueue = "6"

		sections := railSections(cfg)
		if len(sections) != 6 {
			t.Fatalf("rail sections = %d, want 6", len(sections))
		}
		want := []string{"1", "2", "3", "4", "5", "6"}
		for i, s := range sections {
			if s.Key != want[i] {
				t.Errorf("rail[%d] (%s) key = %q, want %q read from clientConfig", i, s.Action, s.Key, want[i])
			}
		}
	})
}
