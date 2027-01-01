package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"charm.land/bubbles/v2/key"

	"github.com/charmbracelet/x/ansi"
)

// TUI/GUI parity inventory test (tui-e2e-plan.md §7, leaf 01): the TUI's
// palette command list, DefaultKeyMap shortcuts, and status-bar element
// inventory are compared against a checked-in manifest
// (internal/tui/testdata/gui_inventory.json) that mirrors the Flutter GUI
// (ui/flutter_ui). The GUI has no Go test runner, so the manifest is the
// shared contract: when a surface changes legitimately, update BOTH the
// code and the manifest in the same commit — the test failure IS the
// reminder to check the other surface (AGENTS.md parity rule).
//
// Manifest shape:
// {
//   "palette_commands": [ {"key","label","description","gui":true} ... ],
//   "shortcuts":       [ {"key","action","gui":true} ... ],
//   "status_elements": [ "..." ],
//   "sections":        [ {"id","label","key","tui":true} ... ],
//   "shell_regions":   [ "rail","column","main","panel" ],
//   "column_contents": [ "header","group","dot","name","age" ]
// }
// gui:false marks a documented TUI-only deviation (justification in the
// "deviations" map: item -> why the other surface does not carry it).
// sections[] is the shared rail model in GUI order (master C5/C7): the Go
// test below pins the TUI rail against the rows with tui:true, and
// ui/flutter_ui/test/features/home/parity_manifest_sections_test.dart pins
// GuiSection order, kSectionLabels and kSectionKeys against every row.
// tui:false marks a GUI-only rail entry and MUST carry a deviations entry.

type guiInventory struct {
	PaletteCommands []struct {
		Key         string `json:"key"`
		Label       string `json:"label"`
		Description string `json:"description"`
		GUI         bool   `json:"gui"`
	} `json:"palette_commands"`
	Shortcuts []struct {
		Key    string `json:"key"`
		Action string `json:"action"`
		GUI    bool   `json:"gui"`
	} `json:"shortcuts"`
	StatusElements []string `json:"status_elements"`
	Sections       []struct {
		ID     string `json:"id"`
		Label  string `json:"label"`
		Key    string `json:"key"`
		TuiKey string `json:"tui_key"`
		TUI    bool   `json:"tui"`
	} `json:"sections"`
	ShellRegions   []string          `json:"shell_regions"`
	ColumnContents []string          `json:"column_contents"`
	Deviations     map[string]string `json:"deviations"`
}

func loadGUIInventory(t *testing.T) *guiInventory {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "gui_inventory.json"))
	if err != nil {
		t.Fatalf("read gui inventory manifest: %v", err)
	}
	var inv guiInventory
	if err := json.Unmarshal(raw, &inv); err != nil {
		t.Fatalf("parse gui inventory manifest: %v", err)
	}
	return &inv
}

// tuiPaletteItems extracts the live palette inventory from the same
// constructor the App uses (CommandPaletteModal) — the manifest comparison
// runs against real code, not a copy.
func tuiPaletteItems(t *testing.T) map[string]string {
	t.Helper()
	m := CommandPaletteModal(DefaultStyles(), DefaultClientConfig())
	items := make(map[string]string, len(m.items))
	for _, it := range m.items {
		items[it.Label] = it.Key
	}
	return items
}

