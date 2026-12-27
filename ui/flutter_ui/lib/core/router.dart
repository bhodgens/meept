import 'dart:async' show unawaited;

import 'package:flutter/material.dart';
import 'package:flutter/services.dart' show KeyDownEvent, LogicalKeyboardKey;
import 'package:go_router/go_router.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../features/activity/activity_tab.dart';
import '../features/automations/automation_detail.dart';
import '../features/intake/intake_tab.dart';
import '../features/kanban/kanban_tab.dart';
import '../features/home/gui_shell.dart'
    show GuiShell, GuiSection, guiColumnOpenProvider;
import '../features/voice/voice_page.dart';
import '../features/settings/settings_page.dart';
import '../features/tools/tools_hub.dart';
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
import '../providers/tool_exit_guard.dart';
import '../widgets/tool_panel_shell.dart' show exitToolPanel;
// gRestoredRoute: module-level restore seam (circular import is fine in
// Dart; route_restore.dart re-exports buildRouter from this file).
import '../services/route_restore.dart' show gRestoredRoute;

/// Global GoRouter instance, accessible via [routerProvider] or directly.
///
/// Route map:
///   /              -> section shell, chat
///   /sessions      -> shell, sessions
///   /tasks         -> shell, tasks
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
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.chat),
        );
      },
    ),
    GoRoute(
      path: '/sessions',
      name: 'sessions',
      // Sessions consolidation stage 6 (2026-12-27): this route stays
      // REGISTERED — the path is frozen per GUI-C1 (route_restore.dart and
      // deep links persist it) — but it no longer renders a sessions tab
      // body. It renders the CHAT shell with the session column forced open
      // (proposal Option A semantics: `/sessions` is now an alias of the
      // session home). Landing here via a deep link or a restored
      // last_view payload resolves to the chat section; the rail keeps ONE
      // 'sessions' entry (chat, key 'c'). `GuiSection` no longer carries a
      // `sessions` member.
      pageBuilder: (context, state) {
        return const NoTransitionPage(child: _SessionsRedirectShell());
      },
    ),
    GoRoute(
      path: '/tasks',
      name: 'tasks',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.tasks),
        );
      },
    ),
    GoRoute(
      path: '/plans',
      name: 'plans',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.plans),
        );
      },
    ),
    GoRoute(
      path: '/agents',
      name: 'agents',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.agents),
        );
      },
    ),
    // Overwatch (plan 20261218-overwatch-tab, OW-C3): mission board next to
    // the agents tab. Same shell shape as every other section route.
    GoRoute(
      path: '/overwatch',
      name: 'overwatch',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.overwatch),
        );
      },
    ),
    GoRoute(
      path: '/activity',
      name: 'activity',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: GuiShell(
            section: GuiSection.chat,
            body: ActivityTab(),
            highlightRailSection: false,
            showColumn: false,
            breadcrumbLabel: 'activity',
          ),
        );
      },
    ),
    // Intake status (issue #109 GUI parity; TUI slash: /intake).
    GoRoute(
      path: '/intake',
      name: 'intake',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: GuiShell(
            section: GuiSection.chat,
            body: IntakeTab(),
            highlightRailSection: false,
            showColumn: false,
            breadcrumbLabel: 'intake',
          ),
        );
      },
    ),
    // Kanban board (plan tree kanban-board 05/05; TUI parity: ViewKanban
    // key 'b', internal/tui/kanban_view.go). Same shape as /intake.
    GoRoute(
      path: '/kanban',
      name: 'kanban',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: GuiShell(
            section: GuiSection.chat,
            body: KanbanTab(),
            highlightRailSection: false,
            showColumn: false,
            breadcrumbLabel: 'kanban',
          ),
        );
      },
    ),
    GoRoute(
      path: '/queue',
      name: 'queue',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.queue),
        );
      },
    ),
    GoRoute(
      path: '/automations',
      name: 'automations',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: _LayoutShell(section: GuiSection.automations),
        );
      },
    ),

    // --- Full-screen routes ---
    // Every panel route vetoes a system pop (the browser Back button, the OS
    // back gesture) through the same guard its own controls ask: those exits
    // never reach the panel, so the route is the only place they can be
    // stopped. See guardRouteExit.
    // Settings hub (plan 20261226-settings-tools-command-hub leaf 01): opened
    // as a modal surface OVER the current screen, so the app behind stays
    // visible but greyed out. The route is non-opaque; when it is pushed on
    // top of a section the previous route remains visible under the dimmed
    // barrier. A restored/deep-linked `/settings` has no route beneath it, so
    // the modal wrapper paints the chat shell as its backdrop.
    GoRoute(
      path: '/settings',
      name: 'settings',
      pageBuilder: (context, state) {
        return CustomTransitionPage<void>(
          key: state.pageKey,
          opaque: false,
          transitionDuration: const Duration(milliseconds: 160),
          reverseTransitionDuration: const Duration(milliseconds: 120),
          transitionsBuilder: (context, animation, secondaryAnimation, child) =>
              FadeTransition(opacity: animation, child: child),
          child: const _SettingsModal(),
        );
      },
      onExit: guardRouteExit,
    ),

    // Automation detail (leaf 04/03): full-screen over the shell, like
    // settings. `extra` carries the AutomationJobView from the tapped row
    // (same seam as /tools/search passing a scope via extra).
    GoRoute(
      path: '/automations/detail',
      name: 'automationDetail',
      builder: (context, state) {
        final job = state.extra;
        // extra missing (deep-link/refresh) -> an empty view; the page's
        // own detail fetch fills it against the id.
        return AutomationDetailPage(
          job: job is AutomationJobView
              ? job
              : AutomationJobView(id: '', name: '', schedule: ''),
        );
      },
      onExit: guardRouteExit,
    ),

    // --- Tool sub-routes ---
    // Tools hub (contract C4 / T-1): the grouped tool directory renders
    // INSIDE the rail shell (rail, footer and drawer stay visible) with the
    // selected tool's panel mounted in the right pane, instead of the old
    // flat popup menu. Back/esc return to the remembered origin route.
    GoRoute(
      path: '/tools',
      name: 'toolsHub',
      pageBuilder: (context, state) {
        return const NoTransitionPage(
          child: GuiShell(
            section: GuiSection.chat,
            body: ToolsHub(),
            highlightRailSection: false,
            toolsActive: true,
            showColumn: false,
            breadcrumbLabel: 'tools',
          ),
        );
      },
      onExit: guardRouteExit,
    ),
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
  errorBuilder: (context, state) {
    final palette = CyberpunkColors.active;
    return Scaffold(
      backgroundColor: palette.background,
      body: Center(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(
              '404',
              style: CyberpunkTypography.headlineLarge.copyWith(
                color: palette.error,
              ),
            ),
            const SizedBox(height: 8),
            Text(
              'route not found',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: palette.textMuted,
              ),
            ),
            const SizedBox(height: 16),
            TextButton(
              onPressed: () => context.go('/'),
              child: Text(
                'go home',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.primary,
                ),
              ),
            ),
          ],
        ),
      ),
    );
  },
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

