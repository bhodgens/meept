// KanbanService — the Dart bridge to the kanban sidecar gateway REST/WS
// surface (plan tree: kanban-board 05/04 'flutter-bridge').
//
// Contract sources (frozen; do not silently drift):
//   * Paths/verbs/param shapes: internal/kanbansvc/gateway.go `restRoutes`
//     (C4 map) — reads take query-string params, mutations take a JSON body
//     (`buildParams`, gateway.go:183).
//   * Grants/auth: C5 — Authorization header (Bearer scheme); the WS lane
//     uses the
//     Sec-WebSocket-Protocol "bearer.<token>" subprotocol because browsers
//     cannot set WS headers (gateway.go `wsBearer`/`pickSubprotocol`).
//   * Error bodies: {"error": msg} for gateway answers and {"rpc", "error"}
//     for forwarded daemon failures (writeJSONError / writeRPCError). 401 =
//     missing/unknown token, 403 = known token without the named grant,
//     404 = unknown path/method-not-found/upstream "not found", 502 =
//     upstream RPC failure — where kanban domain errors (lease held, WIP
//     full, unknown card) surface as messages.
//   * WS event class: C8 WSBoard landed in leaf 05/07 — the daemon relay
//     classifies every kanban.* bus topic as wire type `board_event`
//     (never chat_message). [boardEvents] decodes WSBoard-typed frames
//     into [KanbanBoardEvent] and additionally tolerates pre-05/07
//     progress-class frames; chat frames are dropped.
//
// No dart:io anywhere (web + desktop shared code). WebSocket transport is
// injected via [KanbanEventConnector] so tests never touch a real socket.
//
// Transport security contract (UAC 2026-12-28 SEC-1, S-04 #510 closed):
//   * The sidecar gateway has NO TLS (`internal/kanbansvc/AGENTS.md` — TLS
//     terminates at an operator proxy for remote deployments) and this
//     bridge cannot pin certs in shared web/desktop code. It sends ONLY a
//     daemon-minted, short-lived, board-only bearer token — never the
//     installation dev key (full daemon REST + board authority). The
//     provider obtains that token from the daemon over the authenticated,
//     cert-pinned HTTPS channel (`kanban.token.mint`) and this service
//     caches it, asks for a fresh one before expiry, and retries once on a
//     401; WebSocket (re)connects re-mint when a previous attempt dropped.
//   * The bridge is still restricted to LOOPBACK hosts: `localhost`,
//     `127.0.0.1`, `::1` (plain http/ws on loopback only). A non-loopback
//     host is refused before any request is dialed — REST calls throw
//     [KanbanConnectionException] and the event stream emits a linkError
//     without opening a socket.
//   * Residual: loopback traffic is cleartext, but the credential on it is
//     now board-scoped and expires (the dev key never appears on this lane).

import 'dart:async';
import 'dart:convert';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show kIsWeb, debugPrint;
import 'package:web_socket_channel/web_socket_channel.dart';

import '../../core/constants.dart';
import 'kanban_errors.dart';
import 'kanban_models.dart';

export 'kanban_errors.dart';

// ---------------------------------------------------------------------------
// WebSocket seam (injectable for tests; kIsWeb-safe)
// ---------------------------------------------------------------------------

/// Minimal view of an event socket the service needs. [WebSocketChannel]
/// satisfies it structurally through [_WebSocketChannelAdapter]; tests can
/// hand in a stream-backed fake without any real socket.
abstract class KanbanEventSocket {
  Stream<dynamic> get messages;
  Future<void> close();
}

typedef KanbanEventConnector =
    Future<KanbanEventSocket> Function(Uri uri, List<String> protocols);

class _WebSocketChannelAdapter implements KanbanEventSocket {
  _WebSocketChannelAdapter(this._channel);
  final WebSocketChannel _channel;

  @override
  Stream<dynamic> get messages => _channel.stream;

