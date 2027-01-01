import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../providers/tool_exit_guard.dart';

/// Full-screen route for every tool that the menu can open.
///
/// Both home layouts resolve a tool name through [toolRouteFor]. Routing
/// every menu pick is what makes the shared tool-panel back control (and
/// esc) always return to chat: the panel replaces `/`, so `exitToolPanel`
/// can go straight back.
///
/// 2026-12-28 (issue #498 / FQ-5): DERIVED from [kToolEntries] so a directory
/// tool's id and route have ONE definition (previously `memory-review` and
/// `users` were duplicated by hand and drifted). Only `settings` (rail-only,
/// deliberately not a directory entry) is added here; kanban is a distinct
/// `/kanban` route carried by its directory entry and [routeOnlyTools].
///
/// 2026-12-30: the retired directory ids (`branches`, `changes`,
/// `memory-review`) are deliberately ABSENT — nothing mounts those panels any
/// more, so they are not tool routes. Their legacy `/tools/*` paths are
/// redirects in `core/router.dart`, resolved by the router, not by this map.
final Map<String, String> toolRoutePaths = {
  for (final entry in kToolEntries) entry.id: entry.route,
  'settings': '/settings',
};

/// Route path for [toolName], or null when the tool has no route.
String? toolRouteFor(String toolName) => toolRoutePaths[toolName];

/// Route the user was on before entering the tools surface (C4/T-2).
///
/// Set when the rail tools entry or a tool pick opens the tools view, so the
/// tools hub's back control and every tool panel's shared back control return
/// to the section the user came from instead of always `/`. Null means `/`.
final toolReturnPathProvider = StateProvider<String?>((ref) => null);

/// True when [path] is the tools hub or one of the tool panel routes.
bool isToolsLocation(String path) {
  final clean = path.split('?').first.split('#').first;
  return clean == '/tools' || clean.startsWith('/tools/') || clean == '/kanban';
}

/// Remember [location] as the tools return path unless it is itself inside
/// the tools surface, so switching tool -> tool never overwrites the origin.
void rememberToolOrigin(WidgetRef ref, String location) {
  final clean = location.split('?').first.split('#').first;
  if (clean.isEmpty || isToolsLocation(clean)) return;
  ref.read(toolReturnPathProvider.notifier).state = clean;
}

/// Where a tool panel or the tools hub goes on back; `/` when nothing was
/// remembered.
String toolReturnLocation(WidgetRef ref) {
  final back = ref.read(toolReturnPathProvider);
  return (back == null || back.isEmpty) ? '/' : back;
}

/// One entry in the GUI tool directory (contract C4).
class ToolEntry {
  /// Stable tool id (matches [toolRoutePaths] and the panel builders).
  final String id;

  /// Lowercase UI label.
  final String label;

  /// Plain-words description, also used as the row tooltip.
  final String description;

  /// Surface category: lookup | authoring | dev | connect | observe.
  ///
  /// One grouping, not two: the tools surface's category nav is built from
  /// this field ([kToolCategoryOrder] adds the `all` pseudo-category), so the
  /// directory cannot drift from what the surface renders.
  final String category;

  /// Icon shown in the grouped tool list.
  final IconData icon;

  /// Route the tool resolves to (through [toolRouteFor]).
  final String route;

  const ToolEntry({
    required this.id,
    required this.label,
    required this.description,
    required this.category,
    required this.icon,
    required this.route,
  });
}

/// The tools surface categories in display order.
///
/// `all` is the pseudo-category the nav opens on; the rest are [ToolEntry]
/// categories, one per row of the category nav.
const List<String> kToolCategoryOrder = [
  'all',
  'lookup',
  'authoring',
  'dev',
  'connect',
  'observe',
];

