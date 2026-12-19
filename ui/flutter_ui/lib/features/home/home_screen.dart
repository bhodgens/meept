import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import '../../core/router.dart';
import '../../core/shortcuts.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/command_palette.dart';
import '../../widgets/status_bar.dart';
import '../../widgets/tab_bar.dart';
import '../../providers/providers.dart';
import '../../providers/session_detail.dart';
import '../../providers/status_message_provider.dart';
import '../../providers/tab_activation_provider.dart';
import '../../providers/tool_exit_guard.dart';
import 'tab_content.dart';
import 'tools_dropdown.dart'
    show HamburgerMenu, ToolMenuOutcome, openToolFromMenu;

/// Dialog showing connection details (host, port, cert, uptime, version).
class _ConnectionDetailsDialog extends ConsumerWidget {
  final ConnectionDetails? details;

  const _ConnectionDetailsDialog({required this.details});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final rows = details?.dialogRows ?? [];

    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'connection details',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: SingleChildScrollView(
        child: Column(
          mainAxisSize: MainAxisSize.min,
          crossAxisAlignment: CrossAxisAlignment.start,
          children: rows.map((row) {
            final value = details != null
                ? details!.rowValue(row.label)
                : row.value;
            return Padding(
              padding: const EdgeInsets.symmetric(vertical: 2),
              child: Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: 90,
                    child: Text(
                      '${row.label}:',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.midGray,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ),
                  Expanded(
                    child: GestureDetector(
                      onLongPress: () {
                        Clipboard.setData(ClipboardData(text: value));
                      },
                      child: Text(
                        value,
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.lightGray,
                          fontFamily: 'SourceCodePro',
                        ),
                      ),
                    ),
                  ),
                ],
              ),
            );
          }).toList(),
        ),
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.pop(context),
          child: Text(
            'close',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.orangePrimary,
            ),
          ),
        ),
      ],
    );
  }
}

/// Home tab enum - 7 tabs
enum HomeTab { chat, sessions, plans, tasks, agents, overwatch, queue }

/// Connection status dot - small indicator in toolbar.
/// Tapping opens a popup menu with details, disconnect/reconnect actions.
class _ConnectionDot extends ConsumerWidget {
  const _ConnectionDot();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final connected = ref.watch(connectionStateProvider);
    final isConnecting = ref.watch(isConnectingProvider);
    final statusText = ref.watch(connectionStatusProvider);
    final statusColor = ref.watch(connectionColorProvider);
    final details = ref.watch(connectionDetailsProvider);
    final summary = details?.summary;

    final items = <PopupMenuEntry<String>>[
      if (summary != null)
        PopupMenuItem<String>(
          enabled: false,
          child: Text(
            summary,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.midGray,
            ),
          ),
        ),
      if (summary != null) const PopupMenuDivider(),
      if (connected)
        const PopupMenuItem<String>(value: 'details', child: Text('details')),
      if (connected)
        const PopupMenuItem<String>(
          value: 'disconnect',
          child: Text('disconnect'),
        ),
      if (!connected)
        const PopupMenuItem<String>(
          value: 'reconnect',
          child: Text('reconnect'),
        ),
    ];

    return PopupMenuButton<String>(
      onSelected: (value) {
        if (value == 'details') {
          final details = ref.read(connectionDetailsProvider);
          showDialog(
            context: context,
            builder: (_) => _ConnectionDetailsDialog(details: details),
          );
        } else if (value == 'disconnect') {
          ref.read(websocketProvider).pause();
        } else if (value == 'reconnect') {
          ref.read(websocketProvider).connect();
        }
      },
      itemBuilder: (context) => items,
      child: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            width: 8,
            height: 8,
            decoration: BoxDecoration(
              color: isConnecting
                  ? CyberpunkColors.orangePrimary
                  : connected
                  ? CyberpunkColors.greenSuccess
                  : CyberpunkColors.redAlert,
              shape: BoxShape.circle,
            ),
          ),
          const SizedBox(width: 6),
          Text(
            statusText,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: statusColor == 'green'
                  ? CyberpunkColors.greenSuccess
                  : statusColor == 'orange'
                  ? CyberpunkColors.orangePrimary
                  : CyberpunkColors.redAlert,
              fontFamily: 'SourceCodePro',
              fontSize: 10,
            ),
          ),
        ],
      ),
    );
  }
}

/// Home screen - main app screen with top tab navigation and toolbar
class HomeScreen extends ConsumerStatefulWidget {
  const HomeScreen({super.key});

