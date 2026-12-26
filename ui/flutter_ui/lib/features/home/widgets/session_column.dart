// Session context column (plan 20261219-gui-rail-shell, leaf 03-01).
//
// The persistent, project-grouped, filterable session list the rail shell
// carries. It REPLACES the old sidebar list (features/home/sidebar_home_screen
// .dart `_ProjectGroup` / `_ProjectGroupItem` / `_SidebarSessionList`, lines
// 688-1045) and therefore RE-IMPLEMENTS that grouping here — the sidebar file
// is deleted by leaf 01-04, so nothing in this file imports it.
//
// Grouping semantics carried over verbatim from the sidebar:
//   * key = the session's `project_id` when set; otherwise the normalised
//     `project_path` (falling back to `designation`-free `detection_context
//     .cwd`) matched against a path -> project_id map built from the sessions
//     that DO carry both, plus the active project; unmatched paths get the
//     synthetic key `path:<path>`; a session with no project info at all falls
//     into the active project's group (key '').
//   * path normalisation = trim, strip trailing slashes (keep a bare '/'),
//     lowercase (macOS/Windows case-insensitive filesystems).
//   * group label = the last non-empty path segment (the directory basename),
//     lowercase; the '' bucket borrows the active project's basename and
//     falls back to `no project`.
//   * sessions sort by `last_activity` desc (falling back to `created_at`);
//     groups sort by their most recent session, newest first.
//
// Theme: AppPalette roles only (GUI-C3) — no literal colours, and the `info`
// role is banned in the new shell. Every chrome string is lowercase.
//
// Selection is the ONLY write this column performs: tapping a row sets
// [activeSessionProvider] and never navigates. The top bar breadcrumb and the
// chat pane follow from that provider (leaf 01-01 wires them).
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../providers/providers.dart';
// Also re-exports the WS event models/helpers used below (WsEventTypes,
// TurnTerminalEvent, isTurnTerminalPayload).
import '../../../services/websocket_service.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import '../../../widgets/error_banner.dart' show ErrorText;
// TransientStatusLine renders the create-failure feedback the `+ new` menu
// raises through [statusMessageProvider] (the chat pane mounts no StatusBar).
import '../../../widgets/loading.dart'
    show LoadBar, InlineSpinner, TransientStatusLine;
// The review-count provider comes from the settings bar it shares with the
// status spans; the pending-changes count comes from
// `providers/session_pending_changes.dart` (re-exported by providers.dart).
import '../../../widgets/status_bar.dart' show memoryReviewPendingProvider;
import '../../../theme/colors.dart';
// Hierarchy-era rework (2026-12-26, owner picks): `+ new` opens the MODAL
// browser (new_session_modal.dart), not the dropdown menu — that menu
// (new_session_menu.dart) is deleted as superseded.
import 'new_session_modal.dart';
import 'project_info_dialog.dart';
// guiColumnOpenProvider for the `<<` collapse control (Part 3) — the shell's
// own column state, so the column collapses into the shell's chevron strip.
import '../gui_shell.dart' show guiColumnOpenProvider;

/// Width of the column (GUI-C2 as amended 2026-12-25: fixed 288, no min/max
/// resize range).
const double kSessionColumnWidth = 288;

/// Height of one session row (GUI-C2: 46).
const double kSessionRowHeight = 46;

/// Width of the selected-row rule (GUI-C2: 3px primary left rule).
const double kSessionRowRuleWidth = 3;

// -----------------------------------------------------------------------------
// Filters
// -----------------------------------------------------------------------------

/// The three column filters: `all | active | needs review`.
enum SessionFilter { all, active, needsReview }

/// Lowercase label for [filter] (`needs review` carries the space verbatim —
/// it is one pill, not two words).
String sessionFilterLabel(SessionFilter filter) {
  switch (filter) {
    case SessionFilter.all:
      return 'all';
    case SessionFilter.active:
      return 'active';
    case SessionFilter.needsReview:
      return 'needs review';
  }
}

/// Stable widget key for a filter pill (`session-filter-<label>` with the
/// space turned into a dash).
String sessionFilterKey(SessionFilter filter) =>
    'session-filter-${sessionFilterLabel(filter).replaceAll(' ', '-')}';