  @override
  Future<void> close() async {
    try {
      await _channel.sink.close();
    } catch (e) {
      debugPrint('[kanban] event socket close failed: $e');
    }
  }
}

/// Default connector: opens a real WebSocketChannel with the bearer lane.
/// Browsers negotiate auth through Sec-WebSocket-Protocol only (C5/C7);
/// native passes the header too, matching WebSocketService's precedent.
Future<KanbanEventSocket> _defaultConnect(
  Uri uri,
  List<String> protocols,
) async {
  final channel = WebSocketChannel.connect(
    uri,
    protocols: protocols.isEmpty ? null : protocols,
  );
  // On web the connect() returns before the handshake completes; awaiting
  // ready propagates failures (same posture as websocket_service.dart).
  await channel.ready;
  return _WebSocketChannelAdapter(channel);
}

// ---------------------------------------------------------------------------
// Board-token seam (S-04): daemon-minted, short-lived, board-only credential
// ---------------------------------------------------------------------------

/// A short-lived bearer token scoped to the three C5 board grants, minted by
/// the daemon over its authenticated HTTPS channel (`kanban.token.mint`).
class KanbanBoardToken {
  const KanbanBoardToken({required this.token, required this.expiresAt});

  final String token;
  final DateTime expiresAt;

  /// True when the token is within [skew] of expiry (or already expired):
  /// the bridge mints a fresh one before using it.
  bool needsRefresh({
    DateTime? now,
    Duration skew = const Duration(seconds: 60),
  }) {
    final current = now ?? DateTime.now();
    return !current.isBefore(expiresAt.subtract(skew));
  }
}

/// Mints one fresh board-only token over the daemon's pinned channel.
typedef KanbanBoardTokenMinter = Future<KanbanBoardToken> Function();

// ---------------------------------------------------------------------------
// Service
// ---------------------------------------------------------------------------

/// REST/WS bridge to the kanban sidecar. One instance per connect config;
/// credentials are either a static paired/test [bearerToken] or a
/// [tokenMinter] (the production path: daemon-minted board-only tokens —
/// the installation dev key is NEVER passed to this service). Loopback hosts
/// only: see the file-header transport contract.
class KanbanService {
  KanbanService({
    required String host,
    int? port,
    String? bearerToken,
    KanbanBoardTokenMinter? tokenMinter,
    DateTime Function()? clock,
    String scheme = 'http',
    Dio? dio,
    KanbanEventConnector? eventConnector,
  }) : assert(
         tokenMinter == null || bearerToken == null || bearerToken.isEmpty,
         'pass either a static bearerToken or a tokenMinter, not both',
       ),
       baseUri = Uri(
         scheme: scheme,
         host: host,
         port: port ?? defaultSidecarPort,
       ),
       _token = bearerToken,
       _tokenMinter = tokenMinter,
       _clock = clock ?? DateTime.now,
       _transportRefusal = _refusalForHost(host),
       _dio =
           dio ??
           Dio(
             BaseOptions(
               baseUrl: Uri(
                 scheme: scheme,
                 host: host,
                 port: port ?? defaultSidecarPort,
               ).toString(),
               connectTimeout: AppConstants.connectionTimeout,
               // Board calls are small local-RPC forwards; the daemon's
               // generous chat timeout is wrong here.
               receiveTimeout: const Duration(seconds: 30),
               headers: {
                 'Content-Type': 'application/json',
                 if (bearerToken != null && bearerToken.isNotEmpty)
                   'Authorization': 'Bearer $bearerToken',
               },
               // The bridge maps statuses itself; never throw on 4xx/5xx.
               validateStatus: (status) => status != null && status < 500,
             ),
           ) {
    _eventConnector = eventConnector ?? _defaultConnect;
  }

  /// C7 default sidecar bind port (127.0.0.1:8790).
  static const int defaultSidecarPort = 8790;

  /// WS relay path on the sidecar (gateway.go ServeHTTP: /api/v1/events).
  static const String eventsPath = '/api/v1/events';

