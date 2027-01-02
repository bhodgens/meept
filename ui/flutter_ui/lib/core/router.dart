import 'dart:async' show unawaited;

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart' show KeyDownEvent, LogicalKeyboardKey;
import 'package:go_router/go_router.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../features/activity/activity_tab.dart';
import '../features/automations/automation_detail.dart';
import '../features/intake/intake_tab.dart';
import '../features/kanban/kanban_tab.dart';
import '../features/home/gui_shell.dart'
    show
        GuiShell,
        GuiSection,
        guiColumnOpenProvider,
        guiDrawerOpenProvider,
        guiDrawerTabProvider;
import '../features/home/widgets/context_drawer.dart' show ContextTab;
import '../features/ios/ios_shell.dart';
import '../features/ios/ios_panel_shell.dart';
import '../features/voice/voice_page.dart';
import '../features/settings/settings_page.dart';
import '../features/settings/users_panel.dart';
import '../features/tools/tools_hub.dart';
import '../features/search/search_panel.dart';
import '../features/skills/skill_panel.dart';
import '../features/memory/memory_panel.dart';
import '../features/reflection/reflection_panel.dart';
import '../features/prompts/prompt_panel.dart';
import '../features/calendar/calendar_panel.dart';
import '../features/metrics/metrics_panel.dart';
import '../models/api_models.dart';
import '../providers/providers.dart'
    show
        activeSessionProvider,
        connectionStateProvider,
        isConnectingProvider,
        sdkClientProvider,
        websocketProvider;
import '../services/sdk_client.dart';
import '../services/websocket_service.dart';
import '../theme/colors.dart';
import '../theme/palette_app.dart' show PaletteLiveHost, palettePage;
import '../theme/typography.dart';
import '../providers/tool_exit_guard.dart';
import '../widgets/tool_panel_shell.dart' show ToolPanelShell, exitToolPanel;
// gRestoredRoute: module-level restore seam (circular import is fine in
// Dart; route_restore.dart re-exports buildRouter from this file).
import '../services/route_restore.dart' show gRestoredRoute;
import 'platform/platform_target.dart';

/// Global GoRouter instance, accessible via [routerProvider] or directly.
///
/// Route map:
///   /              -> section shell, chat
///   /sessions      -> shell, chat shell with session column forced open
///   /tasks         -> shell, tasks
///   /settings      -> SettingsPage (modal over the shell)
///   /tools/search   -> SearchPanel
///   /tools/branches -> REDIRECT to /?drawer=branches (sessions drawer tab)
///   /tools/skills   -> SkillPanel
///   /tools/memory   -> MemoryPanel
///   /tools/memory-review -> REDIRECT to /overwatch (attention queue)
///   /tools/users      -> UsersPanel
///   /tools/reflection -> ReflectionPanel
///   /tools/changes    -> REDIRECT to /?drawer=changes (sessions drawer tab)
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

/// Redirect target for a retired tools-directory route whose new home is a
/// sessions drawer tab: the chat section with `?drawer=<tab>`.
///
/// The drawer only exists on the chat section (owner ruling 2026-12-28), so
/// "the branches surface" and "the changes review surface" are `/` plus an
/// open drawer on that tab. Keeping the tab in the query string makes the
/// redirect visible and deep-linkable instead of a silent page swap.
String kDrawerRedirectPath(String tab) => '/?drawer=$tab';

/// The drawer tab named by a `?drawer=<name>` query parameter, or null when
/// the parameter is absent/unknown (the shell then keeps its remembered tab).
ContextTab? drawerTabForName(String? name) {
  if (name == null || name.isEmpty) return null;
  for (final tab in ContextTab.values) {
    if (tab.name == name) return tab;
  }
  return null;
}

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

/// Every route's content root: rebuilt when the palette variant changes.
///
/// A palette swap cannot reach route pages on its own — the router's
/// `GlobalKey<NavigatorState>` makes the framework re-parent the existing
/// Navigator element (and the pages it already built) instead of re-inflating
/// it, so a page's `build()` never re-runs and its `CyberpunkColors.*` reads
/// stay on the old palette. [PaletteLiveHost] replaces the page subtree on a
/// variant change, which repaints every descendant, `const` included.
Widget _live(Widget child) => PaletteLiveHost(child: child);