func TestParityPaletteCommands(t *testing.T) {
	inv := loadGUIInventory(t)
	tui := tuiPaletteItems(t)

	var missingInTUI, missingInGUI []string
	for _, want := range inv.PaletteCommands {
		key, ok := tui[want.Label]
		if !ok {
			missingInTUI = append(missingInTUI, want.Label)
			continue
		}
		if want.GUI && key != want.Key {
			t.Errorf("palette %q: TUI key %q, manifest (GUI) key %q — surfaces diverged",
				want.Label, key, want.Key)
		}
	}
	for label := range tui {
		found := false
		for _, want := range inv.PaletteCommands {
			if want.Label == label {
				found = true
				break
			}
		}
		if !found {
			missingInGUI = append(missingInGUI, label)
		}
	}
	if len(missingInTUI) > 0 {
		t.Errorf("palette commands in manifest but NOT in the TUI (stale manifest or TUI regression): %v",
			missingInTUI)
	}
	if len(missingInGUI) > 0 {
		sort.Strings(missingInGUI)
		t.Errorf("palette commands in the TUI but NOT in the manifest — update the GUI "+
			"(ui/flutter_ui/lib/widgets/command_palette.dart) or document the deviation in "+
			"testdata/gui_inventory.json deviations: %v", missingInGUI)
	}

	// A gui:false deviation must carry a justification entry (bughunt LOW:
	// the deviations map was consulted only by TestParityShortcuts, so a
	// palette deviation's justification could be deleted — or never written —
	// and nothing failed). Empty beats wrong is not the rule here: the entry
	// must be present AND non-empty, because an operator reading the manifest
	// is owed the reason.
	for _, want := range inv.PaletteCommands {
		if want.GUI {
			continue
		}
		just, ok := inv.Deviations["palette:"+want.Label]
		if !ok {
			t.Errorf("palette %q is marked gui:false but has no deviations entry "+
				`"palette:%s" — document WHY the GUI does not carry it (AGENTS.md parity rule)`,
				want.Label, want.Label)
			continue
		}
		if strings.TrimSpace(just) == "" {
			t.Errorf("palette %q: deviations entry for %q is empty — the justification is the point",
				want.Label, "palette:"+want.Label)
		}
	}
}

func TestParityShortcuts(t *testing.T) {
	inv := loadGUIInventory(t)

	// Live TUI shortcut inventory from DefaultKeyMap + the fixed global
	// handlers in Update (ctrl+s/t/v/p/d/b), keyed "key" -> "action".
	tui := map[string]string{
		"ctrl+x": "command palette",
		"ctrl+c": "quit",
		"ctrl+s": "steer",
		"ctrl+t": "toggle tts",
		"ctrl+m": "toggle markdown",
		"ctrl+v": "cycle verbosity",
		"ctrl+p": "fuzzy finder",
		"ctrl+d": "pending changes",
		"esc":    "cancel / back",
	}
	// KeyMap entries are the source of truth for the bound ones.
	km := DefaultKeyMap()
	tui[joinKeys(km.Quit)] = "quit"
	tui[joinKeys(km.Command)] = "command palette"
	tui[joinKeys(km.ToggleTTS)] = "toggle tts"
	tui[joinKeys(km.ToggleMarkdown)] = "toggle markdown"

	for _, want := range inv.Shortcuts {
		got, ok := tui[want.Key]
		if !ok {
			t.Errorf("shortcut %q (%s) in manifest but not bound in the TUI", want.Key, want.Action)
			continue
		}
		if want.GUI && got != want.Action {
			t.Errorf("shortcut %q: TUI action %q, manifest action %q", want.Key, got, want.Action)
		}
	}
	for key := range tui {
		found := false
		for _, want := range inv.Shortcuts {
			if want.Key == key {
				found = true
				break
			}
		}
		if !found {
			if just, ok := inv.Deviations["shortcut:"+key]; ok {
				_ = just // documented deviation
				continue
			}
			t.Errorf("TUI shortcut %q missing from the parity manifest — bind it in the GUI "+
				"or document the deviation (testdata/gui_inventory.json)", key)
		}
	}
}

func joinKeys(b key.Binding) string {
	keys := b.Keys()
	if len(keys) == 0 {
		return ""
	}
	return keys[0]
}

