// E2E-only stub daemon: an in-process HTTP(+WS) server that speaks the
// meept daemon's wire shapes. Field names and framing are copied from the
// Go handlers in internal/comm/http (read-only reference) — that parity is
// the entire point of this stub:
//
//   POST /api/v1/chat/submit   -> ack envelope from SubmitHandler.buildAck
//                                 (internal/rpc/chat_submit.go): frozen key
//                                 set turn_id, conversation_id, session_id,
//                                 accepted, note.
//   GET  /api/v1/sessions      -> {"sessions": [...], "count": N}
//                                 (handleSessionList; KeyCount = "count")
//   GET  /api/v1/sessions/{id} -> raw session row from the scripted list
//                                 (handleSessionGet shape; 404 when absent)
//   POST /api/v1/search        -> {"results": [...], "count": N}
//                                 (handleSearch / SearchService.Search;
//                                 items carry type/id/title/snippet/
//                                 relevance and session_id on message rows)
//   POST /api/v1/search/semantic -> {"results": [...], "mode": "...",
//                                 "err": "..."} (handleSearchSemantic /
//                                 SemanticSearchResponse)
//   GET  /api/v1/sessions/{id}/messages -> {"messages": [], "total": N}
//                                 (handleSessionMessages; total = session
//                                 full count, not page length)
//   GET  /api/v1/projects      -> {"projects": [...], "count": N}
//                                 (handleProjectList; entries carry the
//                                 project.Project JSON keys: id, name,
//                                 mode, branch, local_path, status)
//   GET  /api/v1/projects/{id}/status -> project.ProjectStatus
//                                 (handleProjectStatus: branch, dirty,
//                                 ahead, behind, modified_files; 404 when
//                                 the test declared no status for that id,
//                                 which the client treats as a failed call)
//   GET  /api/v1/config/client -> {"content": "..."} (handleGetClientConfig)
//   GET  /api/v1/status        -> {"status": "ok"}
//   GET  /api/v1/chat/stream   -> SSE, framing from internal/comm/http/sse.go:
//                                 "event: <name>\ndata: <json>\n\n", an
//                                 initial `connected {"status":"ok"}` frame
//                                 and `: heartbeat\n\n` comments. The Go
//                                 handler sends NO terminal sentinel on this
//                                 endpoint — it streams until the client
//                                 disconnects — so the stub does the same:
//                                 after the scripted frames the connection
//                                 stays open (the test client closes it).
//   GET  /ws                   -> WebSocket upgrade (handleWebSocket): a
//                                 `status {"connected":true}` welcome frame,
//                                 `pong` replies, `subscribed` acks, and
//                                 `{type, data}` event frames shaped like
//                                 transformBusEventToWS relays. Event
//                                 frames honor the daemon's PER-CONNECTION
//                                 session filter (see broadcastWsEvent and
//                                 _shouldSend below, mirroring
//                                 WebSocketHub.ShouldSend in
//                                 internal/comm/http/server.go:597): a
//                                 connection that armed no filter gets
//                                 broadcast; one that subscribed receives
//                                 only its granted sessions, minus any
//                                 channel-scoped unsubscribes.
//
// DO NOT import from production code — test/e2e only.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

/// Restore real socket I/O under the flutter_test binding.
///
/// TestWidgetsFlutterBinding installs `HttpOverrides.global =
/// _MockHttpOverrides()` (every HttpClient returns an empty 400 and
/// WebSocket upgrades fail with "Mocked response"). The override is
/// process-global, not zone-local, so tester.runAsync alone cannot bypass
/// it. Each `flutter test` file runs in its own isolate, so clearing the
/// global here affects ONLY this e2e isolate — the rest of the suite keeps
/// the mock. Call once at the top of every e2e main(), after
/// TestWidgetsFlutterBinding.ensureInitialized().
void useRealHttp() {
  HttpOverrides.global = _ZeroIdleHttpOverrides();
}

/// Real loopback I/O, but with idleTimeout zero so a pooled keep-alive
/// connection never leaves a 15s dart:io idle timer pending in the
/// fake-async zone at test end (Dart 3.14 / Flutter 3.50 started tripping
/// the flutter_test "A Timer is still pending" invariant on those).
class _ZeroIdleHttpOverrides extends HttpOverrides {
  @override
  HttpClient createHttpClient(SecurityContext? context) {
    final client = super.createHttpClient(context);
    client.idleTimeout = Duration.zero;
    return client;
  }
}

/// One scripted server-pushed event frame.
///
/// [type] is the wire event name: the SSE `event:` line name, or the WS
/// envelope `type` (transformBusEventToWS classification: `chat_message` or
/// `agent_progress`). [payload] is the event body — the daemon's bus payload
/// keys (turn_id, session_id / conversation_id, content, status, reply,
/// handler_case, ...). Per the leaf contract the payload may carry its own
/// `type` key; it must match [type] and the WS serve path normalizes it.
class StubSseEvent {
  final String type;
  final Map<String, dynamic> payload;

  const StubSseEvent(this.type, this.payload);
}

/// One connection's WS filter state — the Dart twin of the Go
/// `wsConnSubs` struct (internal/comm/http/server.go:354).
class _WsConnSubs {
  /// Sessions this connection has explicitly SUBSCRIBED to. A subscribe is
  /// an opt-IN that clears any suppression recorded for the same session
  /// (SubscribeSession, server.go:518-540).
  final Set<String> sessions = {};

  /// `(channel, session)` opt-outs recorded by unsubscribe frames.
  /// Channel "" normalizes to "all" (normalizeChannel, server.go:571).
  final Set<(String, String)> suppressed = {};

  void subscribe(String sessionId) {
    sessions.add(sessionId);
    suppressed.removeWhere((entry) => entry.$2 == sessionId);
  }

  void unsubscribe(String sessionId, String channel) {
    suppressed.add((channel.isEmpty ? _wsChannelAll : channel, sessionId));
  }
}

const String _wsChannelAll = 'all';
const String _wsChannelChat = 'chat';
const String _wsChannelProgress = 'progress';

/// The subscription channel that scopes an event type (wsEventChannel,
/// internal/comm/http/server.go:381): `chat_message` is chat-scoped,
/// `agent_progress` is progress-scoped, everything else falls back to the
/// legacy catch-all "all".
String _wsEventChannel(String eventType) {
  switch (eventType) {
    case 'chat_message':
      return _wsChannelChat;
    case 'agent_progress':
      return _wsChannelProgress;
    default:
      return _wsChannelAll;
  }
}

/// The delivery decision — the stub's byte-for-byte mirror of
/// WebSocketHub.ShouldSend (internal/comm/http/server.go:597-623).
bool _shouldSend(_WsConnSubs? subs, String eventType, String sessionId) {
  if (sessionId.isEmpty) {
    return true; // session-less event: nothing to match, broadcast
  }
  if (subs == null) {
    return true; // no filters = broadcast to all
  }
  if (!subs.sessions.contains(sessionId)) {
    return false;
  }
  final channel = _wsEventChannel(eventType);
  if (subs.suppressed.contains((channel, sessionId))) {
    return false;
  }
  if (channel != _wsChannelAll &&
      subs.suppressed.contains((_wsChannelAll, sessionId))) {
    return false; // channel-less unsubscribe = connection-wide opt-out
  }
  return true;
}

class _ScriptedTurn {
  final String turnId;
  final String sessionId;
  final List<StubSseEvent> events;