  /// Whether [host] is an allowed loopback sidecar host.
  static bool isLoopbackHost(String host) => AppConstants.isLoopbackHost(host);

  /// Non-null when [host] is refused: the message explains why and is
  /// surfaced as the connection error / event linkError.
  static String? _refusalForHost(String host) {
    if (isLoopbackHost(host)) return null;
    return 'kanban sidecar bridge is loopback-only: refusing to send the '
        'bearer token to non-loopback host $host (the sidecar has no TLS)';
  }

  final Uri baseUri;
  final Dio _dio;
  final String? _token;
  final KanbanBoardTokenMinter? _tokenMinter;
  final DateTime Function() _clock;

  KanbanBoardToken? _mintedToken;
  Future<KanbanBoardToken>? _mintInFlight;

  /// Set when the configured host is not loopback; every transport entry
  /// point checks this before attaching the bearer token or dialing.
  final String? _transportRefusal;

  /// Public read of the loopback refusal (null when loopback); useful for
  /// callers/tests that want to surface the reason without dialing.
  String? get transportRefusal => _transportRefusal;

  late final KanbanEventConnector _eventConnector;

  bool _eventsDisposed = false;
  StreamController<KanbanBoardEvent>? _eventsController;
  KanbanEventSocket? _eventSocket;
  Timer? _reconnectTimer;
  int _reconnectAttempts = 0;
  static const int _maxReconnectAttempts = 3;

  // ------------------------------------------------------------------
  // Reads (grant: board.read; params ride the query string)
  // ------------------------------------------------------------------

  Future<List<KanbanBoard>> listBoards() async {
    final data = await _get('/api/v1/board/list', const {});
    return _listOf(
      data,
      'boards',
    ).map(KanbanBoard.fromJson).toList(growable: false);
  }

  Future<List<KanbanColumn>> listColumns(String boardId) async {
    final data = await _get('/api/v1/column/list', {'board_id': boardId});
    return _listOf(
      data,
      'columns',
    ).map(KanbanColumn.fromJson).toList(growable: false);
  }

  Future<List<KanbanCard>> listCards({
    String? boardId,
    String? columnId,
    int? limit,
  }) async {
    final query = <String, String>{
      if (boardId != null) 'board_id': boardId,
      if (columnId != null) 'column_id': columnId,
      if (limit != null) 'limit': '$limit',
    };
    final data = await _get('/api/v1/card/list', query);
    return _listOf(
      data,
      'cards',
    ).map(KanbanCard.fromJson).toList(growable: false);
  }

  Future<KanbanCard> getCard(String cardId) async {
    final data = await _get('/api/v1/card/get', {'card_id': cardId});
    return KanbanCard.fromJson(_record(data, ['card', 'Card', 'result']));
  }

  Future<List<KanbanCardEvent>> cardTimeline(String cardId) async {
    final data = await _get('/api/v1/card/timeline', {'card_id': cardId});
    return _listOf(
      data,
      'events',
    ).map(KanbanCardEvent.fromJson).toList(growable: false);
  }

  // ------------------------------------------------------------------
  // Mutations (grant: board.mutate — + board.takeover for takeover;
  // params ride the JSON body)
  // ------------------------------------------------------------------

  Future<KanbanBoard> createBoard(String name) async {
    final data = await _post('/api/v1/board/create', {'name': name});
    return KanbanBoard.fromJson(_record(data, ['board', 'Board', 'result']));
  }

  Future<void> setColumnWip(String columnId, int wip) =>
      _post('/api/v1/column/set_wip', {'column_id': columnId, 'wip': wip});

  Future<KanbanCard> createCard({
    required String boardId,
    required String columnId,
    required String title,
    List<String> labels = const [],
    int order = 0,
  }) async {
    final data = await _post('/api/v1/card/create', {
      'board_id': boardId,
      'column_id': columnId,
      'title': title,
      if (labels.isNotEmpty) 'labels': labels,
      if (order != 0) 'order': order,
    });
    return KanbanCard.fromJson(_record(data, ['card', 'Card', 'result']));
  }