/// Which filter pill is lit. `autoDispose` so the choice survives every
/// rebuild of the column (a rebuild re-reads the same live state) but resets
/// when the column unmounts — the leaf's "survives a rebuild, not a route
/// change" rule.
final sessionFilterProvider = StateProvider.autoDispose<SessionFilter>(
  (ref) => SessionFilter.all,
);

/// The `needs review` predicate, as a pure function so the three states
/// (none / changes / claims) are testable without scripting two endpoints.
///
/// Pending file changes scoped to the session, plus pending auto-claims. The
/// review queue carries no session attribution, so the claim half is supplied
/// by the caller for the session it can attribute them to.
bool sessionNeedsReview({
  required int pendingChanges,
  required int pendingClaims,
}) => pendingChanges > 0 || pendingClaims > 0;

/// The row's meta line — `N msgs · when`, with the count OMITTED when the
/// daemon did not report one.
///
/// The count is `session.message_count` off the LIST payload (issue #283):
/// one store-side count for the whole list, zero per-row requests. A null
/// count means an older daemon omitted the key, so the line degrades to the
/// timestamp alone — it must NOT fall back to fetching (that per-row fetch WAS
/// the N+1). 0 is a real count and renders `0 msgs`, never a hidden line.
String sessionMetaLine({required int? messageCount, required String when}) =>
    messageCount == null ? when : '$messageCount msgs · $when';

// -----------------------------------------------------------------------------
// Run state (the row's status dot)
// -----------------------------------------------------------------------------

/// Status dot state: `running` while a turn is in flight, `error` after a
/// failed/timeout terminal, `ok` otherwise.
enum SessionRunStatus { ok, running, error }

/// Tracks which sessions have a turn in flight, from the relay's own frames.
///
/// `agent_progress` frames on the progress lane are either ordinary progress
/// (a turn is running) or turn terminals ([isTurnTerminalPayload]: `turn_id`
/// AND `handler_case`). The chat notifier is NOT consulted: watching
/// `chatProvider(id)` for every row would construct a ChatNotifier — and its
/// WebSocket connect loop — per listed session.
///
/// Scope note: the relay only pushes a session's frames to connections that
/// subscribed to it, so rows the user has not opened mostly read `ok`. That is
/// the client's real knowledge, not a placeholder: `running` appears for every
/// session this client is subscribed to, and the active session is always among
/// them.
class SessionRunTracker extends StateNotifier<Map<String, SessionRunStatus>> {
  SessionRunTracker({required WebSocketService websocket})
    : super(const <String, SessionRunStatus>{}) {
    _sub = websocket.messageStream.listen(
      _onFrame,
      onError: (Object e) => debugPrint('[session-column] ws stream: $e'),
    );
  }

  StreamSubscription<Map<String, dynamic>>? _sub;

  void _onFrame(Map<String, dynamic> frame) {
    try {
      if (frame['type'] != WsEventTypes.agentProgress) return;
      final id = _sessionIdOf(frame);
      if (id == null) return;
      if (isTurnTerminalPayload(frame)) {
        final status = frame['status'];
        final statusText = status is String ? status : '';
        final settled =
            statusText == TurnTerminalEvent.statusCompleted ||
                statusText == TurnTerminalEvent.statusParked
            ? SessionRunStatus.ok
            : SessionRunStatus.error;
        state = {...state, id: settled};
        return;
      }
      if (state[id] == SessionRunStatus.running) return;
      state = {...state, id: SessionRunStatus.running};
    } catch (e) {
      // A malformed frame must never take the column down.
      debugPrint('[session-column] run frame: $e');
    }
  }

  /// Relay session id: `session_id` wins, `conversation_id` is the documented
  /// fallback (the GUI's own submits send only `conversation_id`).
  String? _sessionIdOf(Map<String, dynamic> frame) {
    final sid = frame['session_id'];
    if (sid is String && sid.isNotEmpty) return sid;
    final cid = frame['conversation_id'];
    if (cid is String && cid.isNotEmpty) return cid;
    return null;
  }

