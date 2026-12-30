import 'dart:async';

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../models/api_models.dart';
import '../models/collection.dart';
import 'sdk_client.dart';
import 'websocket_service.dart';

const _unset = Object();

/// Origin filter modes (C4): `all | human | voice | employee | agent | other`.
///
/// - human  = server-side fetch of the origins {tui, cli, gui}
/// - voice / employee / agent = server-side fetch of that single origin
/// - all    = no origin param (legacy fetch-everything)
/// - other  = fetch ALL, then client-drop the known origins
///            {tui, cli, gui, voice, employee, agent} — same complement
///            rule as the TUI (leaf 04); catches mcp/telegram/daemon/''.
const List<String> originFilterModes = [
  'all',
  'human',
  'voice',
  'employee',
  'agent',
  'other',
];

/// Origins considered "human" (C4) — selectable through the origin dropdown.
///
/// Contract delta 2026-12-27 (#340): the DEFAULT view is now `all` (was
/// `human`), so voice/employee/agent/archived sessions are discoverable in
/// the session column without first changing the origin dropdown. `human`
/// remains one of the [originFilterModes].
const List<String> humanOrigins = ['tui', 'cli', 'gui'];

/// All known origins; the client-side 'other' filter drops anything here.
const Set<String> knownOrigins = {
  'tui',
  'cli',
  'gui',
  'voice',
  'employee',
  'agent',
};

/// Server-side origin allow-list for a filter mode, or null when the mode
/// needs no `?origin=` param ('all' and 'other' both fetch everything).
List<String>? originQueryParam(String mode) {
  switch (mode) {
    case 'human':
      return humanOrigins;
    case 'voice':
    case 'employee':
    case 'agent':
      return [mode];
    default:
      return null; // 'all' | 'other' -> no server param
  }
}

/// Client-side predicate for the 'other' mode (complement of [knownOrigins]).
bool sessionMatchesOriginFilter(Session session, String mode) {
  if (mode != 'other') return true;
  return !knownOrigins.contains(session.origin);
}

/// Session state tracked by SessionNotifier
class SessionState {
  final List<Session> sessions;
  final bool isLoading;
  final String? error;

  /// Current origin filter mode (see [originFilterModes]); default 'all'.
  ///
  /// Contract delta 2026-12-27 (#340): default `all` (was `human` per C4) so
  /// archived and non-human-origin sessions are discoverable by default.
  final String originFilter;

  /// Current group-mode axis: 'project' | 'employee' | 'agent'.
  final String groupMode;

  /// Session collections loaded from `GET /api/v1/session-collections`.
  final List<Collection> collections;

  /// Collection whose members currently filter the session feed (null = all).
  final String? activeCollectionId;

  const SessionState({
    this.sessions = const [],
    this.isLoading = false,
    this.error,
    this.originFilter = 'all',
    this.groupMode = 'project',
    this.collections = const [],
    this.activeCollectionId,
  });

  SessionState copyWith({
    List<Session>? sessions,
    bool? isLoading,
    Object? error = _unset,
    String? originFilter,
    String? groupMode,
    List<Collection>? collections,
    Object? activeCollectionId = _unset,
  }) {
    return SessionState(
      sessions: sessions ?? this.sessions,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
      originFilter: originFilter ?? this.originFilter,
      groupMode: groupMode ?? this.groupMode,
      collections: collections ?? this.collections,
      activeCollectionId: identical(activeCollectionId, _unset)
          ? this.activeCollectionId
          : activeCollectionId as String?,
    );
  }
}

/// StateNotifier that manages session CRUD operations
class SessionNotifier extends StateNotifier<SessionState> {
  SessionNotifier({
    required this.sdkClient,
    required WebSocketService websocket,
  }) : super(const SessionState()) {
    _initWebSocket(websocket);
  }

  final SdkApiClient sdkClient;
  StreamSubscription<Map<String, dynamic>>? _titleSubscription;