  /// Human card move. Lease rule A: throws [KanbanLeaseHeldException] when
  /// the target column maps to an actively-claimed work item — the UI must
  /// display holder + age from the exception (C10). wip_mode:"block" throws
  /// [KanbanWipFullException].
  Future<void> moveCard(
    String cardId,
    String columnId, {
    int? order,
    String? actor,
  }) => _post('/api/v1/card/move', {
    'card_id': cardId,
    'column_id': columnId,
    if (order != null) 'order': order,
    if (actor != null && actor.isNotEmpty) 'actor': actor,
  });

  /// The only lease bypass (C10): cancels the episode, releases the token,
  /// audits, then moves. Requires board.mutate AND board.takeover (C5).
  Future<void> takeoverCard(
    String cardId, {
    String? toColumnId,
    String? actor,
  }) => _post('/api/v1/card/takeover', {
    'card_id': cardId,
    if (toColumnId != null && toColumnId.isNotEmpty) 'to_column_id': toColumnId,
    if (actor != null && actor.isNotEmpty) 'actor': actor,
  });

  Future<void> assignCard(String cardId, String employeeId) => _post(
    '/api/v1/card/assign',
    {'card_id': cardId, 'employee_id': employeeId},
  );

  Future<KanbanCardEvent> commentCard(String cardId, String text) async {
    final data = await _post('/api/v1/card/comment', {
      'card_id': cardId,
      'body': text,
    });
    return KanbanCardEvent.fromJson(
      _record(data, ['event', 'Event', 'card_event', 'CardEvent']),
    );
  }

  /// Force a rebuild pass (contract: after rebuild, board == source).
  Future<KanbanReconcileStats> reconcileNow() async {
    // An empty body is a legal mutation (gateway buildParams forwards nil
    // params); {} keeps the Content-Type valid without asserting param keys
    // 05/01 does not define.
    final data = await _post('/api/v1/reconcile/now', const {});
    return KanbanReconcileStats.fromJson(_record(data, ['created', 'Created']));
  }

  // ------------------------------------------------------------------
  // Events (C8 WSBoard)
  // ------------------------------------------------------------------

  /// Board delta stream (C8, WSBoard landed in leaf 05/07). Frames on the
  /// sidecar relay classify as the board_event wire type — the daemon's
  /// WSBoard class (never chat_message; chat frames are dropped here even
  /// if a future producer leaked one). Pre-05/07 progress-class frames
  /// are additionally tolerated so mixed-version feeds keep working:
  /// consumers read [KanbanBoardEvent.wireType] / [KanbanBoardEvent.isBoard]
  /// and the typed accessors on [KanbanBoardEvent] rather than raw keys.
  /// The sidecar's live feed is additionally IdleSource
  /// today (no daemon board-event feed wired), so an empty stream that only
  /// closes on dispose is the expected steady state.
  ///
  /// Auth uses the "bearer.<token>" subprotocol lane (browsers cannot set
  /// WS headers; gateway.go wsBearer). One shared socket per service
  /// instance; late subscribers join the same feed. Transient socket
  /// failures surface as linkError events with bounded reconnect (the
  /// sidecar is loopback — 3 retries like AppConstants.maxRetries).
  Stream<KanbanBoardEvent> boardEvents() {
    if (_eventsDisposed) return const Stream<KanbanBoardEvent>.empty();
    final controller = _eventsController;
    if (controller != null) return controller.stream;

    final fresh = StreamController<KanbanBoardEvent>(
      onCancel: () {
        // The socket is owned by the service lifetime, not one listener:
        // keep it until dispose(). (05/05 is the sole planned consumer.)
      },
    );
    _eventsController = fresh;
    _openEventSocket(fresh);
    return fresh.stream;
  }

  void _openEventSocket(StreamController<KanbanBoardEvent> out) {
    unawaited(_openEventSocketAsync(out));
  }

