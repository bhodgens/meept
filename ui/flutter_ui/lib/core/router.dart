import 'package:flutter/material.dart';
import 'package:go_router/go_router.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../features/activity/activity_tab.dart';
import '../features/intake/intake_tab.dart';
import '../features/kanban/kanban_tab.dart';
import '../features/home/home_screen.dart';
import '../features/home/sidebar_home_screen.dart';
import '../features/voice/voice_page.dart';
import '../features/settings/settings_panel.dart';
import '../features/search/search_panel.dart';
import '../features/projects/branches_panel.dart';
import '../features/skills/skill_panel.dart';
import '../features/memory/memory_panel.dart';
import '../features/reflection/reflection_panel.dart';
import '../features/changes/changes_panel.dart';
import '../features/prompts/prompt_panel.dart';
import '../features/calendar/calendar_panel.dart';
import '../features/metrics/metrics_panel.dart';
import '../models/api_models.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';
import '../providers/preferences_provider.dart';
import '../providers/tool_exit_guard.dart';
// gRestoredRoute: module-level restore seam (circular import is fine in
// Dart; route_restore.dart re-exports buildRouter from this file).
import '../services/route_restore.dart' show gRestoredRoute;

/// Global GoRouter instance, accessible via [routerProvider] or directly.
///
/// Route map:
///   /              -> HomeScreen (chat tab, default)
///   /sessions      -> HomeScreen (sessions tab)
///   /tasks         -> HomeScreen (tasks tab)
///   /settings      -> SettingsPanel (full-screen)
///   /tools/search   -> SearchPanel
///   /tools/branches -> BranchesPanel
///   /tools/skills   -> SkillPanel
///   /tools/memory   -> MemoryPanel
///   /tools/reflection -> ReflectionPanel
///   /tools/changes    -> ChangesPanel
///   /tools/prompts    -> PromptPanel
///   /tools/calendar   -> CalendarPanel
///   /tools/metrics    -> MetricsPanel
/// Root navigator key for the GoRouter. Also the seam
/// AcpPermissionDialogHost pushes/pops its dialog route through (it is
/// mounted in the MaterialApp builder ABOVE the Navigator, so it cannot
/// use its own context for Navigator.of).
final GlobalKey<NavigatorState> rootNavigatorKey = GlobalKey<NavigatorState>(
  debugLabel: 'root',
);

/// Restored-route seam (ui-view-restore leaf 02): the app's startup
/// initialLocation, seeded by main() from the daemon client config before
/// the router is first built. Defined in services/route_restore.dart (C3
/// option A); router.dart imports it so the seam stays module-level.
final GoRouter router = buildRouter();

/// Builds the app router.
///
/// [initialLocation] wins when given; the default reads the module-level
/// [gRestoredRoute] (seeded by main() after the restore fetch), falling
/// back to '/'. Exposed on this module because the gate tests pin it here.
GoRouter buildRouter({String? initialLocation}) {
  final location = initialLocation ?? gRestoredRoute;
  if (location != null && location.isNotEmpty && location.startsWith('/')) {
    return _buildRouter(initialLocation: location);
  }
  return _buildRouter(initialLocation: '/');
}