  @override
  void dispose() {
    _sub?.cancel();
    _sub = null;
    super.dispose();
  }
}

final sessionRunStatusProvider =
    StateNotifierProvider<SessionRunTracker, Map<String, SessionRunStatus>>(
      (ref) => SessionRunTracker(websocket: ref.watch(websocketProvider)),
    );

// -----------------------------------------------------------------------------
// Group collapse (hierarchy rework, owner pick 2026-12-26)
// -----------------------------------------------------------------------------

/// Per-project collapsed state for the session column's group headers.
/// A plain StateProvider holding a key -> bool map (NOT autoDispose): the
/// collapse choices persist for the app session — collapsing `alpha`, leaving
/// chat and coming back keeps it collapsed.
final sessionGroupCollapseProvider = StateProvider<Map<String, bool>>(
  (ref) => const {},
);

/// Aggregate badge row for a COLLAPSED project group: the same badge language
/// the session rows carry, aggregated. Counts come from the run-state map
/// (`running`/`error` — the row dot's states) and the review flag; a review
/// count renders `review xN` (x1 omits the multiplier), running/error counts
/// render only when non-zero.
List<String> groupAggregateBadges({
  required List<SessionRunStatus> runStates,
  required int reviewCount,
}) {
  final badges = <String>[];
  final running = runStates.where((s) => s == SessionRunStatus.running).length;
  final error = runStates.where((s) => s == SessionRunStatus.error).length;
  if (reviewCount > 0) {
    badges.add(reviewCount == 1 ? 'review' : 'review x$reviewCount');
  }
  if (running > 0) badges.add(running == 1 ? 'running' : 'running x$running');
  if (error > 0) badges.add(error == 1 ? 'error' : 'error x$error');
  return badges;
}

// -----------------------------------------------------------------------------
// Project grouping (re-implemented from the old sidebar, lines 688-1045)
// -----------------------------------------------------------------------------

/// One project bucket of the column: a header plus its sessions.
class SessionProjectGroup {
  const SessionProjectGroup({
    required this.projectKey,
    required this.label,
    required this.sessions,
  });

  /// Raw grouping key: a project id, a synthetic `path:<path>`, or '' for the
  /// active project's bucket.
  final String projectKey;

  /// Directory basename shown in the header, lowercase.
  final String label;

  /// Sessions, most recent first.
  final List<Session> sessions;
}

/// Normalise a filesystem path so equivalent paths from different sources
/// (trailing slash, case) land in one group. Best-effort lexicographic
/// normalisation, exactly as the sidebar does it.
String normaliseProjectPath(String p) {
  var n = p.trim();
  while (n.length > 1 && n.endsWith('/')) {
    n = n.substring(0, n.length - 1);
  }
  return n.toLowerCase();
}

String _pathOf(Session s) {
  final p = s.projectPath ?? s.detectionContext?.cwd ?? '';
  return p;
}

String _basename(String path) {
  final parts = path.split('/').where((s) => s.isNotEmpty).toList();
  return parts.isEmpty ? path : parts.last;
}