/// Route → shell adapter (GUI-C1).
///
/// Every section route renders the same [GuiShell]; the shell's [GuiSection]
/// comes from the route, so the rail, top bar, footer and body always agree.
/// The seven paths and names are frozen: deep links and `route_restore.dart`
/// persist them.
///
/// The former `gui.layout` fork (`toptabs` / `sidebar`) is gone: one shell
/// serves every section. The preference and its notifier stay alive until
/// leaf 01-04 removes the last consumer.
class _LayoutShell extends ConsumerStatefulWidget {
  final GuiSection section;

  const _LayoutShell({required this.section});

  @override
  ConsumerState<_LayoutShell> createState() => _LayoutShellState();
}

class _LayoutShellState extends ConsumerState<_LayoutShell> {
  @override
  Widget build(BuildContext context) => GuiShell(section: widget.section);
}

/// Modal presentation for `/settings`.
///
/// Draws the dimmed barrier over whatever is behind the route (the previous
/// route when pushed, or the chat shell when `/settings` is the initial
/// deep-linked route) and mounts [SettingsPage] on top. Taps on the barrier
/// are swallowed so the greyed-out background is not interactive; exit goes
/// through the settings panel's back control and esc (and browser back via
/// the route's onExit guard).
///
/// The root [Focus] is the escape backstop: it wraps the whole modal subtree
/// so an Escape press reaches the exit path even when focus sits on the
/// backdrop shell or outside the panel's own Focus node.
class _SettingsModal extends ConsumerStatefulWidget {
  const _SettingsModal();