  _ScriptedTurn({
    required this.turnId,
    required this.sessionId,
    required this.events,
  });
}

/// In-process stub of the meept daemon's HTTP/WS surface.
///
/// Binds 127.0.0.1 on an ephemeral port; serves ONLY the endpoints the gui
/// flows need. Wire shapes are pinned in stub_daemon_test.dart.
class StubDaemon {
  HttpServer? _server;
  final List<_ScriptedTurn> _queuedTurns = [];
  final Map<String, int> _submitCountsByTurn = {};
  final List<Map<String, dynamic>> _submittedBodies = [];
  List<Map<String, dynamic>> _sessions = const [];

  /// Served by GET /api/v1/projects (production handleProjectList shape).
  List<Map<String, dynamic>> _projects = const [];

  /// Status returned by GET /api/v1/projects/{id}/status, keyed by project
  /// id. A project absent here answers 404 — the "status unavailable"
  /// branch providers must degrade over.
  final Map<String, Map<String, dynamic>> _projectStatus = {};

  /// Per-session scripted bodies for GET /api/v1/sessions/{id}/messages.
  /// Unscripted sessions fall back to the empty-history shape
  /// ({messages: [], total: 0}) pinned in stub_daemon_test.dart.
  final Map<String, ({List<Map<String, dynamic>> messages, int total})>
  _sessionMessages = {};

  /// Scripted rows served by POST /api/v1/search and
  /// POST /api/v1/search/semantic (SearchResult wire shapes from
  /// internal/services/search_service.go: type, id, title, snippet,
  /// relevance, optional session_id). Default empty.
  List<Map<String, dynamic>> _searchResults = const [];

  /// Mode reported by POST /api/v1/search/semantic when the request does not
  /// ask for `mode: "substring"` (the daemon falls back to `keyword` when no
  /// embedder is configured; tests may script `semantic` instead).
  String _semanticMode = 'keyword';

  /// Raw parsed bodies received on POST /api/v1/search, in call order.
  final List<Map<String, dynamic>> _searchKeywordBodies = [];

  /// Raw parsed bodies received on POST /api/v1/search/semantic, in order.
  final List<Map<String, dynamic>> _searchSemanticBodies = [];
  int _submitCount = 0;

  /// Scripted OW-C2 attention items served by GET /api/v1/attention
  /// (internal/rpc/attention.go AttentionItem shapes, `{items: []}` envelope).
  /// Empty until a test scripts them — the GUI's attention feed and the
  /// drawer's change cards both read this one route.
  List<Map<String, dynamic>> _attentionItems = const [];

  /// POST /api/v1/bus/call bodies, in call order (`{method, params}`). The
  /// resolve-path tests read this to prove WHICH rpc an option dispatched.
  final List<Map<String, dynamic>> _busCalls = [];

  /// Session-collections state served by /api/v1/session-collections
  /// (master C4 wire shape: Collection maps keyed id, owner_id, name,
  /// description, created_at, updated_at, member_ids). Mutable: a POST
  /// appends and a PATCH/DELETE rewrites, so the create flow can assert the
  /// new row appears in the lane after submit.
  final List<Map<String, dynamic>> _collections = [];

  /// Bodies received on POST /api/v1/session-collections, in call order
  /// (`{name, description, session_ids, automation_ids}`).
  final List<Map<String, dynamic>> _collectionCreateBodies = [];

  /// Rows served by GET /api/v1/scheduler/jobs (`{jobs: [...], count: N}`).
  /// Empty until a test scripts them.
  List<Map<String, dynamic>> _schedulerJobs = const [];

  /// Bodies received on PATCH /api/v1/session-collections/{id}, in order
  /// (`{name?, description?}`).
  final List<Map<String, dynamic>> _collectionPatchBodies = [];

  /// Bodies received on POST /api/v1/session-collections/{id}/members, in
  /// order (`{session_id, note?}` or `{automation_id}`).
  final List<Map<String, dynamic>> _collectionMemberAddBodies = [];

  /// Membership removals received on DELETE
  /// /api/v1/session-collections/{id}/members/{member_id}, in order
  /// (`{collection_id, member_id, kind}`; kind is `''` for sessions).
  final List<Map<String, String>> _collectionMemberRemoves = [];

  /// Verbatim meept.json5 text served (and rewritten) by
  /// GET/POST /api/v1/config/main. Empty until a test scripts it.
  String _mainConfigContent = '';

  /// Bodies received on POST /api/v1/config/main (`{content}`), in order.
  final List<Map<String, dynamic>> _mainConfigBodies = [];

  /// Per-session scripted pending-change rows for
  /// GET /api/v1/sessions/{id}/pending-changes (bare array: id, file_path,
  /// diff, created_at, expires_at).
  final Map<String, List<Map<String, dynamic>>> _pendingChanges = {};

  /// Accept/reject ids recorded off POST
  /// /api/v1/pending-changes/{id}/{accept,reject}, in call order.
  final List<String> _acceptedChangeIds = [];
  final List<String> _rejectedChangeIds = [];

  /// Number of GET /api/v1/sessions/{id}/pending-changes requests served. The
  /// drawer's change CARDS must come from the attention feed (issue #286), so
  /// a card render leaves this at ZERO; the footer/status counts are the only
  /// readers of this route.
  int _pendingChangesRequestCount = 0;

  /// Total HTTP API requests routed (see [servedRequestCount]).
  int _servedRequestCount = 0;

  /// Scripted accepted-change journal rows for
  /// GET /api/v1/changes/journal (bare array: id, session_id, file_path,
  /// post_sha, applied_at, change_ids, pre_image_size — the
  /// journalListItem shape in internal/comm/http/changes_handlers.go).
  List<Map<String, dynamic>> _journalEntries = [];

  /// When true GET/POST on the journal routes answer the registry-off 503 the
  /// real daemon emits (`{"error": "change journal not enabled"}`).
  bool _journalDisabled = false;

  /// Number of GET /api/v1/changes/journal requests served, and the query the
  /// last one carried (the surface must send an explicit `limit`).
  int _journalRequestCount = 0;
  Map<String, String> _lastJournalQuery = const {};

  /// Journal entry ids reverted through POST
  /// /api/v1/changes/journal/{id}/revert, in call order.
  final List<String> _revertedJournalIds = [];

  /// Number of GET /api/v1/sessions/{id}/messages requests served. The
  /// session column must never hit this route to learn a row's count (issue
  /// #283): the list payload carries `message_count` for every row.
  int _sessionMessagesRequestCount = 0;
  final Set<WebSocket> _wsSockets = {};
  final Set<String> _wsChatSubscriptions = {};

  /// Per-connection WS filter state, keyed by the server-side socket.
  ///
  /// Mirrors WebSocketHub.wsConnSubs (internal/comm/http/server.go:354):
  /// a SUBSCRIBED session set plus a CHANNEL-SCOPED SUPPRESSION set, both
  /// created on the first subscribe OR unsubscribe. A connection absent
  /// from this map has sent neither frame and is therefore in broadcast
  /// mode (ShouldSend: `subs == nil` → true). One present but carrying
  /// no session in `.sessions` is filtered — suppression without a grant
  /// still suppresses, which is the documented least-surprise opt-out.
  final Map<WebSocket, _WsConnSubs> _wsSessionFilters = {};
  bool _disposed = false;

  StubDaemon._();

