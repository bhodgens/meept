import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';
import 'package:timeago/timeago.dart' as timeago;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../dialogs/rename_session_dialog.dart' show showRenameSessionDialog;
import '../../core/router.dart';
import '../../models/api_models.dart';
import '../../providers/providers.dart';
import '../../providers/session_project_provider.dart';
import '../../providers/status_message_provider.dart';
import '../../providers/tool_exit_guard.dart';
import '../../services/session_notifier.dart'
    show SessionState, originFilterModes;
import '../../widgets/loading.dart' show TransientStatusLine;
import 'session_tree.dart';

/// Sessions list widget - displays all sessions with selection
class SessionsList extends ConsumerStatefulWidget {
  const SessionsList({super.key});

  @override
  ConsumerState<SessionsList> createState() => _SessionsListState();
}

class _SessionsListState extends ConsumerState<SessionsList> {
  /// Cursor into [_visibleRows] — the bucket-ordered list of rows the
  /// render actually shows (headers + children of expanded buckets +
  /// show-more tiles).
  int _selectedIndex = 0;
  final FocusNode _focusNode = FocusNode();

  /// Latch so a double-tap / palette-arm / button press racing the async
  /// create cannot fire two POSTs (each create also triggers a background
  /// list reconciliation — two creates are two GETs against the limiter).
  bool _creating = false;

  /// Buckets the user collapsed. ExpansionTile keeps its own expansion
  /// state; onExpansionChanged mirrors it here so keyboard navigation
  /// indexes the SAME visible-row order the render uses (M14 — the old
  /// flat-list indexing could activate a session hidden in a collapsed
  /// bucket). Mirrors the TUI's collapsed map: collapsed children are
  /// unreachable by arrows/enter.
  ///
  /// Keys are namespace-safe collapse keys (C4: 'proj:'/'emp:'/'ag:'
  /// prefixes) so a bucket name cannot collide across group modes.
  final Set<String> _collapsedBuckets = {};

  /// Per-bucket visible row count (namespaced key -> shown). Default is
  /// the C4 cap ([bucketRowCap]); each show-more press adds
  /// [bucketShowMoreStep] without a refetch.
  final Map<String, int> _bucketShown = {};

  /// Per-bucket ExpansionTile controllers so a keyboard enter on a header
  /// drives the SAME widget the mouse toggles (one source of truth).
  final Map<String, ExpansibleController> _bucketControllers = {};

  ExpansibleController _bucketController(String collapseKey) =>
      _bucketControllers.putIfAbsent(collapseKey, ExpansibleController.new);

  int _shownFor(String groupMode, String bucket) =>
      _bucketShown[collapseKey(groupMode, bucket)] ?? bucketRowCap;

  void _showMore(String groupMode, String bucket) {
    setState(() {
      _bucketShown[collapseKey(groupMode, bucket)] =
          _shownFor(groupMode, bucket) + bucketShowMoreStep;
    });
  }