  @override
  ConsumerState<HomeScreen> createState() => _HomeScreenState();
}

class _HomeScreenState extends ConsumerState<HomeScreen> {
  HomeTab _selectedTab = HomeTab.chat;

  final List<String> _tabLabels = [
    'chat',
    'sessions',
    'plans',
    'tasks',
    'agents',
    'overwatch',
    'queue',
  ];

  /// Route paths corresponding to each tab index.
  static const List<String> _tabRoutes = [
    '/',
    '/sessions',
    '/plans',
    '/tasks',
    '/agents',
    '/overwatch',
    '/queue',
  ];

  bool _initialLoadDone = false;
  late final LeaderKeyController _leaderController;

  @override
  void initState() {
    super.initState();
    _leaderController = LeaderKeyController();
    _leaderController.onTabSelected = _onLeaderTabSelected;
    _leaderController.onNavigate = _onLeaderNavigate;
    _leaderController.onShowHelp = _showHelpDialog;
    _leaderController.onFocusInput = () {
      if (_selectedTab != HomeTab.chat) {
        setState(() => _selectedTab = HomeTab.chat);
      }
      ref.read(focusInputRequestProvider.notifier).state = true;
    };
    _leaderController.onFind = () {
      unawaited(_navigateGuarded(context.goToolSearch));
    };
    _leaderController.onInSessionFind = () {
      if (_selectedTab != HomeTab.chat) {
        setState(() => _selectedTab = HomeTab.chat);
      }
      final session = ref.read(activeSessionProvider);
      final sid = session?.id ?? 'default';
      ref.read(findBarVisibleProvider(sid).notifier).state = true;
    };
    _leaderController.onGlobalSearch = () {
      // Single `f` key shortcut fires only when on the sessions tab.
      if (_selectedTab == HomeTab.sessions) {
        unawaited(_navigateGuarded(context.goToolSearch));
      }
    };
    _leaderController.onBranches = () {
      unawaited(_navigateGuarded(context.goToolBranches));
    };
    _leaderController.onShowCommandPalette = _showCommandPalette;
    _leaderController.onCycleVerbosity = _cycleVerbosity;
    _leaderController.onToggleSteer = _toggleSteerMode;
    _leaderController.onToggleTts = () async {
      await ref.read(ttsProvider.notifier).toggleTts();
      showStatusMessage(
        ref,
        'tts ${ref.read(ttsProvider.notifier).enabled ? 'on' : 'off'}',
      );
    };
    // TUI Ctrl+P opens the fuzzy finder over sessions/tasks; the Flutter
    // equivalent is the search tool panel.
    _leaderController.onFuzzyFinder = () =>
        unawaited(_navigateGuarded(context.goToolSearch));
    // Ctrl+C (TUI parity): stop the current turn when one is active; the
    // GUI has no quit semantics, so an idle press is a no-op.
    _leaderController.onStopCurrentTurn = () {
      final session = ref.read(activeSessionProvider);
      final sid = session?.id;
      if (sid == null) {
        showStatusMessage(ref, 'no active session');
        return;
      }
      final state = ref.read(chatProvider(sid));
      if (!state.isAgentProcessing && !state.isLoading) {
        showStatusMessage(ref, 'nothing to stop');
        return;
      }
      ref
          .read(chatProvider(sid).notifier)
          .sendSteer(sessionId: sid, text: '/stop');
      showStatusMessage(ref, 'stop requested');
    };
    WidgetsBinding.instance.addPostFrameCallback((_) {
      unawaited(_onConnectionChanged(ref.read(connectionStateProvider)));
      // Apply the router-forced initial tab if present.
      final override = TabOverrideScope.of(context);
      if (override != null && override != HomeTab.chat) {
        setState(() => _selectedTab = override);
      }
    });
  }

  @override
  void dispose() {
    _leaderController.dispose();
    super.dispose();
  }

  /// Handle leader key tab selection (and palette picks) by switching the
  /// tab through the guarded path: the tab bar, the shortcut and the palette
  /// all drop an embedded tool panel the same way, so all three ask the open
  /// panel's exit guard first.
  void _onLeaderTabSelected(int index) {
    if (index >= 0 && index < HomeTab.values.length) {
      unawaited(_requestTabSwitch(HomeTab.values[index]));
    }
  }

  /// Handle leader key navigation via go_router, after the open panel's exit
  /// guard allows leaving it.
  void _onLeaderNavigate(String path) {
    unawaited(_navigateGuarded(() => context.go(path)));
  }