/// The tools in the directory, in mockup display order.
///
/// AMENDED 2026-12-28 (issue #498 / FQ-5): `users` added to the directory (it
/// was palette-route-only, missing from every tool map). The count is pinned
/// by test/features/home/tools_directory_test.dart; it is deliberately not
/// written here so a future append cannot leave a stale number behind
/// (issue #509 / FQ-16). Settings stays on the rail only and is deliberately
/// absent. Every route resolves through [toolRouteFor] (the single route
/// resolver).
///
/// `category` is the tools surface's category nav grouping (lookup /
/// authoring / dev / connect / observe); it replaced the old recall/work/
/// observe/board `group` so the directory has ONE grouping rather than a
/// second list the surface had to keep in sync.
///
/// AMENDED 2026-12-30 (duplicate-surface retirement): `branches`, `changes`
/// and `memory-review` left the directory. Each duplicated a surface that now
/// lives in a better place — the sessions drawer's branches tab, the drawer's
/// changes review body, and the overwatch attention queue — so keeping a
/// second copy in the tool list was three dead duplicates. The directory is
/// 10 entries. `toolRoutePaths` (derived below) therefore no longer carries
/// those ids; their `/tools/*` routes stay registered in `core/router.dart`
/// as redirects to the new homes so the palette, deep links, e2e maps and
/// docs that still name them keep resolving.
const List<ToolEntry> kToolEntries = [
  ToolEntry(
    id: 'memory',
    label: 'memory',
    description: 'search and review episodic and task memories',
    category: 'lookup',
    icon: Icons.memory,
    route: '/tools/memory',
  ),
  // Issue #355 (QA-33) added `memory review` here; 2026-12-30 RETIRED it: the
  // queue is the overwatch attention surface (`/overwatch`, attention_pane),
  // and `/tools/memory-review` is now a redirect there (core/router.dart).
  ToolEntry(
    id: 'search',
    label: 'search',
    description:
        'global search across sessions, messages, tasks, memories and plans',
    category: 'lookup',
    icon: Icons.search,
    route: '/tools/search',
  ),
  ToolEntry(
    id: 'reflection',
    label: 'reflection',
    description: 'proposal queue with apply and skip',
    category: 'authoring',
    icon: Icons.self_improvement,
    route: '/tools/reflection',
  ),
  ToolEntry(
    id: 'prompts',
    label: 'prompts',
    description: 'prompt library and detail',
    category: 'lookup',
    icon: Icons.edit_note,
    route: '/tools/prompts',
  ),
  ToolEntry(
    id: 'calendar',
    label: 'calendar',
    description: 'agenda and create event',
    category: 'connect',
    icon: Icons.calendar_today,
    route: '/tools/calendar',
  ),
  // `changes` and `branches` were directory entries until 2026-12-30. Both are
  // now the sessions drawer's own tabs (`ContextTab.changes` /
  // `ContextTab.branches`), so the directory keeps only the panels with no
  // better home. `/tools/changes` and `/tools/branches` redirect to the drawer
  // tab (core/router.dart).
  ToolEntry(
    id: 'skills',
    label: 'skills',
    description: 'skill list and dynamic form',
    category: 'authoring',
    icon: Icons.auto_awesome,
    route: '/tools/skills',
  ),
  ToolEntry(
    id: 'metrics',
    label: 'metrics',
    description: 'token usage, models, agents and grades',
    category: 'observe',
    icon: Icons.insights,
    route: '/tools/metrics',
  ),
  ToolEntry(
    id: 'voice',
    label: 'voice',
    description: 'local calls, mic capture and live sessions',
    category: 'observe',
    icon: Icons.graphic_eq,
    route: '/tools/voice',
  ),
  // Issue #498 (FQ-5): users awareness was reachable only from the palette's
  // `u` row; it is a directory tool, a route-resolver entry and a toolPanelFor
  // panel like memory-review.
  ToolEntry(
    id: 'users',
    label: 'users',
    description: 'multi-user awareness and status',
    category: 'connect',
    icon: Icons.people_alt_outlined,
    route: '/tools/users',
  ),
  ToolEntry(
    id: 'kanban',
    label: 'kanban',
    description: 'work-item board',
    category: 'dev',
    icon: Icons.view_kanban,
    route: '/kanban',
  ),
];

/// Directory entry for [toolId], or null when the id is not a tool.
ToolEntry? toolEntryFor(String toolId) {
  for (final entry in kToolEntries) {
    if (entry.id == toolId) return entry;
  }
  return null;
}

// 2026-12-28 (issue #503 / FQ-10): the `knownTools`/`knownToolNames` map was
// deleted. It documented itself as "tool panels that have implementations" but
// omitted `search` and `branches`, and had no production consumer: every
// reader was a test pinning a list nothing rendered. The live sources of truth
// are now [kToolEntries] (directory + icon + order), [toolRoutePaths] (route
// resolver) and `toolPanelFor` (tools_hub.dart). See
// test/features/home/tools_directory_test.dart for the completeness assertion
// that replaced the pinned map.

/// Menu entries that are distinct routes, not /tools/* panels.
///
/// Kanban is a standalone /kanban board (TUI parity: key `b`) and does not
/// render the shared tool-panel chrome, so it is excluded from the tool-panel
/// chrome assertion. It still opens through the same resolver
/// ([openToolFromMenu]) as every other entry and has a directory entry.
const Map<String, IconData> routeOnlyTools = {'kanban': Icons.view_kanban};

/// Route-only menu entry names, in display order (for tests and callers).
List<String> get routeOnlyToolNames => routeOnlyTools.keys.toList();

/// What a menu pick did.
enum ToolMenuOutcome {
  /// The tool opened as its full-screen route.
  routed,

  /// The open panel's exit guard refused the pick, so nothing at all was
  /// replaced: the panel and its unsaved state are still there.
  refused,
}

/// Open [toolName] as a full-screen route.
///
/// Both home layouts route their menu picks through this one helper, which
/// is what keeps the exit behaviour identical.
///
/// The guard of the panel that is currently open is asked first: a menu pick
/// replaces a tool panel exactly like the shared back control does, so a pick
/// that would drop unsaved edits has to warn first.
Future<ToolMenuOutcome> openToolFromMenu(
  BuildContext context,
  WidgetRef ref,
  String toolName,
) async {
  if (!await ref.read(toolExitGuardProvider).requestExit()) {
    return ToolMenuOutcome.refused;
  }
  if (!context.mounted) return ToolMenuOutcome.refused;
  final path = toolRouteFor(toolName);
  if (path == null) return ToolMenuOutcome.refused;
  final here = GoRouter.maybeOf(context)?.state.uri.toString();
  if (here != null) rememberToolOrigin(ref, here);
  context.go(path);
  return ToolMenuOutcome.routed;
}