  /// Start the stub on 127.0.0.1 with an ephemeral port.
  static Future<StubDaemon> start() async {
    final daemon = StubDaemon._();
    daemon._server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    unawaited(daemon._serve());
    return daemon;
  }

  /// http://127.0.0.1:<ephemeral>
  String get baseUrl {
    final s = _server;
    if (s == null) {
      throw StateError('StubDaemon.start() was never called');
    }
    return 'http://${s.address.host}:${s.port}';
  }

  int get port => _server?.port ?? 0;

  /// Number of POST /api/v1/chat/submit calls received.
  int get submitCount => _submitCount;

  /// Number of GET /api/v1/sessions/{id}/messages calls received.
  ///
  /// Issue #283's N+1 proof: a rendered session list must leave this at ZERO —
  /// every row's count comes from `message_count` on the list payload, not a
  /// per-session request.
  int get sessionMessagesRequestCount => _sessionMessagesRequestCount;

  /// Bodies received on the submit endpoint (parsed JSON).
  List<Map<String, dynamic>> get submittedBodies =>
      List.unmodifiable(_submittedBodies);

  /// Session ids seen in `subscribe` frames on the /ws channel.
  Set<String> get wsChatSubscriptions => Set.unmodifiable(_wsChatSubscriptions);

  /// Number of /ws connections this stub has accepted so far.
  ///
  /// Connections are identified to tests by ACCEPT ORDER (index
  /// [0, wsConnectionCount)), because the server-side *WebSocket a
  /// subscribe frame arms belongs to the server's accept loop while the
  /// socket a test holds is the client's end of the same pipe — two
  /// distinct objects that never compare equal.
  int get wsConnectionCount => _wsSockets.length;

  /// The session ids connection [index] has SUBSCRIBED to, or null when
  /// that connection armed no filter at all (broadcast mode).
  Set<String>? sessionFilterOfConnection(int index) {
    final socket = _wsSocketAt(index);
    if (socket == null) return null;
    final subs = _wsSessionFilters[socket];
    return subs == null ? null : Set.unmodifiable(subs.sessions);
  }

  /// Whether the stub would deliver an event of [eventType] for
  /// [sessionId] to connection [index] — the stub's mirror of
  /// WebSocketHub.ShouldSend (internal/comm/http/server.go:597), which
  /// ShouldSendProgress now delegates to (server.go:628):
  ///
  ///   * a session-less event goes to everyone (it cannot be matched
  ///     against any filter, so filtering it would drop it for all);
  ///   * a connection with no filter entry is in broadcast mode;
  ///   * otherwise the session must be a member of the granted session
  ///     set, and must not carry a suppression for this event's channel
  ///     (a channel-less unsubscribe is the connection-wide opt-out and
  ///     suppresses on every channel).
  bool shouldSend(int index, String eventType, String sessionId) {
    final socket = _wsSocketAt(index);
    if (socket == null) return false; // unknown connection: never delivered
    return _shouldSend(_wsSessionFilters[socket], eventType, sessionId);
  }

  /// [shouldSend] for the `agent_progress` channel — the progress-frame
  /// variant the relay uses (ShouldSendProgress).
  bool shouldSendProgress(int index, String sessionId) =>
      shouldSend(index, 'agent_progress', sessionId);

  /// The server-side socket at accept position [index], or null once the
  /// connection has closed.
  WebSocket? _wsSocketAt(int index) {
    if (index < 0 || index >= _wsSockets.length) return null;
    return _wsSockets.elementAt(index);
  }

  /// Script one turn: the submit endpoint will mint exactly [turnId], and the
  /// stream/socket endpoints will push [events] for it.
  void enqueueChatTurn({
    required String turnId,
    String sessionId = 'e2e-session',
    required List<StubSseEvent> events,
  }) {
    _queuedTurns.add(
      _ScriptedTurn(turnId: turnId, sessionId: sessionId, events: events),
    );
  }

  /// Script the GET /api/v1/sessions list body (array of raw session maps —
  /// field names must already match the Go session service's JSON keys).
  void enqueueSessionList(List<Map<String, dynamic>> sessions) {
    _sessions = List.of(sessions);
  }

  /// Script the rows served by both search routes. Each row must already be
  /// in the Go SearchResult wire shape (`type`, `id`, `title`, `snippet`,
  /// `relevance`, and `session_id` on message rows).
  void enqueueSearchResults(
    List<Map<String, dynamic>> results, {
    String semanticMode = 'keyword',
  }) {
    _searchResults = List.of(results);
    _semanticMode = semanticMode;
  }

  /// Parsed bodies received on POST /api/v1/search, in call order.
  List<Map<String, dynamic>> get searchKeywordBodies =>
      List.unmodifiable(_searchKeywordBodies);

  /// Parsed bodies received on POST /api/v1/search/semantic, in call order.
  List<Map<String, dynamic>> get searchSemanticBodies =>
      List.unmodifiable(_searchSemanticBodies);

  /// Script the GET /api/v1/sessions/{id}/messages body for one session.
  ///
  /// [messages] is the array of raw session.Message maps (field names must
  /// already match the Go session service's JSON keys); [total] mirrors
  /// handleSessionMessages' semantics — the session's FULL count, not the
  /// page length — and defaults to the array length.
  void enqueueSessionMessages(
    String sessionId,
    List<Map<String, dynamic>> messages, {
    int? total,
  }) {
    _sessionMessages[sessionId] = (
      messages: List.of(messages),
      total: total ?? messages.length,
    );
  }

  /// Script the GET /api/v1/projects list body (array of raw
  /// project.Project maps — field names must already match the Go
  /// struct's JSON keys: id, name, mode, branch, local_path, status).
  void enqueueProjectList(List<Map<String, dynamic>> projects) {
    _projects = List.of(projects);
  }

  /// Script GET /api/v1/projects/{id}/status for [projectId]. Without an
  /// entry the endpoint answers 404, which clients treat as a failed
  /// status read (branch/dirty degrade to empty).
  void enqueueProjectStatus(String projectId, Map<String, dynamic> status) {
    _projectStatus[projectId] = Map<String, dynamic>.from(status);
  }

  /// Script the OW-C2 attention feed body (`{items: [...]}`, item maps already
  /// in the Go handler's wire shape — see internal/rpc/attention.go
  /// AttentionItem: id, kind, project_id, goal_id, plan_id, task_id, step_id,
  /// question, why, options[{key,label,resolve?}], recommendation, evidence,
  /// created_at, age_secs, resolve).
  void enqueueAttentionItems(List<Map<String, dynamic>> items) {
    _attentionItems = List.of(items);
  }

  /// Script the collections served by GET /api/v1/session-collections. Each
  /// row is a Collection map in the C4 wire shape (id, owner_id, name,
  /// description, created_at, updated_at, member_ids, automation_ids).
  void enqueueCollections(List<Map<String, dynamic>> collections) {
    _collections
      ..clear()
      ..addAll(collections);
  }

  /// Script the scheduler jobs served by GET /api/v1/scheduler/jobs
  /// (`{jobs: [...], count: N}`). Each row is a scheduler job view map.
  void enqueueSchedulerJobs(List<Map<String, dynamic>> jobs) {
    _schedulerJobs = List.of(jobs);
  }

  /// Script the raw meept.json5 text served by GET /api/v1/config/main.
  void enqueueMainConfig(String content) {
    _mainConfigContent = content;
  }

  /// The live stub collections list, in order (POST appends, PATCH rewrites).
  List<Map<String, dynamic>> get collections => List.unmodifiable(_collections);