// TestParityStatusBarElements checks the manifest's status-element list
// against the elements renderStatusBar can emit today. The bar is
// contextual; the manifest lists the INVARIANT elements (always present)
// plus conditionals with their trigger documented in deviations.
func TestParityStatusBarElements(t *testing.T) {
	inv := loadGUIInventory(t)
	app := createTestApp()
	// TUI-C1: the middle hint zone truncates first, so compare at a width
	// where every zone is intact (narrow widths are pinned by
	// TestTUIStatusZones).
	app.width = 200
	bar := stripANSIForInventory(app.renderStatusBar())

	for _, el := range inv.StatusElements {
		if !strings.Contains(bar, el) {
			t.Errorf("status bar missing parity element %q; bar: %q", el, bar)
		}
	}
}

// TestParitySections pins the TUI rail (railSections) against the shared
// manifest's sections[] rows that carry tui:true: same order, same section id
// (the rail's config action without its "view_" prefix), same label and the
// same default key. A dropped, reordered or renamed rail row fails here.
func TestParitySections(t *testing.T) {
	inv := loadGUIInventory(t)
	if len(inv.Sections) != 7 {
		t.Fatalf("manifest sections: got %d rows, want 7 (the GUI rail model)", len(inv.Sections))
	}

	rail := railSections(DefaultClientConfig())
	// The TUI rail is the GUI list minus the GUI-only rows (automations).
	want := make([]int, 0, len(inv.Sections))
	for i, s := range inv.Sections {
		if s.TUI {
			want = append(want, i)
		}
	}
	if len(rail) != len(want) {
		t.Fatalf("TUI rail has %d rows, manifest sections with tui:true has %d — surfaces diverged",
			len(rail), len(want))
	}
	for row, idx := range want {
		sec := inv.Sections[idx]
		got := rail[row]
		if gotID := strings.TrimPrefix(got.Action, "view_"); gotID != sec.ID {
			t.Errorf("rail row %d: TUI section id %q (action %q), manifest id %q — order or id diverged",
				row, gotID, got.Action, sec.ID)
		}
		if got.Label != sec.Label {
			t.Errorf("rail row %d (%s): TUI label %q, manifest label %q",
				row, sec.ID, got.Label, sec.Label)
		}
		wantKey := sec.Key
		if sec.TuiKey != "" {
			wantKey = sec.TuiKey
		}
		if got.Key != wantKey {
			t.Errorf("rail row %d (%s): TUI default key %q, manifest key %q (tui_key %q)",
				row, sec.ID, got.Key, sec.Key, sec.TuiKey)
		}
	}

	// Every GUI-only rail row (tui:false) must explain itself in deviations.
	for _, sec := range inv.Sections {
		if sec.TUI {
			continue
		}
		just, ok := inv.Deviations["sections:"+sec.ID]
		if !ok {
			t.Errorf("section %q is marked tui:false but has no deviations entry %q — document WHY the TUI does not carry it",
				sec.ID, "sections:"+sec.ID)
			continue
		}
		if strings.TrimSpace(just) == "" {
			t.Errorf("section %q: deviations entry %q is empty — the justification is the point",
				sec.ID, "sections:"+sec.ID)
		}
	}
}

// TestParityShellRegions pins the manifest's shell_regions and
// column_contents lists (master C7). Both shells name their regions and
// session-column parts from this shared vocabulary.
func TestParityShellRegions(t *testing.T) {
	inv := loadGUIInventory(t)

	wantRegions := []string{"rail", "column", "main", "panel"}
	if got := strings.Join(inv.ShellRegions, ","); got != strings.Join(wantRegions, ",") {
		t.Errorf("manifest shell_regions: got %q, want %q (master C7)", got, strings.Join(wantRegions, ","))
	}
	wantColumn := []string{"header", "group", "dot", "name", "age"}
	if got := strings.Join(inv.ColumnContents, ","); got != strings.Join(wantColumn, ",") {
		t.Errorf("manifest column_contents: got %q, want %q (master C7)", got, strings.Join(wantColumn, ","))
	}
}

// stripANSIForInventory removes ANSI escapes so substring checks run on
// plain text (app_test.go uses ansi.Strip for the same purpose).
func stripANSIForInventory(s string) string {
	return ansi.Strip(s)
}