/// Group [sessions] by project, strongest identity first.
///
/// [activeProject] resolves display names and absorbs sessions that carry no
/// project information at all (the daemon's working project).
List<SessionProjectGroup> groupSessionsByProject(
  List<Session> sessions, {
  Project? activeProject,
}) {
  final byProject = <String, List<Session>>{};

  // Pass 1 — path -> projectId, from sessions carrying both, plus the active
  // project. `putIfAbsent` keeps the first (most recent) binding.
  final pathToProjectId = <String, String>{};
  if (activeProject != null && activeProject.localPath.isNotEmpty) {
    pathToProjectId[normaliseProjectPath(activeProject.localPath)] =
        activeProject.id;
  }
  for (final session in sessions) {
    final pid = session.projectId;
    if (pid == null || pid.isEmpty) continue;
    final p = _pathOf(session);
    if (p.isNotEmpty) {
      pathToProjectId.putIfAbsent(normaliseProjectPath(p), () => pid);
    }
  }

  // Pass 2 — assign each session a grouping key.
  for (final session in sessions) {
    String key = session.projectId ?? '';
    if (key.isEmpty) {
      final path = _pathOf(session);
      if (path.isNotEmpty) {
        final matched = pathToProjectId[normaliseProjectPath(path)];
        // Key the synthetic bucket on the NORMALISED path: '/a/b/' and
        // '/a/b' are the same project and must not split into two headers.
        key = matched ?? 'path:${normaliseProjectPath(path)}';
      } else if (activeProject != null) {
        key = activeProject.id;
      }
    }
    byProject.putIfAbsent(key, () => <Session>[]).add(session);
  }

  // Display names: active project first, then the path basename.
  final labels = <String, String>{};
  if (activeProject != null) {
    labels[activeProject.id] = _basename(activeProject.name);
  }
  for (final entry in byProject.entries) {
    if (labels.containsKey(entry.key)) continue;
    final String? path = entry.key.startsWith('path:')
        ? entry.key.substring(5)
        : (_pathOf(entry.value.first).isEmpty
              ? null
              : _pathOf(entry.value.first));
    if (path != null && path.isNotEmpty) {
      labels[entry.key] = _basename(path);
    } else if (entry.key.isNotEmpty) {
      labels[entry.key] = entry.key.length > 8
          ? entry.key.substring(0, 8)
          : entry.key;
    }
  }

  int byRecency(Session a, Session b) =>
      (b.lastActivity ?? b.createdAt).compareTo(a.lastActivity ?? a.createdAt);

  final groups = <SessionProjectGroup>[];
  for (final entry in byProject.entries) {
    if (entry.key.isEmpty) continue; // the no-project bucket, handled below
    groups.add(
      SessionProjectGroup(
        projectKey: entry.key,
        label: (labels[entry.key] ?? entry.key).toLowerCase(),
        sessions: List<Session>.from(entry.value)..sort(byRecency),
      ),
    );
  }

  final noProject = byProject[''];
  if (noProject != null && noProject.isNotEmpty) {
    final fallback = activeProject != null
        ? _basename(activeProject.name)
        : 'no project';
    groups.add(
      SessionProjectGroup(
        projectKey: '',
        label: fallback.toLowerCase(),
        sessions: List<Session>.from(noProject)..sort(byRecency),
      ),
    );
  }

  groups.sort((a, b) {
    final aTime = a.sessions.isEmpty
        ? DateTime(1970)
        : (a.sessions.first.lastActivity ?? a.sessions.first.createdAt);
    final bTime = b.sessions.isEmpty
        ? DateTime(1970)
        : (b.sessions.first.lastActivity ?? b.sessions.first.createdAt);
    return bTime.compareTo(aTime);
  });

  return groups;
}

/// Row sub-line timestamp: `just now`, `4m`, `3h`, `2d`.
String relativeSessionTime(DateTime when, {DateTime? now}) {
  final nowLocal = now ?? DateTime.now();
  final diff = nowLocal.difference(when);
  if (diff.inSeconds < 60) return 'just now';
  if (diff.inMinutes < 60) return '${diff.inMinutes}m';
  if (diff.inHours < 24) return '${diff.inHours}h';
  return '${diff.inDays}d';
}

// -----------------------------------------------------------------------------
// The column
// -----------------------------------------------------------------------------