  /// Bodies received on POST /api/v1/session-collections, in call order.
  List<Map<String, dynamic>> get collectionCreateBodies =>
      List.unmodifiable(_collectionCreateBodies);

  /// Bodies received on PATCH /api/v1/session-collections/{id}, in order.
  List<Map<String, dynamic>> get collectionPatchBodies =>
      List.unmodifiable(_collectionPatchBodies);

  /// Bodies received on POST /api/v1/session-collections/{id}/members, in
  /// order (`{session_id}` or `{automation_id}`).
  List<Map<String, dynamic>> get collectionMemberAddBodies =>
      List.unmodifiable(_collectionMemberAddBodies);

  /// Membership removals received on DELETE
  /// /api/v1/session-collections/{id}/members/{member_id}, in order.
  List<Map<String, String>> get collectionMemberRemoves =>
      List.unmodifiable(_collectionMemberRemoves);

  /// Bodies received on POST /api/v1/config/main (`{content}`), in order.
  List<Map<String, dynamic>> get mainConfigBodies =>
      List.unmodifiable(_mainConfigBodies);

  /// The current main config text (rewritten by POST /api/v1/config/main).
  String get mainConfigContent => _mainConfigContent;

  /// Script GET /api/v1/sessions/{id}/pending-changes (bare array of
  /// `{id, file_path, diff, created_at, expires_at}`).
  void enqueuePendingChanges(
    String sessionId,
    List<Map<String, dynamic>> entries,
  ) {
    _pendingChanges[sessionId] = List.of(entries);
  }

  /// Bodies POSTed to /api/v1/bus/call, in call order.
  List<Map<String, dynamic>> get busCalls => List.unmodifiable(_busCalls);

  /// Change ids accepted through POST /api/v1/pending-changes/{id}/accept.
  List<String> get acceptedChangeIds => List.unmodifiable(_acceptedChangeIds);

  /// Change ids rejected through POST /api/v1/pending-changes/{id}/reject.
  List<String> get rejectedChangeIds => List.unmodifiable(_rejectedChangeIds);

  /// Total HTTP API requests routed to the stub (any method/path, ws
  /// upgrades excluded). Tests wait for this counter to stop moving instead
  /// of sleeping a fixed beat.
  int get servedRequestCount => _servedRequestCount;

  /// Number of GET /api/v1/sessions/{id}/pending-changes requests served.
  int get pendingChangesRequestCount => _pendingChangesRequestCount;

  /// Script the accepted-change journal
  /// (`GET /api/v1/changes/journal`), entries in the journalListItem shape.
  void scriptJournal(List<Map<String, dynamic>> entries) {
    _journalEntries = [for (final e in entries) Map<String, dynamic>.from(e)];
  }

  /// Answer every journal route with the registry-off 503, like a daemon
  /// booted without the change journal.
  void disableJournal() {
    _journalDisabled = true;
  }

  /// Number of GET /api/v1/changes/journal requests served.
  int get journalRequestCount => _journalRequestCount;

  /// Query parameters the last journal GET carried.
  Map<String, String> get lastJournalQuery => _lastJournalQuery;

  /// Journal entry ids reverted through POST .../journal/{id}/revert.
  List<String> get revertedJournalIds => List.unmodifiable(_revertedJournalIds);