  Future<void> _openEventSocketAsync(
    StreamController<KanbanBoardEvent> out,
  ) async {
    if (_eventsDisposed || out.isClosed) return;
    final refusal = _transportRefusal;
    if (refusal != null) {
      // Never dial a non-loopback host, and never offer the bearer
      // subprotocol to it. Surface the reason as a terminal linkError.
      out.add(KanbanBoardEvent(const {}, linkError: refusal));
      return;
    }
    // A reconnect after a drop forces a fresh mint: the previous socket may
    // have failed because the short-lived board token expired or rotated.
    String? token;
    try {
      token = await _currentToken(forceRefresh: _reconnectAttempts > 0);
    } catch (e) {
      if (!_eventsDisposed && !out.isClosed) {
        _handleEventDrop(out, e);
      }
      return;
    }
    if (_eventsDisposed || out.isClosed) return;
    final uri = baseUri.replace(
      scheme: baseUri.scheme == 'https' ? 'wss' : 'ws',
      path: eventsPath,
    );
    // C5/C7: token rides the subprotocol lane; the gateway echoes it back
    // (pickSubprotocol) or the browser aborts the upgrade.
    final protocols = <String>[
      if (token != null && token.isNotEmpty) 'bearer.$token',
    ];
    unawaited(
      _eventConnector(uri, protocols)
          .then((socket) {
            _eventSocket = socket;
            _reconnectAttempts = 0;
            socket.messages.listen(
              (data) => _handleEventFrame(out, data),
              onError: (Object e) => _handleEventDrop(out, e),
              onDone: () => _handleEventDrop(out, const _SocketClosed()),
            );
          })
          .catchError((Object e) {
            _handleEventDrop(out, e);
          }),
    );
  }

  void _handleEventFrame(StreamController<KanbanBoardEvent> out, Object? data) {
    if (out.isClosed) return;
    if (data is! String) {
      // The relay sends JSON text frames only (relayEvents → websocket
      // Message.Send(string)). A binary frame is unexpected: pass it along
      // as an opaque board frame rather than dropping it silently.
      out.add(const KanbanBoardEvent({'type': 'board_event'}));
      return;
    }
    Object? decoded;
    try {
      decoded = jsonDecode(data);
    } on FormatException catch (e) {
      out.add(
        KanbanBoardEvent(
          const {},
          linkError: 'malformed relay frame: ${e.message}',
        ),
      );
      return;
    }
    final map = decoded is Map
        ? Map<String, dynamic>.from(decoded)
        : <String, dynamic>{};
    // C8 classification: WSBoard frames (type == 'board_event') decode via
    // the typed KanbanBoardEvent accessors; pre-05/07 progress-class
    // frames stay consumable. chat_message NEVER arrives on this relay
    // (the gateway is board-scoped), but if a future frame claims it,
    // drop it — the bridge must not leak chat.
    if (map['type'] == 'chat_message') return;
    out.add(KanbanBoardEvent(map));
  }

  void _handleEventDrop(StreamController<KanbanBoardEvent> out, Object error) {
    if (_eventsDisposed || out.isClosed) return;
    unawaited(_eventSocket?.close());
    _eventSocket = null;
    // Drop the cached board token so the next connect re-mints (covers
    // rotation and expiry observed as a server-side close).
    _mintedToken = null;
    final message = error is _SocketClosed ? 'event socket closed' : '$error';
    if (_reconnectAttempts >= _maxReconnectAttempts) {
      out.add(
        KanbanBoardEvent(
          const {},
          linkError: 'board events unavailable: $message',
        ),
      );
      return;
    }
    _reconnectAttempts += 1;
    out.add(
      KanbanBoardEvent(
        const {},
        linkError:
            'board events reconnecting (attempt $_reconnectAttempts/$_maxReconnectAttempts): $message',
      ),
    );
    final delay = Duration(seconds: _reconnectAttempts * 2);
    _reconnectTimer?.cancel();
    _reconnectTimer = Timer(delay, () => _openEventSocket(out));
  }