  /// Palette 'new session': switch to the sessions tab, then ask that list to
  /// create a session.
  ///
  /// The request is armed only when the switch was allowed. A refused switch
  /// leaves the open panel and its unsaved edits in place, and an armed
  /// request left behind would create a session the next time the list mounts.
  Future<void> _openNewSession() async {
    final allowed = await _requestTabSwitch(HomeTab.sessions);
    if (!allowed) return;
    ref.read(createSessionRequestProvider.notifier).state = true;
  }

  /// Switch to [next], asking the open panel's exit guard first.
  ///
  /// A tab switch replaces the chat tab, and with it any embedded tool panel,
  /// so it drops unsaved edits exactly like leaving the panel does. A refused
  /// switch changes nothing: the tab, the route and the panel's text all stay
  /// where they were, and the answer returned here is what lets a caller keep
  /// its own side effects (arming a session request) back too.
  Future<bool> _requestTabSwitch(HomeTab next) async {
    if (next != _selectedTab) {
      final allowed = await ref.read(toolExitGuardProvider).requestExit();
      if (!allowed) return false;
      if (!mounted) return false;
      setState(() => _selectedTab = next);
      _syncTabRoute(next);
      return true;
    }
    // Re-selecting the active tab keeps its old behaviour: sync the route
    // and refresh the active-project indicator. Nothing is replaced, so
    // nothing needs guarding.
    _syncTabRoute(next);
    return true;
  }

  /// Run [navigate] - a route change that replaces the open tool panel - only
  /// when the open panel's exit guard allows leaving it.
  Future<void> _navigateGuarded(VoidCallback navigate) async {
    final allowed = await ref.read(toolExitGuardProvider).requestExit();
    if (!allowed) return;
    if (!mounted) return;
    navigate();
  }

  /// Point the router at [next]'s route and refresh the active-project
  /// indicator, as every tab switch has always done (TUI parity: a project
  /// change made on the projects panel reaches the status bar without a
  /// reconnect).
  void _syncTabRoute(HomeTab next) {
    context.go(_tabRoutes[next.index]);
    ref.read(currentProjectProvider.notifier).refresh();
  }

  /// Refresh all data providers from the daemon.
  ///
  /// Called on every successful connection (initial connect AND reconnect)
  /// so the UI always reflects current server state without user intervention.
  Future<void> _refreshAllData() async {
    await ref.read(sessionProvider.notifier).loadSessions();
    ref.read(taskProvider.notifier).loadTasks();
    ref.read(agentProvider.notifier).loadAgents();
    // Best-effort refresh of the active-project indicator. The
    // notifier swallows errors and degrades to CurrentProject.empty.
    ref.read(currentProjectProvider.notifier).refresh();
  }

  Future<void> _onConnectionChanged(bool connected) async {
    if (!connected) return;

    // Always refresh data on every (re)connect so the UI reflects
    // current server state without user intervention.
    await _refreshAllData();

    // Auto-select a session if none is active. This guarantees a chat
    // target on first launch and mirrors the TUI's "always have a
    // session" behaviour. Skip when a previous run already selected one
    // (e.g. reconnect after a transient network drop).
    //
    // Prefer reusing an existing empty session over creating a new one so
    // relaunching the UI doesn't accumulate unused "new session" entries.
    if (!_initialLoadDone) {
      _initialLoadDone = true;
      // Aligned restore policy (03-restore-queue-visibility T1):
      // session.auto_resume=false means "start with no session selected" -
      // the user picks one explicitly. Sidebar honors this; top-tabs must
      // too (the divergence F-ORCH-7 called out).
      final autoResume = ref.read(renderingPrefsProvider).autoResume;
      if (!autoResume) return;
      final active = ref.read(activeSessionProvider);
      if (active == null) {
        // Prefer the most recent session WITH history (the one the user
        // actually used); only reuse an empty session or create one when
        // nothing has content. Restore scans the UNFILTERED list
        // (session-origin-views C4) so the default human-origin view
        // filter cannot change which session auto-resume picks.
        final notifier = ref.read(sessionProvider.notifier);
        var session = await notifier.findMostRecentSessionForRestore();
        session ??=
            await notifier.findReusableEmptyForRestore() ??
            await notifier.createSession('new session');
        if (session != null) {
          ref.read(activeSessionProvider.notifier).state = session;
        }
      }
    }
  }