  /// Initialize WebSocket subscription for session title updates
  void _initWebSocket(WebSocketService websocket) {
    _titleSubscription = websocket.subscribeToSessionTitles().listen((message) {
      final sessionId = message['session_id'] as String?;
      if (sessionId == null) return;
      // Route through Session.fromJson so live title refreshes obey the
      // SAME display precedence as a reload (H5): description wins over
      // the auto-generated name. Applying the raw name here reverted a
      // user rename the moment the periodic refresher fired.
      final refreshed = Session.fromJson({
        ...message,
        'id': sessionId,
        'created_at': message['created_at'] ?? '1970-01-01T00:00:00Z',
      });
      _updateSessionTitle(
        sessionId,
        refreshed.title,
        refreshed.description ?? '',
      );
    });
  }

  /// Internal method to update session title (called from WebSocket listener)
  void _updateSessionTitle(String sessionId, String title, String description) {
    final updated = state.sessions.map((s) {
      if (s.id == sessionId) {
        return s.copyWith(title: title, description: description);
      }
      return s;
    }).toList();
    updated.sort(_sessionSort);
    state = state.copyWith(sessions: updated, error: null);
  }

  @override
  void dispose() {
    _titleSubscription?.cancel();
    _titleSubscription = null;
    super.dispose();
  }

  /// Fetch sessions from the server for the CURRENT origin filter mode.
  ///
  /// SINGLE-FLIGHT (429 fix, same medicine as the overwatch poll): a call
  /// that arrives while one load is in flight shares that load's future
  /// instead of issuing a second GET. Create/delete/archive paths all fire
  /// a reconciliation load; without the dedupe a create + a tab mount could
  /// stack several GETs in the same second and trip the daemon's per-IP
  /// limiter (120 req/min, burst 30).
  Future<void> loadSessions() {
    final existing = _loadInFlight;
    if (existing != null) return existing;
    final completer = Completer<void>();
    _loadInFlight = completer.future;
    unawaited(
      _loadSessionsOnce().whenComplete(() {
        _loadInFlight = null;
        completer.complete();
      }),
    );
    return completer.future;
  }

  Future<void>? _loadInFlight;

