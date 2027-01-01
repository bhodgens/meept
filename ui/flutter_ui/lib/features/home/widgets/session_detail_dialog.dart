// Per-session detail dialog (consolidation wave A, 2026-12-26; mockup 101
// "detail-as-modal-dialog" idiom).
//
// Opened by a session row's hover `i` affordance (session_column.dart), this
// dialog drills into ONE session over the chat pane. It COEXISTS with the
// right context drawer by owner ruling (2026-12-26): this dialog is the
// quick per-session drill; the drawer's session tab (a later wave) is the
// persistent context.
//
// Tabs: overview (title/id/created/last-activity/metadata) | tasks
// (session-scoped, from [taskProvider] filtered by sessionId exactly like
// sessions_detail.dart does) | trace (the C5 dispatch-trace fetch, reusing
// sessions_detail's lazy pattern WITH its C-3 race guard).
//
// PLANS ARE NOT RE-EMBEDDED: the plans tab became the projects overview
// (commit 485c9d122), so the dialog carries a reference line + an open link
// instead of any plan list — re-rendering plan data here would duplicate a
// 2395-line surface inside a dialog.
//
// Close: Escape / the ✕ button / the scrim all pop the route (showDialog's
// barrier + Flutter's built-in Escape handling). The close button autofocuses
// so the dialog is keyboard reachable immediately; Semantics labels carry
// every icon-only control.
//
// Theme: AppPalette roles only (GUI-C3); every chrome string lowercase.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/router.dart' show AppRouterExtension;
import '../../../models/api_models.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import '../../../widgets/loading.dart' show LoadingNote;
import 'session_column.dart' show relativeSessionTime;

/// Open the per-session detail dialog for [session].
Future<void> showSessionDetailDialog(BuildContext context, Session session) {
  return showDialog<void>(
    context: context,
    builder: (_) => _SessionDetailDialog(session: session),
  );
}

class _SessionDetailDialog extends ConsumerStatefulWidget {
  const _SessionDetailDialog({required this.session});

  final Session session;

  @override
  ConsumerState<_SessionDetailDialog> createState() =>
      _SessionDetailDialogState();
}

