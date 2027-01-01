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
// chat pane follow from that provider (leaf 01-01 wires them). PIN UPDATED
// 2026-12-26 (consolidation wave A): row taps still only select; the ROW
// CRUD writes (rename/archive/unarchive/delete) now go through the context
// menu — selection and menu actions are separate gestures.
//
// Consolidation wave A (2026-12-26): the column absorbs the sessions tab's
// ROW-LEVEL capabilities (staged plan in
// .scratch/consolidation-plan-vs-mockup-review.md, steps 1/3/4/5) — per-row
// context menu (rename/archive/unarchive/delete permanently/copy-id, with
// the tab's verbatim confirmations), the per-session detail dialog
// (session_detail_dialog.dart), M14 keyboard navigation + the AX-1
// context-menu key, the origin-filter dropdown, and the scoped-search
// hand-off. Hierarchy/collapse/badges/`<<`/`+ new` modal are untouched.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart'
    show
        Clipboard,
        ClipboardData,
        HardwareKeyboard,
        KeyDownEvent,
        LogicalKeyboardKey;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/router.dart';
import '../../../core/session_steer.dart';
import '../../../dialogs/fork_session_dialog.dart' show showForkSessionDialog;
import '../../../dialogs/rename_session_dialog.dart'
    show showRenameSessionDialog;
import '../../../models/api_models.dart';
import '../../../models/collection.dart';
import '../../../providers/automation_provider.dart';
import '../../../providers/providers.dart';
import '../../../providers/status_message_provider.dart' show showStatusMessage;
// Also re-exports the WS event models/helpers used below (WsEventTypes,
// TurnTerminalEvent, isTurnTerminalPayload).
import '../../../services/websocket_service.dart';
import '../../../services/session_notifier.dart'
    show originFilterModes, SessionState;
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import '../../../theme/typography.dart' show CyberpunkTypography;
import '../../automations/automations_tab.dart'
    show
        AutomationFilter,
        activeAutomationProvider,
        automationFilterProvider,
        automationSearchProvider;
import '../surface_kit.dart' show surfaceErrorLine;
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
import 'new_collection_dialog.dart';
import 'collections_lane.dart';
import 'project_info_dialog.dart';
// Per-session detail dialog (consolidation wave A, 2026-12-26): the row
// hover `i` opens this over the chat pane. It COEXISTS with the right
// context drawer by owner ruling — this is the quick per-session drill; the
// drawer session tab (another wave) is the persistent context.
import 'session_detail_dialog.dart';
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

/// The three column filter pills: `all | active | needs review`.
/// PIN UPDATED 2026-12-26 (consolidation wave A): a fourth control — the
/// origin dropdown (all/human/voice/employee/agent/other) — now composes
/// with these pills in the filter row (daemon-side filtering, see
/// [SessionNotifier.setOriginFilter]); the pill set itself is unchanged.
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
    this.kind = SessionGroupKind.project,
  });

  /// Raw grouping key: a project id, a synthetic `path:<path>`, '' for the
  /// active project's bucket, or `emp:<id>` / `agent:<id>` in the identity
  /// feed and lane modes.
  final String projectKey;

  /// Directory basename shown in the header, lowercase.
  final String label;

  /// Sessions, most recent first.
  final List<Session> sessions;

  /// Which owner this group is keyed by (session-citizens decision A).
  final SessionGroupKind kind;
}

/// Group owner kind for the column's identity feed and lane modes.
enum SessionGroupKind { project, employee, agent }

/// Session column grouping mode (session-citizens decision A, 2026-12-28):
/// identity feed is the default; three lanes and project-only are config
/// options persisted under `gui.session_column_grouping`.
enum SessionColumnMode { identityFeed, lanes, projectOnly }

/// Persisted preference key (client-side prefs, beside `gui_layout`).
const String kSessionColumnGroupingPref = 'gui_session_column_grouping';

/// Parse a persisted grouping value; unknown/absent = identity feed.
SessionColumnMode sessionColumnModeFromString(String? v) {
  switch (v) {
    case 'lanes':
      return SessionColumnMode.lanes;
    case 'project':
    case 'project_only':
      return SessionColumnMode.projectOnly;
    default:
      return SessionColumnMode.identityFeed;
  }
}

/// Persisted value for a mode.
String sessionColumnModeToPref(SessionColumnMode m) => switch (m) {
  SessionColumnMode.identityFeed => 'identity_feed',
  SessionColumnMode.lanes => 'lanes',
  SessionColumnMode.projectOnly => 'project_only',
};

/// Lowercase menu label for a mode.
String sessionColumnModeLabel(SessionColumnMode m) => switch (m) {
  SessionColumnMode.identityFeed => 'identity feed',
  SessionColumnMode.lanes => 'three lanes',
  SessionColumnMode.projectOnly => 'project only',
};

/// Column grouping mode. Initialised from StorageService, written back by the
/// column's grouping menu.
final sessionColumnModeProvider = StateProvider<SessionColumnMode>((ref) {
  final raw = ref.read(storageProvider).getString(kSessionColumnGroupingPref);
  return sessionColumnModeFromString(raw);
});

/// Selected lane in [SessionColumnMode.lanes] (`projects` | `employees` |
/// `agents`). Persisted under [kSessionColumnLanePref] on change.
final sessionColumnLaneProvider = StateProvider<String>((ref) {
  final raw = ref.read(storageProvider).getString(kSessionColumnLanePref);
  if (raw == 'employees') return 'employees';
  if (raw == 'agents') return 'agents';
  return 'projects';
});

/// Column view lane (plan 20261228-collections, master C5): the session
/// column header switches between `sessions` (the feed) and `collections`
/// (the collections lane + filtered feed). Separate axis from
/// [SessionColumnMode] — it never overloads the grouping enum.
enum SessionColumnViewLane { sessions, collections }

/// Persisted preference key for the column lane tab (`projects` |
/// `employees` | `agents`).
const String kSessionColumnLanePref = 'gui_session_column_lane';

/// Persisted preference key for the view lane (`sessions` | `collections`).
/// Kept separate from [kSessionColumnLanePref]: the two used the same key
/// until 2026-12-29, so picking collections persisted 'collections' as a
/// column lane and picking a lane wiped the view-lane choice.
const String kSessionColumnViewLanePref = 'gui_session_column_view_lane';

/// Current view lane. Initialised from StorageService like the grouping mode.
final sessionColumnViewLaneProvider = StateProvider<SessionColumnViewLane>((
  ref,
) {
  // View lane defaults to sessions. The old shared key
  // (kSessionColumnLanePref) is NOT read here: it can hold a lane value
  // ('projects'/'employees'/'agents') or a stale 'collections' from before
  // the key split, and either would reopen the column on the wrong tab.
  final raw = ref.read(storageProvider).getString(kSessionColumnViewLanePref);
  return raw == 'collections'
      ? SessionColumnViewLane.collections
      : SessionColumnViewLane.sessions;
});

/// Narrow [sessions] to the active collection's members when a collection
/// filter is set (C5). Unknown/cleared collection id leaves the list intact.
List<Session> filterSessionsByCollection(
  List<Session> sessions,
  SessionState state,
) {
  final id = state.activeCollectionId;
  if (id == null || id.isEmpty) return sessions;
  Collection? active;
  for (final c in state.collections) {
    if (c.id == id) {
      active = c;
      break;
    }
  }
  if (active == null) return sessions;
  final members = active.memberIds;
  return sessions.where((s) => members.contains(s.id)).toList(growable: false);
}

/// Collections-lane member filter (owner UI correction 2026-12-29): the
/// collections lane renders session rows ONLY for the active collection's
/// members. With no active collection (or an unknown id) it returns an empty
/// list — never the full feed.
List<Session> collectionMemberSessions(
  List<Session> sessions,
  SessionState state,
) {
  final id = state.activeCollectionId;
  if (id == null || id.isEmpty) return const <Session>[];
  Collection? active;
  for (final c in state.collections) {
    if (c.id == id) {
      active = c;
      break;
    }
  }
  if (active == null) return const <Session>[];
  final members = active.memberIds;
  return sessions.where((s) => members.contains(s.id)).toList(growable: false);
}

/// True when the active collection id names a real collection (collections
/// lane: decides hint vs member feed).
bool hasActiveCollection(SessionState state) {
  final id = state.activeCollectionId;
  if (id == null || id.isEmpty) return false;
  return state.collections.any((c) => c.id == id);
}

/// Voice sessions live on the employee page (calls tab, decision B3), never in
/// the session column.
bool isVoiceSession(Session s) => s.origin.trim().toLowerCase() == 'voice';

int _byRecency(Session a, Session b) =>
    (b.lastActivity ?? b.createdAt).compareTo(a.lastActivity ?? a.createdAt);

/// Build identity-feed groups (default mode): project groups (every
/// non-employee-origin session, agent children included) followed by employee
/// groups keyed by owner id (`emp:<id>`).
List<SessionProjectGroup> groupSessionsByIdentityFeed(
  List<Session> sessions, {
  Project? activeProject,
  Map<String, String> agentNames = const {},
}) {
  final projectInput = sessions
      .where((s) => s.origin.trim().toLowerCase() != 'employee')
      .toList();
  final projectGroups = [
    for (final g in groupSessionsByProject(
      projectInput,
      activeProject: activeProject,
    ))
      SessionProjectGroup(
        projectKey: g.projectKey,
        label: g.label,
        sessions: g.sessions,
        kind: SessionGroupKind.project,
      ),
  ];
  final employeeGroups = _ownerGroups(
    sessions.where((s) => s.origin.trim().toLowerCase() == 'employee'),
    kind: SessionGroupKind.employee,
    keyPrefix: 'emp:',
    agentNames: agentNames,
  );
  return [...projectGroups, ...employeeGroups];
}

/// Build agent-lane groups: agent-origin sessions grouped by calling agent.
List<SessionProjectGroup> groupSessionsByAgentOwner(
  List<Session> sessions, {
  Map<String, String> agentNames = const {},
}) {
  return _ownerGroups(
    sessions.where((s) => s.origin.trim().toLowerCase() == 'agent'),
    kind: SessionGroupKind.agent,
    keyPrefix: 'agent:',
    agentNames: agentNames,
  );
}

/// Lanes-mode project groups: project sessions only (employee- and
/// agent-origin sessions live in their own lanes).
List<SessionProjectGroup> groupSessionsForProjectsLane(
  List<Session> sessions, {
  Project? activeProject,
}) {
  final input = sessions
      .where(
        (s) =>
            s.origin.trim().toLowerCase() != 'employee' &&
            s.origin.trim().toLowerCase() != 'agent',
      )
      .toList();
  return [
    for (final g in groupSessionsByProject(input, activeProject: activeProject))
      SessionProjectGroup(
        projectKey: g.projectKey,
        label: g.label,
        sessions: g.sessions,
        kind: SessionGroupKind.project,
      ),
  ];
}