/// C3: non-rail route body on iOS mounts inside the iOS panel chrome
/// ([IosPanelShell]: compact rail + `ios-panel-back` affordance), never the
/// desktop shell. Desktop returns the existing wrapped [child] unchanged.
Widget _iosPanelOrDesktop(String title, Widget child) {
  if (isIosPlatform) {
    return _SettingsSemanticsShield(
      child: IosPanelShell(title: title, child: child),
    );
  }
  return _SettingsSemanticsShield(child: child);
}

/// C3: the GuiShell-hosted routes (/tools, /activity, /intake, /kanban). On
/// desktop the exact [GuiShell] construction is preserved; on iOS the same
/// body mounts in the iOS panel chrome instead.
Widget _shellOrIosPanel({
  required Widget body,
  required String title,
  bool toolsActive = false,
}) {
  if (isIosPlatform) {
    return _SettingsSemanticsShield(
      child: IosPanelShell(title: title, child: body),
    );
  }
  return _SettingsSemanticsShield(
    child: GuiShell(
      section: GuiSection.chat,
      body: body,
      highlightRailSection: false,
      toolsActive: toolsActive,
      showColumn: false,
      breadcrumbLabel: title,
    ),
  );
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
        return palettePage(
          child: _LayoutShell(
            section: GuiSection.chat,
            // `/tools/branches` and `/tools/changes` redirect here with
            // `?drawer=<tab>`; an unknown name is ignored (no drawer tab).
            drawerTab: drawerTabForName(state.uri.queryParameters['drawer']),
          ),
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
        return palettePage(child: const _SessionsRedirectShell());
      },
    ),
    GoRoute(
      path: '/tasks',
      name: 'tasks',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.tasks),
        );
      },
    ),
    GoRoute(
      path: '/plans',
      name: 'plans',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.plans),
        );
      },
    ),
    GoRoute(
      path: '/agents',
      name: 'agents',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.agents),
        );
      },
    ),
    // Overwatch (plan 20261218-overwatch-tab, OW-C3): mission board next to
    // the agents tab. Same shell shape as every other section route.
    GoRoute(
      path: '/overwatch',
      name: 'overwatch',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.overwatch),
        );
      },
    ),
    GoRoute(
      path: '/activity',
      name: 'activity',
      pageBuilder: (context, state) {
        return palettePage(
          child: _shellOrIosPanel(title: 'activity', body: const ActivityTab()),
        );
      },
    ),
    // Intake status (issue #109 GUI parity; TUI slash: /intake).
    GoRoute(
      path: '/intake',
      name: 'intake',
      pageBuilder: (context, state) {
        return palettePage(
          // Palette-repaint law: IntakeTab reads CyberpunkColors.*, so a const
          // instance would freeze its colours.
          // ignore: prefer_const_constructors
          child: _shellOrIosPanel(title: 'intake', body: IntakeTab()),
        );
      },
    ),
    // Kanban board (plan tree kanban-board 05/05; TUI parity: ViewKanban
    // key 'b', internal/tui/kanban_view.go). Same shape as /intake.
    GoRoute(
      path: '/kanban',
      name: 'kanban',
      pageBuilder: (context, state) {
        return palettePage(
          child: _shellOrIosPanel(title: 'kanban', body: const KanbanTab()),
        );
      },
    ),
    GoRoute(
      path: '/queue',
      name: 'queue',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.queue),
        );
      },
    ),
    GoRoute(
      path: '/automations',
      name: 'automations',
      pageBuilder: (context, state) {
        return palettePage(
          child: const _LayoutShell(section: GuiSection.automations),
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
          // Page content root: rebuilt when the palette variant changes.
          child: const PaletteLiveHost(child: _SettingsModal()),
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
        return _live(
          _iosPanelOrDesktop(
            'automation detail',
            AutomationDetailPage(
              job: job is AutomationJobView
                  ? job
                  : AutomationJobView(id: '', name: '', schedule: ''),
            ),
          ),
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
        return palettePage(
          child: _shellOrIosPanel(
            title: 'tools',
            body: const ToolsHub(),
            toolsActive: true,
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
        return _live(
          _iosPanelOrDesktop(
            'search',
            SearchPanel(
              initialScope: scope is SearchScope ? scope : SearchScope.all,
            ),
          ),
        );
      },
      onExit: guardRouteExit,
    ),
    // RETIRED 2026-12-30 (duplicate-surface retirement): this route used to
    // mount BranchesPanel. The branches surface is the sessions drawer's
    // `branches` tab (`ContextTab.branches`, drawer_branches_tab.dart), so the
    // path stays registered (deep links, route_restore, docs and the palette
    // still name it) but REDIRECTS there instead of rendering a second copy.
    GoRoute(
      path: '/tools/branches',
      name: 'toolsBranches',
      redirect: (context, state) => kDrawerRedirectPath('branches'),
    ),
    GoRoute(
      path: '/tools/skills',
      name: 'toolsSkills',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('skills', const SkillPanel()));
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/memory',
      name: 'toolsMemory',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('memory', const MemoryPanel()));
      },
      onExit: guardRouteExit,
    ),
    // Memory review (issue #355 / QA-33) had a registered route and shared
    // tool-panel chrome. RETIRED 2026-12-30: the queue is the overwatch
    // attention surface (attention_pane.dart, which carries the memory claims
    // and reflection proposals), so the legacy path stays registered and
    // REDIRECTS to `/overwatch` rather than duplicating that surface.
    GoRoute(
      path: '/tools/memory-review',
      name: 'toolsMemoryReview',
      redirect: (context, state) => '/overwatch',
    ),
    // Users awareness panel (issue #352 / QA-26): the palette's `users` page
    // entry now routes here, wrapped in the shared panel shell with back/esc.
    GoRoute(
      path: '/tools/users',
      name: 'toolsUsers',
      builder: (context, state) {
        // Palette-repaint law: _UsersToolPanel reads CyberpunkColors.*, so a
        // const instance would freeze its colours.
        // ignore: prefer_const_constructors
        return _live(_iosPanelOrDesktop('users', _UsersToolPanel()));
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/reflection',
      name: 'toolsReflection',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('reflection', const ReflectionPanel()));
      },
      onExit: guardRouteExit,
    ),
    // RETIRED 2026-12-30: `/tools/changes` used to mount ChangesPanel. The
    // rebuilt changes review surface is the sessions drawer's `changes` tab
    // (`_ChangesBody`, context_drawer.dart), so this path REDIRECTS there.
    GoRoute(
      path: '/tools/changes',
      name: 'toolsChanges',
      redirect: (context, state) => kDrawerRedirectPath('changes'),
    ),
    GoRoute(
      path: '/tools/prompts',
      name: 'toolsPrompts',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('prompts', const PromptPanel()));
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/calendar',
      name: 'toolsCalendar',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('calendar', const CalendarPanel()));
      },
      onExit: guardRouteExit,
    ),
    GoRoute(
      path: '/tools/metrics',
      name: 'toolsMetrics',
      builder: (context, state) {
        return _live(_iosPanelOrDesktop('metrics', const MetricsPanel()));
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
        return _live(_iosPanelOrDesktop('voice', const VoicePage()));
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

/// Whether any `/settings` modal route is currently mounted over the app.
///
/// Issue #351 (QA-24): the settings route is non-opaque (the previous route
/// stays visible under the greyed scrim), and Flutter's `BlockSemantics` only
/// blocks earlier semantics inside the same semantic boundary — each route is
/// its own `Semantics(scopesRoute: true)` boundary, so a barrier inside the
/// modal cannot hide the route beneath it. Every non-settings route therefore
/// wraps its page in [_SettingsSemanticsShield]; while this notifier is true
/// the previous route's semantics are excluded, so a screen reader sees only
/// the settings surface.
final ValueNotifier<bool> _settingsModalCovering = ValueNotifier<bool>(false);

/// Number of mounted settings modals (normally 0 or 1). Tracked separately so
/// the notifier only flips off when the last modal is gone.
int _settingsModalCoveringCount = 0;

/// Drops its child's semantics while the settings modal covers it.
class _SettingsSemanticsShield extends StatelessWidget {
  const _SettingsSemanticsShield({required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return ValueListenableBuilder<bool>(
      valueListenable: _settingsModalCovering,
      builder: (context, covered, child) =>
          ExcludeSemantics(excluding: covered, child: child!),
      child: child,
    );
  }
}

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

  /// Drawer tab a redirecting route (`?drawer=<tab>`) opens on mount.
  final ContextTab? drawerTab;

  const _LayoutShell({required this.section, this.drawerTab});

  @override
  ConsumerState<_LayoutShell> createState() => _LayoutShellState();
}

class _LayoutShellState extends ConsumerState<_LayoutShell> {
  @override
  Widget build(BuildContext context) {
    if (isIosPlatform) {
      return _SettingsSemanticsShield(child: IosShell(section: widget.section));
    }
    return _SettingsSemanticsShield(
      child: GuiShell(
        section: widget.section,
        initialDrawerTab: widget.drawerTab,
      ),
    );
  }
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

  @override
  void initState() {
    super.initState();
    // Flip the semantics shield on after the first frame (modifying a
    // listener during build would mark routes dirty while the tree builds).
    // The flag stays true for the modal's whole lifetime, including while an
    // unsaved-edits discard dialog is pending.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _settingsModalCoveringCount++;
      _settingsModalCovering.value = true;
    });
  }

  @override
  void dispose() {
    // Release the shield on the next frame so the previous route's semantics
    // come back without mutating listeners during the unmount phase.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      _settingsModalCoveringCount = _settingsModalCoveringCount > 0
          ? _settingsModalCoveringCount - 1
          : 0;
      _settingsModalCovering.value = _settingsModalCoveringCount > 0;
    });
    super.dispose();
  }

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
                child: ExcludeFocus(child: _SettingsBackdrop()),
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