class _SessionDetailDialogState extends ConsumerState<_SessionDetailDialog>
    with SingleTickerProviderStateMixin {
  late final TabController _tabs;

  // Tasks: fetched once on dialog open (post-frame — never during build),
  // the same defer sessions_detail.dart uses to avoid Riverpod's
  // "tried to modify a provider while the widget tree was building".
  bool _tasksLoading = false;
  bool _tasksFailed = false;

  // Session usage (C-D4, GET /api/v1/usage/session/{id}): fetched once on
  // dialog open alongside tasks; failures degrade to a note, never an error.
  bool _usageLoading = false;
  String? _usageError;
  Map<String, dynamic>? _usage;

  // C5 dispatch trace (09-cli-affordances D-2 pattern): lazily hydrated on
  // FIRST activation of the trace tab, never eagerly — the dialog must not
  // issue an RPC while the user is only reading the overview.
  bool _traceLoading = false;
  String? _traceError;
  List<Map<String, dynamic>>? _traceRows;

  // Lineage (session-fidelity C-E4): GET /api/v1/sessions/{id}/lineage.
  // Fetched once on dialog open alongside usage; failures degrade to a
  // muted note, never an error banner.
  bool _lineageLoading = false;
  String? _lineageError;
  List<Map<String, dynamic>> _lineageAncestors = const [];
  List<Map<String, dynamic>> _lineageChildren = const [];

  @override
  void initState() {
    super.initState();
    _tabs = TabController(length: 3, vsync: this);
    _tabs.addListener(() {
      // indexIsChanging guards the swipe/settle double-fire; act on settles.
      if (_tabs.indexIsChanging) return;
      if (_tabs.index == 2 &&
          _traceRows == null &&
          !_traceLoading &&
          _traceError == null) {
        unawaited(_loadTrace());
      }
    });
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) unawaited(_fetchTasks());
      if (mounted) unawaited(_fetchUsage());
      if (mounted) unawaited(_fetchLineage());
    });
  }

  @override
  void dispose() {
    _tabs.dispose();
    super.dispose();
  }

  String get _sessionId => widget.session.id;

  Future<void> _fetchTasks() async {
    setState(() {
      _tasksLoading = true;
      _tasksFailed = false;
    });
    try {
      await ref.read(taskProvider.notifier).loadTasks();
      if (!mounted) return;
      setState(() => _tasksLoading = false);
    } catch (_) {
      if (!mounted) return;
      setState(() {
        _tasksLoading = false;
        // UX-7: never render the raw exception string; the failure is shown
        // with the same fixed user copy as the trace tab.
        _tasksFailed = true;
      });
    }
  }

  /// Session usage fetch for the overview cost/tokens section (C-D4,
  /// GET /api/v1/usage/session/{id}). Failures and unknown sessions render
  /// a note rather than failing the dialog.
  Future<void> _fetchUsage() async {
    final sessionId = _sessionId;
    setState(() {
      _usageLoading = true;
      _usageError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getUsageSession(sessionId);
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _usageLoading = false;
        _usage = Map<String, dynamic>.from(raw);
      });
    } catch (e) {
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _usageLoading = false;
        _usageError = _shortError(e.toString());
      });
    }
  }

  /// Session lineage fetch for the overview Lineage section (C-E4,
  /// GET /api/v1/sessions/{id}/lineage). Failures degrade to a note.
  /// C-3 guard: the session id is captured at await entry; late answers
  /// for a switched session are discarded.
  Future<void> _fetchLineage() async {
    final sessionId = _sessionId;
    setState(() {
      _lineageLoading = true;
      _lineageError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getSessionLineage(sessionId);
      List<Map<String, dynamic>> refs(Object? value) {
        if (value is! List) return const [];
        return value
            .whereType<Map>()
            .map((e) => Map<String, dynamic>.from(e))
            .toList(growable: false);
      }

      final ancestors = refs(raw['ancestors']);
      final children = refs(raw['children']);
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _lineageLoading = false;
        _lineageAncestors = ancestors;
        _lineageChildren = children;
      });
    } catch (e) {
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _lineageLoading = false;
        _lineageError = _shortError(e.toString());
      });
    }
  }

  /// Switch the active session to a lineage ref (parent/child click-through)
  /// and close the dialog, mirroring the session row tap path
  /// (`activeSessionProvider`).
  ///
  /// FQ-6: a lineage [SessionRef] cannot carry `conversation_id`, `origin`,
  /// `project_id`, message count or agents. Resolve the REAL session instead
  /// of fabricating one: prefer the already-loaded session list, then fetch
  /// `/api/v1/sessions/{id}` and seed the list with the resolved row. Only if
  /// both fail does the click-through fall back to the ref payload — and that
  /// substitution is now VISIBLE (D-9): the row is still installed (the click
  /// would otherwise be a dead end) but a snackbar names the session and says
  /// its details may be incomplete, so a daemon error can no longer pass for
  /// a real click-through.
  Future<void> _openLineageRef(Map<String, dynamic> refData) async {
    final id = (refData['id'] as String?) ?? '';
    if (id.isEmpty) return;

    Session? resolved;
    var substituted = false;
    final seeded = ref.read(sessionProvider).sessions;
    for (final s in seeded) {
      if (s.id == id) {
        resolved = s;
        break;
      }
    }
    if (resolved == null) {
      try {
        final raw = await ref.read(sdkClientProvider).getSession(id);
        if (!mounted) return;
        resolved = Session.fromJson({
          ...raw,
          'id': raw['id'] is String && (raw['id'] as String).isNotEmpty
              ? raw['id']
              : id,
        });
        final current = ref.read(sessionProvider).sessions;
        if (!current.any((s) => s.id == id)) {
          ref.read(sessionProvider.notifier).updateSessions([
            ...current,
            resolved,
          ]);
        }
      } catch (_) {
        if (!mounted) return;
        // D-9: the ref payload cannot carry conversation id, origin, project
        // or agents, so this row is a stand-in — say so instead of installing
        // it as if it were the fetched session (see the note below).
        resolved = _syntheticSessionFromRef(id, refData);
        substituted = true;
      }
    }
    if (!mounted) return;
    // Capture the messenger before the dialog route pops.
    final messenger = substituted ? ScaffoldMessenger.maybeOf(context) : null;
    final navigator = Navigator.of(context);
    ref.read(activeSessionProvider.notifier).state = resolved;
    navigator.pop();
    if (messenger != null) {
      messenger
        ..removeCurrentSnackBar()
        ..showSnackBar(
          SnackBar(
            content: Text(
              'could not load session $id - opened from its lineage '
              'reference; details may be incomplete',
            ),
            duration: const Duration(seconds: 5),
          ),
        );
    }
  }

  /// Fallback when the real session cannot be loaded: carry everything the
  /// lineage ref payload does have (id/name/description/origin/times/kind).
  Session _syntheticSessionFromRef(String id, Map<String, dynamic> refData) {
    final now = DateTime.now().toUtc();
    DateTime parse(Object? raw) {
      if (raw is String && raw.isNotEmpty) {
        return DateTime.tryParse(raw)?.toUtc() ?? now;
      }
      return now;
    }

    final name = (refData['name'] as String?) ?? '';
    final desc = (refData['description'] as String?) ?? '';
    return Session(
      id: id,
      title: desc.isNotEmpty ? desc : (name.isNotEmpty ? name : id),
      description: desc,
      origin: (refData['origin'] as String?) ?? '',
      createdAt: parse(refData['created_at']),
      lastActivity: refData['last_activity'] == null
          ? null
          : parse(refData['last_activity']),
      parentKind: (refData['parent_kind'] as String?) ?? '',
    );
  }

  /// One dispatch-trace fetch for this session: the same C5 route the chat
  /// bubble's "why this route" popover uses
  /// (GET /api/v1/sessions/{id}/dispatch-trace). Failures render an inline
  /// error row — the dialog never invents routing evidence.
  ///
  /// C-3 guard (ported from sessions_detail.dart): the session id is
  /// captured at await entry; after the await, both apply paths discard the
  /// result when the captured id no longer matches the dialog's session.
  /// The dialog is per-open (its session never changes), but the guard keeps
  /// a stale response from repopulating the panel after a retry raced a
  /// state reset — and keeps the loading flag from sticking.
  Future<void> _loadTrace() async {
    final sessionId = _sessionId;
    setState(() {
      _traceLoading = true;
      _traceError = null;
    });
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getDispatchTrace(sessionId);
      final entries = (raw['entries'] as List?)?.whereType<Map>() ?? const [];
      final rows = entries.map((e) => Map<String, dynamic>.from(e)).toList();
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _traceLoading = false;
        _traceRows = rows;
      });
    } catch (e) {
      if (!mounted || sessionId != _sessionId) return;
      setState(() {
        _traceLoading = false;
        _traceError = e.toString();
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    final session = widget.session;

    // Session-scoped tasks (owner ruling: only tasks linked to THIS session).
    // The wire carries the link as `linked_sessions` (Task.isLinkedToSession
    // matches it on the session id and conversation id) — `session_id` is
    // never sent by the daemon.
    final taskState = ref.watch(taskProvider);
    final tasks = taskState.tasks
        .where(
          (t) => t.isLinkedToSession(
            session.id,
            conversationId: session.conversationId,
          ),
        )
        .toList();

    return Dialog(
      key: const ValueKey('session-detail-dialog'),
      child: Semantics(
        label: 'session details',
        container: true,
        child: Container(
          width: 460,
          constraints: const BoxConstraints(maxWidth: 460),
          decoration: BoxDecoration(
            color: palette.surface,
            border: Border.all(color: palette.border),
          ),
          padding: const EdgeInsets.fromLTRB(14, 10, 14, 12),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              // Header: title + ✕ close (Escape and the scrim close too).
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'session details',
                      key: const ValueKey('session-detail-title'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 12,
                        fontWeight: FontWeight.w600,
                        letterSpacing: 0.6,
                        color: palette.textPrimary,
                      ),
                    ),
                  ),
                  Semantics(
                    button: true,
                    label: 'close session details',
                    child: InkWell(
                      key: const ValueKey('session-detail-close'),
                      autofocus: true,
                      onTap: () => Navigator.of(context).pop(),
                      // UX-4: 44x44 minimum hit target around the ✕ glyph.
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(
                          minWidth: 44,
                          minHeight: 44,
                        ),
                        child: Center(
                          child: Text(
                            '✕',
                            style: TextStyle(
                              fontSize: 12,
                              color: palette.textMuted,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 6),
              TabBar(
                controller: _tabs,
                isScrollable: true,
                tabAlignment: TabAlignment.start,
                labelColor: palette.primary,
                unselectedLabelColor: palette.textMuted,
                labelStyle: const TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w600,
                ),
                unselectedLabelStyle: const TextStyle(fontSize: 11),
                dividerColor: palette.border,
                indicatorColor: palette.primary,
                tabs: const [
                  Tab(
                    key: ValueKey('session-detail-tab-overview'),
                    text: 'overview',
                  ),
                  Tab(key: ValueKey('session-detail-tab-tasks'), text: 'tasks'),
                  Tab(key: ValueKey('session-detail-tab-trace'), text: 'trace'),
                ],
              ),
              const SizedBox(height: 8),
              SizedBox(
                height: 360,
                child: TabBarView(
                  controller: _tabs,
                  children: [
                    _overview(palette, session),
                    // UX-7: TaskNotifier.loadTasks records failures in
                    // taskProvider.error instead of throwing; treat that as
                    // the tasks-unavailable state too.
                    _tasksTab(
                      palette,
                      tasks,
                      failed: _tasksFailed || taskState.error != null,
                    ),
                    _traceTab(palette),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  // ---------------------------------------------------------------------
  // Overview tab: title/id/created/last-activity/metadata + plans reference.
  // ---------------------------------------------------------------------

  Widget _overview(AppPalette palette, Session session) {
    return SingleChildScrollView(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          _row(
            palette,
            'title',
            session.title.isEmpty ? 'unnamed' : session.title,
            valueKey: const ValueKey('session-detail-name'),
          ),
          _row(
            palette,
            'id',
            session.id,
            valueKey: const ValueKey('session-detail-id'),
          ),
          _row(
            palette,
            'created',
            _formatDateTime(session.createdAt),
            valueKey: const ValueKey('session-detail-created'),
          ),
          _row(
            palette,
            'last activity',
            session.lastActivity == null
                ? 'never'
                : '${_formatDateTime(session.lastActivity!)} · '
                      '${relativeSessionTime(session.lastActivity!)}',
            valueKey: const ValueKey('session-detail-activity'),
          ),
          _row(
            palette,
            'origin',
            session.origin.isEmpty ? 'unknown' : session.origin,
            valueKey: const ValueKey('session-detail-origin'),
          ),
          _row(
            palette,
            'messages',
            '${session.messageCount ?? 0}',
            valueKey: const ValueKey('session-detail-messages'),
          ),
          if (session.projectPath != null && session.projectPath!.isNotEmpty)
            _row(
              palette,
              'project',
              session.projectPath!,
              valueKey: const ValueKey('session-detail-project'),
            ),
          const SizedBox(height: 10),
          _lineageSection(palette, session),
          const SizedBox(height: 10),
          _usageSection(palette),
          const SizedBox(height: 10),
          // PLANS ARE NOT RE-EMBEDDED (485c9d122 made the plans tab the
          // projects overview): a reference line + an open link, nothing
          // more.
          Container(
            key: const ValueKey('session-detail-plans-ref'),
            padding: const EdgeInsets.all(8),
            decoration: BoxDecoration(
              border: Border.all(color: palette.border),
            ),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    'plans live in the projects overview',
                    style: TextStyle(fontSize: 11, color: palette.textMuted),
                  ),
                ),
                Semantics(
                  button: true,
                  label: 'open projects overview',
                  child: InkWell(
                    key: const ValueKey('session-detail-plans-open'),
                    onTap: () {
                      Navigator.of(context).pop();
                      context.goPlans();
                    },
                    // UX-4: 44x44 minimum hit target around the link.
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(
                        minWidth: 44,
                        minHeight: 44,
                      ),
                      child: Center(
                        child: Padding(
                          padding: const EdgeInsets.symmetric(horizontal: 6),
                          child: Text(
                            'open projects overview',
                            style: TextStyle(
                              fontSize: 11,
                              color: palette.primary,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------
  // Lineage section (session-fidelity C-E4): parent row + children list,
  // both clickable (switch the active session and close the dialog).
  // ---------------------------------------------------------------------

  Widget _lineageSection(AppPalette palette, Session session) {
    Map<String, dynamic>? parentRef;
    if (_lineageAncestors.isNotEmpty) {
      parentRef = _lineageAncestors.first;
    }
    final parentId = (parentRef?['id'] as String?) ?? session.parentSessionId;
    final parentName =
        (parentRef?['name'] as String?) ??
        (parentRef?['description'] as String?) ??
        '';
    final parentKind = session.parentKind.isNotEmpty
        ? session.parentKind
        : ((parentRef?['parent_kind'] as String?) ?? '');
    final hasParent = parentId.isNotEmpty || parentRef != null;

    final children = _lineageChildren;
    const maxChildren = 6;
    final shown = children.take(maxChildren).toList(growable: false);
    final more = children.length - shown.length;

    Widget refRow({
      required Key key,
      required String label,
      required String text,
      required Map<String, dynamic> refData,
    }) {
      return Semantics(
        button: true,
        label: label,
        child: InkWell(
          key: key,
          onTap: () => unawaited(_openLineageRef(refData)),
          // UX-4: 44x44 minimum hit target on the clickable ref row.
          child: ConstrainedBox(
            constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
            child: Align(
              alignment: Alignment.centerLeft,
              child: Text(
                text,
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(fontSize: 11, color: palette.primary),
              ),
            ),
          ),
        ),
      );
    }

    return Container(
      key: const ValueKey('session-detail-lineage'),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(border: Border.all(color: palette.border)),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'lineage',
            style: TextStyle(
              fontSize: 11,
              fontWeight: FontWeight.w600,
              letterSpacing: 0.6,
              color: palette.textMuted,
            ),
          ),
          const SizedBox(height: 4),
          if (_lineageLoading)
            Text(
              'loading lineage...',
              key: const ValueKey('session-detail-lineage-loading'),
              style: TextStyle(fontSize: 11, color: palette.textMuted),
            )
          else if (_lineageError != null)
            Text(
              'lineage unavailable: $_lineageError',
              key: const ValueKey('session-detail-lineage-error'),
              style: TextStyle(
                fontSize: 11,
                fontStyle: FontStyle.italic,
                color: palette.textMuted,
              ),
            )
          else ...[
            if (hasParent) ...[
              Row(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  SizedBox(
                    width: 48,
                    child: Text(
                      'parent',
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                  ),
                  Expanded(
                    child: refRow(
                      key: const ValueKey('session-detail-lineage-parent'),
                      label: 'open parent session',
                      text:
                          '${parentName.isEmpty ? '' : '$parentName '}'
                          '$parentId${parentKind.isEmpty ? '' : ' ($parentKind)'}',
                      refData:
                          parentRef ??
                          <String, dynamic>{
                            'id': parentId,
                            'parent_kind': parentKind,
                          },
                    ),
                  ),
                ],
              ),
            ],
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 48,
                  child: Text(
                    'children',
                    style: TextStyle(fontSize: 11, color: palette.textMuted),
                  ),
                ),
                Expanded(
                  child: children.isEmpty
                      ? Text(
                          'none',
                          key: const ValueKey(
                            'session-detail-lineage-children-none',
                          ),
                          style: TextStyle(
                            fontSize: 11,
                            color: palette.textMuted,
                          ),
                        )
                      : Column(
                          crossAxisAlignment: CrossAxisAlignment.start,
                          children: [
                            for (final child in shown)
                              if ((child['id'] as String? ?? '').isNotEmpty)
                                refRow(
                                  key: ValueKey(
                                    'session-detail-lineage-child-${child['id']}',
                                  ),
                                  label: 'open child session',
                                  text:
                                      '${((child['name'] as String?) ?? (child['description'] as String?) ?? (child['id'] as String? ?? '')).trim()} '
                                      '${child['id']}',
                                  refData: child,
                                ),
                            if (more > 0)
                              Text(
                                '+$more more',
                                key: const ValueKey(
                                  'session-detail-lineage-more',
                                ),
                                style: TextStyle(
                                  fontSize: 11,
                                  color: palette.textMuted,
                                ),
                              ),
                          ],
                        ),
                ),
              ],
            ),
          ],
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------
  // Cost/tokens section: C-D4 GET /api/v1/usage/session/{id} totals.
  // ---------------------------------------------------------------------

  Widget _usageSection(AppPalette palette) {
    if (_usageLoading) {
      return _row(
        palette,
        'cost / tokens',
        'fetching usage...',
        valueKey: const ValueKey('session-detail-usage-loading'),
      );
    }
    if (_usageError != null) {
      return _row(
        palette,
        'cost / tokens',
        'usage unavailable: $_usageError',
        valueKey: const ValueKey('session-detail-usage-error'),
      );
    }
    final usage = _usage;
    final totals = usage?['totals'];
    if (totals is! Map) {
      return _row(
        palette,
        'cost / tokens',
        'not reported',
        valueKey: const ValueKey('session-detail-usage-empty'),
      );
    }
    final cost = totals['cost_usd'];
    // FQ-7: an absent cost field is "not reported", never a fake $0.00.
    final costText = cost is num
        ? '\$${cost.toStringAsFixed(2)}'
        : 'not reported';
    String count(String key) => '${totals[key] ?? 0}';
    return Column(
      key: const ValueKey('session-detail-usage'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _row(
          palette,
          'cost / tokens',
          costText,
          valueKey: const ValueKey('session-detail-usage-cost'),
        ),
        _row(
          palette,
          'tokens in',
          count('input_tokens'),
          valueKey: const ValueKey('session-detail-usage-input'),
        ),
        _row(
          palette,
          'tokens out',
          count('output_tokens'),
          valueKey: const ValueKey('session-detail-usage-output'),
        ),
        _row(palette, 'cached tokens', count('cached_tokens')),
        _row(palette, 'reasoning tokens', count('reasoning_tokens')),
        _row(palette, 'calls', count('calls')),
      ],
    );
  }

  // ---------------------------------------------------------------------
  // Tasks tab: session-scoped, from taskProvider filtered by sessionId.
  // ---------------------------------------------------------------------

  Widget _tasksTab(
    AppPalette palette,
    List<Task> tasks, {
    required bool failed,
  }) {
    if (_tasksLoading) {
      // ignore: prefer_const_constructors
      return LoadingNote(
        'loading tasks',
        key: const ValueKey('session-detail-tasks-loading'),
      );
    }
    if (failed) {
      // UX-7: fixed user copy, never the raw exception/stack/URL.
      return Text(
        'tasks unavailable',
        key: const ValueKey('session-detail-tasks-error'),
        style: TextStyle(
          fontSize: 11,
          fontStyle: FontStyle.italic,
          color: palette.textMuted,
        ),
      );
    }
    if (tasks.isEmpty) {
      return Text(
        'no tasks',
        key: const ValueKey('session-detail-tasks-empty'),
        style: TextStyle(
          fontSize: 11,
          fontStyle: FontStyle.italic,
          color: palette.textMuted,
        ),
      );
    }
    return SingleChildScrollView(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (final task in tasks)
            Container(
              key: ValueKey('session-detail-task-${task.id}'),
              padding: const EdgeInsets.symmetric(vertical: 4),
              child: Row(
                children: [
                  _taskStateIcon(palette, task.status),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      task.title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 11,
                        color: palette.textPrimary,
                      ),
                    ),
                  ),
                  if ((task.completedJobs ?? 0) > 0 ||
                      (task.totalJobs ?? 0) > 0)
                    Text(
                      '${task.completedJobs}/${task.totalJobs}',
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  // ---------------------------------------------------------------------
  // Trace tab: the C5 dispatch-trace rows, lazily fetched on first view.
  // ---------------------------------------------------------------------

  Widget _traceTab(AppPalette palette) {
    if (_traceLoading) {
      return Text(
        'loading dispatch trace...',
        key: const ValueKey('session-detail-trace-loading'),
        style: TextStyle(fontSize: 11, color: palette.textMuted),
      );
    }
    if (_traceError != null) {
      return Text(
        'dispatch trace unavailable',
        key: const ValueKey('session-detail-trace-error'),
        style: TextStyle(
          fontSize: 11,
          fontStyle: FontStyle.italic,
          color: palette.textMuted,
        ),
      );
    }
    final rows = _traceRows;
    if (rows == null) {
      return Text(
        'trace not fetched yet',
        key: const ValueKey('session-detail-trace-idle'),
        style: TextStyle(fontSize: 11, color: palette.textMuted),
      );
    }
    if (rows.isEmpty) {
      return Text(
        'no dispatch evidence recorded',
        key: const ValueKey('session-detail-trace-empty'),
        style: TextStyle(
          fontSize: 11,
          fontStyle: FontStyle.italic,
          color: palette.textMuted,
        ),
      );
    }
    return SingleChildScrollView(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          for (var i = 0; i < rows.length; i++)
            Container(
              key: ValueKey('session-detail-trace-row-$i'),
              margin: const EdgeInsets.only(bottom: 6),
              padding: const EdgeInsets.all(6),
              decoration: BoxDecoration(
                border: Border.all(color: palette.border),
              ),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  if ((rows[i]['input_summary'] as String? ?? '').isNotEmpty)
                    Text(
                      rows[i]['input_summary'] as String,
                      style: TextStyle(
                        fontSize: 11,
                        color: palette.textPrimary,
                      ),
                    ),
                  Text(
                    'intent: ${rows[i]['intent_type'] ?? ''}  '
                    'method: ${rows[i]['classifier_method'] ?? ''}  '
                    'confidence: ${rows[i]['confidence'] ?? ''}',
                    style: TextStyle(
                      fontSize: 11,
                      color: palette.secondary,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                  Text(
                    'handler: ${rows[i]['handler_case'] ?? ''}  '
                    'task: ${rows[i]['task_id'] ?? ''}  '
                    'turn: ${rows[i]['turn_id'] ?? ''}',
                    style: TextStyle(
                      fontSize: 11,
                      color: palette.textMuted,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _row(AppPalette palette, String label, String value, {Key? valueKey}) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 8),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 96,
            child: Text(
              label,
              style: TextStyle(fontSize: 11, color: palette.textMuted),
            ),
          ),
          Expanded(
            child: Text(
              // UX-6: user-authored data (titles, project paths) renders
              // verbatim; the lowercase convention applies to chrome only.
              value,
              key: valueKey,
              style: TextStyle(fontSize: 11, color: palette.textPrimary),
            ),
          ),
        ],
      ),
    );
  }

  Widget _taskStateIcon(AppPalette palette, String status) {
    final (icon, color) = switch (status) {
      'completed' => (Icons.check_circle, palette.textMuted),
      'failed' => (Icons.error, palette.error),
      'executing' || 'planning' => (Icons.pending, palette.secondary),
      _ => (Icons.circle_outlined, palette.textMuted),
    };
    return Icon(icon, size: 13, color: color);
  }

  String _formatDateTime(DateTime date) {
    final local = date.toLocal();
    return '${local.year}-${local.month.toString().padLeft(2, '0')}-'
        '${local.day.toString().padLeft(2, '0')}';
  }

  /// One-line error: a 429 from the limiter arrives wrapped in Dio's
  /// multi-sentence validateStatus essay; the first line is the useful one
  /// (same trim sessions_detail.dart applies).
  static String _shortError(String raw) {
    var s = raw.trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 160) s = '${s.substring(0, 157)}…';
    return s;
  }
}