  @override
  ConsumerState<_SettingsModal> createState() => _SettingsModalState();
}

class _SettingsModalState extends ConsumerState<_SettingsModal> {
  bool _exiting = false;

  Future<void> _exitSettings() async {
    if (_exiting) return;
    _exiting = true;
    try {
      // Share the registry's in-flight request instead of calling the guard
      // directly: a browser pop that is already asking (and showing its
      // discard dialog) must not get a second dialog stacked on top of it.
      final allowed = await ref.read(toolExitGuardProvider).requestExit();
      if (!allowed || !mounted) return;
      exitToolPanel(context, ref);
    } finally {
      _exiting = false;
    }
  }

  @override
  Widget build(BuildContext context) {
    final canPop = Navigator.maybeOf(context)?.canPop() ?? false;
    final palette = CyberpunkColors.active;
    return Focus(
      autofocus: true,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape) {
          unawaited(_exitSettings());
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: Stack(
        fit: StackFit.expand,
        children: [
          if (!canPop)
            const IgnorePointer(
              child: ExcludeSemantics(
                child: ExcludeFocus(
                  child: _LayoutShell(section: GuiSection.chat),
                ),
              ),
            ),
          Positioned.fill(
            child: ModalBarrier(
              color: palette.background.withValues(alpha: 0.68),
              dismissible: false,
              semanticsLabel: 'settings open',
            ),
          ),
          const SettingsPage(),
        ],
      ),
    );
  }
}

/// The `/sessions` redirect body (stage 6, 2026-12-27).
///
/// Exactly the chat shell shape with the session column forced open: the
/// column-open provider is flipped to true on mount (a restored
/// `/sessions` payload means the user asked for the session list, so a
/// collapsed column would defeat the redirect), then the plain chat shell
/// renders. The mount-flip (rather than a permanent override) keeps the
/// user's later collapse/reopen choices live — the same provider the chat
/// shell normally watches.
class _SessionsRedirectShell extends ConsumerStatefulWidget {
  const _SessionsRedirectShell();

  @override
  ConsumerState<_SessionsRedirectShell> createState() =>
      _SessionsRedirectShellState();
}

class _SessionsRedirectShellState
    extends ConsumerState<_SessionsRedirectShell> {
  @override
  void initState() {
    super.initState();
    // Proposal Option A: landing on /sessions forces the column open. Set
    // post-frame so a mid-build provider write never marks this widget
    // dirty during its own first build.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      ref.read(guiColumnOpenProvider.notifier).state = true;
    });
  }

  @override
  Widget build(BuildContext context) =>
      const _LayoutShell(section: GuiSection.chat);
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

  /// Navigate to the automations tab (replace current entry).
  void goAutomations() => go('/automations');

  /// Open one automation's detail page (leaf 04/03): full-screen route,
  /// the job view rides along as `extra` (same seam as goToolSearchScoped).
  void goAutomationDetail(AutomationJobView job) =>
      go('/automations/detail', extra: job);

  /// Open the settings screen on top of the current route so back (esc)
  /// returns to where the user came from.
  void goSettings() => push('/settings');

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