/// Static-liveness backdrop for a deep-linked `/settings` route.
///
/// Issue #351 (QA-25): the fallback paints the chat shell behind the modal so
/// a deep link still opens over a greyed app. Mounting a live [GuiShell]
/// straight into the app scope left its Riverpod listeners (connection,
/// refresh, auto-resume) alive behind the modal. This widget keeps the same
/// shell visual (existing tests and layout depend on it) but mounts it under
/// its own independent [ProviderContainer] whose daemon seams are inert and
/// whose connection state is frozen disconnected:
///   - a dead [WebSocketService] (never connects, never emits),
///   - an offline-backed [SdkApiClient] (every list/read returns empty),
///   - `connectionStateProvider` / `isConnectingProvider` frozen false, so the
///     shell's `_onConnected` refresh + auto-resume listener never fires,
///   - `activeSessionProvider` frozen null, so no session-scoped fetch runs.
///
/// The container has NO parent, so nothing in the backdrop can read or write
/// the app's providers; it is disposed with the modal.
///
/// Tradeoff (documented per the issue): the listener registrations still
/// exist inside the inert scope, but they can never observe a live connection
/// or reach the daemon. Replacing GuiShell with a hand-rolled static mock would
/// duplicate all shell chrome and break the deep-link fallback UI, so this
/// inert-scope option was chosen. Input, semantics and focus remain disabled by
/// the IgnorePointer/ExcludeSemantics/ExcludeFocus wrappers above.
class _SettingsBackdrop extends StatefulWidget {
  const _SettingsBackdrop();