  /// Close the event socket and end [boardEvents]. Call from provider
  /// onDispose; safe to call twice.
  Future<void> dispose() async {
    if (_eventsDisposed) return;
    _eventsDisposed = true;
    _mintedToken = null;
    _mintInFlight = null;
    _reconnectTimer?.cancel();
    _reconnectTimer = null;
    final controller = _eventsController;
    _eventsController = null;
    await _eventSocket?.close();
    _eventSocket = null;
    await controller?.close();
  }

  /// kIsWeb posture note (leaf doc checklist): this service needs no
  /// platform branch — HTTP rides Dio on both targets and WS auth rides the
  /// subprotocol lane the gateway understands on both. The guard exists so
  /// a future header-based native WS auth change cannot silently break web.
  static bool get supportsWebTransport => true;
  static bool get isWebRuntime => kIsWeb;

  // ------------------------------------------------------------------
  // HTTP plumbing + error mapping
  // ------------------------------------------------------------------

  Future<Map<String, dynamic>> _get(String path, Map<String, String> query) =>
      _send(path, query: query);

  Future<Map<String, dynamic>> _post(String path, Map<String, Object?> body) =>
      _send(path, body: body);

  /// One authenticated request. When the service was built with a
  /// [KanbanBoardTokenMinter] the bearer attached here is ALWAYS the freshly
  /// minted board-only token (never the installation dev key); a 401 on the
  /// minted lane expires the cache and retries exactly once with a re-mint.
  Future<Map<String, dynamic>> _send(
    String path, {
    Map<String, String>? query,
    Map<String, Object?>? body,
  }) async {
    _ensureTransportAllowed();
    final canRefresh =
        _tokenMinter != null && (_token == null || _token.isEmpty);
    for (var attempt = 0; ; attempt++) {
      final token = await _currentToken(forceRefresh: attempt > 0);
      final options = (token == null || token.isEmpty)
          ? null
          : Options(headers: {'Authorization': 'Bearer $token'});
      Response<dynamic> resp;
      try {
        resp = body != null
            ? await _dio.post<dynamic>(path, data: body, options: options)
            : await _dio.get<dynamic>(
                path,
                queryParameters: query,
                options: options,
              );
      } on DioException catch (e) {
        throw mapDioError(e);
      }
      final status = resp.statusCode ?? 0;
      if (status == 401 && attempt == 0 && canRefresh) {
        _mintedToken = null;
        continue;
      }
      return _checkedBody(resp, path);
    }
  }

  /// Current bearer for the sidecar lane: the static token when configured
  /// (paired browser/test), else the cached daemon-minted board token, minting
  /// on first use, before expiry, or when [forceRefresh] is set.
  Future<String?> _currentToken({bool forceRefresh = false}) async {
    final staticToken = _token;
    if (staticToken != null && staticToken.isNotEmpty) return staticToken;
    final minter = _tokenMinter;
    if (minter == null) return null;
    if (!forceRefresh) {
      final cached = _mintedToken;
      if (cached != null && !cached.needsRefresh(now: _clock())) {
        return cached.token;
      }
      final inflight = _mintInFlight;
      if (inflight != null) return (await inflight).token;
    }
    final future = minter();
    _mintInFlight = future;
    try {
      final fresh = await future;
      _mintedToken = fresh;
      return fresh.token;
    } finally {
      if (identical(_mintInFlight, future)) _mintInFlight = null;
    }
  }

  /// Loopback-only transport gate: throws before any request is made when
  /// the configured sidecar host is not loopback (SEC-1).
  void _ensureTransportAllowed() {
    final refusal = _transportRefusal;
    if (refusal != null) throw KanbanConnectionException(refusal);
  }