List<SessionProjectGroup> _ownerGroups(
  Iterable<Session> sessions, {
  required SessionGroupKind kind,
  required String keyPrefix,
  Map<String, String> agentNames = const {},
}) {
  final byOwner = <String, List<Session>>{};
  for (final s in sessions) {
    final owner = sessionOwnerId(s);
    final key = owner.isEmpty ? 'unknown' : owner;
    byOwner.putIfAbsent(key, () => <Session>[]).add(s);
  }
  final groups = <SessionProjectGroup>[];
  for (final entry in byOwner.entries) {
    final sorted = List<Session>.from(entry.value)..sort(_byRecency);
    final name = agentNames[entry.key] ?? entry.key;
    groups.add(
      SessionProjectGroup(
        projectKey: '$keyPrefix${entry.key}',
        label: name.toLowerCase(),
        sessions: sorted,
        kind: kind,
      ),
    );
  }
  groups.sort((a, b) {
    final at = a.sessions.isEmpty
        ? DateTime(1970)
        : (a.sessions.first.lastActivity ?? a.sessions.first.createdAt);
    final bt = b.sessions.isEmpty
        ? DateTime(1970)
        : (b.sessions.first.lastActivity ?? b.sessions.first.createdAt);
    return bt.compareTo(at);
  });
  return groups;
}

/// Display-name map from the agent roster (`id -> name`), used for owner
/// group labels and row owner chips.
Map<String, String> agentNameMap(List<Agent> agents) => {
  for (final a in agents)
    if (a.id.isNotEmpty) a.id: a.name.isEmpty ? a.id : a.name,
};

