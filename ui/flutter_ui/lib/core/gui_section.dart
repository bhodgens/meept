/// Single navigation model for the rail shell (GUI-C1).
///
/// Replaces the retired per-shell tab enum. The declaration order IS the rail
/// order and the `cmd`/`ctrl`+1..7 order, so a reordering here reorders both
/// surfaces at once — add a section at the end or not at all.
///
/// Sessions consolidation stages 6-8 (2026-12-27): the `sessions` member was
/// REMOVED — the chat section IS the sessions home now (wave B rename), and
/// the old sessions tab body was a duplicate rail entry. The removal shifts
/// every section after index 1 down one: the ctrl/cmd+digit chords renumber
/// (plans is ctrl+2 now; automations GAINS ctrl+7). The add-at-end rule
/// governs appends; a removal is allowed but MUST be recorded in the parity
/// manifest (internal/tui/testdata/gui_inventory.json, deviations
/// "sections:sessions-retired"). The frozen `/sessions` PATH survives as a
/// redirect route (core/router.dart) serving the chat shell, so persisted
/// route-restore payloads and deep links still resolve (to chat via the
/// redirect; `sectionFromPath('/sessions')` falls back to chat directly).
library;

/// One rail slot / one centre-pane body.
///
/// Order is the rail order and the cmd/ctrl+1..7 order. SEVEN sections since
/// the 2026-12-27 sessions retirement (see the library doc above).
enum GuiSection { chat, plans, tasks, agents, overwatch, queue, automations }

/// Frozen route paths per section (GUI-C1).
///
/// These strings are persisted (`route_restore.dart`) and deep-linked, so they
/// MUST NOT change even when the shell around them is replaced.
const Map<GuiSection, String> kSectionRoutes = {
  GuiSection.chat: '/',
  GuiSection.plans: '/plans',
  GuiSection.tasks: '/tasks',
  GuiSection.agents: '/agents',
  GuiSection.overwatch: '/overwatch',
  GuiSection.queue: '/queue',
  GuiSection.automations: '/automations',
};

/// Lowercase display labels, one per section.
///
/// The repo rule is that all UI text is lowercase. Wave B (2026-12-26,
/// session-consolidation ruling): the chat section is RENAMED 'sessions' and
/// becomes the session home. The section key stays `chat` (enum member), the
/// keybind stays 'c' and the route stays '/' (all frozen) — only the DISPLAY
/// label changed. Side effect to keep in mind: the command palette derives
/// its rows from this map, so the row label is 'sessions' too.
///
/// Stages 6-8 (2026-12-27): the duplicate sessions SECTION is gone entirely —
/// one 'sessions' rail entry (the chat section) remains; the old 's' key was
/// retired with it (see [kSectionKeys]).
/// keybind stays '/' (frozen) and the display label is 'sessions'; the key is
/// 's' since the 2026-12-31 owner directive (sessions = s, collections = c on
/// both surfaces). Side effect to keep in mind: the command palette derives
/// its rows from this map, so the row label is 'sessions' too.
const Map<GuiSection, String> kSectionLabels = {
  GuiSection.chat: 'sessions',
  GuiSection.plans: 'plans',
  GuiSection.tasks: 'tasks',
  GuiSection.agents: 'agents',
  GuiSection.overwatch: 'overwatch',
  GuiSection.queue: 'queue',
  GuiSection.automations: 'automations',
};

/// Rail key letters (TUI-C2 owner remap, 2026-12-19; 2026-12-31 owner
/// directive: sessions = s, collections = c on BOTH surfaces).
///
/// The letters are the TUI's real bindings, never digits: the rail derives its
/// key hint from this map instead of hard-coding `1..7`. `p` belongs to
/// projects in the TUI, which is why plans took `l`.
///
/// 2026-12-31 (keyboard review, owner directive 'both should be s for sessions
/// and c for collections'): the chat/sessions section moved from the frozen
/// 'c' to 's', and 'c' is now the palette-only collections lane row
/// ([CommandPalette.defaultItems] in widgets/command_palette.dart). The
/// collision this resolves: a letter may name exactly one action across the
/// sections, the palette index and the single-key dispatch — with the section
/// still on 'c' a collections row on 'c' would share the key with the sessions
/// section row and one of the two would silently shadow the other.
///
/// F-03 (2026-12-25): `automations`'s entry 'a' remains GUI-only — the TUI
/// binds activity to 'a' and has no automation view (the TUI's rail letters
/// are s l t e o q). The RAIL renders no letter hint for automations anymore
/// (`gui_rail.dart` omits it); the letter still dispatches GUI-side via
/// `gui_shell._dispatchSingleKey`, and gui_key_dispatch_test still pins it.
const Map<GuiSection, String> kSectionKeys = {
  GuiSection.chat: 's',
  GuiSection.plans: 'l',
  GuiSection.tasks: 't',
  GuiSection.agents: 'e',
  GuiSection.overwatch: 'o',
  GuiSection.queue: 'q',
  // Deviation (plan 04-Q1, ruling R7): the TUI has no automation view
  // binding today (internal/tui/rpc.go references scheduler RPC only), so
  // 'a' is rail-only — a GUI-first key, mirroring how queue took 'q'.
  GuiSection.automations: 'a',
};

/// Per-section keybind hint shown in the footer hint zone.
///
/// Mirrors the shipped status-bar hints (`widgets/status_bar.dart`) so the new
/// footer does not invent bindings the app does not have.
const Map<GuiSection, String> kSectionHints = {
  // Wave B (2026-12-26, session-consolidation): the chat section's DISPLAY
  // label is 'sessions' (kSectionLabels); the route '/' is frozen and the key
  // is 's' (2026-12-31 owner directive). Hint text unchanged otherwise.
  GuiSection.chat: '^k focus · / cmd · ^f find · ^v verbosity',
  // plans->projects overview redesign (2026-12-26): the surface is now
  // pointer/touch-first (project dropdown, mode toggles, state filter,
  // row tap -> detail pane) — no list keyboard nav remains, so the old
  // j/k hint would advertise bindings the section dropped. Mirrors the
  // 003 mockup interactions.
  GuiSection.plans: 'project · mode · filter · select plan for detail',
  // 302 tree-outline section: j/k move the selection, enter opens the
  // inspector, +/- collapse the selected plan / expand all.
  GuiSection.tasks: 'j/k select · enter open · +/- collapse',
  GuiSection.agents: 'j/k navigate · enter select',
  GuiSection.overwatch: 'j/k navigate · enter select',
  GuiSection.queue: 'j/k navigate · enter select',
  GuiSection.automations: 'j/k navigate · enter open · a actions',
};

/// Resolve a route path back to its section.
///
/// Trailing slashes and query/fragment suffixes are ignored so
/// `/sessions/?x=1` still resolves. An unknown path resolves to
/// [GuiSection.chat] — the shell must always have a body, and `/` is the
/// default route.
GuiSection sectionFromPath(String path) {
  final wanted = _normalisePath(path);
  for (final entry in kSectionRoutes.entries) {
    if (_normalisePath(entry.value) == wanted) return entry.key;
  }
  return GuiSection.chat;
}

/// Strip query/fragment and trailing slashes; keep the bare `/`.
String _normalisePath(String path) {
  var p = path;
  final query = p.indexOf('?');
  if (query >= 0) p = p.substring(0, query);
  final fragment = p.indexOf('#');
  if (fragment >= 0) p = p.substring(0, fragment);
  if (p.length > 1 && p.endsWith('/')) p = p.substring(0, p.length - 1);
  return p.isEmpty ? '/' : p;
}