  Future<void> _loadSessionsOnce() async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      final sessions = await _fetchFiltered(state.originFilter);
      // Collections ride along with the session load so chips render on the
      // first frame and the collections lane is populated when opened. A
      // collections failure degrades to the cached list (never fails the
      // session load — older daemons have no collections route).
      List<Collection>? collections;
      try {
        collections = await sdkClient.listCollections();
      } catch (_) {}
      if (!mounted) return;
      state = state.copyWith(
        sessions: sessions,
        collections: collections ?? state.collections,
        isLoading: false,
      );
    } catch (e) {
      if (!mounted) return;
      state = state.copyWith(isLoading: false, error: e.toString());
    }
  }

  /// Change the origin filter mode and reload from the server.
  Future<void> setOriginFilter(String mode) async {
    if (mode == state.originFilter) return;
    state = state.copyWith(originFilter: mode);
    await loadSessions();
  }

  /// Change the group-mode axis (client-side only — no refetch needed;
  /// the cached list is regrouped by the view).
  void setGroupMode(String mode) {
    if (mode == state.groupMode) return;
    state = state.copyWith(groupMode: mode);
  }

  Future<List<Session>> _fetchFiltered(String mode) async {
    // SdkApiClient.listSessions returns the raw `sessions` array;
    // callers deserialize each entry via Session.fromJson because
    // the OpenAPI spec leaves the Session entity untyped.
    final rawSessions = await sdkClient.listSessions(
      origin: originQueryParam(mode),
    );
    final sessions = rawSessions
        .map(Session.fromJson)
        .where((s) => sessionMatchesOriginFilter(s, mode))
        .toList(growable: false);
    return sessions;
  }

  /// Unfiltered session list for the restore/reuse paths (C4 safety):
  /// a narrowed view filter ('human', 'voice', ...) must never hide the most
  /// recent voice/employee session from startup restore, so restore scans an
  /// ALL-origins fetch exactly like pre-leaf behaviour, never the
  /// possibly-narrowed filtered cache. On fetch failure it degrades to
  /// the cached list (restore then behaves like the filtered view).
  Future<List<Session>> _sessionsForRestore() async {
    if (state.originFilter == 'all') return state.sessions;
    try {
      return await _fetchFiltered('all');
    } catch (e) {
      state = state.copyWith(error: e.toString());
      return state.sessions;
    }
  }

  /// Restore-path variant of [findMostRecentSessionWithHistory]: always
  /// evaluates against an UNFILTERED fetch so a narrowed origin view filter
  /// (for example 'human') cannot change which session auto-resume restores.
  Future<Session?> findMostRecentSessionForRestore() async {
    return _mostRecentWithHistory(await _sessionsForRestore());
  }

  /// Restore-path variant of [findReusableEmptySession] with the same
  /// unfiltered-fetch guarantee.
  Future<Session?> findReusableEmptyForRestore() async {
    return _reusableEmpty(await _sessionsForRestore());
  }

  /// Find an existing empty session to reuse instead of creating a new one.
  ///
  /// An "empty" session has no messages, which the backend signals via a
  /// null `leaf_message_id`. Returns the most recent non-archived empty
  /// session (state.sessions is already sorted non-archived-first, then by
  /// lastActivity descending), or null when every session has content.
  ///
  /// Callers should prefer this over [createSession] on startup so relaunching
  /// the UI doesn't accumulate a pile of unused "new session" entries.
  /// NOTE: scans the CURRENT (filtered) list — startup restore paths must use
  /// [findReusableEmptyForRestore] instead.
  Session? findReusableEmptySession() => _reusableEmpty(state.sessions);

  Session? _reusableEmpty(List<Session> sessions) {
    for (final s in sessions) {
      if (s.archived) continue;
      if (s.leafMessageId == null) return s;
    }
    return null;
  }

  /// Find the most recent non-archived session that has real history
  /// (non-null `leaf_message_id`). This is the restore target for
  /// auto_resume=true (03-restore-queue-visibility T1: the GUI half of the
  /// aligned policy - restore the LAST session the user actually used,
  /// never a leftover empty one). Returns null when no session has
  /// content; callers then fall back to [findReusableEmptySession].
  /// NOTE: scans the CURRENT (filtered) list — startup restore paths must
  /// use [findMostRecentSessionForRestore] instead.
  Session? findMostRecentSessionWithHistory() =>
      _mostRecentWithHistory(state.sessions);

  Session? _mostRecentWithHistory(List<Session> sessions) {
    for (final s in sessions) {
      if (s.archived) continue;
      if (s.leafMessageId != null) return s;
    }
    return null;
  }

  /// Create a new session with the given title.
  ///
  /// Inserts the newly created session into local state immediately so
  /// the caller gets it back without waiting for a list refresh. A
  /// background [loadSessions] is fired-and-forgotten via [unawaited]
  /// to reconcile with the server's persisted ordering; that call is
  /// single-flight-deduped inside [loadSessions], so a create storm can
  /// never stack reconciliation GETs against the daemon limiter.
  ///
  /// When [cwd] is provided, the daemon resolves or registers a project
  /// at that path, binding the session to the user's actual repo instead
  /// of a synthetic default.
  ///
  /// Failure contract (the 'new'-button fix): returns null on failure and
  /// carries the failure message in state.error — INCLUDING an HTTP 429
  /// from the daemon limiter — so every caller can render WHY the create
  /// failed instead of reading a silent no-op. Null on failure, never a
  /// throw: some callers (the chat input's /new) fire-and-forget this.
  Future<Session?> createSession(
    String title, {
    String? projectId,
    String? cwd,
  }) async {
    try {
      final raw = await sdkClient.createSession(
        title: title,
        projectId: projectId,
        cwd: cwd,
      );
      final session = Session.fromJson(raw);
      // Insert into local state right away — no server round-trip.
      final updated = [session, ...state.sessions];
      updateSessions(updated);
      // Refresh in the background to pick up server-side sort order or
      // server-defaulted fields. Deliberately unawaited: the caller has
      // already received the session and the UI must not hang if the
      // daemon's GET /api/v1/sessions stalls. Single-flight inside
      // loadSessions, so a create storm never stacks reconciliation GETs.
      unawaited(loadSessions());
      return session;
    } catch (e) {
      state = state.copyWith(isLoading: false, error: _createFailure(e));
      return null;
    }
  }

  /// One-line failure message for a create rejection. Dio wraps the
  /// multi-sentence validateStatus essay; the server's user-language line
  /// (or at least the status code) is what the user can act on.
  static String _createFailure(Object e) {
    final s = e.toString();
    if (s.length <= 200) return s;
    return s.substring(0, 200);
  }

  /// Delete a session by its ID
  Future<void> deleteSession(String id) async {
    try {
      await sdkClient.deleteSession(id);
      state = state.copyWith(
        sessions: state.sessions.where((s) => s.id != id).toList(),
        error: null,
      );
    } catch (e) {
      state = state.copyWith(isLoading: false, error: e.toString());
    }
  }

  /// Replace the sessions list in state without a server round-trip.
  ///
  /// Used by callers that patch a single session field (e.g. the chat
  /// input auto-derives a title via `session.generate_description` and
  /// patches the matching entry locally). The daemon has already
  /// persisted the change by the time this is called, so a subsequent
  /// [loadSessions] would also reflect it — this method avoids the
  /// extra round-trip.
  void updateSessions(List<Session> sessions) {
    state = state.copyWith(sessions: sessions, error: null);
  }

  /// Archive a session. Mutates local state to flip the flag and re-sorts
  /// the list so archived sessions move to the bottom.
  Future<void> archiveSession(String sessionId) async {
    try {
      await sdkClient.archiveSession(sessionId, archived: true);
      state = _withArchiveFlag(state, sessionId, archived: true);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  /// Rename a session (same daemon endpoint the TUI rename uses: the TUI's
  /// renameSession calls RPC UpdateSessionDescription, which lands on
  /// PATCH /api/v1/sessions/{id} {"description": ...}). Updates the local
  /// list in place so no round-trip is needed.
  Future<void> renameSession(String sessionId, String title) async {
    try {
      await sdkClient.updateSessionDescription(sessionId, title);
      final updated = state.sessions.map((s) {
        if (s.id == sessionId) {
          return s.copyWith(title: title, description: title);
        }
        return s;
      }).toList();
      state = state.copyWith(sessions: updated, error: null);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  /// Fork a session at a persisted message (POST
  /// /api/v1/sessions/{id}/fork).
  ///
  /// On success the new fork is appended to the local session list and
  /// returned; on failure state.error carries the message and null is
  /// returned so callers never navigate to a fork that was not created.
  Future<Session?> forkSession(
    String sessionId,
    int fromMessageId, {
    String? name,
  }) async {
    try {
      final forked = await sdkClient.forkSession(
        sessionId,
        fromMessageId,
        name: name,
      );
      state = state.copyWith(
        sessions: [...state.sessions, forked],
        error: null,
      );
      return forked;
    } catch (e) {
      state = state.copyWith(error: e.toString());
      return null;
    }
  }

  /// Unarchive a session. Mutates local state to flip the flag and re-sorts.
  Future<void> unarchiveSession(String sessionId) async {
    try {
      await sdkClient.archiveSession(sessionId, archived: false);
      state = _withArchiveFlag(state, sessionId, archived: false);
    } catch (e) {
      state = state.copyWith(error: e.toString());
    }
  }

  // -------------------------------------------------------------------------
  // Session collections (plan 20261228-collections, master C4/C5)
  // -------------------------------------------------------------------------

  /// Reload the collections list from the daemon. Failures keep the cached
  /// list so the lane and chips degrade instead of blanking.
  Future<void> loadCollections() async {
    try {
      final collections = await sdkClient.listCollections();
      if (!mounted) return;
      state = state.copyWith(collections: collections);
    } catch (e) {
      // Degrade to the cached list; surface in the collections error slot is
      // not required for the feed, so keep session state untouched.
      debugPrint('[session-notifier] loadCollections: $e');
    }
  }

  /// Create a collection; on success it is appended to state and returned.
  /// On failure state.error carries the message and null is returned.
  Future<Collection?> createCollection({
    required String name,
    String description = '',
    List<String> sessionIds = const <String>[],
    List<String> automationIds = const <String>[],
  }) async {
    try {
      final created = await sdkClient.createCollection(
        name: name,
        description: description,
        sessionIds: sessionIds,
        automationIds: automationIds,
      );
      if (!mounted) return created;
      state = state.copyWith(
        collections: [...state.collections, created],
        error: null,
      );
      return created;
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
      return null;
    }
  }

  /// Update a collection's name/description in place.
  Future<void> updateCollection(
    String collectionId, {
    String? name,
    String? description,
  }) async {
    try {
      final updated = await sdkClient.updateCollection(
        collectionId,
        name: name,
        description: description,
      );
      if (!mounted) return;
      final next = state.collections
          .map((c) => c.id == collectionId ? updated : c)
          .toList(growable: false);
      state = state.copyWith(collections: next, error: null);
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  /// Delete a collection; clears the active filter when it pointed at it.
  Future<void> deleteCollection(String collectionId) async {
    try {
      await sdkClient.deleteCollection(collectionId);
      if (!mounted) return;
      state = state.copyWith(
        collections: state.collections
            .where((c) => c.id != collectionId)
            .toList(growable: false),
        activeCollectionId: state.activeCollectionId == collectionId
            ? null
            : state.activeCollectionId,
        error: null,
      );
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  /// Add a session to a collection.
  Future<void> addCollectionMember(
    String collectionId,
    String sessionId, {
    String? note,
  }) async {
    try {
      final updated = await sdkClient.addCollectionMember(
        collectionId,
        sessionId,
        note: note,
      );
      if (!mounted) return;
      _replaceCollection(updated);
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  /// Remove a session from a collection.
  Future<void> removeCollectionMember(
    String collectionId,
    String sessionId,
  ) async {
    try {
      final updated = await sdkClient.removeCollectionMember(
        collectionId,
        sessionId,
      );
      if (!mounted) return;
      _replaceCollection(updated);
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  /// Add an automation (scheduler job) to a collection (gh-541).
  Future<void> addCollectionAutomation(
    String collectionId,
    String automationId,
  ) async {
    try {
      final updated = await sdkClient.addCollectionAutomation(
        collectionId,
        automationId,
      );
      if (!mounted) return;
      _replaceCollection(updated);
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  /// Remove an automation (scheduler job) from a collection (gh-541).
  Future<void> removeCollectionAutomation(
    String collectionId,
    String automationId,
  ) async {
    try {
      final updated = await sdkClient.removeCollectionAutomation(
        collectionId,
        automationId,
      );
      if (!mounted) return;
      _replaceCollection(updated);
    } catch (e) {
      if (mounted) state = state.copyWith(error: e.toString());
    }
  }

  void _replaceCollection(Collection updated) {
    state = state.copyWith(
      collections: state.collections
          .map((c) => c.id == updated.id ? updated : c)
          .toList(growable: false),
      error: null,
    );
  }

  /// Set the collection whose members filter the session feed (null clears).
  void setActiveCollection(String? collectionId) {
    if (state.activeCollectionId == collectionId) return;
    state = state.copyWith(activeCollectionId: collectionId);
  }

  /// Toggle the feed filter: picking the active collection clears it (C5).
  void toggleActiveCollection(String collectionId) {
    if (state.activeCollectionId == collectionId) {
      setActiveCollection(null);
    } else {
      setActiveCollection(collectionId);
    }
  }
}

/// Returns a new SessionState with the given session's archived flag
/// flipped, and the list re-sorted (non-archived first, then by
/// lastActivity descending — mirroring the backend's ORDER BY).
SessionState _withArchiveFlag(
  SessionState current,
  String sessionId, {
  required bool archived,
}) {
  final updated = current.sessions.map((s) {
    if (s.id == sessionId) return s.copyWith(archived: archived);
    return s;
  }).toList();
  updated.sort(_sessionSort);
  return current.copyWith(sessions: updated, error: null);
}

/// Comparator: non-archived first, then by lastActivity descending
/// (falls back to createdAt when lastActivity is null).
int _sessionSort(Session a, Session b) {
  if (a.archived != b.archived) {
    return a.archived ? 1 : -1;
  }
  final aTime = a.lastActivity ?? a.createdAt;
  final bTime = b.lastActivity ?? b.createdAt;
  return bTime.compareTo(aTime);
}
