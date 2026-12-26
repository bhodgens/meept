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

/// Tool panels that have implementations, in menu display order.
///
/// Every entry here renders the shared tool-panel chrome. Full-screen routes
/// that are not /tools/* panels belong in [routeOnlyTools] so this contract
/// stays unchanged.
const Map<String, IconData> knownTools = {
  'memory': Icons.memory,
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
  context.go(path);
  return ToolMenuOutcome.routed;
}