  /// Push [event] to every connected WebSocket client the daemon's
  /// per-connection session filter selects for it
  /// (transformBusEventToWS envelope: {"type": <type>, "data": <payload>}).
  ///
  /// PARITY (was a stub-vs-real gap — this used to fan out to every
  /// socket unconditionally, which made cross-session suppression
  /// structurally untestable in the gui-flows tier): the real relay
  /// derives an event session id from `session_id`, falling back to
  /// `conversation_id`, then keeps the connection only when the id is
  /// empty (nothing to filter on) or ShouldSendProgress(wc, id) says
  /// yes (internal/comm/http/server.go:599-627 and :472). Unsubscribing
  /// the last session returns that connection to broadcast mode on both
  /// sides — the Go hub keeps the (now empty) map entry rather than
  /// deleting it (server.go:455-467 documents exactly that).
  void broadcastWsEvent(StubSseEvent event) {
    final data = Map<String, dynamic>.from(event.payload);
    data['type'] = event.type; // client flatten() re-promotes it to the top
    final frame = jsonEncode({'type': event.type, 'data': data});

    // Relay-site session id: session_id first, conversation_id as the
    // fallback for events that only carry the internal id
    // (agent.progress, tool.execution.progress, agent.event.*).
    final sessionKey = data['session_id'];
    final String sessionId;
    if (sessionKey is String && sessionKey.isNotEmpty) {
      sessionId = sessionKey;
    } else {
      final conv = data['conversation_id'];
      sessionId = conv is String ? conv : '';
    }

    for (final socket in List.of(_wsSockets)) {
      if (!_shouldSend(_wsSessionFilters[socket], event.type, sessionId)) {
        continue; // filtered out for this connection (not delivered)
      }
      try {
        socket.add(frame);
      } catch (_) {
        _wsSockets.remove(socket);
        _wsSessionFilters.remove(socket);
      }
    }
  }

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    for (final socket in _wsSockets) {
      try {
        await socket.close();
      } catch (_) {}
    }
    _wsSockets.clear();
    _wsSessionFilters.clear();
    for (final inbound in _wsInbound) {
      if (!inbound.isClosed) await inbound.close();
    }
    _wsInbound.clear();
    await _server?.close(force: true);
    _server = null;
  }

  // ------------------------------------------------------------------
  // Routing
  // ------------------------------------------------------------------

  Future<void> _serve() async {
    final server = _server;
    if (server == null) return;
    try {
      await for (final req in server) {
        if (_disposed) break;
        unawaited(_route(req));
      }
    } catch (_) {
      // Server force-closed during dispose — expected.
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    try {
      if (req.method == 'GET' && path == '/ws') {
        return await _handleWs(req);
      }
      // Every HTTP API request that reaches the stub, ws upgrades excluded —
      // the quiet/idle signal tests wait on instead of fixed sleeps.
      _servedRequestCount++;
      if (req.method == 'GET' && path == '/api/v1/sessions') {
        return _writeJson(req, 200, {
          'sessions': _sessions,
          'count': _sessions.length, // KeyCount
        });
      }
      if (req.method == 'POST' && path == '/api/v1/search/semantic') {
        return await _handleSearch(req, semantic: true);
      }
      if (req.method == 'POST' && path == '/api/v1/search') {
        return await _handleSearch(req, semantic: false);
      }
      final sessionMatch = RegExp(r'^/api/v1/sessions/([^/]+)$')
          .firstMatch(path);
      if (req.method == 'GET' && sessionMatch != null) {
        final id = sessionMatch.group(1)!;
        final row = _sessions
            .where((s) => s['id'] == id)
            .cast<Map<String, dynamic>?>()
            .firstWhere((s) => true, orElse: () => null);
        if (row == null) {
          return _writeJson(req, 404, {'error': 'session not found: $id'});
        }
        return _writeJson(req, 200, row);
      }
      if (req.method == 'POST' && path == '/api/v1/chat/submit') {
        return await _handleChatSubmit(req);
      }
      if (req.method == 'GET' && path == '/api/v1/chat/stream') {
        return await _handleChatStream(req);
      }
      final messagesMatch = RegExp(r'^/api/v1/sessions/([^/]+)/messages$')
          .firstMatch(path);
      if (req.method == 'GET' && messagesMatch != null) {
        // handleSessionMessages shape: messages guaranteed non-null array,
        // total = the session's FULL count (not the page length).
        _sessionMessagesRequestCount++;
        final scripted = _sessionMessages[messagesMatch.group(1)];
        return _writeJson(req, 200, {
          'messages': scripted?.messages ?? <Map<String, dynamic>>[],
          'total': scripted?.total ?? 0,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/projects') {
        // handleProjectList: {"projects": [...], "count": N}
        return _writeJson(req, 200, {
          'projects': _projects,
          'count': _projects.length,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/missions') {
        // handleMissionsAll (internal/comm/http/api_handlers.go): the
        // all-scope project.missions form the batched overwatch poll
        // reads. Wire shape = ProjectMissionsResponse with project null
        // and per-mission project_id/project_name attribution
        // (internal/rpc/project_missions.go). The stub serves an empty
        // mission set — the attention feed is scripted separately.
        return _writeJson(req, 200, {
          'project': null,
          'missions': const <Map<String, dynamic>>[],
          'attention': const <Map<String, dynamic>>[],
        });
      }
      final projectMissionsMatch = RegExp(
        r'^/api/v1/projects/([^/]+)/missions$',
      ).firstMatch(path);
      if (req.method == 'GET' && projectMissionsMatch != null) {
        // OW-C1 GET /api/v1/projects/{id}/missions shape
        // (internal/rpc/project_missions.go): project + missions + the
        // project's attention slice. The stub serves an empty mission set —
        // the attention feed is scripted separately.
        final id = projectMissionsMatch.group(1)!;
        return _writeJson(req, 200, {
          'project': {'id': id, 'name': id, 'mode': 'git', 'status': 'active'},
          'missions': const <Map<String, dynamic>>[],
          'attention': const <Map<String, dynamic>>[],
        });
      }
      if (req.method == 'GET' && path == '/api/v1/attention') {
        // OW-C2 attention.list mirror (internal/rpc/attention.go handleAttentionList):
        // {"items": [...], "count": N}; ?project_id= scopes the feed, which
        // the handler implements by filtering item.project_id.
        final projectId = req.uri.queryParameters['project_id'] ?? '';
        final items = projectId.isEmpty
            ? _attentionItems
            : _attentionItems
                  .where((item) => item['project_id'] == projectId)
                  .toList(growable: false);
        return _writeJson(req, 200, {'items': items, 'count': items.length});
      }
      if (req.method == 'POST' && path == '/api/v1/bus/call') {
        // POST /api/v1/bus/call (the RPC bridge every attention resolve uses):
        // record {method, params} and answer {"result": {}}. The attention
        // resolve contract is "dispatch the feed's own envelope", so the test
        // asserts the METHOD + PARAMS that arrived, not a side effect.
        final raw = await utf8.decoder.bind(req).join();
        Map<String, dynamic> body = {};
        if (raw.isNotEmpty) {
          final decoded = jsonDecode(raw);
          if (decoded is Map) {
            body = decoded.map((k, v) => MapEntry('$k', v));
          }
        }
        _busCalls.add(body);
        return _writeJson(req, 200, {'result': <String, dynamic>{}});
      }
      // ===== changes journal (GET list / POST per-entry revert) =====
      //
      // Mirrors internal/comm/http/changes_handlers.go: the list is a BARE
      // array of journalListItem (newest first, `session` + `limit` honored),
      // and both routes answer 503 `change journal not enabled` when the
      // journal registry is off — a STATE the drawer renders, not an error.
      if (path == '/api/v1/changes/journal' && req.method == 'GET') {
        _journalRequestCount++;
        _lastJournalQuery = req.uri.queryParameters;
        if (_journalDisabled) {
          return _writeJson(req, 503, {'error': 'change journal not enabled'});
        }
        final session = req.uri.queryParameters['session'] ?? '';
        final limit =
            int.tryParse(req.uri.queryParameters['limit'] ?? '') ??
            _journalEntries.length;
        final rows = [
          for (final entry in _journalEntries)
            if (session.isEmpty || entry['session_id'] == session) entry,
        ];
        return _writeJson(req, 200, rows.take(limit).toList());
      }
      final journalRevertMatch = RegExp(
        r'^/api/v1/changes/journal/([^/]+)/revert$',
      ).firstMatch(path);
      if (req.method == 'POST' && journalRevertMatch != null) {
        if (_journalDisabled) {
          return _writeJson(req, 503, {'error': 'change journal not enabled'});
        }
        final id = journalRevertMatch.group(1)!;
        Map<String, dynamic>? row;
        for (final entry in _journalEntries) {
          if (entry['id'] == id) row = entry;
        }
        if (row == null) {
          return _writeJson(req, 404, {'error': 'entry not found: $id'});
        }
        // A second revert of the same entry is the drift refusal the daemon
        // raises (`Journal.Revert` -> "changed since apply" -> 409,
        // internal/comm/http/changes_handlers.go). The journal row itself is
        // unchanged by a revert, so a client that forgot it reverted re-offers
        // the action and lands here.
        if (_revertedJournalIds.contains(id)) {
          return _writeJson(req, 409, {
            'error':
                'change journal: ${row['file_path']}: file changed since apply '
                '(refusing to overwrite)',
          });
        }
        _revertedJournalIds.add(id);
        return _writeJson(req, 200, {'restored_path': row['file_path']});
      }
      final pendingChangesMatch = RegExp(
        r'^/api/v1/sessions/([^/]+)/pending-changes$',
      ).firstMatch(path);
      if (req.method == 'GET' && pendingChangesMatch != null) {
        // listPendingChanges: a BARE array ({id, file_path, diff, created_at,
        // expires_at}). Only the pending-count surfaces read this route now
        // (issue #286 moved the change cards onto the attention feed).
        _pendingChangesRequestCount++;
        final sid = pendingChangesMatch.group(1)!;
        return _writeJson(req, 200, _pendingChanges[sid] ?? const []);
      }
      final changeResolveMatch = RegExp(
        r'^/api/v1/pending-changes/([^/]+)/(accept|reject)$',
      ).firstMatch(path);
      if (req.method == 'POST' && changeResolveMatch != null) {
        // POST /api/v1/pending-changes/{id}/accept -> {status:"applied"}
        // POST /api/v1/pending-changes/{id}/reject -> {status:"rejected"}
        final id = changeResolveMatch.group(1)!;
        if (changeResolveMatch.group(2) == 'accept') {
          _acceptedChangeIds.add(id);
          return _writeJson(req, 200, {'status': 'applied'});
        }
        _rejectedChangeIds.add(id);
        return _writeJson(req, 200, {'status': 'rejected'});
      }
      final projectStatusMatch = RegExp(r'^/api/v1/projects/([^/]+)/status$')
          .firstMatch(path);
      if (req.method == 'GET' && projectStatusMatch != null) {
        final id = projectStatusMatch.group(1)!;
        final status = _projectStatus[id];
        if (status == null) {
          return _writeJson(req, 404, {'error': 'project not found: $id'});
        }
        // handleProjectStatus writes project.ProjectStatus verbatim.
        return _writeJson(req, 200, status);
      }
      if (req.method == 'GET' && path == '/api/v1/scheduler/jobs') {
        // handleSchedulerJobs: {jobs: [...], count: N}.
        return _writeJson(req, 200, {
          'jobs': _schedulerJobs,
          'count': _schedulerJobs.length,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/session-collections') {
        // handleSessionCollectionList (C4): {"collections": [Collection]}.
        return _writeJson(req, 200, {'collections': _collections});
      }
      if (req.method == 'POST' && path == '/api/v1/session-collections') {
        // handleSessionCollectionCreate (C4 + gh-541): body {name,
        // description, session_ids, automation_ids} -> 201 Collection.
        // 400 empty name, 409 duplicate name.
        final body = await _readJsonBody(req);
        _collectionCreateBodies.add(body);
        final name = '${body['name'] ?? ''}'.trim();
        if (name.isEmpty) {
          return _writeJson(req, 400, {'error': 'collection name is required'});
        }
        if (_collections.any((c) => c['name'] == name)) {
          return _writeJson(req, 409, {
            'error': 'collection name already exists',
          });
        }
        final rawIds = body['session_ids'];
        final memberIds = rawIds is List
            ? rawIds.map((e) => '$e').toList(growable: false)
            : const <String>[];
        final rawAutomationIds = body['automation_ids'];
        final automationIds = rawAutomationIds is List
            ? rawAutomationIds.map((e) => '$e').toList(growable: false)
            : const <String>[];
        final created = _stubCollection(
          'coll-${_collections.length + 1}',
          name,
          '${body['description'] ?? ''}',
          memberIds,
          automationIds: automationIds,
        );
        _collections.add(created);
        return _writeJson(req, 201, created);
      }
      final collectionMemberMatch = RegExp(
        r'^/api/v1/session-collections/([^/]+)/members/([^/]+)$',
      ).firstMatch(path);
      if (req.method == 'DELETE' && collectionMemberMatch != null) {
        // handleSessionCollectionRemoveMember (C4): bare Collection body.
        final id = collectionMemberMatch.group(1)!;
        final sid = collectionMemberMatch.group(2)!;
        final kind = req.uri.queryParameters['kind'] ?? '';
        _collectionMemberRemoves.add({
          'collection_id': id,
          'member_id': sid,
          'kind': kind,
        });
        final row = _collectionById(id);
        if (row == null) {
          return _writeJson(req, 404, {'error': 'collection not found: $id'});
        }
        if (kind == 'automation') {
          final automations = (row['automation_ids'] is List)
              ? (row['automation_ids'] as List).map((e) => '$e').toList()
              : <String>[];
          row['automation_ids'] = automations
              .where((e) => e != sid)
              .toList(growable: false);
          return _writeJson(req, 200, row);
        }
        final members = (row['member_ids'] as List)
            .map((e) => '$e')
            .where((e) => e != sid)
            .toList(growable: false);
        row['member_ids'] = members;
        return _writeJson(req, 200, row);
      }
      final collectionMembersMatch = RegExp(
        r'^/api/v1/session-collections/([^/]+)/members$',
      ).firstMatch(path);
      if (req.method == 'POST' && collectionMembersMatch != null) {
        // handleSessionCollectionAddMember (C4): body {session_id, note?} or
        // {automation_id} -> bare Collection body; add is idempotent.
        final id = collectionMembersMatch.group(1)!;
        final body = await _readJsonBody(req);
        _collectionMemberAddBodies.add(body);
        final row = _collectionById(id);
        if (row == null) {
          return _writeJson(req, 404, {'error': 'collection not found: $id'});
        }
        final aid = '${body['automation_id'] ?? ''}';
        if (aid.isNotEmpty) {
          final automations = (row['automation_ids'] is List)
              ? (row['automation_ids'] as List).map((e) => '$e').toList()
              : <String>[];
          if (!automations.contains(aid)) automations.add(aid);
          row['automation_ids'] = automations;
          return _writeJson(req, 200, row);
        }
        final sid = '${body['session_id'] ?? ''}';
        final members = (row['member_ids'] as List).map((e) => '$e').toList();
        if (sid.isNotEmpty && !members.contains(sid)) members.add(sid);
        row['member_ids'] = members;
        return _writeJson(req, 200, row);
      }
      final collectionMatch = RegExp(r'^/api/v1/session-collections/([^/]+)$')
          .firstMatch(path);
      if (collectionMatch != null) {
        final id = collectionMatch.group(1)!;
        final row = _collectionById(id);
        if (req.method == 'GET') {
          // handleSessionCollectionGet (C4): {collection, members} where
          // each member carries the CollectionMember key set.
          if (row == null) {
            return _writeJson(req, 404, {'error': 'collection not found: $id'});
          }
          final memberIds = (row['member_ids'] as List).map((e) => '$e');
          var pos = 0;
          final members = [
            for (final sid in memberIds)
              {
                'collection_id': id,
                'session_id': sid,
                'position': pos++,
                'note': '',
                'added_at': '2026-12-29T00:00:00Z',
                'added_by': '',
              },
          ];
          return _writeJson(req, 200, {'collection': row, 'members': members});
        }
        if (req.method == 'PATCH') {
          // handleSessionCollectionUpdate (C4): bare Collection body.
          final body = await _readJsonBody(req);
          _collectionPatchBodies.add(body);
          if (row == null) {
            return _writeJson(req, 404, {'error': 'collection not found: $id'});
          }
          if (body['name'] is String) row['name'] = body['name'];
          if (body['description'] is String) {
            row['description'] = body['description'];
          }
          return _writeJson(req, 200, row);
        }
        if (req.method == 'DELETE') {
          // handleSessionCollectionDelete (C4): 200 {}.
          if (row == null) {
            return _writeJson(req, 404, {'error': 'collection not found: $id'});
          }
          _collections.remove(row);
          return _writeJson(req, 200, <String, dynamic>{});
        }
      }
      if (req.method == 'GET' && path == '/api/v1/config/main') {
        // handleGetMainConfig: {path, content, writable} — the client raises
        // a malformed-shape error unless path and content are strings.
        return _writeJson(req, 200, {
          'path': '/stub/meept.json5',
          'content': _mainConfigContent,
          'writable': true,
        });
      }
      if (req.method == 'POST' && path == '/api/v1/config/main') {
        // handleSaveMainConfig: body {content} -> {ok, path}; the stub keeps
        // the posted text so a second GET reads the saved document back.
        final body = await _readJsonBody(req);
        _mainConfigBodies.add(body);
        if (body['content'] is String) {
          _mainConfigContent = body['content'] as String;
        }
        return _writeJson(req, 200, {'ok': true, 'path': '/stub/meept.json5'});
      }
      if (req.method == 'GET' && path == '/api/v1/config/client') {
        // handleGetClientConfig: {"content": <json5 text>}
        return _writeJson(req, 200, {'content': ''});
      }
      if (req.method == 'GET' && path == '/api/v1/metrics/live') {
        // handleLiveMetrics shape: the base snapshot keys the Flutter
        // MetricsSnapshot model parses (requests_per_sec is a double).
        return _writeJson(req, 200, {
          'timestamp': '2024-01-01T10:00:00Z',
          'active_agents': 1,
          'requests_per_sec': 1.0,
          'queue_depth': 0,
          'total_jobs': 1,
          'running_jobs': 0,
          'pending_jobs': 0,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/metrics/reviews') {
        // handleReviewsMetrics shape (internal/comm/http/reviews_endpoint.go,
        // contract C5): {"window", "group_by", "rows": [{group, verdicts,
        // defects, pass_rate, label}], "workflow_excluded"}. The query is
        // echoed; rows are frozen wire-shape fixtures so the Flutter grades
        // section renders from daemon-shaped data.
        final query = req.uri.queryParameters;
        final groupBy = query['group_by'] ?? 'model';
        final rows = switch (groupBy) {
          'judge' => [
            {
              'group': 'code-reviewer',
              'verdicts': 5,
              'defects': 2,
              'pass_rate': 0.6,
              'label': 'code reviewer',
            },
          ],
          _ => [
            {
              'group': 'provider/glm-x',
              'verdicts': 4,
              'defects': 2,
              'pass_rate': 0.5,
              'label': 'GLM X',
            },
            {
              'group': 'local/llama',
              'verdicts': 1,
              'defects': 0,
              'pass_rate': 1.0,
              'label': '',
            },
          ],
        };
        return _writeJson(req, 200, {
          'window': query['window'] ?? '30d',
          'group_by': groupBy,
          'rows': rows,
          'workflow_excluded': 2,
        });
      }
      if (req.method == 'GET' && path == '/api/v1/status') {
        return _writeJson(req, 200, {'status': 'ok'});
      }
      _writeJson(req, 404, {
        'error': 'stub daemon: unhandled $req.method $path',
      });
    } catch (e) {
      try {
        _writeJson(req, 500, {'error': '$e'});
      } catch (_) {}
    }
  }

  void _writeJson(HttpRequest req, int status, Object body) {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    req.response.close();
  }

  /// Decode a JSON request body into a mutable string-keyed map; an empty
  /// body reads as `{}`.
  Future<Map<String, dynamic>> _readJsonBody(HttpRequest req) async {
    final raw = await utf8.decoder.bind(req).join();
    if (raw.isEmpty) return <String, dynamic>{};
    final decoded = jsonDecode(raw);
    if (decoded is Map) {
      return decoded.map((k, v) => MapEntry('$k', v));
    }
    return <String, dynamic>{};
  }

  /// One Collection map in the C4 wire shape (master C1 Collection JSON keys).
  Map<String, dynamic> _stubCollection(
    String id,
    String name,
    String description,
    List<String> memberIds, {
    List<String> automationIds = const <String>[],
  }) => <String, dynamic>{
    'id': id,
    'owner_id': '',
    'name': name,
    'description': description,
    'created_at': '2026-12-29T00:00:00Z',
    'updated_at': '2026-12-29T00:00:00Z',
    'member_ids': List<String>.of(memberIds),
    'automation_ids': List<String>.of(automationIds),
  };

  /// The live collection row for [id], or null when absent (404 path).
  Map<String, dynamic>? _collectionById(String id) {
    for (final row in _collections) {
      if (row['id'] == id) return row;
    }
    return null;
  }

  // ------------------------------------------------------------------
  // POST /api/v1/search and /api/v1/search/semantic — SearchService wire
  // ------------------------------------------------------------------

  Future<void> _handleSearch(HttpRequest req, {required bool semantic}) async {
    final raw = await utf8.decoder.bind(req).join();
    Map<String, dynamic> body = {};
    if (raw.isNotEmpty) {
      final decoded = jsonDecode(raw);
      if (decoded is Map) {
        body = decoded.map((k, v) => MapEntry('$k', v));
      }
    }
    if (semantic) {
      _searchSemanticBodies.add(body);
    } else {
      _searchKeywordBodies.add(body);
    }

    final query = (body['query'] as String?) ?? '';
    if (query.isEmpty) {
      return _writeJson(req, 400, {
        'error': 'invalid input: query is required',
      });
    }

    final scope = (body['scope'] as String?) ?? '';
    String? typeForScope(String s) => switch (s) {
      '' || 'all' => null,
      'sessions' => 'session',
      'messages' => 'message',
      'tasks' => 'task',
      'memories' => 'memory',
      'plans' => 'plan',
      _ => '\u0000', // unknown scope: match nothing
    };
    final wantedType = typeForScope(scope);
    final results = wantedType == null
        ? List<Map<String, dynamic>>.of(_searchResults)
        : _searchResults
              .where((r) => r['type'] == wantedType)
              .map((r) => Map<String, dynamic>.from(r))
              .toList();

    if (semantic) {
      final requestedMode = body['mode'];
      final mode = requestedMode == 'substring' ? 'substring' : _semanticMode;
      return _writeJson(req, 200, {
        'results': results,
        'mode': mode,
        'err': '',
      });
    }
    return _writeJson(req, 200, {'results': results, 'count': results.length});
  }

  // ------------------------------------------------------------------
  // POST /api/v1/chat/submit — SubmitHandler.buildAck envelope
  // ------------------------------------------------------------------

  Future<void> _handleChatSubmit(HttpRequest req) async {
    final raw = await utf8.decoder.bind(req).join();
    Map<String, dynamic> body = {};
    if (raw.isNotEmpty) {
      final decoded = jsonDecode(raw);
      if (decoded is Map) {
        body = decoded.map((k, v) => MapEntry('$k', v));
      }
    }
    _submitCount++;
    _submittedBodies.add(body);

    final message = (body['message'] as String?) ?? '';
    if (message.trim().isEmpty) {
      // buildAck validation path: empty turn_id + rejection note.
      return _writeJson(req, 200, {
        'turn_id': '',
        'conversation_id': body['conversation_id'] ?? '',
        'session_id': body['session_id'] ?? '',
        'accepted': false,
        'note': 'message is required',
      });
    }

    final turn = _queuedTurns.isNotEmpty ? _queuedTurns.removeAt(0) : null;
    final turnId = turn?.turnId ?? (body['turn_id'] as String? ?? '');
    if (turnId.isEmpty) {
      return _writeJson(req, 200, {
        'turn_id': '',
        'conversation_id': body['conversation_id'] ?? '',
        'session_id': body['session_id'] ?? '',
        'accepted': false,
        'note': 'stub daemon: no scripted turn queued',
      });
    }
    _submitCountsByTurn[turnId] = (_submitCountsByTurn[turnId] ?? 0) + 1;
    final fallbackSessionId = turn?.sessionId ?? 'e2e-session';

    // Conversation-id resolution: the daemon resolves the session's own
    // conversation id when only session_id is passed (buildAck). The stub
    // echoes the client's conversation_id, falling back to session_id.
    final conversationId =
        (body['conversation_id'] as String?)?.isNotEmpty == true
        ? body['conversation_id'] as String
        : ((body['session_id'] as String?) ?? fallbackSessionId);

    // Frozen ack key set (leaf 04, internal/rpc/chat_submit.go buildAck):
    // turn_id, conversation_id, session_id, accepted, note.
    if (turn != null) {
      unawaited(_broadcastTurnEvents(turn, overrideTurnId: turnId));
    }
    return _writeJson(req, 200, {
      'turn_id': turnId,
      'conversation_id': conversationId,
      'session_id': body['session_id'] ?? conversationId,
      'accepted': true,
      'note': 'accepted; result arrives via turn.terminal',
    });
  }

  /// Push a scripted turn's events to every connected WS client, shaped like
  /// the daemon's bus->WS relay.
  Future<void> _broadcastTurnEvents(
    _ScriptedTurn turn, {
    String? overrideTurnId,
  }) async {
    // Give the submit reply a chance to reach the client before the event
    // frames land (the real daemon's terminal arrives well after the ack).
    await Future<void>.delayed(const Duration(milliseconds: 30));
    final turnId = overrideTurnId ?? turn.turnId;
    for (final event in turn.events) {
      final payload = Map<String, dynamic>.from(event.payload);
      payload['turn_id'] = turnId;
      payload['session_id'] = turn.sessionId;
      payload['type'] = event.type;
      broadcastWsEvent(StubSseEvent(event.type, payload));
      await Future<void>.delayed(const Duration(milliseconds: 10));
    }
  }

  // ------------------------------------------------------------------
  // GET /api/v1/chat/stream — SSE (internal/comm/http/sse.go framing)
  // ------------------------------------------------------------------

  Future<void> _handleChatStream(HttpRequest req) async {
    final turnId = req.uri.queryParameters['turn_id'];

    // Build the full body first, then send it with an explicit
    // Content-Length. DEVIATION from the Go handler (documented): with
    // chunked transfer encoding dart:io's HttpResponse does not push
    // body bytes on flush() — frames only reach the client when the
    // response closes. The Go SSEWriter streams live via http.Flusher
    // (small writes flush immediately); this stub serves the scripted
    // frames as one self-terminating stream instead. Per-frame BYTES are
    // Go-identical: "event: <name>\ndata: <json>\n\n" (sse.go SendEvent),
    // leading `connected {"status":"ok"}` frame (handleChatStream). No
    // app code reads this endpoint (the GUI consumes the WS relay), so
    // the framing bytes are what the shape contract pins.
    final body = StringBuffer();
    void sendEvent(String event, Object data) {
      // SendEvent: "event: <name>\ndata: <json>\n\n"
      body.write('event: $event\ndata: ${jsonEncode(data)}\n\n');
    }

    // Initial connection event (handleChatStream).
    sendEvent('connected', {'status': 'ok'});

    final turns = _queuedTurns.toList();
    if (turnId != null) {
      turns.retainWhere((t) => t.turnId == turnId);
    }
    for (final turn in turns) {
      for (final event in turn.events) {
        final payload = Map<String, dynamic>.from(event.payload);
        payload['turn_id'] = turn.turnId;
        payload['session_id'] = turn.sessionId;
        sendEvent(event.type, payload);
      }
    }

    final payload = body.toString();
    req.response.headers.set('Content-Type', 'text/event-stream');
    req.response.headers.set('Cache-Control', 'no-cache');
    req.response.statusCode = 200;
    req.response.headers.set(
      'Content-Length',
      utf8.encode(payload).length.toString(),
    );
    req.response.write(payload);
    await req.response.close();
  }

  // ------------------------------------------------------------------
  // GET /ws — WebSocket upgrade (handleWebSocket)
  // ------------------------------------------------------------------

  Future<void> _handleWs(HttpRequest req) async {
    final socket = await WebSocketTransformer.upgrade(req);
    _wsSockets.add(socket);
    // Broadcast mirror of inbound frames (see wsInboundMessages).
    final inbound = StreamController<Map<String, dynamic>>.broadcast();
    _wsInbound.add(inbound);
    inbound.stream.listen(_wsFrameQueue.add);
    // handleWebSocket welcome frame: status {"connected":true}.
    socket.add(
      jsonEncode({
        'type': 'status',
        'data': {'connected': true},
      }),
    );
    socket.listen(
      (data) {
        if (data is! String) return;
        Map<String, dynamic> msg = {};
        try {
          final decoded = jsonDecode(data);
          if (decoded is Map) {
            msg = decoded.map((k, v) => MapEntry('$k', v));
          }
        } catch (_) {
          return;
        }
        if (!inbound.isClosed) inbound.add(msg);
        final dataField = msg['data'];
        final envelope = dataField is Map
            ? dataField.map((k, v) => MapEntry('$k', v))
            : <String, dynamic>{};
        // BOTH shapes parse, envelope wins on conflict — the real
        // handler's WSMessage carries `data` PLUS top-level
        // `channel`/`session_id` flat-frame aliases (server.go:2550-2563,
        // added by 5073c159 "WS subscribe accepts the Flutter client's
        // flat frame shape"), and handleWSSubscribe reads the envelope
        // first, then falls back to the aliases (server.go:2595-2611).
        // The Flutter client sends the FLAT shape
        // ({type, channel, session_id}, no data envelope), so a stub that
        // only read `data` would never arm this connection's session
        // filter against the real daemon — it would sit in permanent
        // broadcast mode and cross-session suppression would be
        // untestable.
        String? field(String name) {
          final v = envelope[name];
          if (v is String && v.isNotEmpty) return v;
          final top = msg[name];
          return top is String && top.isNotEmpty ? top : null;
        }

        switch (msg['type']) {
          case 'ping':
            _safeSocketAdd(socket, {'type': 'pong'});
          case 'subscribe':
            final channel = field('channel') ?? 'all';
            // The real handler arms the per-connection session filter
            // BEFORE sending the ack (handleWSSubscribe,
            // internal/comm/http/server.go:2617-2623), so a client that
            // fires a turn on "subscribed" receipt does not lose the
            // early events to an ack/filter-arm race. Same order here.
            final sid = field('session_id');
            if (sid != null) {
              _wsChatSubscriptions.add(sid);
              (_wsSessionFilters[socket] ??= _WsConnSubs()).subscribe(sid);
            }
            _safeSocketAdd(socket, {
              'type': 'subscribed',
              'data': {'channel': channel},
            });
          case 'unsubscribe':
            final sid = field('session_id');
            if (sid != null && sid.isNotEmpty) {
              _wsChatSubscriptions.remove(sid);
              // Unsubscribe records a CHANNEL-SCOPED opt-out and
              // deliberately CREATES the entry even for a connection that
              // never subscribed (UnsubscribeSession,
              // internal/comm/http/server.go:561-579) — so an unsubscribe
              // is never a silent no-op. The session STAYS granted; only
              // delivery on that channel stops (a later subscribe clears
              // the suppression, SubscribeSession server.go:536-539).
              (_wsSessionFilters[socket] ??= _WsConnSubs()).unsubscribe(
                sid,
                field('channel') ?? '',
              );
            }
          default:
            break;
        }
      },
      onDone: () {
        _wsSockets.remove(socket);
        _wsSessionFilters.remove(socket);
        inbound.close();
        _wsInbound.remove(inbound);
      },
      onError: (_) {
        _wsSockets.remove(socket);
        _wsSessionFilters.remove(socket);
        inbound.close();
        _wsInbound.remove(inbound);
      },
      cancelOnError: true,
    );
  }

  /// Broadcast mirrors of every connected socket's inbound frames.
  final Set<StreamController<Map<String, dynamic>>> _wsInbound = {};

  final StreamController<Map<String, dynamic>> _wsFrameQueue =
      StreamController<Map<String, dynamic>>.broadcast();

  /// Ordered stream of every inbound WS frame (welcome acks, client-sent
  /// frames, broadcast echoes). The raw socket stream is single-subscription
  /// and server-owned; tests read this re-listenable queue instead
  /// ([Stream.first] on the socket itself would detach the server-side
  /// listener).
  Stream<Map<String, dynamic>> wsFrames() => _wsFrameQueue.stream;

  /// Add a frame to [socket], ignoring a sink already closed by the peer
  /// (the GUI churns its WS connection across loadMessages reloads; a
  /// reply racing that close must not crash the stub's listen handler).
  void _safeSocketAdd(WebSocket socket, Map<String, dynamic> frame) {
    try {
      socket.add(jsonEncode(frame));
    } on StateError {
      // Sink closed — the client is gone; nothing to reply to.
    }
  }
}