  @override
  State<_SettingsBackdrop> createState() => _SettingsBackdropState();
}

class _SettingsBackdropState extends State<_SettingsBackdrop> {
  late final ProviderContainer _container;

  @override
  void initState() {
    super.initState();
    _container = ProviderContainer(
      overrides: [
        websocketProvider.overrideWith((ref) {
          final ws = _InertBackdropWebSocket();
          ref.onDispose(ws.disconnect);
          return ws;
        }),
        sdkClientProvider.overrideWith((ref) {
          final client = _InertBackdropSdkClient();
          ref.onDispose(client.dispose);
          return client;
        }),
        connectionStateProvider.overrideWith((ref) => false),
        isConnectingProvider.overrideWith((ref) => false),
        activeSessionProvider.overrideWith((ref) => null),
      ],
    );
  }

  @override
  void dispose() {
    _container.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    return UncontrolledProviderScope(
      container: _container,
      child: const _LayoutShell(section: GuiSection.chat),
    );
  }
}

/// WebSocket stand-in for the inert settings backdrop: no socket, no retry
/// loop, no stream events.
class _InertBackdropWebSocket extends WebSocketService {
  _InertBackdropWebSocket() : super(host: 'localhost', port: 65530);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}

  @override
  bool get isConnected => false;
}