  @override
  void dispose() {
    _focusNode.dispose();
    for (final c in _bucketControllers.values) {
      c.dispose();
    }
    super.dispose();
  }

  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(sessionProvider.notifier).loadSessions();
      // Request focus for keyboard navigation when the list is first shown
      _focusNode.requestFocus();
    });
  }

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    // Re-request focus when dependencies change (e.g., when tab becomes active)
    if (!_focusNode.hasFocus) {
      WidgetsBinding.instance.addPostFrameCallback((_) {
        if (mounted && !_focusNode.hasFocus) {
          _focusNode.requestFocus();
        }
      });
    }
  }

  /// One navigable row of the sessions tree: a bucket header (session ==
  /// null and showMore == false), a session child of an expanded bucket,
  /// or a bucket's show-more tile (session == null, showMore == true).
  ///
  /// Built from the SAME grouping + collapse + cap state the render uses,
  /// in render order (bucket insertion order, sessions in list order
  /// inside each bucket, capped at the bucket's shown count).
  List<({String bucket, String collapseKey, Session? session, bool showMore})>
  _visibleRows(SessionState sessionState) {
    final grouped = groupSessionsByBucket(
      sessionState.sessions,
      groupMode: sessionState.groupMode,
    );
    final rows =
        <
          ({String bucket, String collapseKey, Session? session, bool showMore})
        >[];
    for (final entry in grouped.entries) {
      final key = collapseKey(sessionState.groupMode, entry.key);
      rows.add((
        bucket: entry.key,
        collapseKey: key,
        session: null,
        showMore: false,
      ));
      if (_collapsedBuckets.contains(key)) continue;
      final visibleCount = visibleBucketCount(
        entry.value.length,
        _shownFor(sessionState.groupMode, entry.key),
      );
      for (final session in entry.value.take(visibleCount)) {
        rows.add((
          bucket: entry.key,
          collapseKey: key,
          session: session,
          showMore: false,
        ));
      }
      if (visibleCount < entry.value.length) {
        rows.add((
          bucket: entry.key,
          collapseKey: key,
          session: null,
          showMore: true,
        ));
      }
    }
    return rows;
  }

  /// Handle keyboard navigation for the sessions list.
  ///
  /// Navigates the VISIBLE rows (M14): arrows move across bucket headers
  /// and the children of expanded buckets only; enter on a header toggles
  /// its bucket (TUI parity — collapsed children are unreachable), enter
  /// on a session activates it.
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is KeyDownEvent && node.hasFocus) {
      final rows = _visibleRows(ref.read(sessionProvider));
      if (rows.isEmpty) return KeyEventResult.ignored;
      final maxIndex = rows.length - 1;
      final index = _selectedIndex.clamp(0, maxIndex);

      if (event.logicalKey == LogicalKeyboardKey.arrowDown) {
        setState(() {
          _selectedIndex = (index + 1).clamp(0, maxIndex);
        });
        return KeyEventResult.handled;
      }
      if (event.logicalKey == LogicalKeyboardKey.arrowUp) {
        setState(() {
          _selectedIndex = (index - 1).clamp(0, maxIndex);
        });
        return KeyEventResult.handled;
      }
      if (event.logicalKey == LogicalKeyboardKey.enter) {
        final row = rows[index];
        final session = row.session;
        if (row.showMore) {
          // Show-more tile: extend this bucket by one step (no activation).
          _showMore(ref.read(sessionProvider).groupMode, row.bucket);
          return KeyEventResult.handled;
        }
        if (session == null) {
          // Header row: toggle the bucket through its ExpansionTile
          // controller — onExpansionChanged mirrors the state into
          // _collapsedBuckets and fixes up the cursor.
          final controller = _bucketController(row.collapseKey);
          if (_collapsedBuckets.contains(row.collapseKey)) {
            controller.expand();
          } else {
            controller.collapse();
          }
        } else {
          _activateSession(context, session);
        }
        return KeyEventResult.handled;
      }
      // AX-1 (qa-theme-ux-findings.md): keyboard path to the session context
      // menu — the context-menu key or Ctrl+M on the cursor row opens the
      // same rename/archive/delete menu the long-press and right-click use.
      final isContextMenuKey =
          event.logicalKey == LogicalKeyboardKey.contextMenu ||
          (event.logicalKey == LogicalKeyboardKey.keyM &&
              HardwareKeyboard.instance.isControlPressed);
      if (isContextMenuKey) {
        final session = rows[index].session;
        if (session != null) {
          _showContextMenu(context, session);
          return KeyEventResult.handled;
        }
      }
    }
    return KeyEventResult.ignored;
  }

  /// Quick-create a new session and switch to the chat tab.
  ///
  /// Replaces the former title-prompt dialog (`_showCreateSessionDialog`)
  /// because session titles are now auto-derived from the first user
  /// message (see `_maybeGenerateSessionDescription` in chat_input.dart).
  /// The session is created with a placeholder title "new session" and
  /// the LLM summariser rewrites it after the first exchange.
  ///
  /// FEEDBACK CONTRACT (the 'new'-button fix): every branch renders WHY
  /// through the status line — a guard refusal names the open panel, a
  /// create failure (including an HTTP 429 from the daemon limiter) shows
  /// the error, and success navigates to chat. Before this, a refusal was
  /// a silent return that read as "the button does not work".
  ///
  /// Parity: mirrors the TUI's "always have a session" behaviour.
  Future<void> _createQuickSession() async {
    if (_creating) return;
    _creating = true;
    try {
      // Leaving the sessions tab for chat replaces any tool panel embedded
      // in the chat tab, so the switch asks the open panel's exit guard
      // first - the same question the tab bar and the hamburger menu ask.
      // A refusal keeps the route; the STATUS LINE names the panel whose
      // guard refused, so the press is never a silent no-op.
      if (!await _maySwitchToChat()) {
        if (mounted) {
          showStatusMessage(
            ref,
            'new session blocked: the open tool panel refused the exit '
            '(confirm or cancel its dialog first)',
          );
        }
        return;
      }
      final notifier = ref.read(sessionProvider.notifier);
      final session = await notifier.createSession('new session');
      if (!mounted) return;
      if (session == null) {
        // Notifier sets state.error on failure — including an HTTP 429
        // from the daemon limiter. Surface it; never a bare no-op.
        final error =
            ref.read(sessionProvider).error ?? 'failed to create session';
        showStatusMessage(ref, 'create failed: ${_shortCreateError(error)}');
        return;
      }
      ref.read(activeSessionProvider.notifier).state = session;
      if (mounted) context.go('/');
    } finally {
      _creating = false;
    }
  }

  /// Trim a create failure to one status-line-sized sentence (a Dio 429
  /// carries a multi-line validateStatus essay under the useful part).
  static String _shortCreateError(String raw) {
    var s = raw.replaceFirst('Exception: ', '').trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 120) s = '${s.substring(0, 117)}…';
    return s;
  }

  /// Whether the chat tab may be entered.
  ///
  /// Between them, the session list's two switches to chat change providers,
  /// the tab and the route; all of that is a tool panel's exit if one is open,
  /// so the open panel's guard answers first (and releases its registration
  /// when it allows the exit).
  Future<bool> _maySwitchToChat() =>
      ref.read(toolExitGuardProvider).requestExit();

  /// Activate [session] as the active session, prompting for project
  /// binding if the session has no project context.
  Future<void> _activateSession(BuildContext context, Session session) async {
    if (!SessionProjectChecker.needsProjectPrompt(session)) {
      // Already bound — fast path.
      await _doActivateSession(session);
      return;
    }

    SessionProjectChecker.checkAndPrompt(
      context: context,
      ref: ref,
      session: session,
      onSkip: () {
        unawaited(_doActivateSession(session));
      },
      onProjectBound: (cwd) async {
        // Project will be bound by the daemon on next RPC; for now
        // just activate the session and let the project context
        // resolve on the next refresh.
        await _doActivateSession(session);
      },
    );
  }

  /// Perform the actual session activation (navigate, clear messages).
  Future<void> _doActivateSession(Session session) async {
    // Activation leaves the sessions tab for chat, dropping any tool panel
    // embedded there, so the guard answers before anything changes.
    if (!await _maySwitchToChat()) return;
    if (!mounted) return;
    ref.read(activeSessionProvider.notifier).state = session;
    context.go('/');
  }

  Future<void> _showArchiveConfirmation(String sessionId, String title) async {
    await showDialog(
      context: context,
      builder: (context) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: Text(
          'archive session?',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: CyberpunkColors.orangePrimary,
          ),
        ),
        content: Text(
          '"${title.toLowerCase()}"',
          style: CyberpunkTypography.bodyMedium,
        ),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: Text(
              'cancel',
              style: CyberpunkTypography.bodyMedium.copyWith(
                color: CyberpunkColors.midGray,
              ),
            ),
          ),
          FilledButton(
            onPressed: () async {
              final notifier = ref.read(sessionProvider.notifier);
              await notifier.archiveSession(sessionId);
              // Reflect outcome: notifier sets state.error on failure, clears
              // it on success. Show status AFTER the async resolves so we
              // never report success prematurely (parity with TUI).
              final error = ref.read(sessionProvider).error;
              if (error == null) {
                showStatusMessage(ref, 'archived: ${title.toLowerCase()}');
                if (context.mounted) Navigator.pop(context);
              } else {
                showStatusMessage(ref, 'archive failed: $error');
                // Keep dialog open so user can retry / see the failure.
              }
            },
            child: const Text('archive', style: CyberpunkTypography.bodyMedium),
          ),
        ],
      ),
    );
  }

  /// Rename dialog: mirrors the TUI rename modal (default key 'r').
  /// Submits through [SessionNotifier.renameSession], which hits the same
  /// PATCH /api/v1/sessions/{id} description endpoint the TUI's
  /// renameSession RPC path uses.
  Future<void> _showRenameDialog(String sessionId, String currentTitle) async {
    final value = await showRenameSessionDialog(
      context,
      currentTitle: currentTitle,
    );
    if (value == null || value.isEmpty) return;
    if (!mounted) return;
    await ref.read(sessionProvider.notifier).renameSession(sessionId, value);
    final error = ref.read(sessionProvider).error;
    if (!mounted) return;
    if (error == null) {
      showStatusMessage(ref, 'renamed: ${value.toLowerCase()}');
    } else {
      showStatusMessage(ref, 'rename failed: $error');
    }
  }

  /// Unarchive via the notifier (archive toggled off) — same status-message
  /// feedback pattern as archive/delete.
  Future<void> _unarchiveSession(String sessionId, String title) async {
    final notifier = ref.read(sessionProvider.notifier);
    await notifier.unarchiveSession(sessionId);
    final error = ref.read(sessionProvider).error;
    if (!mounted) return;
    if (error == null) {
      showStatusMessage(ref, 'unarchived: ${title.toLowerCase()}');
    } else {
      showStatusMessage(ref, 'unarchive failed: $error');
    }
  }

  /// Open the session context menu.
  ///
  /// [position] pins the popup near the invoking pointer (AX-1: right-click /
  /// long-press open it there); when null (keyboard invocation on the cursor
  /// row) the menu opens at the list origin, as before.
  void _showContextMenu(
    BuildContext context,
    Session session, {
    Offset? position,
  }) {
    showMenu<String>(
      context: context,
      position: position != null
          ? RelativeRect.fromLTRB(
              position.dx,
              position.dy,
              position.dx,
              position.dy,
            )
          : const RelativeRect.fromLTRB(0, 0, 0, 0),
      items: [
        const PopupMenuItem(value: 'rename', child: Text('rename')),
        PopupMenuItem(
          value: session.archived ? 'unarchive' : 'archive',
          child: Text(session.archived ? 'unarchive' : 'archive'),
        ),
        const PopupMenuItem(value: 'delete', child: Text('delete permanently')),
      ],
    ).then((value) {
      switch (value) {
        case 'rename':
          _showRenameDialog(session.id, session.title);
          break;
        case 'archive':
          _showArchiveConfirmation(session.id, session.title);
          break;
        case 'unarchive':
          _unarchiveSession(session.id, session.title);
          break;
        case 'delete':
          _showDeleteConfirmation(session.id, session.title);
          break;
      }
    });
  }

  /// AX-1 convenience: open the context menu anchored at a pointer position
  /// (secondary-tap / right-click on desktop).
  void _showContextMenuAt(
    BuildContext context,
    Session session,
    Offset globalPosition,
  ) {
    _showContextMenu(context, session, position: globalPosition);
  }

  Future<void> _showDeleteConfirmation(String sessionId, String title) async {
    await showDialog(
      context: context,
      builder: (context) => AlertDialog(
        backgroundColor: CyberpunkColors.darkGray,
        title: const Text(
          'delete permanently?',
          style: CyberpunkTypography.headlineMedium,
        ),
        content: Text('"$title"', style: CyberpunkTypography.bodyMedium),
        actions: [
          TextButton(
            onPressed: () => Navigator.pop(context),
            child: const Text('cancel', style: CyberpunkTypography.bodyMedium),
          ),
          FilledButton(
            style: FilledButton.styleFrom(
              backgroundColor: CyberpunkColors.redAlert,
            ),
            onPressed: () async {
              final activeSession = ref.read(activeSessionProvider);
              final isActive = activeSession?.id == sessionId;
              final notifier = ref.read(sessionProvider.notifier);
              await notifier.deleteSession(sessionId);
              // Reflect outcome: notifier sets state.error on failure. Show
              // status AFTER the async resolves — parity with TUI delete
              // (which uses SessionDeletedMsg to set status from RPC result).
              final error = ref.read(sessionProvider).error;
              if (error == null) {
                showStatusMessage(ref, 'deleted: ${title.toLowerCase()}');
                if (isActive) {
                  ref.read(activeSessionProvider.notifier).state = null;
                }
                if (context.mounted) Navigator.pop(context);
              } else {
                showStatusMessage(ref, 'delete failed: $error');
                // Keep dialog open so user can see the failure.
              }
            },
            child: const Text('delete', style: CyberpunkTypography.bodyMedium),
          ),
        ],
      ),
    );
  }

  @override
  Widget build(BuildContext context) {
    final sessionState = ref.watch(sessionProvider);
    final activeSession = ref.watch(activeSessionProvider);

    // C4: group sessions into buckets for the CURRENT group mode
    // (project/employee/agent) for the expandable tree. Keyboard
    // navigation indexes the SAME bucket/collapse/cap state via
    // _visibleRows (M14), not the flat session list.
    final groupedSessions = groupSessionsByBucket(
      sessionState.sessions,
      groupMode: sessionState.groupMode,
    );
    final bucketOrder = groupedSessions.keys.toList();
    final visibleRows = _visibleRows(sessionState);
    if (_selectedIndex >= visibleRows.length) {
      _selectedIndex = visibleRows.isEmpty ? 0 : visibleRows.length - 1;
    }

    // Listen for command-palette "new session" requests. The palette arms
    // this AFTER switching to the sessions section (gui_shell._openNewSession).
    // The session column's `+ new` no longer routes through this provider —
    // it opens the new-session MODAL and creates directly
    // (new_session_modal.dart; reworked 2026-12-26, mockup 203 — the
    // superseded dropdown was new_session_menu.dart).
    ref.listen<bool>(createSessionRequestProvider, (previous, next) {
      if (next) {
        _createQuickSession();
        ref.read(createSessionRequestProvider.notifier).state = false;
      }
    });

    return Container(
      width: 280,
      decoration: BoxDecoration(
        border: Border(
          right: BorderSide(
            color: CyberpunkColors.orangeDark.withValues(alpha: 0.3),
            width: 1,
          ),
        ),
      ),
      child: Column(
        children: [
          // Visible feedback channel: the rail shell no longer mounts the
          // legacy StatusBar, so the 'new'-button contract ("on refusal show
          // WHY, on error show the error") renders here.
          const TransientStatusLine(),
          Padding(
            padding: const EdgeInsets.all(16),
            child: Row(
              children: [
                Flexible(
                  child: Text(
                    'sessions',
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.headlineMedium.copyWith(
                      color: CyberpunkColors.orangePrimary,
                    ),
                  ),
                ),
                const Spacer(),
                IconButton(
                  tooltip: 'search sessions',
                  icon: const Icon(Icons.search, size: 18),
                  color: CyberpunkColors.orangePrimary,
                  onPressed: () =>
                      context.goToolSearchScoped(SearchScope.sessions),
                ),
                IconButton(
                  tooltip: 'new session',
                  icon: const Icon(Icons.add, size: 18),
                  color: CyberpunkColors.orangePrimary,
                  onPressed: _createQuickSession,
                ),
              ],
            ),
          ),
          // C4 controls row: origin dropdown + group-mode dropdown.
          // PopupMenuButtons (not DropdownButton — its internal IndexedStack
          // collides with the session-info-overlay's IndexedStack pin).
          // Current selections stay visible in the trigger labels; all
          // labels lowercase (UI rule).
          Padding(
            padding: const EdgeInsets.symmetric(horizontal: 12),
            child: Row(
              children: [
                Expanded(
                  child: PopupMenuButton<String>(
                    key: const ValueKey('session-origin-filter'),
                    tooltip: 'origin filter',
                    color: CyberpunkColors.darkGray,
                    padding: EdgeInsets.zero,
                    initialValue: sessionState.originFilter,
                    onSelected: (mode) {
                      unawaited(
                        ref
                            .read(sessionProvider.notifier)
                            .setOriginFilter(mode),
                      );
                    },
                    itemBuilder: (context) => [
                      for (final mode in originFilterModes)
                        PopupMenuItem<String>(
                          value: mode,
                          child: Text(
                            'origin: $mode',
                            style: CyberpunkTypography.bodySmall,
                          ),
                        ),
                    ],
                    child: Padding(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 6,
                      ),
                      child: Text(
                        'origin: ${sessionState.originFilter}',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: CyberpunkColors.orangePrimary,
                        ),
                      ),
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                PopupMenuButton<String>(
                  key: const ValueKey('session-group-mode'),
                  tooltip: 'group by',
                  color: CyberpunkColors.darkGray,
                  padding: EdgeInsets.zero,
                  initialValue: sessionState.groupMode,
                  onSelected: (mode) {
                    setState(() {
                      ref.read(sessionProvider.notifier).setGroupMode(mode);
                    });
                  },
                  itemBuilder: (context) => [
                    for (final mode in groupModes)
                      PopupMenuItem<String>(
                        value: mode,
                        child: Text(
                          'by: $mode',
                          style: CyberpunkTypography.bodySmall,
                        ),
                      ),
                  ],
                  child: Padding(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 8,
                      vertical: 6,
                    ),
                    child: Text(
                      'by: ${sessionState.groupMode}',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: CyberpunkColors.orangePrimary,
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 4),
          if (sessionState.isLoading)
            const Expanded(child: Center(child: CircularProgressIndicator()))
          else if (sessionState.error != null)
            Expanded(
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  SizedBox(
                    width: double.infinity,
                    child: _SessionErrorBanner(message: sessionState.error!),
                  ),
                  const SizedBox(height: 12),
                  FilledButton.tonal(
                    onPressed: () =>
                        ref.read(sessionProvider.notifier).loadSessions(),
                    child: const Text(
                      'retry',
                      style: CyberpunkTypography.bodySmall,
                    ),
                  ),
                ],
              ),
            )
          else if (sessionState.sessions.isEmpty)
            const Expanded(child: Center(child: Text('no sessions')))
          else
            Expanded(
              child: Focus(
                focusNode: _focusNode,
                onKeyEvent: _handleKey,
                child: ListView.builder(
                  itemCount: bucketOrder.length,
                  itemBuilder: (context, groupIndex) {
                    final bucket = bucketOrder[groupIndex];
                    return _buildBucketGroup(
                      sessionState.groupMode,
                      bucket,
                      groupedSessions[bucket]!,
                      visibleRows,
                      activeSession,
                    );
                  },
                ),
              ),
            ),
        ],
      ),
    );
  }

  /// Build one C4 bucket (per the current group mode) as an expandable
  /// group. Headers render the bucket name (project: id/path/'unbound';
  /// employee/agent: id/'unassigned') in lowercase; children are the
  /// existing session tiles indented under it, capped at the bucket's
  /// shown count with a 'show more (N)' tile extending it by
  /// [bucketShowMoreStep] per press. Groups start expanded;
  /// `ExpansionTile` owns its own expand/collapse state, keyed by the
  /// NAMESPACED collapse key so it survives rebuilds and cannot collide
  /// across group modes — onExpansionChanged mirrors that state into
  /// [_collapsedBuckets] for keyboard nav (M14).
  Widget _buildBucketGroup(
    String groupMode,
    String bucket,
    List<Session> bucketSessions,
    List<({String bucket, String collapseKey, Session? session, bool showMore})>
    visibleRows,
    Session? activeSession,
  ) {
    final key = collapseKey(groupMode, bucket);
    final collapsed = _collapsedBuckets.contains(key);
    final headerIndex = visibleRows.indexWhere(
      (r) => r.collapseKey == key && r.session == null && !r.showMore,
    );
    final isHeaderKeyboardSelected =
        headerIndex >= 0 && _selectedIndex == headerIndex;
    final visibleCount = visibleBucketCount(
      bucketSessions.length,
      _shownFor(groupMode, bucket),
    );
    final remaining = bucketSessions.length - visibleCount;
    return ExpansionTile(
      key: ValueKey('session-bucket-$key'),
      controller: _bucketController(key),
      initiallyExpanded: !collapsed,
      onExpansionChanged: (expanded) {
        setState(() {
          if (expanded) {
            _collapsedBuckets.remove(key);
          } else {
            _collapsedBuckets.add(key);
          }
          // If the cursor sat on a child that just became hidden, move it
          // to this bucket's header (TUI parity: the cursor returns to
          // the header after a collapse). Otherwise keep the cursor.
          final rows = _visibleRows(ref.read(sessionProvider));
          final cursor = _selectedIndex.clamp(0, rows.length - 1);
          final row = rows.isEmpty ? null : rows[cursor];
          if (row == null ||
              (!expanded && row.session != null && row.bucket == bucket)) {
            final h = rows.indexWhere(
              (r) => r.collapseKey == key && r.session == null && !r.showMore,
            );
            if (h >= 0) _selectedIndex = h;
          } else {
            _selectedIndex = cursor;
          }
        });
      },
      tilePadding: const EdgeInsets.symmetric(horizontal: 16, vertical: 2),
      iconColor: CyberpunkColors.orangePrimary,
      collapsedIconColor: CyberpunkColors.orangeDark,
      backgroundColor: isHeaderKeyboardSelected
          ? CyberpunkColors.orangePrimary.withValues(alpha: 0.1)
          : null,
      collapsedBackgroundColor: isHeaderKeyboardSelected
          ? CyberpunkColors.orangePrimary.withValues(alpha: 0.1)
          : null,
      title: Text(
        bucket.toLowerCase(),
        key: ValueKey('session-bucket-label-$key'),
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
          fontWeight: FontWeight.bold,
        ),
      ),
      // Header count is the bucket TOTAL (cap only slices the rendered
      // children, TUI parity).
      subtitle: Text(
        '${bucketSessions.length}',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: CyberpunkColors.midGray,
        ),
      ),
      children: [
        for (final session in bucketSessions.take(visibleCount))
          Padding(
            padding: const EdgeInsets.only(left: 16),
            child: _buildSessionTile(
              session,
              activeSession?.id == session.id ||
                  _isKeyboardRow(visibleRows, session.id),
              _isKeyboardRow(visibleRows, session.id),
            ),
          ),
        if (remaining > 0)
          // C4 show-more tile: extends this bucket by one step (no
          // refetch — the full list is cached in the notifier).
          Padding(
            padding: const EdgeInsets.only(left: 16),
            child: InkWell(
              key: ValueKey('session-show-more-$key'),
              onTap: () => _showMore(groupMode, bucket),
              child: Container(
                padding: const EdgeInsets.symmetric(
                  horizontal: 16,
                  vertical: 8,
                ),
                child: Text(
                  'show more ($remaining)',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: CyberpunkColors.orangePrimary,
                  ),
                ),
              ),
            ),
          ),
      ],
    );
  }

  bool _isKeyboardRow(
    List<({String bucket, String collapseKey, Session? session, bool showMore})>
    visibleRows,
    String sessionId,
  ) {
    if (_selectedIndex < 0 || _selectedIndex >= visibleRows.length) {
      return false;
    }
    return visibleRows[_selectedIndex].session?.id == sessionId;
  }

  Widget _buildSessionTile(
    Session session,
    bool isSelected,
    bool isKeyboardSelected,
  ) {
    return Opacity(
      opacity: session.archived ? 0.5 : 1.0,
      child: InkWell(
        key: ValueKey('session-tile-${session.id}'),
        onTap: () => _activateSession(context, session),
        onDoubleTap: () {
          // Activate unconditionally: Flutter suppresses onTap when a
          // double-tap is recognized, so we cannot assume activation
          // already happened (fast double-click on an unbound session
          // would otherwise navigate to chat with no active session).
          _activateSession(context, session);
        },
        // AX-1 (qa-theme-ux-findings.md): the context menu (rename / archive /
        // delete permanently) must not be long-press-only. Desktop users get
        // right-click; keyboard users get the context-menu key / Ctrl+M on the
        // cursor row (see _handleKey). Long-press stays for touch.
        onLongPress: () => _showContextMenu(context, session),
        onSecondaryTapUp: (details) =>
            _showContextMenuAt(context, session, details.globalPosition),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          decoration: BoxDecoration(
            color: isSelected
                ? CyberpunkColors.orangePrimary.withValues(alpha: 0.1)
                : null,
            border: Border(
              left: BorderSide(
                color: isSelected
                    ? CyberpunkColors.orangePrimary
                    : Colors.transparent,
                width: 2,
              ),
            ),
          ),
          child: Row(
            children: [
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      session.title.toLowerCase(),
                      style: CyberpunkTypography.bodyMedium.copyWith(
                        color: isSelected
                            ? CyberpunkColors.orangePrimary
                            : CyberpunkColors.greenSuccess,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      timeago.format(session.lastActivity ?? session.createdAt),
                      style: CyberpunkTypography.bodySmall,
                    ),
                  ],
                ),
              ),
              if (session.archived)
                IconButton(
                  tooltip: 'unarchive session',
                  icon: const Icon(Icons.unarchive, size: 16),
                  color: CyberpunkColors.orangeDark,
                  onPressed: () => _unarchiveSession(session.id, session.title),
                )
              else
                IconButton(
                  tooltip: 'archive session',
                  icon: const Icon(Icons.archive_outlined, size: 16),
                  color: CyberpunkColors.orangeDark,
                  onPressed: () =>
                      _showArchiveConfirmation(session.id, session.title),
                ),
            ],
          ),
        ),
      ),
    );
  }
}

/// Inline error banner for session list errors
class _SessionErrorBanner extends StatelessWidget {
  final String message;

  const _SessionErrorBanner({required this.message});

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      color: CyberpunkColors.redAlert.withValues(alpha: 0.2),
      child: Row(
        children: [
          Icon(Icons.error_outline, color: CyberpunkColors.redAlert, size: 20),
          const SizedBox(width: 8),
          Expanded(
            child: Text(
              message,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: CyberpunkColors.redAlert,
              ),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }
}