/// Persistent session context column: header, filter pills, project-grouped
/// session rows. Reads the session list, the active session, the pending
/// counters and the run-state map; writes [activeSessionProvider] only.
class SessionColumn extends ConsumerWidget {
  const SessionColumn({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);
    final sessionState = ref.watch(sessionProvider);
    final activeSession = ref.watch(activeSessionProvider);
    // activeProjectProvider (plain state) rather than resolveActiveProject
    // Provider: resolving would fire a projects GET from inside the widget
    // build, and the column only needs the binding to name the
    // no-project bucket and to merge path-only sessions under it.
    final activeProject = ref.watch(activeProjectProvider);
    final filter = ref.watch(sessionFilterProvider);
    final runStates = ref.watch(sessionRunStatusProvider);

    // The review queue carries no session attribution: the claim count is the
    // daemon-global pending total, so it can only be attributed to the session
    // the user actually has open. Watched ONLY for the `needs review` pill —
    // the other two filters must not fetch pending counters at all.
    final activeId = activeSession?.id ?? '';
    final claims = filter == SessionFilter.needsReview
        ? (ref.watch(memoryReviewPendingProvider).valueOrNull ?? 0)
        : 0;

    final visible = sessionState.sessions
        .where(
          (s) => _passesFilter(ref, s, filter, activeId, runStates, claims),
        )
        .toList();

    // In-flight marker (owner ask: explicit loading states). The column's
    // only fetch-driven branch is the `needs review` filter's per-session
    // pending counts — rendered with a thin top bar; `all`/`active` are
    // pure client-side filters and never light it.
    final loading =
        filter == SessionFilter.needsReview && sessionState.isLoading;

    return Container(
      key: const ValueKey('session-column'),
      width: kSessionColumnWidth,
      // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
      // column is transparent over the shell-level BackgroundImage (the
      // pre-remake sidebar drew the image behind itself via
      // TintedBackgroundImage; the shell mount replaces that per-surface
      // layer), so no opaque surface fill here.
      decoration: BoxDecoration(
        border: Border(right: BorderSide(color: palette.border, width: 1)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          // Create-failure feedback channel (repo convention): the chat pane
          // mounts no StatusBar, so the `+ new` menu's `create failed: …`
          // messages render here or nowhere.
          const TransientStatusLine(),
          _header(context, ref, palette, sessionState.sessions.length),
          _filterRow(ref, palette, filter),
          if (loading) const LoadBar(),
          Expanded(
            child: sessionState.error != null
                ? SingleChildScrollView(
                    child: ErrorText(message: sessionState.error!),
                  )
                : visible.isEmpty
                ? _empty(context, ref, palette, sessionState.isLoading)
                : _list(
                    context,
                    ref,
                    palette,
                    visible,
                    activeProject,
                    activeId,
                  ),
          ),
        ],
      ),
    );
  }

  /// `+ new` — opens the new-session MODAL browser (owner pick 2026-12-26,
  /// mockup 203; supersedes the deleted new_session_menu.dart dropdown).
  /// Creates + activates the picked session directly; never navigates (the
  /// chat pane follows [activeSessionProvider] on its own).
  void _requestNewSession(BuildContext context, WidgetRef ref) {
    unawaited(showNewSessionModal(context, ref));
  }

  /// Filter application. `all` and `active` read already-cached state;
  /// `needs review` is the only branch that reads a per-session pending
  /// counter, so no pending-changes request is made while another pill is lit.
  bool _passesFilter(
    WidgetRef ref,
    Session session,
    SessionFilter filter,
    String activeId,
    Map<String, SessionRunStatus> runStates,
    int claims,
  ) {
    switch (filter) {
      case SessionFilter.all:
        return true;
      case SessionFilter.active:
        return session.id == activeId ||
            runStates[session.id] == SessionRunStatus.running;
      case SessionFilter.needsReview:
        // STAGGERED read (see needsReviewPendingChangesProvider): this pill
        // is the one surface that fans a registry GET out across EVERY
        // listed session in one frame — the spread keeps the burst inside
        // the daemon limiter's budget. Rows still resolving count as 0
        // until their slot lands.
        final changes =
            ref
                .watch(needsReviewPendingChangesProvider(session.id))
                .valueOrNull ??
            0;
        return sessionNeedsReview(
          pendingChanges: changes,
          pendingClaims: session.id == activeId ? claims : 0,
        );
    }
  }