/// Offline SDK stand-in for the inert settings backdrop. The few reads the
/// chat shell chrome can issue resolve empty locally; anything else falls
/// through to the base client pointed at a closed port (no daemon contact).
class _InertBackdropSdkClient extends SdkApiClient {
  _InertBackdropSdkClient() : super(host: 'localhost', port: 65530);

  @override
  Future<Map<String, dynamic>> getDefaultModel() async => {'model': ''};

  @override
  Future<Map<String, dynamic>> getAcpAgents() async => {};

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => const [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async => {'auto_claims': const [], 'total': 0};

  @override
  Future<Map<String, Map<String, String>>> listUserThemes() async =>
      const <String, Map<String, String>>{};

  @override
  Future<void> saveUserTheme({
    required String name,
    required Map<String, String> roles,
  }) async {}
}

/// Users awareness panel mounted behind the shared tool-panel chrome
/// (issue #352): a registered `/tools/users` destination so the palette's
/// `users` entry has a back control and a route the browser/OS back can pop.
class _UsersToolPanel extends StatelessWidget {
  const _UsersToolPanel();

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Scaffold(
      backgroundColor: palette.background,
      body: const ToolPanelShell(
        title: 'users',
        icon: Icons.people_alt_outlined,
        child: SingleChildScrollView(child: UsersPanel()),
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

  /// Navigate to the branches drawer tab on the chat section.
  ///
  /// Sets the drawer providers directly instead of relying on the
  /// `/tools/branches` redirect: once the location was `/?drawer=branches`
  /// go_router short-circuits an identical redirect match, so a collapsed or
  /// re-tabbed drawer could never be re-opened from the palette (C-13).
  /// `go('/')` also clears the sticky query.
  void goToolBranches() => _openDrawerTab(ContextTab.branches);

  /// Navigate to the skills tool panel (replace current entry).
  void goToolSkills() => go('/tools/skills');

  /// Navigate to the memory tool panel (replace current entry).
  void goToolMemory() => go('/tools/memory');

  /// Navigate to the reflection tool panel (replace current entry).
  void goToolReflection() => go('/tools/reflection');

  /// Navigate to the changes-review drawer tab on the chat section.
  ///
  /// Same direct-provider seam as [goToolBranches] (C-13): a sticky
  /// `?drawer=changes` location must not make the navigation a no-op.
  void goToolChanges() => _openDrawerTab(ContextTab.changes);

  /// Navigate to the prompt-editor tool panel (replace current entry).
  void goToolPrompts() => go('/tools/prompts');

  /// Navigate to the calendar tool panel (replace current entry).
  void goToolCalendar() => go('/tools/calendar');

  /// Navigate to the metrics tool panel (replace current entry).
  void goToolMetrics() => go('/tools/metrics');

  /// Open the chat section with the sessions drawer on [tab], clearing any
  /// sticky `?drawer=` query from the location.
  void _openDrawerTab(ContextTab tab) {
    final container = ProviderScope.containerOf(this, listen: false);
    container.read(guiDrawerTabProvider.notifier).state = tab;
    container.read(guiDrawerOpenProvider.notifier).state = true;
    go('/');
  }

  /// Navigate to the voice tool panel (replace current entry).
  void goToolVoice() => go('/tools/voice');
}
