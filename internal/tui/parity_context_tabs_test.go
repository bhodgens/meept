package tui

// TUI/GUI context-tabs parity contract (delta audit D-05).
//
// internal/tui/testdata/gui_inventory.json carries a context_tabs block:
//   - gui:          the ordered GUI ContextTab enum names
//                   (ui/flutter_ui/lib/features/home/widgets/context_drawer.dart)
//   - tui_sections: the ordered TUI panel tab labels per ViewType wire id,
//                   exactly as internal/tui/panel.go panelTabsFor +
//                   panelTabLabel render them (empty list = panel hidden)
//
// This Go sibling pins the TUI half against the manifest: every ViewType the
// shell knows (viewNames in view_restore.go) must have a tui_sections entry
// whose labels match the live panelTabsFor output in order. The GUI half is
// pinned by ui/flutter_ui/test/features/home/parity_manifest_context_tabs_test.dart.

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

type contextTabsManifest struct {
	ContextTabs struct {
		GUI         []string            `json:"gui"`
		TUISections map[string][]string `json:"tui_sections"`
	} `json:"context_tabs"`
	Deviations map[string]string `json:"deviations"`
}

// contextTabsPanelLabelsFor returns the live panel tab labels for a view in
// render order, using the same code path as panel.go's header.
func contextTabsPanelLabelsFor(view ViewType) []string {
	tabs := panelTabsFor(view)
	out := make([]string, 0, len(tabs))
	for _, tab := range tabs {
		out = append(out, panelTabLabel(tab))
	}
	return out
}

func loadContextTabsManifest(t *testing.T) *contextTabsManifest {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "gui_inventory.json"))
	if err != nil {
		t.Fatalf("read gui inventory manifest: %v", err)
	}
	var m contextTabsManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("parse gui inventory manifest: %v", err)
	}
	return &m
}

// TestParityContextTabs pins the TUI per-section panel tabs against the
// manifest context_tabs.tui_sections block for every ViewType the shell has.
func TestParityContextTabs(t *testing.T) {
	m := loadContextTabsManifest(t)
	tuiSections := m.ContextTabs.TUISections
	if len(tuiSections) == 0 {
		t.Fatal("manifest context_tabs.tui_sections is missing or empty")
	}
	if len(m.ContextTabs.GUI) == 0 {
		t.Fatal("manifest context_tabs.gui is missing or empty")
	}

	// The manifest ids must cover exactly the ViewType values the shell has
	// (viewNames is the wire-name table for the ViewType constants in app.go).
	for view, id := range viewNames {
		if _, ok := tuiSections[id]; !ok {
			t.Errorf("manifest context_tabs.tui_sections missing entry %q for ViewType %d — add it and keep both surfaces in sync", id, view)
		}
		want := tuiSections[id]
		got := contextTabsPanelLabelsFor(view)
		if len(got) == 0 {
			got = nil
		}
		if len(want) == 0 {
			want = nil
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("view %q: TUI panel tabs = %v, manifest tui_sections = %v — tabs diverged (D-05)", id, got, want)
		}
	}
	for id := range tuiSections {
		if _, ok := ViewFromName(id); !ok {
			t.Errorf("manifest context_tabs.tui_sections has entry %q that is not a TUI ViewType wire name", id)
		}
	}

	// Both deviation halves must be documented with a non-empty justification.
	for _, key := range []string{"context_tabs:gui-only", "context_tabs:tui-only"} {
		just, ok := m.Deviations[key]
		if !ok {
			t.Errorf("deviations missing %q — document why the other surface does not carry those tabs", key)
			continue
		}
		if strings.TrimSpace(just) == "" {
			t.Errorf("deviations %q is empty — the justification is the point", key)
		}
	}

	// The GUI drawer tabs are pinned by the Dart sibling; here we only check
	// the block is a clean list (no duplicates, lowercase) so the two readers
	// agree on its shape.
	seen := map[string]bool{}
	for i, name := range m.ContextTabs.GUI {
		if name == "" || name != strings.ToLower(name) {
			t.Errorf("context_tabs.gui[%d] = %q, want lowercase ContextTab name", i, name)
		}
		if seen[name] {
			t.Errorf("context_tabs.gui has duplicate tab %q", name)
		}
		seen[name] = true
	}

	// Sorted keys make any future failure message deterministic.
	if t.Failed() {
		ids := make([]string, 0, len(tuiSections))
		for id := range tuiSections {
			ids = append(ids, id)
		}
		sort.Strings(ids)
		t.Logf("manifest tui_sections ids: %v", ids)
	}
}