/// Automation jobs that belong to [group]'s project: by target session id, or
/// by `session_root` path (normalised) matching a session/active project path.
List<AutomationJobView> automationsForProjectGroup(
  SessionProjectGroup group,
  List<AutomationJobView> jobs, {
  Project? activeProject,
}) {
  if (group.kind != SessionGroupKind.project) return const [];
  final paths = <String>{};
  for (final s in group.sessions) {
    final p = _pathOf(s);
    if (p.isNotEmpty) paths.add(normaliseProjectPath(p));
  }
  if (activeProject != null &&
      activeProject.id == group.projectKey &&
      activeProject.localPath.isNotEmpty) {
    paths.add(normaliseProjectPath(activeProject.localPath));
  }
  if (group.projectKey.startsWith('path:')) {
    paths.add(group.projectKey.substring(5));
  }
  final ids = {for (final s in group.sessions) s.id};
  return jobs.where((j) {
    if (j.targetSessionId.isNotEmpty && ids.contains(j.targetSessionId)) {
      return true;
    }
    if (j.sessionRoot.isNotEmpty &&
        paths.contains(normaliseProjectPath(j.sessionRoot))) {
      return true;
    }
    return false;
  }).toList();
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

/// Resolve the registered [Project] behind a session-column group.
///
/// Group keys are the project id when known, else `path:<normalised path>`,
/// else `''` for sessions with no project info. Match the catalog by id first,
/// then by normalised path, then by any session's bound project/path. Returns
/// null for synthetic path groups with no registered project.
Project? projectForSessionGroup(
  SessionProjectGroup group,
  List<Project> projects,
  Project? activeProject,
) {
  if (group.kind != SessionGroupKind.project) return null;
  final key = group.projectKey;
  if (key.isNotEmpty && !key.startsWith('path:')) {
    for (final p in projects) {
      if (p.id == key) return p;
    }
    if (activeProject != null && activeProject.id == key) {
      return activeProject;
    }
  }
  if (key.startsWith('path:')) {
    final want = normaliseProjectPath(key.substring(5));
    if (activeProject != null &&
        activeProject.localPath.isNotEmpty &&
        normaliseProjectPath(activeProject.localPath) == want) {
      return activeProject;
    }
    for (final p in projects) {
      if (p.localPath.isNotEmpty && normaliseProjectPath(p.localPath) == want) {
        return p;
      }
    }
    return null;
  }
  for (final s in group.sessions) {
    final pid = s.projectId ?? '';
    if (pid.isNotEmpty) {
      if (activeProject != null && activeProject.id == pid) {
        return activeProject;
      }
      for (final p in projects) {
        if (p.id == pid) return p;
      }
    }
    final path = normaliseProjectPath(
      s.projectPath ?? s.detectionContext?.cwd ?? '',
    );
    if (path.isEmpty) continue;
    if (activeProject != null &&
        activeProject.localPath.isNotEmpty &&
        normaliseProjectPath(activeProject.localPath) == path) {
      return activeProject;
    }
    for (final p in projects) {
      if (p.localPath.isNotEmpty && normaliseProjectPath(p.localPath) == path) {
        return p;
      }
    }
  }
  return null;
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

/// Persistent session context column: header, filter pills + origin dropdown,
/// project-grouped session rows. Reads the session list, the active session,
/// the pending counters and the run-state map; writes [activeSessionProvider]
/// and the session CRUD notifier (wave A row capabilities).
///
/// Wave A keyboard model (M14, ported from the sessions tab): the column
/// holds a Focus that indexes the VISIBLE rows (group headers + the children
/// of expanded groups, in render order) — arrows move, enter activates a
/// session or toggles a header, the context-menu key / Ctrl+M opens the row
/// menu (AX-1). Collapsed groups' children are unreachable, exactly like the
/// tab's rule.
class SessionColumn extends ConsumerStatefulWidget {
  const SessionColumn({super.key});

  @override
  ConsumerState<SessionColumn> createState() => _SessionColumnState();
}

class _SessionColumnState extends ConsumerState<SessionColumn> {
  final FocusNode _focusNode = FocusNode();
  final ScrollController _listScroll = ScrollController();
  final Map<String, GlobalKey> _rowKeys = {};

  // Inline header search (owner UI correction 2026-12-29): the search icon
  // toggles a text box in the header. Sessions lane: semantic search via
  // POST /api/v1/search/semantic scoped to sessions, filtering rows to the
  // result session ids. Collections lane: client-side case-insensitive
  // substring over collection name + description (the semantic endpoint has
  // no collections scope).
  bool _searchOpen = false;
  final TextEditingController _searchController = TextEditingController();
  Timer? _searchDebounce;
  String _searchQuery = '';
  Set<String>? _searchSessionIds;
  String _searchError = '';
  int _searchEpoch = 0;

  /// Cursor into the visible-row list ([_visibleRows]) — M14.
  int _selectedIndex = 0;

  /// Active-session id the cursor was last synchronized to (FQ-2). Whenever
  /// the active session changes (tap, keyboard enter, provider restore or
  /// create) the cursor moves onto that session's row so there is ONE
  /// selection highlight; arrow keys move the cursor freely afterwards.
  String? _cursorActiveId;

  int _indexOfSessionRow(
    List<({SessionProjectGroup? group, Session? session})> rows,
    String sessionId,
  ) {
    for (var i = 0; i < rows.length; i++) {
      if (rows[i].session?.id == sessionId) return i;
    }
    return -1;
  }

  @override
  void dispose() {
    _searchDebounce?.cancel();
    _searchController.dispose();
    _focusNode.dispose();
    _listScroll.dispose();
    super.dispose();
  }

  String _rowIdentity(({SessionProjectGroup? group, Session? session}) row) =>
      row.session != null
      ? 'session:${row.session!.id}'
      : 'header:${row.group!.projectKey}';

  /// Keep the keyboard cursor row on screen: rows deeper than the viewport
  /// are not mounted by the ListView, so estimate the offset from the row
  /// metrics first, then snap to the real row once it is built.
  void _scrollToRow(
    List<({SessionProjectGroup? group, Session? session})> rows,
    int index,
  ) {
    if (index < 0 || index >= rows.length) return;
    final id = _rowIdentity(rows[index]);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      final ctx = _rowKeys[id]?.currentContext;
      if (ctx != null) {
        unawaited(
          Scrollable.ensureVisible(
            ctx,
            alignment: 0.5,
            duration: const Duration(milliseconds: 120),
            curve: Curves.easeOut,
          ),
        );
        return;
      }
      if (!_listScroll.hasClients) return;
      var offset = 0.0;
      for (var i = 0; i < index; i++) {
        offset += rows[i].session != null ? kSessionRowHeight : 32.0;
      }
      final target = (offset - 32).clamp(
        0.0,
        _listScroll.position.maxScrollExtent,
      );
      unawaited(
        _listScroll
            .animateTo(
              target,
              duration: const Duration(milliseconds: 120),
              curve: Curves.easeOut,
            )
            .whenComplete(() {
              if (!mounted) return;
              WidgetsBinding.instance.addPostFrameCallback((_) {
                if (!mounted) return;
                final newCtx = _rowKeys[id]?.currentContext;
                if (newCtx != null) {
                  unawaited(
                    Scrollable.ensureVisible(
                      newCtx,
                      alignment: 0.5,
                      duration: const Duration(milliseconds: 80),
                      curve: Curves.easeOut,
                    ),
                  );
                }
              });
            }),
      );
    });
  }

  /// Groups for the current grouping mode (identity feed default; lanes and
  /// project-only via configuration). `listen: false` reads are used from the
  /// keyboard path; build passes the same providers it watches.
  List<SessionProjectGroup> _groupsForSessions(
    WidgetRef ref,
    List<Session> visible, {
    required Project? activeProject,
  }) {
    final mode = ref.read(sessionColumnModeProvider);
    final names = agentNameMap(ref.read(agentProvider).agents);
    switch (mode) {
      case SessionColumnMode.projectOnly:
        return [
          for (final g in groupSessionsByProject(
            visible,
            activeProject: activeProject,
          ))
            SessionProjectGroup(
              projectKey: g.projectKey,
              label: g.label,
              sessions: g.sessions,
              kind: SessionGroupKind.project,
            ),
        ];
      case SessionColumnMode.identityFeed:
        return groupSessionsByIdentityFeed(
          visible,
          activeProject: activeProject,
          agentNames: names,
        );
      case SessionColumnMode.lanes:
        final lane = ref.read(sessionColumnLaneProvider);
        if (lane == 'employees') {
          return groupSessionsByIdentityFeed(
            visible,
            agentNames: names,
          ).where((g) => g.kind == SessionGroupKind.employee).toList();
        }
        if (lane == 'agents') {
          return groupSessionsByAgentOwner(visible, agentNames: names);
        }
        return groupSessionsForProjectsLane(
          visible,
          activeProject: activeProject,
        );
    }
  }

  /// One visible row of the column, built from the SAME grouping + collapse
  /// state the render uses, in render order (M14: keyboard indexes what the
  /// render shows, nothing hidden).
  List<({SessionProjectGroup? group, Session? session})> _visibleRows(
    List<SessionProjectGroup> groups,
    Map<String, bool> collapsed,
  ) {
    final rows = <({SessionProjectGroup? group, Session? session})>[];
    for (final group in groups) {
      rows.add((group: group, session: null));
      if (collapsed[group.projectKey] ?? false) continue;
      for (final session in group.sessions) {
        rows.add((group: group, session: session));
      }
    }
    return rows;
  }

  /// Copy the session id and report the real result (D-07). A failed
  /// platform-channel write must never print "copied".
  Future<void> _copySessionId(String id) async {
    try {
      await Clipboard.setData(ClipboardData(text: id));
      if (!mounted) return;
      showStatusMessage(ref, 'copied: ${id.toLowerCase()}');
    } catch (e) {
      if (!mounted) return;
      showStatusMessage(ref, 'copy failed: $e');
    }
  }

  /// Keyboard navigation (M14 + AX-1, ported from sessions_list.dart).
  KeyEventResult _handleKey(FocusNode node, KeyEvent event) {
    if (event is! KeyDownEvent || !node.hasFocus) {
      return KeyEventResult.ignored;
    }
    final palette = ref.read(paletteProvider);
    final sessionState = ref.read(sessionProvider);
    final collapsed = ref.read(sessionGroupCollapseProvider);
    final activeId = ref.read(activeSessionProvider)?.id ?? '';
    final runStates = ref.read(sessionRunStatusProvider);
    final filter = ref.read(sessionFilterProvider);
    final claims = filter == SessionFilter.needsReview
        ? (ref.read(memoryReviewPendingProvider).valueOrNull ?? 0)
        : 0;
    final viewLane = ref.read(sessionColumnViewLaneProvider);
    final pillFiltered = sessionState.sessions
        .where(
          (s) =>
              !isVoiceSession(s) &&
              _passesFilter(
                ref,
                s,
                filter,
                activeId,
                runStates,
                claims,
                listen: false,
              ),
        )
        .toList();
    final groups = _groupsForSessions(
      ref,
      _visibleSessions(pillFiltered, sessionState, viewLane),
      activeProject: ref.read(scopedProjectProvider),
    );
    final rows = _visibleRows(groups, collapsed);
    if (rows.isEmpty) return KeyEventResult.ignored;
    final maxIndex = rows.length - 1;
    final index = _selectedIndex.clamp(0, maxIndex);

    if (event.logicalKey == LogicalKeyboardKey.arrowDown) {
      final next = (index + 1).clamp(0, maxIndex);
      setState(() => _selectedIndex = next);
      _scrollToRow(rows, next);
      return KeyEventResult.handled;
    }
    if (event.logicalKey == LogicalKeyboardKey.arrowUp) {
      final next = (index - 1).clamp(0, maxIndex);
      setState(() => _selectedIndex = next);
      _scrollToRow(rows, next);
      return KeyEventResult.handled;
    }
    if (event.logicalKey == LogicalKeyboardKey.enter ||
        event.logicalKey == LogicalKeyboardKey.numpadEnter) {
      final row = rows[index];
      if (row.session != null) {
        ref.read(activeSessionProvider.notifier).state = row.session;
        return KeyEventResult.handled;
      }
      if (row.group != null) {
        // Header: toggle the group through the same provider the mouse
        // toggle writes (one source of truth), then fix the cursor up so it
        // cannot point at a child that just became hidden (TUI parity).
        final map = {...collapsed};
        map[row.group!.projectKey] =
            !(collapsed[row.group!.projectKey] ?? false);
        ref.read(sessionGroupCollapseProvider.notifier).state = map;
        setState(() {});
      }
      return KeyEventResult.handled;
    }
    // UX-1: keyboard path to the per-session detail dialog — `i` on the
    // cursor row mirrors the TUI session-detail key (sessions.go `case "i"`).
    if (event.logicalKey == LogicalKeyboardKey.keyI &&
        !HardwareKeyboard.instance.isControlPressed &&
        !HardwareKeyboard.instance.isAltPressed &&
        !HardwareKeyboard.instance.isMetaPressed) {
      final session = rows[index].session;
      if (session != null) {
        unawaited(showSessionDetailDialog(context, session));
        return KeyEventResult.handled;
      }
    }
    // AX-1 (qa-theme-ux-findings.md): keyboard path to the session context
    // menu — the context-menu key or Ctrl+M on the cursor row opens the
    // same rename/archive/delete menu the right-click and long-press use.
    final isContextMenuKey =
        event.logicalKey == LogicalKeyboardKey.contextMenu ||
        (event.logicalKey == LogicalKeyboardKey.keyM &&
            HardwareKeyboard.instance.isControlPressed);
    if (isContextMenuKey) {
      final session = rows[index].session;
      if (session != null) {
        _showContextMenu(context, ref, palette, session);
        return KeyEventResult.handled;
      }
    }
    return KeyEventResult.ignored;
  }

  /// Apply the inline-search session-id filter (sessions lane semantic
  /// results). Null = unfiltered; empty set = no rows.
  List<Session> _applySearchFilter(List<Session> sessions) {
    final ids = _searchSessionIds;
    if (ids == null) return sessions;
    return sessions.where((s) => ids.contains(s.id)).toList(growable: false);
  }

  /// Rows the column actually renders for the current view lane: sessions
  /// lane = pill filters + active-collection filter + semantic search ids;
  /// collections lane = ONLY the active collection's members (never
  /// non-members), plus the same pills/search composition.
  List<Session> _visibleSessions(
    List<Session> pillFiltered,
    SessionState state,
    SessionColumnViewLane viewLane,
  ) {
    if (viewLane == SessionColumnViewLane.collections) {
      return _applySearchFilter(collectionMemberSessions(pillFiltered, state));
    }
    return _applySearchFilter(filterSessionsByCollection(pillFiltered, state));
  }

  void _onSearchChanged(SessionColumnViewLane lane, String value) {
    if (lane == SessionColumnViewLane.collections) {
      // No semantic collections scope: filter collection rows client-side.
      _searchDebounce?.cancel();
      setState(() {
        _searchQuery = value;
        _searchError = '';
      });
      return;
    }
    _searchDebounce?.cancel();
    _searchDebounce = Timer(const Duration(milliseconds: 250), () {
      if (!mounted) return;
      unawaited(_runSessionSearch(value));
    });
  }

  void _onSearchSubmitted(SessionColumnViewLane lane, String value) {
    _searchDebounce?.cancel();
    if (lane == SessionColumnViewLane.collections) {
      setState(() {
        _searchQuery = value;
        _searchError = '';
      });
      return;
    }
    unawaited(_runSessionSearch(value));
  }

  Future<void> _runSessionSearch(String raw) async {
    final q = raw.trim();
    final epoch = ++_searchEpoch;
    if (q.isEmpty) {
      if (!mounted) return;
      setState(() {
        _searchQuery = '';
        _searchSessionIds = null;
        _searchError = '';
      });
      return;
    }
    if (mounted) {
      setState(() {
        _searchQuery = q;
        _searchError = '';
      });
    }
    try {
      final res = await ref
          .read(sdkClientProvider)
          .searchSemantic(query: q, scope: SearchScope.sessions);
      if (!mounted || epoch != _searchEpoch) return;
      final err = res.err.trim();
      if (err.isNotEmpty) {
        setState(() {
          _searchError = err.toLowerCase();
          _searchSessionIds = const <String>{};
        });
        return;
      }
      final ids = <String>{};
      for (final r in res.results) {
        if (r.type == SearchResultType.session) {
          ids.add(r.id);
        } else if (r.sessionId.isNotEmpty) {
          ids.add(r.sessionId);
        }
      }
      setState(() {
        _searchSessionIds = ids;
        _searchError = '';
      });
    } catch (e) {
      if (!mounted || epoch != _searchEpoch) return;
      setState(() {
        _searchError = '$e'.toLowerCase();
        _searchSessionIds = const <String>{};
      });
    }
  }

  void _clearSearch() {
    _searchDebounce?.cancel();
    _searchEpoch++;
    _searchController.clear();
    setState(() {
      _searchQuery = '';
      _searchSessionIds = null;
      _searchError = '';
    });
  }

  void _closeSearch() {
    _clearSearch();
    setState(() => _searchOpen = false);
  }

  void _toggleSearch() {
    if (_searchOpen) {
      _closeSearch();
      return;
    }
    setState(() => _searchOpen = true);
  }

  /// Switch the column view lane (C5): switching clears the active collection
  /// feed filter and any inline search (contextual search differs per lane);
  /// opening collections refreshes the list in the background.
  void _selectViewLane(WidgetRef ref, SessionColumnViewLane lane) {
    if (ref.read(sessionColumnViewLaneProvider) == lane) return;
    ref.read(sessionColumnViewLaneProvider.notifier).state = lane;
    unawaited(
      ref
          .read(storageProvider)
          .setString(
            kSessionColumnViewLanePref,
            lane == SessionColumnViewLane.collections
                ? 'collections'
                : 'sessions',
          ),
    );
    ref.read(sessionProvider.notifier).setActiveCollection(null);
    _searchDebounce?.cancel();
    _searchEpoch++;
    _searchController.clear();
    if (mounted) {
      setState(() {
        _searchOpen = false;
        _searchQuery = '';
        _searchSessionIds = null;
        _searchError = '';
      });
    }
    if (lane == SessionColumnViewLane.collections) {
      unawaited(ref.read(sessionProvider.notifier).loadCollections());
    }
  }

  /// Select a lane tab in three-lanes mode and persist it (C4).
  void _selectColumnLane(WidgetRef ref, String lane) {
    if (ref.read(sessionColumnLaneProvider) == lane) return;
    ref.read(sessionColumnLaneProvider.notifier).state = lane;
    unawaited(
      ref.read(storageProvider).setString(kSessionColumnLanePref, lane),
    );
  }

  /// Anchor a popup menu directly beneath the widget whose context is
  /// [anchorContext] (the shared geometry the filter popover and the `+`
  /// collection context menu share).
  RelativeRect _menuPositionBelow(BuildContext anchorContext) {
    var position = const RelativeRect.fromLTRB(0, 0, 0, 0);
    final box = anchorContext.findRenderObject();
    final overlayBox = Overlay.maybeOf(
      anchorContext,
    )?.context.findRenderObject();
    if (box is RenderBox &&
        box.hasSize &&
        overlayBox is RenderBox &&
        overlayBox.hasSize) {
      final topLeft = overlayBox.globalToLocal(box.localToGlobal(Offset.zero));
      final bottom = topLeft.dy + box.size.height;
      position = RelativeRect.fromLTRB(
        topLeft.dx.clamp(0.0, overlayBox.size.width),
        bottom.clamp(0.0, overlayBox.size.height),
        (overlayBox.size.width - topLeft.dx - box.size.width).clamp(
          0.0,
          overlayBox.size.width,
        ),
        (overlayBox.size.height - bottom).clamp(0.0, overlayBox.size.height),
      );
    }
    return position;
  }

  /// Compact-header filter popover (C4): one anchored popup holding status,
  /// origin and grouping. Outside tap and escape dismiss it (menu route).
  Future<void> _showFilterPopover(
    BuildContext anchorContext,
    WidgetRef ref,
  ) async {
    final palette = ref.read(paletteProvider);
    await showMenu<void>(
      context: anchorContext,
      position: _menuPositionBelow(anchorContext),
      color: palette.surfaceAlt,
      items: [
        PopupMenuItem<void>(
          enabled: false,
          padding: EdgeInsets.zero,
          height: 44,
          child: _SessionFilterPopover(palette: palette),
        ),
      ],
    );
  }

  /// Header `+` (owner UI correction 2026-12-29). Sessions lane: new-session
  /// modal. Collections lane with NO collection picked: the empty
  /// new-collection dialog directly. Collections lane WITH a picked
  /// collection: an anchored context menu offering `modify collection`
  /// (the same dialog prefilled in edit mode) and `new collection` (empty
  /// create dialog).
  Future<void> _onHeaderPlus(
    BuildContext anchorContext,
    WidgetRef ref, {
    required bool isCollections,
  }) async {
    if (!isCollections) {
      _requestNewSession(anchorContext, ref);
      return;
    }
    final state = ref.read(sessionProvider);
    Collection? active;
    final activeId = state.activeCollectionId;
    if (activeId != null && activeId.isNotEmpty) {
      for (final c in state.collections) {
        if (c.id == activeId) {
          active = c;
          break;
        }
      }
    }
    if (active == null) {
      unawaited(showNewCollectionDialog(anchorContext));
      return;
    }
    final palette = ref.read(paletteProvider);
    final choice = await showMenu<String>(
      context: anchorContext,
      position: _menuPositionBelow(anchorContext),
      color: palette.surfaceAlt,
      items: const [
        PopupMenuItem<String>(
          value: 'modify',
          key: ValueKey('session-collection-menu-modify'),
          height: 32,
          child: Text('modify collection'),
        ),
        PopupMenuItem<String>(
          value: 'new',
          key: ValueKey('session-collection-menu-new'),
          height: 32,
          child: Text('new collection'),
        ),
      ],
    );
    if (choice == null || !anchorContext.mounted) return;
    if (choice == 'new') {
      unawaited(showNewCollectionDialog(anchorContext));
    } else if (choice == 'modify') {
      unawaited(showNewCollectionDialog(anchorContext, collection: active));
    }
  }

  /// The feed body (error / empty / grouped list) shared by both view lanes.
  Widget _feed(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette,
    List<Session> visible,
    Project? activeProject,
    String activeId,
    SessionState sessionState,
  ) {
    if (sessionState.error != null) {
      // R4-01 (bughunt 2026-12-31 iter-2): the provider stores the raw
      // `e.toString()`, so render through surfaceErrorLine — no
      // `SdkApiException:` class prefix or `(HTTP n)` suffix in the UI.
      return SingleChildScrollView(
        child: ErrorText(message: surfaceErrorLine(sessionState.error!)),
      );
    }
    if (visible.isEmpty) {
      return _empty(context, ref, palette, sessionState.isLoading);
    }
    return Focus(
      key: const ValueKey('session-column-focus'),
      focusNode: _focusNode,
      onKeyEvent: _handleKey,
      child: _list(context, ref, palette, visible, activeProject, activeId),
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    final sessionState = ref.watch(sessionProvider);
    final activeSession = ref.watch(activeSessionProvider);
    // scopedProjectProvider: the project scope's active project (explicit
    // pick else the daemon-active project the top bar names), or null in
    // global scope. Watched so the column agrees with the top bar and
    // resolveActiveProjectProvider, without firing a projects GET in build.
    // In global scope no project is highlighted/aliased (all groups show).
    final activeProject = ref.watch(scopedProjectProvider);
    final filter = ref.watch(sessionFilterProvider);
    final runStates = ref.watch(sessionRunStatusProvider);
    final viewLane = ref.watch(sessionColumnViewLaneProvider);

    // The review queue carries no session attribution: the claim count is the
    // daemon-global pending total, so it can only be attributed to the session
    // the user actually has open. Watched ONLY for the `needs review` pill —
    // the other two filters must not fetch pending counters at all.
    final activeId = activeSession?.id ?? '';
    final claims = filter == SessionFilter.needsReview
        ? (ref.watch(memoryReviewPendingProvider).valueOrNull ?? 0)
        : 0;

    final pillFiltered = sessionState.sessions
        .where(
          (s) =>
              !isVoiceSession(s) &&
              _passesFilter(ref, s, filter, activeId, runStates, claims),
        )
        .toList();
    // Collections lane (owner correction 2026-12-29): only the active
    // collection's members render in the feed; no active collection renders
    // the empty hint instead of the full feed. Sessions lane keeps the
    // existing behaviour plus the inline semantic-search id filter.
    final visible = _visibleSessions(pillFiltered, sessionState, viewLane);
    final collectionActive = hasActiveCollection(sessionState);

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
          // ignore: prefer_const_constructors
          TransientStatusLine(),
          _header(context, ref, palette, viewLane),
          // ignore: prefer_const_constructors
          if (loading) LoadBar(),
          Expanded(
            child: viewLane == SessionColumnViewLane.collections
                ? Column(
                    children: [
                      CollectionsLane(searchQuery: _searchQuery),
                      Expanded(
                        child: collectionActive
                            ? _feed(
                                context,
                                ref,
                                palette,
                                visible,
                                activeProject,
                                activeId,
                                sessionState,
                              )
                            : _collectionsHint(palette),
                      ),
                    ],
                  )
                : _feed(
                    context,
                    ref,
                    palette,
                    visible,
                    activeProject,
                    activeId,
                    sessionState,
                  ),
          ),
        ],
      ),
    );
  }

  /// Collections lane with no picked collection: empty feed area + lowercase
  /// hint, never session rows (owner correction 2026-12-29).
  Widget _collectionsHint(AppPalette palette) {
    return Center(
      key: const ValueKey('collections-hint'),
      child: Padding(
        padding: const EdgeInsets.all(12),
        child: Text(
          'pick a collection to see its sessions',
          textAlign: TextAlign.center,
          style: TextStyle(fontSize: 11, color: palette.textMuted),
        ),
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

  // -------------------------------------------------------------------------
  // Row context menu + CRUD (consolidation wave A, 2026-12-26).
  //
  // Ported from sessions_list.dart (the sessions tab) so the column and the
  // tab stay behaviour-identical while both exist. The confirmation dialogs
  // are preserved VERBATIM (destructive actions must ask the same question
  // from every surface). Rename goes through [showRenameSessionDialog] (the
  // shared dialog both surfaces already used). copy-id is new (mockup 101's
  // row menu carries it).
  // -------------------------------------------------------------------------

  /// Open the session context menu.
  ///
  /// [position] pins the popup near the invoking pointer (AX-1: right-click /
  /// long-press open it there); when null (keyboard invocation on the cursor
  /// row) the menu opens at the column origin, as the tab does.
  void _showContextMenu(
    BuildContext context,
    WidgetRef ref,
    AppPalette palette,
    Session session, {
    Offset? position,
  }) {
    // #339: RelativeRect is a set of INSETS from the overlay's four edges,
    // not a rect whose left/top/right/bottom all mirror the pointer. Passing
    // `(dx, dy, dx, dy)` made the right/bottom insets grow with the pointer
    // position, squeezing the menu (or mis-anchoring it) near the edges of a
    // narrow column. Derive left/top from the pointer and right/bottom from
    // the overlay size minus the pointer.
    RelativeRect menuPosition = const RelativeRect.fromLTRB(0, 0, 0, 0);
    if (position != null) {
      final overlay = Overlay.maybeOf(context)?.context.findRenderObject();
      if (overlay is RenderBox && overlay.hasSize) {
        final local = overlay.globalToLocal(position);
        final size = overlay.size;
        menuPosition = RelativeRect.fromLTRB(
          local.dx,
          local.dy,
          (size.width - local.dx).clamp(0.0, size.width),
          (size.height - local.dy).clamp(0.0, size.height),
        );
      } else {
        menuPosition = RelativeRect.fromLTRB(
          position.dx,
          position.dy,
          position.dx,
          position.dy,
        );
      }
    }
    showMenu<String>(
      context: context,
      position: menuPosition,
      color: palette.surfaceAlt,
      items: [
        const PopupMenuItem(value: 'rename', height: 32, child: Text('rename')),
        PopupMenuItem(
          value: session.archived ? 'unarchive' : 'archive',
          height: 32,
          child: Text(session.archived ? 'unarchive' : 'archive'),
        ),
        const PopupMenuItem(
          value: 'copy-id',
          height: 32,
          child: Text('copy id'),
        ),
        PopupMenuItem(
          value: 'fork-session',
          height: 32,
          enabled: session.leafMessageId != null,
          child: const Text('fork session'),
        ),
        const PopupMenuItem(
          value: 'delete',
          height: 32,
          child: Text('delete permanently'),
        ),
      ],
    ).then((value) {
      if (!mounted || value == null || !context.mounted) return;
      switch (value) {
        case 'rename':
          unawaited(_showRenameDialog(context, ref, session.id, session.title));
          break;
        case 'archive':
          unawaited(
            _showArchiveConfirmation(context, ref, session.id, session.title),
          );
          break;
        case 'unarchive':
          unawaited(_unarchiveSession(ref, session.id, session.title));
          break;
        case 'copy-id':
          unawaited(_copySessionId(session.id));
          break;
        case 'fork-session':
          unawaited(_showForkDialog(context, ref, session));
          break;
        case 'delete':
          unawaited(
            _showDeleteConfirmation(context, ref, session.id, session.title),
          );
          break;
      }
    });
  }

  /// Fork the session at its leaf message (ruling 3a/4a): prompt for a name
  /// prefilled `fork of <title>`, POST /api/v1/sessions/{id}/fork through the
  /// notifier, then make the new fork the active session. A failed fork shows
  /// a status message and never navigates.
  Future<void> _showForkDialog(
    BuildContext context,
    WidgetRef ref,
    Session session,
  ) async {
    final leaf = session.leafMessageId;
    if (leaf == null) return;
    final value = await showForkSessionDialog(
      context,
      defaultName: 'fork of ${session.title}',
    );
    if (value == null || value.isEmpty) return;
    if (!mounted) return;
    final forked = await ref
        .read(sessionProvider.notifier)
        .forkSession(session.id, leaf, name: value);
    if (!mounted) return;
    if (forked == null) {
      final error = ref.read(sessionProvider).error;
      showStatusMessage(ref, 'fork failed: ${error ?? 'unknown'}');
      return;
    }
    ref.read(activeSessionProvider.notifier).state = forked;
    showStatusMessage(ref, 'forked: ${forked.title.toLowerCase()}');
  }

  /// Rename dialog: mirrors the TUI rename modal (default key 'r').
  /// Submits through [SessionNotifier.renameSession], which hits the same
  /// PATCH /api/v1/sessions/{id} description endpoint the TUI's
  /// renameSession RPC path uses.
  Future<void> _showRenameDialog(
    BuildContext context,
    WidgetRef ref,
    String sessionId,
    String currentTitle,
  ) async {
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

  /// VERBATIM port of the sessions tab's archive confirmation
  /// (sessions_list.dart `_showArchiveConfirmation`).
  Future<void> _showArchiveConfirmation(
    BuildContext context,
    WidgetRef ref,
    String sessionId,
    String title,
  ) async {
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
                color: CyberpunkColors.active.textMuted,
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

  /// Unarchive via the notifier (archive toggled off) — same status-message
  /// feedback pattern as archive/delete (tab-verbatim).
  Future<void> _unarchiveSession(
    WidgetRef ref,
    String sessionId,
    String title,
  ) async {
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

  /// VERBATIM port of the sessions tab's delete confirmation
  /// (sessions_list.dart `_showDeleteConfirmation`), including the
  /// active-session clear.
  Future<void> _showDeleteConfirmation(
    BuildContext context,
    WidgetRef ref,
    String sessionId,
    String title,
  ) async {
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

  /// Filter application. `all` and `active` read already-cached state;
  /// `needs review` is the only branch that reads a per-session pending
  /// counter, so no pending-changes request is made while another pill is lit.
  bool _passesFilter(
    WidgetRef ref,
    Session session,
    SessionFilter filter,
    String activeId,
    Map<String, SessionRunStatus> runStates,
    int claims, {

    /// False for the keyboard walk ([_handleKey] runs outside build, where
    /// watching would throw); true from the render.
    bool listen = true,
  }) {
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
            (listen
                ? ref
                      .watch(needsReviewPendingChangesProvider(session.id))
                      .valueOrNull
                : ref
                      .read(needsReviewPendingChangesProvider(session.id))
                      .valueOrNull) ??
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
    SessionColumnViewLane lane,
  ) {
    final filter = ref.watch(sessionFilterProvider);
    final originFilter = ref.watch(
      sessionProvider.select((s) => s.originFilter),
    );
    final mode = ref.watch(sessionColumnModeProvider);
    final laneName = ref.watch(sessionColumnLaneProvider);
    final summary = [
      sessionFilterLabel(filter),
      'origin $originFilter',
      mode == SessionColumnMode.lanes
          ? '${sessionColumnModeLabel(mode)} › $laneName'
          : sessionColumnModeLabel(mode),
    ].join(' · ');
    final isCollections = lane == SessionColumnViewLane.collections;
    final searchLabel = isCollections
        ? 'search collections'
        : 'search sessions';
    return Container(
      padding: const EdgeInsets.fromLTRB(8, 0, 4, 0),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border, width: 1)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          // Owner correction 2026-12-29 (increased 2026-12-29): extra space
          // above the lane tabs — they were crunched against the top of the
          // column.
          Padding(
            padding: const EdgeInsets.only(top: 16),
            // Owner correction 2026-12-29: reserve the collapse handle's width
            // so the selected tab underline stops at the sidebar border line
            // instead of running under the vertical collapse bar.
            child: Padding(
              padding: const EdgeInsets.only(right: 10),
              child: Row(
                key: const ValueKey('session-header-tabs'),
                children: [
                  Expanded(
                    child: _SessionLaneTab(
                      keyName: 'session-lane-sessions',
                      label: 'sessions',
                      selected: lane == SessionColumnViewLane.sessions,
                      palette: palette,
                      onTap: () =>
                          _selectViewLane(ref, SessionColumnViewLane.sessions),
                    ),
                  ),
                  const SizedBox(width: 4),
                  Expanded(
                    child: _SessionLaneTab(
                      keyName: 'session-lane-collections',
                      label: 'collections',
                      selected: lane == SessionColumnViewLane.collections,
                      palette: palette,
                      onTap: () => _selectViewLane(
                        ref,
                        SessionColumnViewLane.collections,
                      ),
                    ),
                  ),
                ],
              ),
            ),
          ),
          // Owner correction 2026-12-29: icons row carries search, `+` and
          // `<<`; the filter summary line sits BENEATH this row.
          Row(
            key: const ValueKey('session-header-icons'),
            children: [
              const Spacer(),
              // Search icon toggles the inline search box (owner correction
              // 2026-12-29; no longer routes to /tools/search).
              Semantics(
                button: true,
                label: searchLabel,
                child: Tooltip(
                  message: searchLabel,
                  child: InkWell(
                    key: const ValueKey('session-search'),
                    onTap: _toggleSearch,
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(
                        minWidth: 44,
                        minHeight: 44,
                      ),
                      child: Center(
                        child: Icon(
                          Icons.search,
                          size: 18,
                          color: palette.primary,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
              // Lane-aware `+` (owner correction 2026-12-29): sessions lane
              // opens the new-session modal; collections lane opens the
              // new-collection dialog directly when no collection is picked,
              // otherwise an anchored context menu (modify collection / new
              // collection). The Builder gives the menu the button's own
              // context so it anchors under the `+`.
              Builder(
                builder: (buttonContext) => Semantics(
                  button: true,
                  label: isCollections ? 'new collection' : 'new session',
                  child: InkWell(
                    key: const ValueKey('session-new'),
                    onTap: () => unawaited(
                      _onHeaderPlus(
                        buttonContext,
                        ref,
                        isCollections: isCollections,
                      ),
                    ),
                    child: ConstrainedBox(
                      constraints: const BoxConstraints(
                        minWidth: 44,
                        minHeight: 44,
                      ),
                      child: Center(
                        child: Icon(
                          Icons.add,
                          size: 22,
                          color: palette.primary,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
              // `<<` collapse affordance (owner pick 2026-12-26, mockup 203
              // puts it in the sidebar header): wired to the shell's
              // [guiColumnOpenProvider], collapsing to the same chevron-strip
              // reopen state the shell renders (gui_shell.dart).
              Semantics(
                button: true,
                label: 'collapse sessions sidebar',
                child: InkWell(
                  key: const ValueKey('session-column-collapse'),
                  onTap: () =>
                      ref.read(guiColumnOpenProvider.notifier).state = false,
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(
                      minWidth: 44,
                      minHeight: 44,
                    ),
                    child: Center(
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
              ),
            ],
          ),
          if (_searchOpen) _searchRow(palette, lane, searchLabel),
          // Filter summary line beneath the icons row (owner correction
          // 2026-12-29): opens the filter popover.
          Row(
            key: const ValueKey('session-header-filter'),
            children: [
              Expanded(
                child: Builder(
                  builder: (buttonContext) => Semantics(
                    button: true,
                    label: 'filters: $summary',
                    child: InkWell(
                      key: const ValueKey('session-filter-button'),
                      onTap: () =>
                          unawaited(_showFilterPopover(buttonContext, ref)),
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(
                          minWidth: 44,
                          minHeight: 44,
                        ),
                        child: Align(
                          alignment: Alignment.centerLeft,
                          child: Text(
                            summary,
                            maxLines: 1,
                            overflow: TextOverflow.ellipsis,
                            style: TextStyle(
                              fontSize: 11,
                              color: palette.textMuted,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ],
          ),
          if (lane == SessionColumnViewLane.sessions &&
              mode == SessionColumnMode.lanes)
            _laneTabs(ref, palette, laneName),
        ],
      ),
    );
  }

  /// Inline header search box (owner correction 2026-12-29): autofocus field,
  /// explicit clear and close controls, inline lowercase server errors. The
  /// box composes with the filter pills (both narrow the visible rows).
  Widget _searchRow(
    AppPalette palette,
    SessionColumnViewLane lane,
    String hint,
  ) {
    return Column(
      key: const ValueKey('session-header-search'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      mainAxisSize: MainAxisSize.min,
      children: [
        Row(
          children: [
            Expanded(
              child: TextField(
                key: const ValueKey('session-search-field'),
                controller: _searchController,
                autofocus: true,
                style: TextStyle(fontSize: 11, color: palette.textPrimary),
                cursorColor: palette.primary,
                decoration: InputDecoration(
                  isDense: true,
                  hintText: hint,
                  hintStyle: TextStyle(fontSize: 11, color: palette.textMuted),
                  contentPadding: const EdgeInsets.symmetric(
                    horizontal: 6,
                    vertical: 8,
                  ),
                  enabledBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(3),
                    borderSide: BorderSide(color: palette.border),
                  ),
                  focusedBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(3),
                    borderSide: BorderSide(color: palette.primary),
                  ),
                ),
                onChanged: (v) => _onSearchChanged(lane, v),
                onSubmitted: (v) => _onSearchSubmitted(lane, v),
              ),
            ),
            Semantics(
              button: true,
              label: 'clear search',
              child: InkWell(
                key: const ValueKey('session-search-clear'),
                onTap: _clearSearch,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(
                    minWidth: 44,
                    minHeight: 44,
                  ),
                  child: Center(
                    child: Text(
                      'clear',
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                  ),
                ),
              ),
            ),
            Semantics(
              button: true,
              label: 'close search',
              child: InkWell(
                key: const ValueKey('session-search-close'),
                onTap: _closeSearch,
                child: ConstrainedBox(
                  constraints: const BoxConstraints(
                    minWidth: 44,
                    minHeight: 44,
                  ),
                  child: Center(
                    child: Text(
                      'x',
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                  ),
                ),
              ),
            ),
          ],
        ),
        if (_searchError.isNotEmpty)
          Padding(
            padding: const EdgeInsets.only(top: 2, bottom: 4),
            child: Text(
              _searchError,
              key: const ValueKey('session-search-error'),
              style: TextStyle(fontSize: 11, color: palette.error),
            ),
          ),
      ],
    );
  }

  /// Three-lane tabs row (C4): rendered ONLY while grouping is three lanes.
  Widget _laneTabs(WidgetRef ref, AppPalette palette, String lane) {
    return Container(
      key: const ValueKey('session-lane-tabs'),
      decoration: BoxDecoration(
        border: Border(top: BorderSide(color: palette.border, width: 1)),
      ),
      child: Row(
        children: [
          for (final entry in const [
            ('projects', 'projects'),
            ('employees', 'employees'),
            ('agents', 'agents'),
          ])
            Expanded(
              child: Semantics(
                button: true,
                selected: lane == entry.$1,
                child: InkWell(
                  key: ValueKey('session-lane-${entry.$1}'),
                  onTap: () => _selectColumnLane(ref, entry.$1),
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(
                      minWidth: 44,
                      minHeight: 44,
                    ),
                    child: Container(
                      alignment: Alignment.center,
                      decoration: BoxDecoration(
                        border: Border(
                          bottom: BorderSide(
                            color: lane == entry.$1
                                ? palette.primary
                                : Colors.transparent,
                            width: lane == entry.$1 ? 2 : 1,
                          ),
                        ),
                      ),
                      child: Text(
                        entry.$2,
                        style: TextStyle(
                          fontSize: 11,
                          fontWeight: lane == entry.$1
                              ? FontWeight.w600
                              : FontWeight.w400,
                          color: lane == entry.$1
                              ? palette.primary
                              : palette.textMuted,
                        ),
                      ),
                    ),
                  ),
                ),
              ),
            ),
        ],
      ),
    );
  }

  Widget _automationsSubHeader(AppPalette palette, int count) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 3),
      child: Row(
        children: [
          Text(
            'automations',
            style: TextStyle(
              fontSize: 11,
              color: palette.textMuted,
              letterSpacing: 0.5,
            ),
          ),
          const SizedBox(width: 6),
          Expanded(child: Container(height: 1, color: palette.border)),
          const SizedBox(width: 6),
          Text(
            '$count',
            style: TextStyle(fontSize: 11, color: palette.textMuted),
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
          // ignore: prefer_const_constructors
          InlineSpinner(size: 16)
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
    final groups = _groupsForSessions(
      ref,
      visible,
      activeProject: activeProject,
    );
    final automationJobs = ref.watch(automationProvider).jobs;
    final ctx = context;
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
    // M14 keyboard cursor: the visible-row index the Focus handler walks,
    // recomputed from the same grouping/collapse state (the tab's rule — the
    // cursor must never point at a hidden row).
    final visibleRows = _visibleRows(groups, collapsed);
    if (_selectedIndex >= visibleRows.length) {
      _selectedIndex = visibleRows.isEmpty ? 0 : visibleRows.length - 1;
    }
    // FQ-2: single selection source of truth. A change of the active session
    // (row tap, keyboard enter, provider restore/create) moves the keyboard
    // cursor onto that session's row; arrow navigation leaves it free.
    if (_cursorActiveId != activeId) {
      _cursorActiveId = activeId;
      if (activeId.isNotEmpty && visibleRows.isNotEmpty) {
        final activeIndex = _indexOfSessionRow(visibleRows, activeId);
        if (activeIndex >= 0) _selectedIndex = activeIndex;
      }
    }
    final keyboardRowId =
        (visibleRows.isNotEmpty &&
            _selectedIndex >= 0 &&
            _selectedIndex < visibleRows.length)
        ? visibleRows[_selectedIndex].session?.id
        : null;

    for (final group in groups) {
      final seen = (usedLabels[group.label] ?? 0) + 1;
      usedLabels[group.label] = seen;
      final keyName = seen == 1
          ? 'session-group-${group.label}'
          : 'session-group-${group.label}-$seen';
      final isCollapsed = collapsed[group.projectKey] ?? false;
      children.add(
        KeyedSubtree(
          key: _rowKeys.putIfAbsent(
            'header:${group.projectKey}',
            () => GlobalKey(),
          ),
          child: _groupHeader(
            context,
            ref,
            palette,
            group: group,
            keyName: keyName,
            collapsed: isCollapsed,
            runStates: runStates,
            onSelectGroup: (selected) =>
                unawaited(_selectProjectGroup(ref, selected)),
          ),
        ),
      );
      if (isCollapsed) continue;
      for (final session in group.sessions) {
        children.add(
          KeyedSubtree(
            key: _rowKeys.putIfAbsent(
              'session:${session.id}',
              () => GlobalKey(),
            ),
            child: _SessionRow(
              key: ValueKey('session-row-${session.id}'),
              session: session,
              selected: session.id == activeId,
              keyboardSelected: session.id == keyboardRowId,
              onTap: () {
                ref.read(activeSessionProvider.notifier).state = session;
                // FQ-2: sync the keyboard cursor immediately so the tap
                // never leaves a second highlighted row behind.
                final next = _indexOfSessionRow(visibleRows, session.id);
                if (next >= 0) {
                  setState(() {
                    _selectedIndex = next;
                    _cursorActiveId = session.id;
                  });
                }
              },
              onLongPress: () =>
                  _showContextMenu(context, ref, palette, session),
              onSecondaryTapUp: (details) => _showContextMenu(
                context,
                ref,
                palette,
                session,
                position: details.globalPosition,
              ),
              onInfo: () =>
                  unawaited(showSessionDetailDialog(context, session)),
            ),
          ),
        );
      }
      // Session-citizens decision C1 (2026-12-28): a project group carries an
      // `automations` sub-group with the automation jobs bound to it (by
      // target session or session_root path). Automations tab stays config.
      if (group.kind == SessionGroupKind.project) {
        final jobs = automationsForProjectGroup(
          group,
          automationJobs,
          activeProject: activeProject,
        );
        if (jobs.isNotEmpty) {
          children.add(_automationsSubHeader(palette, jobs.length));
          for (final job in jobs) {
            children.add(
              _AutomationRow(
                key: ValueKey('automation-row-${job.id}'),
                job: job,
                onTap: () {
                  // Rebuilt automations surface (pane), not the legacy
                  // full-screen detail page: select the rule and land on
                  // /automations with a filter that cannot hide it.
                  ref.read(automationSearchProvider.notifier).state = '';
                  ref.read(automationFilterProvider.notifier).state =
                      AutomationFilter.all;
                  ref.read(activeAutomationProvider.notifier).state = job;
                  ctx.goAutomations();
                },
              ),
            );
          }
        }
      }
    }

    return ListView(
      controller: _listScroll,
      padding: const EdgeInsets.only(bottom: 8),
      children: children,
    );
  }

  /// Select a project from the session list: resolve the group against the
  /// active project or the project catalog, then write the shared context.
  Future<void> _selectProjectGroup(
    WidgetRef ref,
    SessionProjectGroup group,
  ) async {
    final active = ref.read(activeProjectProvider);
    var project = projectForSessionGroup(group, const [], active);
    if (project == null) {
      try {
        final projects = await ref.read(projectsListProvider.future);
        project = projectForSessionGroup(group, projects, active);
      } catch (_) {
        showStatusMessage(ref, 'project unavailable');
        return;
      }
    }
    if (project == null || !mounted) return;
    // In global scope a group pick must leave global (the scoped surfaces
    // short-circuit on the scope, so writing only activeProjectProvider was a
    // silent no-op).
    if (ref.read(projectScopeProvider) == ProjectScope.global) {
      ref.read(projectScopeProvider.notifier).state = ProjectScope.project;
    }
    if (ref.read(activeProjectProvider)?.id == project.id) return;
    ref.read(activeProjectProvider.notifier).state = project;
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
    required ValueChanged<SessionProjectGroup> onSelectGroup,
  }) {
    // Project identity for the info dialog and project selection: resolve
    // from the scoped project (null in global ⇒ nothing highlighted), so the
    // header can highlight the active project and click-select it.
    final activeProject = ref.watch(scopedProjectProvider);
    final project = projectForSessionGroup(group, const [], activeProject);
    final selectedProject = project != null && activeProject?.id == project.id;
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
      decoration: BoxDecoration(
        color: selectedProject ? palette.surfaceAlt : Colors.transparent,
      ),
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
              // UX-4: 44x44 minimum hit target around the +/- glyph.
              child: ConstrainedBox(
                constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
                child: Center(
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
          ),
          const SizedBox(width: 4),
          Expanded(
            child: Semantics(
              button: group.kind == SessionGroupKind.project,
              selected: selectedProject,
              label: 'select project ${group.label}',
              child: InkWell(
                key: ValueKey('$keyName-project-select'),
                onTap: group.kind == SessionGroupKind.project
                    ? () => onSelectGroup(group)
                    : null,
                child: Padding(
                  padding: const EdgeInsets.symmetric(vertical: 8),
                  child: Text(
                    group.label,
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(
                      fontSize: 11,
                      letterSpacing: 0.6,
                      color: selectedProject
                          ? palette.textPrimary
                          : palette.textMuted,
                      fontWeight: selectedProject
                          ? FontWeight.w600
                          : FontWeight.w400,
                    ),
                  ),
                ),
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
                    fontSize: 11,
                    fontWeight: FontWeight.w700,
                    color: palette.textMuted,
                  ),
                ),
              ),
          ],
          const SizedBox(width: 2),
          Text(
            '${group.sessions.length}',
            style: TextStyle(fontSize: 11, color: palette.textMuted),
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
              // UX-4: 44x44 minimum hit target around the `i` glyph.
              child: ConstrainedBox(
                constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
                child: Center(
                  child: Text(
                    'i',
                    style: TextStyle(
                      fontSize: 11,
                      fontStyle: FontStyle.italic,
                      color: palette.textMuted,
                    ),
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

/// Lane switch tab in the session column header (`sessions | collections`,
/// master C5). Lowercase label; the active tab is marked with the primary
/// underline + primary text.
class _SessionLaneTab extends StatelessWidget {
  const _SessionLaneTab({
    required this.keyName,
    required this.label,
    required this.selected,
    required this.palette,
    required this.onTap,
  });

  final String keyName;
  final String label;
  final bool selected;
  final AppPalette palette;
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
          alignment: Alignment.centerLeft,
          padding: const EdgeInsets.symmetric(horizontal: 4),
          decoration: BoxDecoration(
            border: Border(
              bottom: BorderSide(
                color: selected ? palette.primary : Colors.transparent,
                width: 1.5,
              ),
            ),
          ),
          child: Text(
            label,
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: TextStyle(
              // UAC UX-12: no explicit type below 11px in the session column.
              // The lane tab shipped at 10px; 11px keeps the lowercase label
              // legible without changing the tab geometry.
              fontSize: 11,
              letterSpacing: 0.4,
              fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
              color: selected ? palette.primary : palette.textMuted,
            ),
          ),
        ),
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
        child: ConstrainedBox(
          constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
          child: Center(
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
                  fontSize: 11,
                  color: selected ? palette.primary : palette.textMuted,
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Compact filter popover body (C4): status pills, origin control and
/// grouping control in one anchored popup. Lives inside the showMenu route so
/// outside tap / escape closes it.
class _SessionFilterPopover extends ConsumerWidget {
  const _SessionFilterPopover({required this.palette});

  final AppPalette palette;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final filter = ref.watch(sessionFilterProvider);
    final originFilter = ref.watch(
      sessionProvider.select((s) => s.originFilter),
    );
    final mode = ref.watch(sessionColumnModeProvider);
    final sessionCount = ref.watch(
      sessionProvider.select((s) => s.sessions.length),
    );
    return Focus(
      autofocus: true,
      onKeyEvent: (node, event) {
        if (event is KeyDownEvent &&
            event.logicalKey == LogicalKeyboardKey.escape) {
          Navigator.of(context).pop();
          return KeyEventResult.handled;
        }
        return KeyEventResult.ignored;
      },
      child: SizedBox(
        width: 248,
        child: Padding(
          padding: const EdgeInsets.all(8),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Text(
                    'filters',
                    style: TextStyle(
                      fontSize: 11,
                      letterSpacing: 0.6,
                      color: palette.textMuted,
                    ),
                  ),
                  const Spacer(),
                  Semantics(
                    button: true,
                    label: 'close filters',
                    child: InkWell(
                      key: const ValueKey('session-filter-close'),
                      onTap: () => Navigator.of(context).pop(),
                      child: ConstrainedBox(
                        constraints: const BoxConstraints(
                          minWidth: 44,
                          minHeight: 44,
                        ),
                        child: Center(
                          child: Text(
                            '×',
                            style: TextStyle(
                              fontSize: 13,
                              color: palette.textMuted,
                            ),
                          ),
                        ),
                      ),
                    ),
                  ),
                ],
              ),
              Text(
                'status',
                style: TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w600,
                  letterSpacing: 0.5,
                  color: palette.textMuted,
                ),
              ),
              Wrap(
                spacing: 4,
                runSpacing: 4,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  for (final f in SessionFilter.values)
                    _FilterPill(
                      palette: palette,
                      label: sessionFilterLabel(f),
                      keyName: sessionFilterKey(f),
                      selected: f == filter,
                      onTap: () =>
                          ref.read(sessionFilterProvider.notifier).state = f,
                    ),
                ],
              ),
              const SizedBox(height: 6),
              Text(
                'origin',
                style: TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w600,
                  letterSpacing: 0.5,
                  color: palette.textMuted,
                ),
              ),
              Align(
                alignment: Alignment.centerLeft,
                child: PopupMenuButton<String>(
                  key: const ValueKey('session-origin-filter'),
                  tooltip: 'origin filter',
                  color: palette.surfaceAlt,
                  padding: EdgeInsets.zero,
                  initialValue: originFilter,
                  onSelected: (m) => unawaited(
                    ref.read(sessionProvider.notifier).setOriginFilter(m),
                  ),
                  itemBuilder: (context) => [
                    for (final m in originFilterModes)
                      PopupMenuItem<String>(
                        value: m,
                        height: 44,
                        child: Text(
                          'origin: $m',
                          style: TextStyle(
                            fontSize: 11,
                            color: m == originFilter
                                ? palette.primary
                                : palette.textPrimary,
                          ),
                        ),
                      ),
                  ],
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(
                      minWidth: 44,
                      minHeight: 44,
                    ),
                    child: Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 3,
                      ),
                      decoration: BoxDecoration(
                        border: Border.all(
                          color: originFilter == 'all'
                              ? palette.primary
                              : palette.border,
                        ),
                        borderRadius: BorderRadius.circular(9),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            'origin: $originFilter',
                            style: TextStyle(
                              fontSize: 11,
                              color: originFilter == 'all'
                                  ? palette.primary
                                  : palette.textMuted,
                            ),
                          ),
                          Icon(
                            Icons.arrow_drop_down,
                            size: 14,
                            color: palette.textMuted,
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 6),
              Text(
                'grouping',
                style: TextStyle(
                  fontSize: 11,
                  fontWeight: FontWeight.w600,
                  letterSpacing: 0.5,
                  color: palette.textMuted,
                ),
              ),
              Align(
                alignment: Alignment.centerLeft,
                child: PopupMenuButton<SessionColumnMode>(
                  key: const ValueKey('session-grouping'),
                  tooltip: 'session grouping',
                  color: palette.surfaceAlt,
                  padding: EdgeInsets.zero,
                  initialValue: mode,
                  onSelected: (m) {
                    ref.read(sessionColumnModeProvider.notifier).state = m;
                    unawaited(
                      ref
                          .read(storageProvider)
                          .setString(
                            kSessionColumnGroupingPref,
                            sessionColumnModeToPref(m),
                          ),
                    );
                  },
                  itemBuilder: (_) => [
                    for (final m in SessionColumnMode.values)
                      PopupMenuItem<SessionColumnMode>(
                        value: m,
                        height: 44,
                        child: Text(
                          sessionColumnModeLabel(m),
                          style: TextStyle(
                            fontSize: 11,
                            color: m == mode
                                ? palette.primary
                                : palette.textPrimary,
                          ),
                        ),
                      ),
                  ],
                  child: ConstrainedBox(
                    constraints: const BoxConstraints(
                      minWidth: 44,
                      minHeight: 44,
                    ),
                    child: Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 3,
                      ),
                      decoration: BoxDecoration(
                        border: Border.all(color: palette.border),
                        borderRadius: BorderRadius.circular(9),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Text(
                            sessionColumnModeLabel(mode),
                            style: TextStyle(
                              fontSize: 11,
                              color: palette.textMuted,
                            ),
                          ),
                          Icon(
                            Icons.arrow_drop_down,
                            size: 14,
                            color: palette.textMuted,
                          ),
                        ],
                      ),
                    ),
                  ),
                ),
              ),
              const SizedBox(height: 4),
              Row(
                children: [
                  Expanded(
                    child: Semantics(
                      button: true,
                      label: 'reset filters',
                      child: InkWell(
                        key: const ValueKey('session-filter-reset'),
                        onTap: () => _resetFilters(ref),
                        child: ConstrainedBox(
                          constraints: const BoxConstraints(
                            minWidth: 44,
                            minHeight: 44,
                          ),
                          child: Align(
                            alignment: Alignment.centerLeft,
                            child: Text(
                              'reset filters',
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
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
                  const SizedBox(width: 4),
                  Flexible(
                    child: Text(
                      '$sessionCount sessions',
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      textAlign: TextAlign.right,
                      style: TextStyle(fontSize: 11, color: palette.textMuted),
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }

  void _resetFilters(WidgetRef ref) {
    ref.read(sessionFilterProvider.notifier).state = SessionFilter.all;
    if (ref.read(sessionProvider).originFilter != 'all') {
      unawaited(ref.read(sessionProvider.notifier).setOriginFilter('all'));
    }
    ref.read(sessionColumnModeProvider.notifier).state =
        SessionColumnMode.identityFeed;
    unawaited(
      ref
          .read(storageProvider)
          .setString(
            kSessionColumnGroupingPref,
            sessionColumnModeToPref(SessionColumnMode.identityFeed),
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
            style: TextStyle(fontSize: 11, color: palette.primary),
          ),
        ),
      ),
    );
  }
}

/// One session row: status dot, ellipsised name, `N msgs · when` sub-line,
/// hover `i` detail affordance.
///
/// Selected rows take the `surfaceAlt` wash plus a 3px `primary` left rule,
/// and expose `Semantics(selected: true)` (the web `aria-current` equivalent).
/// The M14 keyboard cursor ([keyboardSelected]) is the ONLY row that paints
/// the wash (FQ-2: the column keeps one selection highlight; a selection
/// change moves the cursor onto the active row). The 3px `primary` left rule
/// stays on the selected row.
///
/// Wave A (2026-12-26): long-press (touch), right-click (desktop, AX-1) and
/// the keyboard context-menu key (handled in the column's Focus) all open the
/// row context menu; the hover `i` opens the per-session detail dialog
/// (session_detail_dialog.dart).
class _SessionRow extends ConsumerStatefulWidget {
  const _SessionRow({
    super.key,
    required this.session,
    required this.selected,
    required this.keyboardSelected,
    required this.onTap,
    required this.onLongPress,
    required this.onSecondaryTapUp,
    required this.onInfo,
  });

  final Session session;
  final bool selected;

  /// The M14 keyboard cursor sits on this row (highlight, no selection
  /// semantics — the cursor is transient navigation state).
  final bool keyboardSelected;
  final VoidCallback onTap;
  final VoidCallback onLongPress;
  final GestureTapUpCallback onSecondaryTapUp;
  final VoidCallback onInfo;

  @override
  ConsumerState<_SessionRow> createState() => _SessionRowState();
}

class _SessionRowState extends ConsumerState<_SessionRow> {
  bool _hovering = false;

  @override
  Widget build(BuildContext context) {
    final session = widget.session;
    final selected = widget.selected;
    final keyboardSelected = widget.keyboardSelected;
    final onTap = widget.onTap;
    final onLongPress = widget.onLongPress;
    final onSecondaryTapUp = widget.onSecondaryTapUp;
    final onInfo = widget.onInfo;
    final palette = ref.watch(paletteProvider);
    final runStatus =
        ref.watch(sessionRunStatusProvider)[session.id] ?? SessionRunStatus.ok;
    final when = relativeSessionTime(session.lastActivity ?? session.createdAt);
    final meta = sessionMetaLine(
      messageCount: session.messageCount,
      when: when,
    );
    final title = session.title.isEmpty ? 'unnamed' : session.title;
    // Session-citizens identity row (decision A, 2026-12-28): origin chip,
    // owner name and lock glyph for read-only origins (voice/agent).
    final originChip = sessionOriginChip(session);
    final ownerId = sessionOwnerId(session);
    var ownerName = ownerId;
    if (ownerId.isNotEmpty) {
      for (final a in ref.watch(agentProvider).agents) {
        if (a.id == ownerId) {
          ownerName = a.name.isEmpty ? a.id : a.name;
          break;
        }
      }
    }
    final locked = isReadOnlySession(session);
    // Collection chips (C5): the session's collections by member_ids, one
    // chip per member row keyed on the session id.
    final collections = ref.watch(sessionProvider.select((s) => s.collections));
    final collectionNames = <String>[
      for (final c in collections)
        if (c.memberIds.contains(session.id)) c.name.toLowerCase(),
    ];

    return Semantics(
      selected: selected,
      button: true,
      child: InkWell(
        onTap: onTap,
        // AX-1 (qa-theme-ux-findings.md): the context menu (rename / archive /
        // copy id / delete permanently) must not be long-press-only. Desktop
        // users get right-click; keyboard users get the context-menu key /
        // Ctrl+M on the cursor row (the column's Focus handler). Long-press
        // stays for touch.
        onLongPress: onLongPress,
        onSecondaryTapUp: onSecondaryTapUp,
        child: MouseRegion(
          cursor: SystemMouseCursors.basic,
          onEnter: (_) {
            if (!_hovering) setState(() => _hovering = true);
          },
          onExit: (_) {
            if (_hovering) setState(() => _hovering = false);
          },
          child: Container(
            height: kSessionRowHeight,
            decoration: BoxDecoration(
              color: keyboardSelected ? palette.surfaceAlt : null,
              border: Border(
                left: BorderSide(
                  color: selected
                      ? palette.primary
                      : CyberpunkColors.blackTransparent(0.0),
                  width: kSessionRowRuleWidth,
                ),
              ),
            ),
            padding: const EdgeInsets.only(
              left: 9,
              right: 4,
              top: 1,
              bottom: 1,
            ),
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
                      Row(
                        children: [
                          Flexible(
                            child: Text(
                              title,
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                              style: TextStyle(
                                fontSize: 11.5,
                                color: selected
                                    ? palette.textPrimary
                                    : palette.textPrimary.withValues(
                                        alpha: 0.88,
                                      ),
                              ),
                            ),
                          ),
                          if (collectionNames.isNotEmpty) ...[
                            const SizedBox(width: 5),
                            Flexible(
                              child: Container(
                                key: ValueKey(
                                  'session-collection-chip-${session.id}',
                                ),
                                padding: const EdgeInsets.symmetric(
                                  horizontal: 4,
                                  vertical: 1,
                                ),
                                decoration: BoxDecoration(
                                  border: Border.all(color: palette.border),
                                  borderRadius: BorderRadius.circular(3),
                                ),
                                child: Text(
                                  collectionNames.join(', '),
                                  maxLines: 1,
                                  overflow: TextOverflow.ellipsis,
                                  style: TextStyle(
                                    fontSize: 11,
                                    color: palette.textMuted,
                                  ),
                                ),
                              ),
                            ),
                          ],
                          if (session.archived) ...[
                            const SizedBox(width: 5),
                            Text(
                              'archived',
                              key: ValueKey(
                                'session-row-archived-${session.id}',
                              ),
                              style: TextStyle(
                                fontSize: 11,
                                fontStyle: FontStyle.italic,
                                color: palette.textMuted,
                              ),
                            ),
                          ],
                          if (originChip.isNotEmpty) ...[
                            const SizedBox(width: 5),
                            _OriginBadge(
                              key: ValueKey('session-origin-${session.id}'),
                              label: originChip,
                              color: switch (originChip) {
                                'voice' => palette.secondary,
                                'employee' => palette.primaryGlow,
                                'agent' => palette.primary,
                                _ => palette.textMuted,
                              },
                            ),
                          ],
                          if (ownerName.isNotEmpty &&
                              originChip.isNotEmpty) ...[
                            const SizedBox(width: 4),
                            Flexible(
                              child: Text(
                                ownerName.toLowerCase(),
                                maxLines: 1,
                                overflow: TextOverflow.ellipsis,
                                style: TextStyle(
                                  fontSize: 11,
                                  color: palette.textMuted,
                                ),
                              ),
                            ),
                          ],
                          if (locked) ...[
                            const SizedBox(width: 4),
                            Icon(
                              Icons.lock_outline,
                              key: ValueKey('session-lock-${session.id}'),
                              size: 10,
                              color: palette.textMuted,
                            ),
                          ],
                        ],
                      ),
                      const SizedBox(height: 2),
                      Text(
                        meta,
                        maxLines: 1,
                        overflow: TextOverflow.ellipsis,
                        style: TextStyle(
                          fontSize: 11,
                          color: palette.textMuted,
                        ),
                      ),
                    ],
                  ),
                ),
                // Hover `i` (mockup 101 #7): per-session detail dialog over
                // the chat pane. Visible while the pointer hovers ANYWHERE on
                // the row (tracked by the row's MouseRegion), not just the
                // tiny glyph itself.
                _RowInfoButton(
                  palette: palette,
                  rowHovering: _hovering,
                  rowSelected: keyboardSelected,
                  onInfo: onInfo,
                ),
              ],
            ),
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

/// The row's hover `i` detail affordance (mockup 101 #7): fades in while the
/// pointer hovers the ROW (tracked here on a full-row MouseRegion so the
/// hover works regardless of where over the row the pointer sits — a
/// MouseRegion on the `i` itself would never fire: the button is
/// zero-sized while hidden). Opens the per-session detail dialog.
class _RowInfoButton extends StatefulWidget {
  const _RowInfoButton({
    required this.palette,
    required this.rowHovering,
    required this.rowSelected,
    required this.onInfo,
  });

  final AppPalette palette;

  /// Whether the enclosing row currently has pointer hover. The row's
  /// MouseRegion owns this so the `i` reveals from anywhere on the row.
  final bool rowHovering;

  /// Whether the M14 keyboard cursor sits on this row (UX-1: the affordance
  /// is revealed at rest for keyboard users, not hover-only).
  final bool rowSelected;
  final VoidCallback onInfo;

  @override
  State<_RowInfoButton> createState() => _RowInfoButtonState();
}

class _RowInfoButtonState extends State<_RowInfoButton> {
  bool _hovering = false;
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final palette = widget.palette;
    // UX-1: visible on pointer hover, on the keyboard-cursor row, or when
    // the button itself holds focus; the tap action is ALWAYS live so the
    // semantics node exposes a real tap action at rest (never a no-op).
    final visible =
        widget.rowHovering || widget.rowSelected || _hovering || _focused;
    return MouseRegion(
      onEnter: (_) => setState(() => _hovering = true),
      onExit: (_) => setState(() => _hovering = false),
      // UX-1: the semantics node wraps the fade, not the reverse — an
      // opacity-0 subtree is excluded from the semantics tree, which left
      // screen readers with no activatable `session details` button at rest.
      child: Semantics(
        container: true,
        button: true,
        label: 'session details',
        onTap: widget.onInfo,
        child: AnimatedOpacity(
          opacity: visible ? 1.0 : 0.0,
          duration: const Duration(milliseconds: 120),
          child: Focus(
            onFocusChange: (focused) {
              if (_focused != focused) setState(() => _focused = focused);
            },
            child: InkWell(
              key: const ValueKey('session-row-info'),
              onTap: widget.onInfo,
              excludeFromSemantics: true,
              // UX-4: 44x44 minimum hit target around the `i` glyph.
              child: ConstrainedBox(
                constraints: const BoxConstraints(minWidth: 44, minHeight: 44),
                child: Center(
                  child: Text(
                    'i',
                    style: TextStyle(
                      fontSize: 11,
                      fontStyle: FontStyle.italic,
                      color: palette.textMuted,
                    ),
                  ),
                ),
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Small lowercase origin chip on a session row (`voice`, `employee`,
/// `agent`, ...), session-citizens decision A.
class _OriginBadge extends StatelessWidget {
  const _OriginBadge({super.key, required this.label, required this.color});

  final String label;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
      decoration: BoxDecoration(
        color: color.withValues(alpha: 0.14),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        label,
        style: TextStyle(
          fontSize: 11,
          fontWeight: FontWeight.w600,
          color: color,
        ),
      ),
    );
  }
}

/// One automation row inside a project group's `automations` sub-group
/// (session-citizens decision C1): name, cadence chip, owner badge, and a
/// next-run/status meta line; tap opens the automation detail page.
class _AutomationRow extends ConsumerWidget {
  const _AutomationRow({super.key, required this.job, required this.onTap});

  final AutomationJobView job;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);
    final paused = !job.enabled;
    final next = job.nextRun == null
        ? (paused ? 'paused' : 'no next run')
        : 'next ${relativeSessionTime(job.nextRun!.toLocal())}';
    final last = job.lastError.isNotEmpty
        ? 'last error'
        : (job.lastRun == null
              ? 'never run'
              : 'last ${relativeSessionTime(job.lastRun!.toLocal())}');
    return InkWell(
      onTap: onTap,
      child: Container(
        height: kSessionRowHeight,
        padding: const EdgeInsets.only(left: 9, right: 4),
        child: Row(
          children: [
            Container(
              width: 6,
              height: 6,
              decoration: BoxDecoration(
                color: paused ? palette.textMuted : palette.secondary,
                shape: BoxShape.circle,
              ),
            ),
            const SizedBox(width: 8),
            Expanded(
              child: Column(
                mainAxisAlignment: MainAxisAlignment.center,
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Row(
                    children: [
                      Flexible(
                        child: Text(
                          job.name.isEmpty ? 'automation' : job.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: TextStyle(
                            fontSize: 11.5,
                            color: palette.textPrimary,
                          ),
                        ),
                      ),
                      if (job.schedule.isNotEmpty) ...[
                        const SizedBox(width: 5),
                        _OriginBadge(
                          label: job.schedule,
                          color: palette.textMuted,
                        ),
                      ],
                      if (job.agentId.isNotEmpty) ...[
                        const SizedBox(width: 4),
                        _OriginBadge(
                          label: job.agentId.toLowerCase(),
                          color: palette.primaryGlow,
                        ),
                      ],
                    ],
                  ),
                  const SizedBox(height: 2),
                  Text(
                    '$next · $last · ${job.runCount} runs',
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: TextStyle(fontSize: 11, color: palette.textMuted),
                  ),
                ],
              ),
            ),
          ],
        ),
      ),
    );
  }
}