  Map<String, dynamic> _checkedBody(Response<dynamic> resp, String path) {
    final status = resp.statusCode ?? 0;
    final raw = _asObjectMap(resp.data);
    if (status >= 200 && status < 300) return raw;
    throw mapStatusError(status, raw, path);
  }

  /// The gateway forwards daemon reply bytes verbatim, so a success body is
  /// either a JSON object or (depending on 05/01) a bare array. Normalize to
  /// an object view; _listOf/_record handle the array form via {'items': …}.
  static Map<String, dynamic> _asObjectMap(Object? data) {
    if (data is Map) return Map<String, dynamic>.from(data);
    if (data is List) return {'items': data};
    if (data is String && data.isNotEmpty) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map) return Map<String, dynamic>.from(decoded);
        if (decoded is List) return {'items': decoded};
      } on FormatException {
        // fall through
      }
    }
    return <String, dynamic>{};
  }

  /// Maps a transport DioException (no HTTP answer) to a typed exception.
  static KanbanApiException mapDioError(DioException e) {
    if (e.response != null) {
      // validateStatus caps errors at <500, so a DioException WITH a
      // response is a 5xx (502 upstream) or a timeout after headers.
      final body = _bodyOf(e.response!);
      if (e.response!.statusCode == 502) {
        return mapStatusError(502, body, e.requestOptions.path);
      }
      return KanbanConnectionException(
        _messageOf(
          body,
          e.message ?? 'gateway answered ${e.response!.statusCode}',
        ),
        statusCode: e.response!.statusCode,
      );
    }
    final reason = switch (e.type) {
      DioExceptionType.connectionTimeout ||
      DioExceptionType.sendTimeout ||
      DioExceptionType.receiveTimeout => 'sidecar request timed out',
      DioExceptionType.connectionError =>
        'cannot connect to the kanban sidecar',
      _ => e.message ?? 'transport failure',
    };
    return KanbanConnectionException(
      '$reason (${e.requestOptions.uri.host}:${e.requestOptions.uri.port})',
    );
  }

  /// Maps an HTTP error answer to the typed hierarchy. Table mirrors
  /// gateway.go: authorize() (401/403), serveAPI() (404/405/400),
  /// writeRPCError() (404/502 with the "rpc" key). Domain errors that
  /// surface inside a forwarded RPC message (lease held, WIP full, unknown
  /// card) are recognized by their Go Error() phrasing (kanban/types.go).
  static KanbanApiException mapStatusError(
    int status,
    Map<String, dynamic> body,
    String path,
  ) {
    final message = _messageOf(body, 'request failed ($status)');
    final rpc = body['rpc'] is String ? body['rpc'] as String : '';

    // Domain errors ride the forwarded message; recognize before status.
    final lease = _parseLeaseHeld(message);
    if (lease != null) return lease;
    final wip = _parseWipFull(message);
    if (wip != null) return wip;
    // ErrUnknownCard surfaces as 502 from writeRPCError ("not found"
    // matching aside), so bind the cardId wherever the phrasing appears.
    final cardMatch = message.indexOf('unknown card: ');
    if (cardMatch != -1) {
      return KanbanNotFoundException(
        message,
        cardId: message
            .substring(cardMatch + 'unknown card: '.length)
            .trim()
            .split(' ')
            .first,
        body: body,
      );
    }

    switch (status) {
      case 400:
        return KanbanBadRequestException(message, body: body);
      case 401:
        return KanbanUnauthorizedException(message, body: body);
      case 403:
        return KanbanForbiddenException(
          message,
          grant: _grantFromMessage(message),
          body: body,
        );
      case 404:
        return KanbanNotFoundException(
          message,
          cardId: _cardIdFromMessage(message),
          body: body,
        );
      case 405:
        return KanbanBadRequestException(
          'method not allowed for $path',
          body: body,
        );
      case 502:
        return KanbanUpstreamException(message, rpc: rpc, body: body);
      default:
        return KanbanApiException(message, statusCode: status, body: body);
    }
  }

  static Map<String, dynamic> _bodyOf(Response<dynamic> resp) {
    final data = resp.data;
    if (data is Map) return Map<String, dynamic>.from(data);
    if (data is String && data.isNotEmpty) {
      try {
        final decoded = jsonDecode(data);
        if (decoded is Map) return Map<String, dynamic>.from(decoded);
      } on FormatException {
        // fall through
      }
    }
    return <String, dynamic>{};
  }

  static String _messageOf(Map<String, dynamic> body, String fallback) {
    final m = body['error'];
    return m is String && m.isNotEmpty ? m : fallback;
  }

  /// "missing grant board.mutate" → the grant name (authorize() formats).
  static String _grantFromMessage(String message) {
    const prefix = 'missing grant ';
    if (message.startsWith(prefix)) {
      final rest = message.substring(prefix.length).trim();
      final space = rest.indexOf(' ');
      return space == -1 ? rest : rest.substring(0, space);
    }
    return '';
  }

  /// "unknown card: c-123" (ErrUnknownCard.Error()).
  static String _cardIdFromMessage(String message) {
    const prefix = 'unknown card: ';
    if (message.startsWith(prefix)) {
      return message.substring(prefix.length).trim();
    }
    return '';
  }

  /// ErrLeaseHeld.Error() = "lease held by <holder> since <RFC3339>"
  /// (wrapped messages keep that substring).
  static KanbanLeaseHeldException? _parseLeaseHeld(String message) {
    final match = RegExp(
      r'lease held by (\S+) since (\S+)',
    ).firstMatch(message);
    if (match == null) return null;
    return KanbanLeaseHeldException(
      message,
      holder: match.group(1)!,
      since: DateTime.tryParse(match.group(2) ?? ''),
    );
  }

  /// ErrWIPFull.Error() = "WIP limit reached for column <id>: <limit>".
  static KanbanWipFullException? _parseWipFull(String message) {
    final match = RegExp(
      r'WIP limit reached for column (\S+): (\d+)',
    ).firstMatch(message);
    if (match == null) return null;
    return KanbanWipFullException(
      message,
      columnId: match.group(1)!,
      limit: int.tryParse(match.group(2) ?? '') ?? 0,
    );
  }

  // ------------------------------------------------------------------
  // Reply-envelope tolerance
  // ------------------------------------------------------------------

  /// The gateway forwards the daemon RPC reply verbatim; the exact envelope
  /// keys are pinned when leaf 05/01 lands its handlers. Accept the two
  /// shapes the repo uses today ({"boards": [...]}-style map or a bare
  /// JSON array) and both naming conventions.
  static List<Map<String, dynamic>> _listOf(
    Map<String, dynamic> data,
    String key,
  ) {
    for (final candidate in <Object?>[
      data[key],
      data[_snakeToPascal(key)],
      data['items'],
      data['Items'],
      data, // a bare-map single record, upgraded below
    ]) {
      final items = candidate is List ? candidate : null;
      if (items != null) {
        return items
            .whereType<Map>()
            .map((e) => Map<String, dynamic>.from(e))
            .toList(growable: false);
      }
    }
    return const [];
  }

  /// Single-record reply: unwrap {key: {...}} envelopes, else use the map
  /// itself. [prefer] lists known envelope keys to strip when the payload
  /// is nested.
  static Map<String, dynamic> _record(
    Map<String, dynamic> data,
    List<String> prefer,
  ) {
    for (final key in prefer) {
      final inner = data[key];
      if (inner is Map) return Map<String, dynamic>.from(inner);
    }
    for (final inner in data.values) {
      if (inner is Map && data.length == 1) {
        return Map<String, dynamic>.from(inner);
      }
    }
    return data;
  }

  static String _snakeToPascal(String key) {
    final parts = key.split('_');
    return parts
        .map((p) => p.isEmpty ? p : p[0].toUpperCase() + p.substring(1))
        .join();
  }
}

class _SocketClosed implements Exception {
  const _SocketClosed();
}