  /// Edit the active session's description via PATCH /sessions/{id}.
  void _showEditDescriptionDialog() {
    final session = ref.read(activeSessionProvider);
    if (session == null) {
      showStatusMessage(ref, 'no active session');
      return;
    }
    final controller = TextEditingController(text: session.description ?? '');
    showDialog(
      context: context,
      builder: (dialogContext) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          'edit description',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        content: TextField(
          controller: controller,
          autofocus: true,
          style: CyberpunkTypography.bodyMedium,
          decoration: InputDecoration(
            hintText: 'session description',
            hintStyle: CyberpunkTypography.bodyMedium.copyWith(
              color: CyberpunkColors.midGray,
            ),
            filled: true,
            fillColor: CyberpunkColors.black,
            border: OutlineInputBorder(
              borderSide: BorderSide(color: CyberpunkColors.orangeDark),
            ),
          ),
          maxLines: 3,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.of(dialogContext).pop(),
            child: const Text('cancel', style: CyberpunkTypography.bodySmall),
          ),
          TextButton(
            onPressed: () async {
              final description = controller.text.trim();
              Navigator.of(dialogContext).pop();
              try {
                await ref
                    .read(sdkClientProvider)
                    .updateSessionDescription(session.id, description);
                ref.invalidate(sessionDetailFamily(session.id));
                showStatusMessage(ref, 'description updated');
              } catch (e) {
                showStatusMessage(ref, 'update failed: $e');
              }
            },
            child: Text(
              'save',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.orangePrimary,
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// Ctrl+S (TUI parity): when the agent is processing, arm/disarm steer
  /// mode for the next message; when idle, jump to the sessions tab —
  /// exactly the dual behaviour of TUI app.go ctrl+s.
  void _toggleSteerMode() {
    final session = ref.read(activeSessionProvider);
    final sid = session?.id;
    if (sid == null) {
      showStatusMessage(ref, 'no active session');
      return;
    }
    final chat = ref.read(chatProvider(sid).notifier);
    final state = ref.read(chatProvider(sid));
    if (state.isAgentProcessing || state.isLoading) {
      final armed = chat.toggleSteerMode();
      showStatusMessage(ref, 'steer mode: ${armed ? 'on' : 'off'}');
    } else {
      _onLeaderTabSelected(HomeTab.sessions.index);
    }
  }

  /// Open the command palette modal. Replaces the former leader-key
  /// two-stage input. Items mirror the TUI modal.go command list.
  void _showCommandPalette() {
    showDialog(
      context: context,
      builder: (_) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          'command palette',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        contentPadding: const EdgeInsets.symmetric(vertical: 8),
        content: SizedBox(
          width: 480,
          child: CommandPalette(
            items: CommandPalette.defaultItems,
            onSelected: (item) {
              Navigator.of(context).pop();
              _handlePaletteSelection(item);
            },
          ),
        ),
      ),
    );
  }

  /// Dispatch a palette selection to the appropriate action. Tab
  /// switches route through [_onLeaderTabSelected] for DRY (it handles
  /// both setState and router sync). The find/projects items reuse the
  /// existing shortcut callbacks.
  void _handlePaletteSelection(CommandPaletteItem item) {
    switch (item.label) {
      case 'chat':
        _onLeaderTabSelected(HomeTab.chat.index);
        break;
      case 'sessions':
        _onLeaderTabSelected(HomeTab.sessions.index);
        break;
      case 'plans':
        _onLeaderTabSelected(HomeTab.plans.index);
        break;
      case 'tasks':
        _onLeaderTabSelected(HomeTab.tasks.index);
        break;
      case 'agents':
        _onLeaderTabSelected(HomeTab.agents.index);
        break;
      case 'overwatch':
        _onLeaderTabSelected(HomeTab.overwatch.index);
        break;
      case 'find…':
        _leaderController.onFind?.call();
        break;
      case 'new session':
        unawaited(_openNewSession());
        break;
      case 'edit description':
        _showEditDescriptionDialog();
        break;
      case 'projects':
        _leaderController.onBranches?.call();
        break;
      case 'activity view':
        // Same push the intake item gets from the default branch
        // (core/router.dart /activity). Named so a missing route cannot
        // fall through as a silent no-op (issue #114).
        context.push('/activity');
        break;
      default:
        // Items carrying a route/page target navigate directly (memory,
        // memory review, users, intake). Unhandled items without a target
        // are ignored.
        if (item.route != null) {
          context.push(item.route!);
        } else if (item.page != null) {
          Navigator.of(
            context,
          ).push(MaterialPageRoute<void>(builder: item.page!));
        }
        break;
    }
  }

  /// Cycle the verbosity level (Ctrl+V, all platforms, TUI parity).
  /// State cycles immediately; persistence is fire-and-forget via
  /// VerbosityNotifier.onPersist → PATCH /api/v1/config/client.
  void _cycleVerbosity() {
    ref.read(verbosityProvider.notifier).cycle();
    final level = ref.read(verbosityProvider);
    showStatusMessage(ref, 'verbosity: ${VerbosityLevel.name(level)}');
  }

  void _showHelpDialog() {
    showDialog(
      context: context,
      builder: (context) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          'keyboard shortcuts',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        content: SingleChildScrollView(
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              _buildHelpRow('cmd+x / ctrl+x', 'command palette'),
              _buildHelpRow('ctrl+v', 'cycle verbosity'),
              _buildHelpRow('cmd+k / ctrl+k', 'focus input (/)'),
              _buildHelpRow('cmd+f / ctrl+f', 'find in session'),
              _buildHelpRow('f', 'global search (sessions tab)'),
              _buildHelpRow('esc', 'close / dismiss / blur'),
              const SizedBox(height: 8),
              Text(
                'ctrl = cmd on mac; ctrl+v matches TUI on all platforms',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: CyberpunkColors.midGray,
                  fontSize: 10,
                ),
              ),
            ],
          ),
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: Text(
              'close',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.orangePrimary,
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildHelpRow(String key, String description) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 3),
      child: Row(
        children: [
          SizedBox(
            width: 100,
            child: Text(
              key,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.orangePrimary,
                fontFamily: 'SourceCodePro',
              ),
            ),
          ),
          Expanded(
            child: Text(
              description,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.lightGray,
              ),
            ),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    ref.listen<bool>(connectionStateProvider, (prev, connected) {
      unawaited(_onConnectionChanged(connected));
    });

    // Child widgets request tab switches via tabActivationProvider.
    // Consume the request either way (a refused switch must not linger and
    // fire again) and route it through the guarded switch, so a child cannot
    // drop an open tool panel silently either.
    ref.listen<HomeTab?>(tabActivationProvider, (prev, next) {
      if (next == null) return;
      ref.read(tabActivationProvider.notifier).state = null;
      unawaited(_requestTabSwitch(next));
    });

    return AppShortcuts(
      controller: _leaderController,
      child: Scaffold(
        backgroundColor: CyberpunkColors.black,
        body: SafeArea(
          child: Column(
            children: [
              // Top tab bar
              OrangeVoidTabBar(
                tabs: _tabLabels,
                selectedIndex: _selectedTab.index,
                onTabSelected: (index) =>
                    unawaited(_requestTabSwitch(HomeTab.values[index])),
              ),
              // Toolbar with hamburger menu (left) + connection indicator (right)
              Container(
                padding: const EdgeInsets.symmetric(
                  horizontal: 16,
                  vertical: 4,
                ),
                color: CyberpunkColors.blackTransparent(0.7),
                child: Row(
                  children: [
                    HamburgerMenu(
                      onToolSelected: (tool) async {
                        final outcome = await openToolFromMenu(
                          context,
                          ref,
                          tool,
                        );
                        // routed: the shared helper already left the panel.
                        // refused: the open panel's exit guard vetoed the
                        // pick, so nothing changes at all.
                        // noRoute: fall back to the embedded chat-tab slot.
                        if (outcome != ToolMenuOutcome.noRoute || !mounted) {
                          return;
                        }
                        ref.read(activeToolProvider.notifier).state = tool;
                        if (_selectedTab != HomeTab.chat) {
                          setState(() => _selectedTab = HomeTab.chat);
                        }
                      },
                    ),
                    const SizedBox(width: 12),
                    const _ConnectionDot(),
                    const Spacer(),
                  ],
                ),
              ),
              Divider(height: 1, color: CyberpunkColors.midGray),
              // Main content area
              Expanded(child: _buildTabContent()),
              // Status bar (TUI parity)
              StatusBar(selectedTabIndex: _selectedTab.index),
            ],
          ),
        ),
      ),
    );
  }

  Widget _buildTabContent() {
    final activeSession = ref.watch(activeSessionProvider);
    return TabContent(selectedTab: _selectedTab, activeSession: activeSession);
  }
}