  Widget _header(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette,
    int count,
  ) {
    return Container(
      padding: const EdgeInsets.fromLTRB(12, 10, 8, 8),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border, width: 1)),
      ),
      child: Row(
        children: [
          Text(
            'sessions',
            style: TextStyle(
              fontSize: 11,
              letterSpacing: 0.8,
              fontWeight: FontWeight.w600,
              color: palette.textPrimary,
            ),
          ),
          const SizedBox(width: 6),
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
            decoration: BoxDecoration(
              border: Border.all(color: palette.border),
              borderRadius: BorderRadius.circular(8),
            ),
            child: Text(
              '$count',
              style: TextStyle(fontSize: 9, color: palette.textMuted),
            ),
          ),
          const Spacer(),
          _NewSessionButton(
            palette: palette,
            onPressed: () => _requestNewSession(context, ref),
            keyName: 'session-new',
          ),
          // `<<` collapse affordance (owner pick 2026-12-26, mockup 203 puts
          // it in the sidebar header): wired to the shell's
          // [guiColumnOpenProvider], collapsing to the same chevron-strip
          // reopen state the shell renders (gui_shell.dart).
          Semantics(
            button: true,
            label: 'collapse sessions sidebar',
            child: InkWell(
              key: const ValueKey('session-column-collapse'),
              onTap: () =>
                  ref.read(guiColumnOpenProvider.notifier).state = false,
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 2),
                child: Text(
                  '<<',
                  style: TextStyle(
                    fontSize: 11,
                    fontWeight: FontWeight.w600,
                    color: palette.textMuted,
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }

  Widget _filterRow(WidgetRef ref, AppPalette palette, SessionFilter current) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
      // Wrap, not Row: at the 240px minimum column width the three pills do
      // not fit on one line, and a hard Row would overflow.
      child: Wrap(
        spacing: 6,
        runSpacing: 6,
        children: [
          for (final filter in SessionFilter.values)
            _FilterPill(
              palette: palette,
              label: sessionFilterLabel(filter),
              keyName: sessionFilterKey(filter),
              selected: filter == current,
              onTap: () =>
                  ref.read(sessionFilterProvider.notifier).state = filter,
            ),
        ],
      ),
    );
  }

  Widget _empty(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette,
    bool loading,
  ) {
    return Column(
      mainAxisAlignment: MainAxisAlignment.center,
      children: [
        // First-load vs genuinely-empty distinction (owner ask): a session
        // list still fetching renders the in-flight marker, never a bare
        // 'no sessions' that reads as data loss.
        if (loading)
          const InlineSpinner(size: 16)
        else
          Text(
            'no sessions',
            style: TextStyle(fontSize: 11, color: palette.textMuted),
          ),
        const SizedBox(height: 6),
        _NewSessionButton(
          palette: palette,
          onPressed: () => _requestNewSession(context, ref),
          keyName: 'session-new-empty',
        ),
      ],
    );
  }

  Widget _list(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette,
    List<Session> visible,
    Project? activeProject,
    String activeId,
  ) {
    final groups = groupSessionsByProject(
      visible,
      activeProject: activeProject,
    );
    // Group keys are the directory basename (the gate contract). Two
    // projects can share a basename, so later collisions get a numeric
    // suffix instead of duplicating a global key.
    final usedLabels = <String, int>{};
    // Hierarchy rework (2026-12-26): per-project collapse. Read once per
    // build; header taps write through the same provider.
    final collapsed = ref.watch(sessionGroupCollapseProvider);
    final runStates = ref.watch(sessionRunStatusProvider);
    // Project identity for the info dialog: the group key is a project id
    // when one exists, so match it against a per-group cached fetch
    // ([projectStatusProvider] family — list + status, degraded to empty on
    // error). Kept off the widget's own build loop: each header watches its
    // own family slot, and a miss just degrades the dialog to path-only
    // identity (synthetic path buckets never match).
    //
    // `Project?` lookup happens inside _groupHeader via [ref], see below.

    final children = <Widget>[];
    for (final group in groups) {
      final seen = (usedLabels[group.label] ?? 0) + 1;
      usedLabels[group.label] = seen;
      final keyName = seen == 1
          ? 'session-group-${group.label}'
          : 'session-group-${group.label}-$seen';
      final isCollapsed = collapsed[group.projectKey] ?? false;
      children.add(
        _groupHeader(
          context,
          ref,
          palette,
          group: group,
          keyName: keyName,
          collapsed: isCollapsed,
          runStates: runStates,
        ),
      );
      if (isCollapsed) continue;
      for (final session in group.sessions) {
        children.add(
          _SessionRow(
            key: ValueKey('session-row-${session.id}'),
            session: session,
            selected: session.id == activeId,
            onTap: () =>
                ref.read(activeSessionProvider.notifier).state = session,
          ),
        );
      }
    }

    return ListView(
      padding: const EdgeInsets.only(bottom: 8),
      children: children,
    );
  }

  /// Group header, hierarchy rework (2026-12-26): `+/-` collapse toggle,
  /// project name, aggregate badge row when collapsed (review/running/error,
  /// the rows' own badge language), session count, and an `i` info button
  /// opening the project dialog.
  Widget _groupHeader(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette, {
    required SessionProjectGroup group,
    required String keyName,
    required bool collapsed,
    required Map<String, SessionRunStatus> runStates,
  }) {
    // Project identity for the info dialog: resolve lazily from the group's
    // own sessions (a project-id group's first session carries projectId +
    // projectPath) plus the active project; no extra GET is fired from the
    // header build. The dialog renders the group's real path/id from session
    // data; a Project row is matched when one is already in state.
    final activeProject = ref.watch(activeProjectProvider);
    Project? project;
    if (group.projectKey.isNotEmpty &&
        !group.projectKey.startsWith('path:') &&
        activeProject?.id == group.projectKey) {
      project = activeProject;
    }
    final badges = collapsed
        ? groupAggregateBadges(
            runStates: [
              for (final s in group.sessions)
                runStates[s.id] ?? SessionRunStatus.ok,
            ],
            // The review queue carries no session attribution (see the
            // filter's comment): an aggregate `review xN` can only come from
            // per-session knowledge, which the column caches in the
            // staggered provider family. A session still resolving counts 0.
            reviewCount: group.sessions
                .where(
                  (s) =>
                      (ref
                              .watch(needsReviewPendingChangesProvider(s.id))
                              .valueOrNull ??
                          0) >
                      0,
                )
                .length,
          )
        : const <String>[];

    return Container(
      key: ValueKey(keyName),
      padding: const EdgeInsets.fromLTRB(8, 8, 4, 4),
      child: Row(
        children: [
          // `+/-` collapse toggle. `Semantics(label:)` carries the state
          // ("expand project x" / "collapse project x").
          Semantics(
            button: true,
            label:
                '${collapsed ? 'expand' : 'collapse'} project ${group.label}',
            child: InkWell(
              key: ValueKey('$keyName-collapse'),
              onTap: () {
                final map = {...ref.read(sessionGroupCollapseProvider)};
                // Toggle; absent == expanded (the default).
                map[group.projectKey] = !collapsed;
                ref.read(sessionGroupCollapseProvider.notifier).state = map;
              },
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text(
                  collapsed ? '+' : '–',
                  style: TextStyle(
                    fontSize: 11,
                    fontWeight: FontWeight.w700,
                    color: palette.textMuted,
                  ),
                ),
              ),
            ),
          ),
          const SizedBox(width: 4),
          Expanded(
            child: Text(
              group.label,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 10,
                letterSpacing: 0.6,
                color: palette.textMuted,
              ),
            ),
          ),
          if (badges.isNotEmpty) ...[
            const SizedBox(width: 4),
            for (final badge in badges)
              Container(
                key: ValueKey('$keyName-badge-$badge'),
                margin: const EdgeInsets.only(right: 3),
                padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
                decoration: BoxDecoration(
                  border: Border.all(color: palette.border),
                  borderRadius: BorderRadius.circular(3),
                ),
                child: Text(
                  badge,
                  style: TextStyle(
                    fontSize: 8.5,
                    fontWeight: FontWeight.w700,
                    color: palette.textMuted,
                  ),
                ),
              ),
          ],
          const SizedBox(width: 2),
          Text(
            '${group.sessions.length}',
            style: TextStyle(fontSize: 9, color: palette.textMuted),
          ),
          const SizedBox(width: 2),
          // `i` — project info dialog (path/id/count/last activity).
          Semantics(
            button: true,
            label: 'project info for ${group.label}',
            child: InkWell(
              key: ValueKey('$keyName-info'),
              onTap: () => unawaited(
                showProjectInfoDialog(
                  context,
                  groupName: group.label,
                  projectKey: group.projectKey,
                  project: project,
                  sessions: group.sessions,
                ),
              ),
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 3, vertical: 1),
                child: Text(
                  'i',
                  style: TextStyle(
                    fontSize: 10,
                    fontStyle: FontStyle.italic,
                    color: palette.textMuted,
                  ),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// One filter pill: lowercase label, primary outline when lit.
class _FilterPill extends StatelessWidget {
  const _FilterPill({
    required this.palette,
    required this.label,
    required this.keyName,
    required this.selected,
    required this.onTap,
  });

  final AppPalette palette;
  final String label;
  final String keyName;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      selected: selected,
      child: InkWell(
        key: ValueKey(keyName),
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
          decoration: BoxDecoration(
            color: selected ? palette.surfaceAlt : null,
            border: Border.all(
              color: selected ? palette.primary : palette.border,
            ),
            borderRadius: BorderRadius.circular(9),
          ),
          child: Text(
            label,
            style: TextStyle(
              fontSize: 10,
              color: selected ? palette.primary : palette.textMuted,
            ),
          ),
        ),
      ),
    );
  }
}

/// `+ new` action — drops the new-session project menu (see
/// `SessionColumn._requestNewSession` / new_session_menu.dart).
class _NewSessionButton extends StatelessWidget {
  const _NewSessionButton({
    required this.palette,
    required this.onPressed,
    required this.keyName,
  });

  final AppPalette palette;
  final VoidCallback onPressed;
  final String keyName;

  @override
  Widget build(BuildContext context) {
    return Semantics(
      button: true,
      child: InkWell(
        key: ValueKey(keyName),
        onTap: onPressed,
        child: Padding(
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 2),
          child: Text(
            '+ new',
            style: TextStyle(fontSize: 10, color: palette.primary),
          ),
        ),
      ),
    );
  }
}

/// One session row: status dot, ellipsised name, `N msgs · when` sub-line.
///
/// Selected rows take the `surfaceAlt` wash plus a 3px `primary` left rule,
/// and expose `Semantics(selected: true)` (the web `aria-current` equivalent).
class _SessionRow extends ConsumerWidget {
  const _SessionRow({
    super.key,
    required this.session,
    required this.selected,
    required this.onTap,
  });

  final Session session;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);
    final runStatus =
        ref.watch(sessionRunStatusProvider)[session.id] ?? SessionRunStatus.ok;
    final when = relativeSessionTime(session.lastActivity ?? session.createdAt);
    final meta = sessionMetaLine(
      messageCount: session.messageCount,
      when: when,
    );
    final title = session.title.isEmpty ? 'unnamed' : session.title;

    return Semantics(
      selected: selected,
      button: true,
      child: InkWell(
        onTap: onTap,
        child: Container(
          height: kSessionRowHeight,
          decoration: BoxDecoration(
            color: selected ? palette.surfaceAlt : null,
            border: Border(
              left: BorderSide(
                color: selected
                    ? palette.primary
                    : CyberpunkColors.blackTransparent(0.0),
                width: kSessionRowRuleWidth,
              ),
            ),
          ),
          padding: const EdgeInsets.only(left: 9, right: 10, top: 7, bottom: 7),
          child: Row(
            crossAxisAlignment: CrossAxisAlignment.center,
            children: [
              _statusDot(palette, runStatus),
              const SizedBox(width: 8),
              Expanded(
                child: Column(
                  mainAxisAlignment: MainAxisAlignment.center,
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      title,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 11.5,
                        color: selected
                            ? palette.textPrimary
                            : palette.textPrimary.withValues(alpha: 0.88),
                      ),
                    ),
                    const SizedBox(height: 2),
                    Text(
                      meta,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(fontSize: 10, color: palette.textMuted),
                    ),
                  ],
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _statusDot(AppPalette palette, SessionRunStatus status) {
    final color = switch (status) {
      // In-progress accents are `secondary` in the new shell (GUI-C3).
      SessionRunStatus.running => palette.secondary,
      SessionRunStatus.error => palette.error,
      // `ok` stays quiet: accents are reserved, a green dot on every row
      // would spend the palette's budget on a non-event.
      SessionRunStatus.ok => palette.textMuted,
    };
    return Container(
      width: 6,
      height: 6,
      decoration: BoxDecoration(color: color, shape: BoxShape.circle),
    );
  }
}
