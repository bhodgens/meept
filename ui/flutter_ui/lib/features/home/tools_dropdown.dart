import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import '../../providers/tool_exit_guard.dart';

/// Full-screen route for every tool that the menu can open.
///
/// Both home layouts resolve a tool name through [toolRouteFor]. Routing
/// every menu pick is what makes the shared tool-panel back control (and
/// esc) always return to chat: the panel replaces `/`, so `exitToolPanel`
/// can go straight back.
const Map<String, String> toolRoutePaths = {
  'search': '/tools/search',
  'branches': '/tools/branches',
  'skills': '/tools/skills',
  'memory': '/tools/memory',
  'memory-review': '/tools/memory-review',
  'reflection': '/tools/reflection',
  'changes': '/tools/changes',
  'prompts': '/tools/prompts',
  'settings': '/settings',
  'calendar': '/tools/calendar',
  'metrics': '/tools/metrics',
  'voice': '/tools/voice',
  // Kanban is a distinct /kanban route, not a /tools/* panel. It is offered
  // by the menu through routeOnlyTools and routed by openToolFromMenu.
  'kanban': '/kanban',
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

  /// Directory group: recall | work | observe | board.
  final String group;

  /// Icon shown in the grouped tool list.
  final IconData icon;

  /// Route the tool resolves to (through [toolRouteFor]).
  final String route;

  const ToolEntry({
    required this.id,
    required this.label,
    required this.description,
    required this.group,
    required this.icon,
    required this.route,
  });
}

/// The tool directory groups in mockup display order.
const List<String> kToolGroupOrder = ['recall', 'work', 'observe', 'board'];

/// The 11 tools in the directory, in mockup display order.
///
/// Settings stays on the rail only and is deliberately absent. Every route
/// resolves through [toolRouteFor] (the single route resolver).
const List<ToolEntry> kToolEntries = [
  ToolEntry(
    id: 'memory',
    label: 'memory',
    description: 'search and review episodic and task memories',
    group: 'recall',
    icon: Icons.memory,
    route: '/tools/memory',
  ),
  // Issue #355 (QA-33): memory review is a directory tool as well as a
  // palette row and registered route.
  ToolEntry(
    id: 'memory-review',
    label: 'memory review',
    description: 'review queued memory claims with apply or reject',
    group: 'recall',
    icon: Icons.fact_check_outlined,
    route: '/tools/memory-review',
  ),
  ToolEntry(
    id: 'search',
    label: 'search',
    description:
        'global search across sessions, messages, tasks, memories and plans',
    group: 'recall',
    icon: Icons.search,
    route: '/tools/search',
  ),
  ToolEntry(
    id: 'reflection',
    label: 'reflection',
    description: 'proposal queue with apply and skip',
    group: 'recall',
    icon: Icons.self_improvement,
    route: '/tools/reflection',
  ),
  ToolEntry(
    id: 'prompts',
    label: 'prompts',
    description: 'prompt library and detail',
    group: 'work',
    icon: Icons.edit_note,
    route: '/tools/prompts',
  ),
  ToolEntry(
    id: 'calendar',
    label: 'calendar',
    description: 'agenda and create event',
    group: 'work',
    icon: Icons.calendar_today,
    route: '/tools/calendar',
  ),
  ToolEntry(
    id: 'changes',
    label: 'changes',
    description: 'pending changes and change journal',
    group: 'work',
    icon: Icons.compare_arrows,
    route: '/tools/changes',
  ),
  ToolEntry(
    id: 'branches',
    label: 'branches',
    description: 'project branches and checkout',
    group: 'work',
    icon: Icons.account_tree,
    route: '/tools/branches',
  ),
  ToolEntry(
    id: 'skills',
    label: 'skills',
    description: 'skill list and dynamic form',
    group: 'work',
    icon: Icons.auto_awesome,
    route: '/tools/skills',
  ),
  ToolEntry(
    id: 'metrics',
    label: 'metrics',
    description: 'token usage, models, agents and grades',
    group: 'observe',
    icon: Icons.insights,
    route: '/tools/metrics',
  ),
  ToolEntry(
    id: 'voice',
    label: 'voice',
    description: 'local calls, mic capture and live sessions',
    group: 'observe',
    icon: Icons.graphic_eq,
    route: '/tools/voice',
  ),
  ToolEntry(
    id: 'kanban',
    label: 'kanban',
    description: 'work-item board',
    group: 'board',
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

/// Tool panels that have implementations, in menu display order.
///
/// Every entry here renders the shared tool-panel chrome. Full-screen routes
/// that are not /tools/* panels belong in [routeOnlyTools] so this contract
/// stays unchanged.
const Map<String, IconData> knownTools = {
  'memory': Icons.memory,
  // Issue #355 (QA-33): memory review is a tool panel again - it has a
  // registered route (/tools/memory-review), shared ToolPanelShell chrome,
  // and the palette's `v` row navigates to it instead of a raw page push.
  'memory-review': Icons.fact_check_outlined,
  'changes': Icons.compare_arrows,
  'skills': Icons.auto_awesome,
  'reflection': Icons.self_improvement,
  'calendar': Icons.calendar_today,
  'metrics': Icons.insights,
  'prompts': Icons.edit_note,
  'voice': Icons.graphic_eq,
  'settings': Icons.settings,
};

/// Tool names offered by the menu, in display order.
///
/// Pins exactly the tool panels that render the shared back control. Entries
/// that are full-screen routes (rather than tool panels) belong in
/// [routeOnlyTools] so this contract stays unchanged.
List<String> get knownToolNames => knownTools.keys.toList();

/// Menu entries that are distinct routes, not /tools/* panels.
///
/// Kanban is a standalone /kanban board (TUI parity: key `b`) and does not
/// render the shared tool-panel chrome, so it must not be counted as a
/// known tool. It still opens through the same resolver ([openToolFromMenu])
/// as every other entry.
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