GoRouter _buildRouter({required String initialLocation}) => GoRouter(
  navigatorKey: rootNavigatorKey,
  initialLocation: initialLocation,
  debugLogDiagnostics: true,
  routes: [
    // --- Top-level tab routes ---
    // HomeScreen is the shell; it reads the current route to pick the tab.
    GoRoute(
      path: '/',
      name: 'chat',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _LayoutShell(tab: HomeTab.chat));
      },
    ),
    GoRoute(
      path: '/sessions',
      name: 'sessions',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(tab: HomeTab.sessions),
        );
      },
    ),
    GoRoute(
      path: '/tasks',
      name: 'tasks',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _LayoutShell(tab: HomeTab.tasks));
      },
    ),
    GoRoute(
      path: '/plans',
      name: 'plans',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _LayoutShell(tab: HomeTab.plans));
      },
    ),
    GoRoute(
      path: '/agents',
      name: 'agents',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _LayoutShell(tab: HomeTab.agents));
      },
    ),
    // Overwatch (plan 20261218-overwatch-tab, OW-C3): mission board next to
    // the agents tab. Same shell shape as the other HomeTab routes.
    GoRoute(
      path: '/overwatch',
      name: 'overwatch',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(tab: HomeTab.overwatch),
        );
      },
    ),
    GoRoute(
      path: '/activity',
      name: 'activity',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: ActivityTab());
      },
    ),
    // Intake status (issue #109 GUI parity; TUI slash: /intake).
    GoRoute(
      path: '/intake',
      name: 'intake',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: IntakeTab());
      },
    ),
    // Kanban board (plan tree kanban-board 05/05; TUI parity: ViewKanban
    // key 'b', internal/tui/kanban_view.go). Same shape as /intake.
    GoRoute(
      path: '/kanban',
      name: 'kanban',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: KanbanTab());
      },
    ),
    GoRoute(
      path: '/queue',
      name: 'queue',
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _LayoutShell(tab: HomeTab.queue));
      },
    ),

    // --- Full-screen routes ---
    // Every panel route vetoes a system pop (the browser Back button, the OS
    // back gesture) through the same guard its own controls ask: those exits
    // never reach the panel, so the route is the only place they can be
    // stopped. See guardRouteExit.
    GoRoute(
      path: '/settings',
      name: 'settings',
      builder: (context, state) {
        return const SettingsPanel();
      },
      onExit: guardRouteExit,
    ),

    // --- Tool sub-routes ---
    GoRoute(
      path: '/tools/search',
      name: 'toolsSearch',
      builder: (context, state) {
        // Optional scope passed via `extra` (e.g. SearchScope.sessions from
        // the sessions tree) pre-filters the existing SearchPanel.
        final scope = state.extra;
        return SearchPanel(
          initialScope: scope is SearchScope ? scope : SearchScope.all,
        );
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/branches',
      name: 'toolsBranches',
      builder: (context, state) {
        return const BranchesPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/skills',
      name: 'toolsSkills',
      builder: (context, state) {
        return const SkillPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/memory',
      name: 'toolsMemory',
      builder: (context, state) {
        return const MemoryPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/reflection',
      name: 'toolsReflection',
      builder: (context, state) {
        return const ReflectionPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/changes',
      name: 'toolsChanges',
      builder: (context, state) {
        return const ChangesPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/prompts',
      name: 'toolsPrompts',
      builder: (context, state) {
        return const PromptPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/calendar',
      name: 'toolsCalendar',
      builder: (context, state) {
        return const CalendarPanel();
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/metrics',
      name: 'toolsMetrics',
      builder: (context, state) {
        return const MetricsPanel();
      },
      onExit: guardRouteExit,
    ),

    // Voice page (voice-local-leg leaf 13b): the GUI half of push-to-talk
    // parity, driving the same voice.local.* RPC plane as the TUI/CLI
    // through the daemon's bus/call bridge.
    GoRoute(
      path: '/tools/voice',
      name: 'toolsVoice',
      builder: (context, state) {
        return const VoicePage();
      },
      onExit: guardRouteExit,
    ),
  ],

  // Gentle error page instead of a redirect.
  errorBuilder: (context, state) => Scaffold(
    backgroundColor: CyberpunkColors.black,
    body: Center(
      child: Column(
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            '404',
            style: CyberpunkTypography.headlineLarge.copyWith(
              color: CyberpunkColors.redAlert,
            ),
          ),
          const SizedBox(height: 8),
          Text(
            'route not found',
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.midGray,
            ),
          ),
          const SizedBox(height: 16),
          TextButton(
            onPressed: () => context.go('/'),
            child: Text(
              'go home',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.orangePrimary,
              ),
            ),
          ),
        ],
      ),
    ),
  ),
);

/// A Riverpod provider that exposes the [GoRouter] instance.
///
/// Widgets can call `ref.read(routerProvider)` if they need access
/// to the router outside of the widget tree (e.g. in shortcut
/// callbacks that don't have a BuildContext).
final routerProvider = Provider<GoRouter>((ref) => router);

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

/// Wraps [HomeScreen] with a forced initial tab determined by the route.
///
/// This is a lightweight adapter — HomeScreen still owns tab state
/// internally, but it will call `setState` to the provided [initialTab]
/// during the first build frame.

/// Layout shell that chooses between HomeScreen and SidebarHomeScreen
/// based on the gui.layout configuration option.
///
/// Default: "toptabs" -> HomeScreen (traditional top tab bar)
/// Alternative: "sidebar" -> SidebarHomeScreen (left sidebar navigation)
class _LayoutShell extends ConsumerStatefulWidget {
  final HomeTab tab;

  const _LayoutShell({required this.tab});

  @override
  ConsumerState<_LayoutShell> createState() => _LayoutShellState();
}

class _LayoutShellState extends ConsumerState<_LayoutShell> {
  @override
  Widget build(BuildContext context) {
    // Watch the layout preference so the shell rebuilds on change.
    // ref.watch must be used here (not ref.listen in initState) because
    // Riverpod only allows ref.listen inside build.
    final layout = ref.watch(guiLayoutProvider);

    if (layout == 'sidebar') {
      // Sidebar layout only uses the chat tab - other tabs accessed via overlay
      return const SidebarHomeScreen();
    }

    // Default toptabs layout
    return _HomeShell(initialTab: widget.tab);
  }
}

class _HomeShell extends StatefulWidget {
  final HomeTab initialTab;

  const _HomeShell({required this.initialTab});

  @override
  State<_HomeShell> createState() => _HomeShellState();
}

class _HomeShellState extends State<_HomeShell> {
  late HomeTab _selectedTab;

  @override
  void initState() {
    super.initState();
    _selectedTab = widget.initialTab;
  }

  @override
  void didUpdateWidget(covariant _HomeShell oldWidget) {
    super.didUpdateWidget(oldWidget);
    if (oldWidget.initialTab != widget.initialTab) {
      _selectedTab = widget.initialTab;
    }
  }

  @override
  Widget build(BuildContext context) {
    // Delegate to HomeScreen — the router has already picked the tab.
    // HomeScreen itself still handles the tab bar UI; this wrapper
    // ensures the correct tab is pre-selected on route entry.
    return TabOverrideScope(
      initialTab: _selectedTab,
      child: const HomeScreen(),
    );
  }
}

/// InheritedWidget that lets HomeScreen (or any descendant) read the
/// router-forced initial tab without requiring HomeScreen to know
/// about go_router.
class TabOverrideScope extends InheritedWidget {
  final HomeTab initialTab;

  const TabOverrideScope({
    super.key,
    required this.initialTab,
    required super.child,
  });

  static HomeTab? of(BuildContext context) {
    final scope = context
        .dependOnInheritedWidgetOfExactType<TabOverrideScope>();
    return scope?.initialTab;
  }

  @override
  bool updateShouldNotify(covariant TabOverrideScope oldWidget) =>
      oldWidget.initialTab != initialTab;
}

// ---------------------------------------------------------------------------
// Navigation helper extensions
// ---------------------------------------------------------------------------

/// Convenience extensions on [BuildContext] for go_router navigation.
///
/// These keep call sites readable and centralize route paths so they
/// don't need to be hard-coded throughout the widget tree.
extension AppRouterExtension on BuildContext {
  /// Navigate to the chat tab (replace current entry).
  void goChat() => go('/');

  /// Navigate to the sessions tab (replace current entry).
  void goSessions() => go('/sessions');

  /// Navigate to the tasks tab (replace current entry).
  void goTasks() => go('/tasks');

  /// Navigate to the plans tab (replace current entry).
  void goPlans() => go('/plans');

  /// Navigate to the agents tab (replace current entry).
  void goAgents() => go('/agents');

  /// Navigate to the overwatch tab (replace current entry).
  void goOverwatch() => go('/overwatch');

  /// Navigate to the queue tab (replace current entry).
  void goQueue() => go('/queue');

  /// Navigate to the settings screen (replace current entry).
  void goSettings() => go('/settings');

  /// Navigate to the search tool panel (replace current entry).
  void goToolSearch() => go('/tools/search');

  /// Navigate to search pre-filtered to [scope] (e.g. from the sessions tree).
  void goToolSearchScoped(SearchScope scope) =>
      go('/tools/search', extra: scope);

  /// Navigate to the branches tool panel (replace current entry).
  void goToolBranches() => go('/tools/branches');

  /// Navigate to the skills tool panel (replace current entry).
  void goToolSkills() => go('/tools/skills');

  /// Navigate to the memory tool panel (replace current entry).
  void goToolMemory() => go('/tools/memory');

  /// Navigate to the reflection tool panel (replace current entry).
  void goToolReflection() => go('/tools/reflection');

  /// Navigate to the changes-review tool panel (replace current entry).
  void goToolChanges() => go('/tools/changes');

  /// Navigate to the prompt-editor tool panel (replace current entry).
  void goToolPrompts() => go('/tools/prompts');

  /// Navigate to the calendar tool panel (replace current entry).
  void goToolCalendar() => go('/tools/calendar');

  /// Navigate to the metrics tool panel (replace current entry).
  void goToolMetrics() => go('/tools/metrics');

  /// Navigate to the voice tool panel (replace current entry).
  void goToolVoice() => go('/tools/voice');
}
