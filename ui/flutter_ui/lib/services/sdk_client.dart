// NATIVE-ONLY FILE: Uses dart:io HttpClient for certificate pinning.
// Web uses the browser's built-in HTTP client without custom cert handling.
// The web build tree-shakes this unused code.
import 'dart:async';
import 'dart:io'
    show HttpClient, X509Certificate; // ignore: web_unsafe_import - native only

import 'package:built_value/serializer.dart';
import 'package:dio/dio.dart';
import 'package:dio/io.dart';
import 'package:flutter/foundation.dart';

import 'package:meept_client/meept_client.dart' as sdk;

import '../core/constants.dart';
import '../models/collection.dart';
import '../models/api_models.dart'
    show
        ReviewBreakdownRow,
        SearchResults,
        SemanticSearchResults,
        SearchScope,
        SearchScopeX,
        Session;
import 'api_error_envelope.dart';
import 'daemon_cert_pinner.dart';
import 'retry_interceptor.dart';
import 'storage_service.dart';

/// HTTP client that uses the generated OpenAPI SDK models for request
/// serialization and response deserialization.
///
/// Wraps a pre-configured [Dio] instance that carries the base URL,
/// timeouts, TLS config (via [DaemonCertPinner]), and auth header.
/// Request bodies are produced via the built_value serializers exposed by
/// the generated `meept_client` package (dart-dio generator), and response
/// bodies are consumed via the same serializers where the SDK provides a
/// type.
///
/// For endpoints whose response schema is not modeled in the OpenAPI spec
/// (Session, Task, Plan, Agent, Job, Project, BranchInfo, ChatMessage),
/// the method returns the raw `Map<String, dynamic>` and the caller is
/// expected to deserialize via the appropriate local `fromJson`.
///
/// Import convention:
/// ```dart
/// import 'package:meept_client/meept_client.dart' as sdk;
/// ```
class SdkApiClient {
  final Dio _dio;
  final String baseUrl;

  /// Shared retry ("daemon busy") state, bumped by [RetryInterceptor] while a
  /// request is being retried so the connection indicator can show a subtle
  /// reconnecting chip. Null when the client was built without one (tests,
  /// one-off clients).
  final ReconnectState? reconnectState;

  /// Retry interceptor installed on [_dio]. Exposed so tests can drive the
  /// attempt count / sleep seam without reaching into the interceptor list.
  late final RetryInterceptor retryInterceptor;

  /// In-flight GET ledger: identical concurrent GETs (method + path + query)
  /// share one future so a fan-out of panels cannot storm the daemon and
  /// trigger its rate limiter. Dedupe only - no response cache, so a request
  /// that starts after the previous one settled always hits the daemon.
  final Map<String, Future<Object?>> _inflightGets = {};

  /// Upper bound on the in-flight GET ledger (defensive; entries are removed
  /// as soon as the shared future settles).
  static const int _maxInflightGets = 64;

  /// Built_value serializers exposed by the generated SDK (with the
  /// StandardJsonPlugin already applied via [sdk.standardSerializers]).
  /// Used to serialize request bodies and deserialize responses for
  /// endpoints whose payload has a generated model.
  static Serializers get _serializers => sdk.standardSerializers;

  /// Serialize a built_value model to a JSON-compatible [Map].
  static Map<String, dynamic> _toJson<T>(T model) {
    final serialized = _serializers.serialize(
      model,
      specifiedType: FullType(T),
    );
    return Map<String, dynamic>.from(serialized as Map);
  }

  /// Deserialize a JSON [Map] into a built_value model of type [T].
  static T? _fromJson<T>(Map<String, dynamic> raw) {
    final result = _serializers.deserialize(raw, specifiedType: FullType(T));
    return result as T?;
  }

  // ------------------------------------------------------------------
  // Construction
  // ------------------------------------------------------------------

  SdkApiClient({
    required String host,
    int? port,
    String? apiKey,
    String scheme = 'https',
    this.reconnectState,
    RetrySleep? retrySleep,
  }) : baseUrl = '$scheme://$host:${port ?? AppConstants.defaultApiPort}',
       _dio = Dio(
         BaseOptions(
           baseUrl: '$scheme://$host:${port ?? AppConstants.defaultApiPort}',
           connectTimeout: AppConstants.connectionTimeout,
           receiveTimeout: AppConstants.receiveTimeout,
           headers: {
             'Content-Type': 'application/json',
             if (apiKey != null) 'Authorization': 'Bearer $apiKey',
           },
         ),
       ) {
    // Configure TLS with certificate pinning on native platforms.
    // Web uses the browser's default HTTP client with browser TLS handling.
    if (!kIsWeb) {
      _dio.httpClientAdapter = IOHttpClientAdapter(
        createHttpClient: () {
          final client = HttpClient();
          client.badCertificateCallback =
              (X509Certificate cert, String host, int port) {
                if (AppConstants.isLoopbackHost(host)) {
                  // Loopback: on-disk daemon cert pin (desktop policy).
                  return DaemonCertPinner.validateCert(cert, host);
                }
                // Remote: only a fingerprint the user confirmed during
                // pairing is trusted; fails closed without one.
                return DaemonCertPinner.verifyPaired(host, cert.der);
              };
          return client;
        },
      );
    }

    // Absorb rate-limit / busy responses BEFORE logging so a retried request
    // never reaches an error surface (owner contract: 429 is a short in-UI
    // delay, never a toast). Installed on the same Dio every request uses.
    retryInterceptor = RetryInterceptor(
      dio: _dio,
      reconnectState: reconnectState,
      sleep: retrySleep,
    );
    _dio.interceptors.add(retryInterceptor);

    // Log all errors for debugging.
    _dio.interceptors.add(
      LogInterceptor(
        requestHeader: false,
        responseHeader: false,
        requestBody: false,
        responseBody: false,
        error: true,
        logPrint: (obj) => debugPrint('[sdk-http] $obj'),
      ),
    );
  }

  /// Create an SDK-backed client, optionally loading persisted host/port/API
  /// key from [StorageService].
  ///
  /// **Note:** The underlying storage must have been initialized (via
  /// `StorageService.init()` in `main`) before constructing the client.
  factory SdkApiClient.storage({
    StorageService? storage,
    ReconnectState? reconnectState,
    RetrySleep? retrySleep,
  }) {
    String? host = AppConstants.defaultApiHost;
    int? port = AppConstants.defaultApiPort;
    String? apiKey;

    if (storage != null) {
      host = storage.getApiHost() ?? host;
      port = storage.getApiPort() ?? port;
      apiKey = storage.getApiKey();
    }

    // Fallback to default dev API key if not configured.
    if ((apiKey == null || apiKey.isEmpty) &&
        AppConstants.defaultApiKey.isNotEmpty) {
      apiKey = AppConstants.defaultApiKey;
    }

    return SdkApiClient(
      reconnectState: reconnectState,
      retrySleep: retrySleep,
      host: host,
      port: port,
      apiKey: apiKey,
    );
  }

  /// Initialize cert pinning by loading the daemon's certificate fingerprint.
  /// Must be called before constructing any SdkApiClient instances.
  ///
  /// Delegates to [DaemonCertPinner] which loads the fingerprint exactly once,
  /// then warms the paired-fingerprint cache from the platform keychain so a
  /// remote daemon paired in a previous session verifies synchronously.
  static Future<void> initCertPinning() async {
    await DaemonCertPinner.loadFingerprint();
    await DaemonCertPinner.loadPairedFingerprints();
  }

  /// Returns the underlying Dio instance for advanced usage (e.g. interceptors).
  Dio get dio => _dio;

  /// Returns the fully-qualified base URL (without trailing slash or /api/v1 prefix).
  String get buildBaseUrl => baseUrl;

  /// Dispose the underlying Dio/HttpClient resources.
  void dispose() {
    // Drop the in-flight GET ledger and clear any reconnecting indicator so a
    // torn-down client never leaves the UI spinning.
    _inflightGets.clear();
    reconnectState?.reset();
    _dio.close(force: true);
  }

  // ------------------------------------------------------------------
  // Error handling
  // ------------------------------------------------------------------

  /// Calm wording for a daemon that is still busy after the retry budget.
  ///
  /// No status code, no "slow down": the user did nothing wrong and the
  /// client already retried in the background.
  static const String _busyMessage = 'daemon is busy -- try again in a moment';

  SdkApiException _handleError(DioException e) {
    final statusCode = e.response?.statusCode;
    final rawResponse = e.response?.data;
    // Two server error shapes: {"message": "..."} (flat), and
    // {"error": "..." } (legacy) / {"error": {code, message}} (the RPC
    // error envelope — error is a MAP, never cast it to String; that
    // cast threw inside the error path itself and replaced the server
    // message with a _TypeError). `errorBodyMessage` type-tests every
    // field instead of casting (`message` gets the same treatment: a route
    // that answers {"message": {code, message}} or {"message": 42} must not
    // re-throw out of the error handler and replace the real server text
    // (D-02, 2026-12-27).
    final serverMessage = errorBodyMessage(rawResponse);

    String message;
    // Typed classification of the failure, so widgets never have to
    // string-match the human message.
    var kind = SdkApiFailureKind.failure;
    switch (e.type) {
      case DioExceptionType.connectionTimeout:
        message = 'Connection timeout -- is the daemon running?';
        break;
      case DioExceptionType.connectionError:
        if (kIsWeb) {
          message =
              'cannot connect to daemon at $baseUrl - '
              'the browser may be rejecting the self-signed TLS certificate. '
              'Visit $baseUrl in a browser tab and accept the certificate, '
              'then retry.';
        } else {
          message = 'Cannot connect to daemon at $baseUrl';
        }
        break;
      case DioExceptionType.badResponse:
        switch (statusCode) {
          case 401:
            message =
                serverMessage ?? 'missing API token -- configure in settings';
            break;
          case 429:
            // Owner contract (rate-limit absorb, 2026-12-29): a 429 must read
            // as a short in-UI delay, never as "slow down". Reaching this
            // branch means the retry interceptor already burned its
            // attempts, so keep the wording calm and free of status codes -
            // and keep it even when the limiter's body carries text: a rate
            // limit genuinely is transient and the calm wording is the whole
            // point of the retry wave.
            message = _busyMessage;
            kind = SdkApiFailureKind.busy;
            break;
          case 418:
            message = serverMessage ?? 'invalid API token (HTTP 418)';
            break;
          case 426:
            message = serverMessage ?? 'Use HTTPS for this endpoint (HTTP 426)';
            break;
          case 502:
          case 503:
          case 504:
            // Owner contract (rate-limit absorb, 2026-12-29): this family is
            // *normally* "daemon restarting / gateway busy" and the retry
            // interceptor already spent its budget, so the wording stays calm
            // and carries no raw status code.
            //
            // What that intent must NOT do is swallow a message the server
            // actually wrote (error-honesty fix, 2026-12-29). A permanent
            // 503 - the daemon booted with a feature switched off and every
            // route answers {"error": "calendar service not available"} -
            // reported as "daemon is busy -- try again in a moment" is
            // simply false: nothing is busy and retrying will never help, so
            // the operator retries a broken loop instead of switching the
            // feature on. Use the server text whenever the body carries one;
            // fall back to the calm wording only when the body is
            // empty/unparseable. 429 keeps the calm wording above.
            if (serverMessage != null) {
              message = serverMessage;
              if (isServiceUnavailableBody(statusCode, rawResponse)) {
                // Typed marker (never a widget-side string match): the
                // feature is off, so the UI renders a not-configured state
                // and no retry.
                kind = SdkApiFailureKind.serviceUnavailable;
              }
            } else {
              message = _busyMessage;
              kind = SdkApiFailureKind.busy;
            }
            break;
          default:
            message = serverMessage ?? 'Server error: $statusCode';
        }
        break;
      case DioExceptionType.cancel:
        message = 'Request cancelled';
        break;
      case DioExceptionType.unknown:
        message = 'Network error -- check your connection';
        break;
      default:
        message = e.message ?? 'Unknown error';
    }

    return SdkApiException(
      message: message,
      statusCode: statusCode ?? 0,
      response: rawResponse,
      kind: kind,
      serverMessage: serverMessage,
    );
  }

  // ------------------------------------------------------------------
  // Raw HTTP helpers (used by typed methods below)
  // ------------------------------------------------------------------

  /// Canonical dedupe key for an in-flight GET: method + path + sorted query.
  static String _inflightKey(
    String method,
    String path,
    Map<String, dynamic>? query,
  ) {
    final parts = <String>[];
    if (query != null && query.isNotEmpty) {
      final keys = query.keys.where((k) => query[k] != null).toList()..sort();
      for (final k in keys) {
        parts.add('$k=${query[k]}');
      }
    }
    return '$method $path?${parts.join('&')}';
  }

  /// Share one future between identical concurrent GETs.
  ///
  /// Dedupe only - the entry is removed the instant the shared future
  /// settles, so a later call always goes to the daemon (no stale cache).
  /// The very same [Future] is handed to every caller, which keeps the
  /// daemon-facing request count at one for a fan-out of panels asking the
  /// same question (the daemon's per-IP limiter is the reason).
  Future<T> _dedupeGet<T>(String key, Future<T> Function() run) {
    final existing = _inflightGets[key];
    if (existing != null) {
      return existing.then((value) => value as T);
    }
    final future = run();
    // Bound the ledger: a pathological burst of distinct keys would otherwise
    // grow unbounded for as long as the requests hang.
    if (_inflightGets.length >= _maxInflightGets) {
      _inflightGets.remove(_inflightGets.keys.first);
    }
    _inflightGets[key] = future;
    // Swallow the settle notification into the cleanup only (callers still
    // see the original future, including its error).
    unawaited(
      future.then<void>(
        (_) => _clearInflight(key, future),
        onError: (Object _) => _clearInflight(key, future),
      ),
    );
    return future;
  }

  void _clearInflight(String key, Future<Object?> future) {
    if (identical(_inflightGets[key], future)) {
      _inflightGets.remove(key);
    }
  }

  Future<Map<String, dynamic>> _get(
    String path, {
    Map<String, dynamic>? query,
  }) async {
    try {
      final response = await _dedupeGet<Response<dynamic>>(
        _inflightKey('GET', path, query),
        () => _dio.get(path, queryParameters: query),
      );
      return response.data as Map<String, dynamic>;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> _post(
    String path, {
    Map<String, dynamic>? body,
    Map<String, dynamic>? query,
  }) async {
    try {
      final response = await _dio.post(
        path,
        data: body,
        queryParameters: query,
      );
      return response.data as Map<String, dynamic>;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> _put(
    String path, {
    Map<String, dynamic>? body,
    Map<String, dynamic>? query,
  }) async {
    try {
      final response = await _dio.put(path, data: body, queryParameters: query);
      return response.data as Map<String, dynamic>;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// PATCH helper. Some endpoints (e.g. session archive) return 204
  /// No Content with an empty body; Dio's default JSON decoder raises
  /// on an empty body, so we coerce null/empty responses to `{}`.
  Future<Map<String, dynamic>> _patch(
    String path, {
    Map<String, dynamic>? body,
    Map<String, dynamic>? query,
  }) async {
    try {
      final response = await _dio.patch(
        path,
        data: body,
        queryParameters: query,
      );
      final data = response.data;
      if (data == null) return {};
      if (data is Map<String, dynamic>) return data;
      // Dio may return the raw body for non-JSON responses (204).
      if (data is String && data.isEmpty) return {};
      return data as Map<String, dynamic>;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> _delete(String path) async {
    try {
      await _dio.delete(path);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// DELETE helper that returns the response JSON object (endpoints such as
  /// session-collection member removal answer with the updated Collection
  /// body). Null/empty/non-map bodies coerce to `{}`.
  Future<Map<String, dynamic>> _deleteMap(
    String path, {
    Map<String, dynamic>? query,
  }) async {
    try {
      final response = await _dio.delete(path, queryParameters: query);
      final data = response.data;
      if (data is Map<String, dynamic>) return data;
      if (data is Map) return data.map((k, v) => MapEntry('$k', v));
      return <String, dynamic>{};
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// GET helper for endpoints that return a bare JSON array rather than a
  /// wrapped object (e.g. pending-changes listing, changes journal).
  /// Mirrors [_get] but coerces the response to a list of maps.
  ///
  /// [cancelToken] lets a caller (typically a Riverpod provider wiring
  /// `ref.onDispose`) abort the request: dio completes the future with a
  /// `DioExceptionType.cancel` error and tears down its timeout timers, so
  /// nothing stays armed after the caller is gone.
  Future<List<Map<String, dynamic>>> _getList(
    String path, {
    Map<String, dynamic>? query,
    CancelToken? cancelToken,
  }) async {
    try {
      // A caller-scoped cancel token must never be shared with another
      // caller, so only token-less GETs join the in-flight dedupe ledger.
      final response = cancelToken == null
          ? await _dedupeGet<Response<dynamic>>(
              _inflightKey('GET', path, query),
              () => _dio.get(path, queryParameters: query),
            )
          : await _dio.get(
              path,
              queryParameters: query,
              cancelToken: cancelToken,
            );
      final data = response.data;
      if (data is! List) return <Map<String, dynamic>>[];
      return data
          .whereType<Map>()
          .map((e) => Map<String, dynamic>.from(e))
          .toList();
    } on DioException catch (e) {
      // A caller-initiated cancel (ref.onDispose) is not an API failure: let
      // the caller see dio's own cancellation so it can tell "cancelled"
      // from "the daemon rejected this".
      if (CancelToken.isCancel(e)) rethrow;
      throw _handleError(e);
    }
  }

  // ==================================================================
  // Typed endpoint layer -- uses SDK models for serialization.
  //
  // These methods live on the class (rather than in an extension) so
  // that test suites can subclass [SdkApiClient] and override the
  // endpoint methods with stub implementations.  They call into the
  // private `_get`/`_post`/`_put`/`_delete` helpers above, which means
  // overrides don't need to touch the Dio transport.
  // ==================================================================

  // ===== Health =====

  /// Returns the raw `/health` JSON `{status: ok}`.
  ///
  /// Do NOT deserialize into `sdk.DaemonStatus` — the OpenAPI schema for
  /// that model does not match what `/health` actually returns. The
  /// caller can check `result['status'] == 'ok'` directly.
  Future<Map<String, dynamic>> healthCheck() async {
    try {
      return await _get('/health');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Daemon =====

  /// Returns the raw `/api/v1/daemon/status` JSON.
  ///
  /// The daemon returns `{running, pid, uptime, state, budget, runtimes}`
  /// which does NOT match the OpenAPI-generated `sdk.DaemonStatus` model
  /// (that model expects `{status, tokens_used, budget_used, ...}`).
  /// Callers should access fields directly off the map. Existing callers
  /// already use [getDaemonStatusRaw] for this reason.
  Future<Map<String, dynamic>> getDaemonStatus() async {
    try {
      return await _get('/api/v1/daemon/status');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw `/api/v1/daemon/status` JSON for callers that need
  /// to inspect fields (e.g. `state`, `pid`, `uptime`) as dynamic values
  /// without going through the typed [sdk.DaemonStatus] model.
  Future<Map<String, dynamic>> getDaemonStatusRaw() async {
    return _get('/api/v1/daemon/status');
  }

  /// Returns GET /api/v1/acp/agents envelope.
  Future<Map<String, dynamic>> getAcpAgents() async {
    try {
      return await _get('/api/v1/acp/agents');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns GET /api/v1/acp/permissions envelope
  /// `{enabled: bool, pending: [...]}` (acp-human-permission-relay leaf 05,
  /// Contract C route; leaf 03 handler never returns 500 for a disabled
  /// relay, so callers get an empty `pending` list rather than an error).
  Future<Map<String, dynamic>> getAcpPermissions() async {
    try {
      return await _get('/api/v1/acp/permissions');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// POST /api/v1/acp/permissions/resolve with `{id, decision}`. The daemon
  /// validates decision explicitly as "allow", "deny", or "always" (400
  /// otherwise); callers must pass one of those lowercase verbs.
  Future<Map<String, dynamic>> resolveAcpPermission({
    required String id,
    required String decision,
  }) async {
    try {
      return await _post(
        '/api/v1/acp/permissions/resolve',
        body: {'id': id, 'decision': decision},
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Chat =====

  /// Sends a chat message and returns the raw JSON response map.
  ///
  /// Returns the raw map rather than a typed [sdk.ChatResponse] because the
  /// chat provider needs to inspect the `error` field which is not modeled
  /// in the OpenAPI spec's ChatResponse schema (the field only appears when
  /// the agent fails before producing a reply).
  Future<Map<String, dynamic>> sendChatMessage({
    required String message,
    String? conversationId,
    String? agentId,
  }) async {
    final req = sdk.ChatRequest(
      (b) => b
        ..message = message
        ..conversationId = conversationId ?? ''
        ..agentId = agentId,
    );

    final body = _toJson(req);
    body['source_client'] = 'flutter_ui';
    return _post('/api/v1/chat', body: body);
  }

  /// Sends a chat message with multimodal content parts.
  ///
  /// Bypasses the OpenAPI-generated [sdk.ChatRequest] because the schema
  /// does not yet model content parts.  The body is constructed manually as
  /// a plain JSON map and dispatched via the same [_post] helper so all
  /// transport config (TLS, auth header, timeouts) still applies.
  Future<Map<String, dynamic>> sendChatMessageWithParts({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async {
    final body = <String, dynamic>{
      'message': message,
      'conversation_id': conversationId ?? '',
      'source_client': 'flutter_ui',
    };
    if (agentId != null) body['agent_id'] = agentId;
    if (parts != null && parts.isNotEmpty) body['parts'] = parts;
    return _post('/api/v1/chat', body: body);
  }

  /// Submits a chat turn asynchronously (async-turn-migration leaf 05).
  ///
  /// POSTs the chat body to `/api/v1/chat/submit` (Contract 5) and returns
  /// the ack immediately. The daemon does NOT run the turn inside this HTTP
  /// call — the final reply arrives later on the WebSocket as a
  /// turn.terminal relay (classified `agent_progress`). This method never
  /// blocks on agent work.
  ///
  /// The body is the same JSON the legacy `/api/v1/chat` endpoint accepts,
  /// with `parts` passed through for multimodal sends.
  Future<ChatSubmitAck> submitTurn({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async {
    final body = <String, dynamic>{
      'message': message,
      'conversation_id': conversationId ?? '',
      'source_client': 'flutter_ui',
    };
    if (agentId != null) body['agent_id'] = agentId;
    if (parts != null && parts.isNotEmpty) body['parts'] = parts;
    return submitChatRaw(body);
  }

  /// Typed submit variant taking the generated [sdk.ChatRequest] (spec
  /// surface). See [submitTurn] for the parts-carrying variant.
  Future<ChatSubmitAck> submitChat(sdk.ChatRequest req) async {
    final body = _toJson(req);
    body['source_client'] = 'flutter_ui';
    return submitChatRaw(body);
  }

  /// POSTs a pre-built chat body to `/api/v1/chat/submit` and parses the
  /// ack. Single funnel for [submitTurn] and [submitChat].
  Future<ChatSubmitAck> submitChatRaw(Map<String, dynamic> body) async {
    final raw = await _post('/api/v1/chat/submit', body: body);
    return ChatSubmitAck.fromParse(raw);
  }

  /// Upload an image attachment to the daemon's upload service.
  ///
  /// Uses [Dio]'s [FormData] for multipart/form-data upload so we don't need
  /// a separate `http` package dependency.  The response is the raw upload
  /// descriptor JSON returned by `POST /api/v1/uploads` (contains an
  /// `uploads` array with `id`, `mime_type`, `size_bytes`, etc.).
  ///
  /// Throws [SdkApiException] on every failure: a Dio transport error, a
  /// non-2xx status (413 too large, 401, 500, receive timeout), or a 2xx
  /// response without a JSON body. Callers MUST surface the throw — ERR-05
  /// (2026-12-25) was a silent image drop precisely because this method
  /// debugPrint-ed the failure and returned null, which the composer read as
  /// "nothing to do".
  Future<Map<String, dynamic>> uploadFile(
    Uint8List bytes,
    String filename,
    String mimeType,
  ) async {
    try {
      final formData = FormData.fromMap({
        'file': MultipartFile.fromBytes(bytes, filename: filename),
      });
      final response = await _dio.post(
        '/api/v1/uploads',
        data: formData,
        options: Options(
          headers: {
            // Let Dio set the multipart boundary.
            'Content-Type': 'multipart/form-data',
          },
          // Uploads may take longer than the default receive timeout for
          // large images — extend the deadline for this request only.
          receiveTimeout: const Duration(seconds: 60),
          sendTimeout: const Duration(seconds: 60),
        ),
      );
      final data = response.data;
      if (data is Map<String, dynamic>) return data;
      if (data is Map) return Map<String, dynamic>.from(data);
      throw SdkApiException(
        message: 'upload returned no JSON body (HTTP ${response.statusCode})',
        statusCode: response.statusCode ?? 0,
        response: data,
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Sends a steering message and returns the raw JSON response map.
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    final req = sdk.SteerRequest(
      (b) => b
        ..message = message
        ..conversationId = conversationId
        ..source_ = source,
    );

    return _post('/api/v1/chat/steer', body: _toJson(req));
  }

  /// Sends a follow-up message and returns the raw JSON response map.
  Future<Map<String, dynamic>> sendFollowUpMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    final req = sdk.FollowUpRequest(
      (b) => b
        ..message = message
        ..conversationId = conversationId
        ..source_ = source,
    );

    return _post('/api/v1/chat/followup', body: _toJson(req));
  }

  // ===== Sessions =====

  /// Returns the raw `sessions` array from `/api/v1/sessions`.
  ///
  /// The SDK does not currently model the Session entity because the
  /// OpenAPI spec leaves the response shape untyped; callers must
  /// deserialize each entry via the local `Session.fromJson`.
  ///
  /// [origin] is the session-origin-views C2 allow-list: when non-empty
  /// it is sent as `?origin=a,b` (comma-joined); nil/empty fetches ALL
  /// rows, byte-identical to the legacy call.
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    final query = <String, dynamic>{};
    if (limit != null) query['limit'] = limit;
    if (origin != null && origin.isNotEmpty) {
      query['origin'] = origin.join(',');
    }

    final raw = await _get('/api/v1/sessions', query: query);
    final sessionsRaw = raw['sessions'] as List?;
    if (sessionsRaw == null) return [];
    return sessionsRaw
        .whereType<Map>()
        .map((s) => Map<String, dynamic>.from(s))
        .toList();
  }

  // ===== Session collections (master C4) =====

  /// GET /api/v1/session-collections -> `{collections: [Collection]}`.
  Future<List<Collection>> listCollections() async {
    final raw = await _get('/api/v1/session-collections');
    final rows = raw['collections'];
    if (rows is! List) return const <Collection>[];
    return rows
        .whereType<Map>()
        .map((c) => Collection.fromJson(Map<String, dynamic>.from(c)))
        .toList(growable: false);
  }

  /// POST /api/v1/session-collections -> 201 Collection.
  Future<Collection> createCollection({
    required String name,
    String description = '',
    List<String> sessionIds = const <String>[],
    List<String> automationIds = const <String>[],
  }) async {
    final raw = await _post(
      '/api/v1/session-collections',
      body: <String, dynamic>{
        'name': name,
        'description': description,
        'session_ids': List<String>.of(sessionIds),
        'automation_ids': List<String>.of(automationIds),
      },
    );
    return Collection.fromJson(raw);
  }

  /// GET /api/v1/session-collections/{id} -> `{collection, members}`.
  Future<({Collection collection, List<CollectionMember> members})>
  getCollection(String collectionId) async {
    final raw = await _get('/api/v1/session-collections/$collectionId');
    final rawCollection = raw['collection'];
    final collection = rawCollection is Map
        ? Collection.fromJson(Map<String, dynamic>.from(rawCollection))
        : const Collection(id: '', name: '');
    final rawMembers = raw['members'];
    final members = rawMembers is List
        ? rawMembers
              .whereType<Map>()
              .map(
                (m) => CollectionMember.fromJson(Map<String, dynamic>.from(m)),
              )
              .toList(growable: false)
        : const <CollectionMember>[];
    return (collection: collection, members: members);
  }

  /// PATCH /api/v1/session-collections/{id} -> Collection.
  Future<Collection> updateCollection(
    String collectionId, {
    String? name,
    String? description,
  }) async {
    final body = <String, dynamic>{
      if (name != null) 'name': name,
      if (description != null) 'description': description,
    };
    final raw = await _patch(
      '/api/v1/session-collections/$collectionId',
      body: body,
    );
    return Collection.fromJson(raw);
  }

  /// DELETE /api/v1/session-collections/{id} -> 200 {}.
  Future<void> deleteCollection(String collectionId) async {
    await _delete('/api/v1/session-collections/$collectionId');
  }

  /// POST /api/v1/session-collections/{id}/members -> Collection.
  Future<Collection> addCollectionMember(
    String collectionId,
    String sessionId, {
    String? note,
  }) async {
    final raw = await _post(
      '/api/v1/session-collections/$collectionId/members',
      body: <String, dynamic>{
        'session_id': sessionId,
        if (note != null && note.isNotEmpty) 'note': note,
      },
    );
    return Collection.fromJson(raw);
  }

  /// DELETE /api/v1/session-collections/{id}/members/{sessionId} -> Collection.
  Future<Collection> removeCollectionMember(
    String collectionId,
    String sessionId,
  ) async {
    final raw = await _deleteMap(
      '/api/v1/session-collections/$collectionId/members/$sessionId',
    );
    return Collection.fromJson(raw);
  }

  /// POST /api/v1/session-collections/{id}/members `{automation_id}` ->
  /// Collection (gh-541 automation membership; the body key selects the
  /// automation arm of the shared add-member route).
  Future<Collection> addCollectionAutomation(
    String collectionId,
    String automationId,
  ) async {
    final raw = await _post(
      '/api/v1/session-collections/$collectionId/members',
      body: <String, dynamic>{'automation_id': automationId},
    );
    return Collection.fromJson(raw);
  }

  /// DELETE /api/v1/session-collections/{id}/members/{automationId}
  /// `?kind=automation` -> Collection.
  Future<Collection> removeCollectionAutomation(
    String collectionId,
    String automationId,
  ) async {
    final raw = await _deleteMap(
      '/api/v1/session-collections/$collectionId/members/$automationId',
      query: const <String, dynamic>{'kind': 'automation'},
    );
    return Collection.fromJson(raw);
  }

  /// Returns the raw session JSON for `/api/v1/sessions/{id}`.
  Future<Map<String, dynamic>> getSession(String id) async {
    try {
      return await _get('/api/v1/sessions/$id');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw `messages` array for `/api/v1/sessions/{id}/messages`.
  ///
  /// Each entry should be passed to the local `ChatMessage.fromBackendMessage`.
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async {
    try {
      final raw = await _get(
        '/api/v1/sessions/$id/messages',
        query: {'offset': offset, 'limit': limit},
      );
      final messagesRaw = raw['messages'] as List?;
      if (messagesRaw == null) return [];
      return messagesRaw
          .whereType<Map>()
          .map((m) => Map<String, dynamic>.from(m))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Fetch a page of messages plus the session's TOTAL message count.
  ///
  /// The daemon's `total` field is the full session count (not the page
  /// length), so callers can decide whether older pages exist:
  /// `hasMore = offset + returned.length < total`.
  ///
  /// [includeToolCalls] sends the C4 read param
  /// (`include_tool_calls=true`): the daemon then persists tool-call
  /// rows ({id,name,args_summary,result_summary,at}) on each message so
  /// the GUI trace-expand affordance has data to show.
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async {
    try {
      final query = <String, dynamic>{'offset': offset, 'limit': limit};
      if (includeToolCalls) query['include_tool_calls'] = true;
      final raw = await _get('/api/v1/sessions/$id/messages', query: query);
      final messagesRaw = raw['messages'] as List? ?? [];
      final messages = messagesRaw
          .whereType<Map>()
          .map((m) => Map<String, dynamic>.from(m))
          .toList();
      final total = (raw['total'] as num?)?.toInt() ?? messages.length;
      return (messages: messages, total: total);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Creates a session and returns the raw JSON.
  ///
  /// Sends `{"name": title}` directly. The OpenAPI spec previously
  /// emitted the property name as the literal `name,omitempty` (a Go
  /// struct-tag artifact), which silently dropped the title on the
  /// daemon side and forced the server-defaulted name "default".
  /// The spec has since been corrected, but inline JSON is kept as a
  /// defensive measure against any future regression in the generated
  /// model.
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    final body = <String, dynamic>{'name': title};
    if (agentId != null) body['agent_id'] = agentId;
    if (projectId != null && projectId.isNotEmpty) {
      body['project_id'] = projectId;
    }
    if (cwd != null && cwd.isNotEmpty) {
      body['detection_context'] = {'cwd': cwd};
    }
    return _post('/api/v1/sessions', body: body);
  }

  Future<void> deleteSession(String id) async {
    await _delete('/api/v1/sessions/$id');
  }

  /// PATCH /api/v1/sessions/{id} -- set the archived flag.
  ///
  /// Backend returns 204 No Content on success; the [_patch] helper
  /// coerces the empty response to `{}` so callers can treat this
  /// as `Future<void>`.
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {
    await _patch('/api/v1/sessions/$sessionId', body: {'archived': archived});
  }

  /// POST /api/v1/sessions/{id}/fork -- fork a session at a persisted
  /// message.
  ///
  /// Body carries `from_message_id` and the optional fork `name`; the
  /// daemon answers 201 Created with the new session's JSON.
  Future<Session> forkSession(
    String sessionId,
    int fromMessageId, {
    String? name,
  }) async {
    final body = <String, dynamic>{'from_message_id': fromMessageId};
    if (name != null && name.isNotEmpty) body['name'] = name;
    final raw = await _post('/api/v1/sessions/$sessionId/fork', body: body);
    return Session.fromJson(raw);
  }

  /// PATCH /api/v1/sessions/{id} -- set the session description.
  ///
  /// Returns the updated session JSON (daemon responds 200 with the body
  /// for description updates; archive-only requests still return 204).
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async {
    return _patch(
      '/api/v1/sessions/$sessionId',
      body: {'description': description},
    );
  }

  /// Generate a session description/title via the daemon's LLM summarizer.
  ///
  /// Calls the `session.generate_description` RPC through the bus/call
  /// bridge (`POST /api/v1/bus/call`). The daemon auto-saves the new title
  /// to the session, so callers should refresh their local session list
  /// (or update the active session in place) after a successful call.
  ///
  /// Returns the inner `result` object with `name` and `description`
  /// fields. Throws on transport errors or when the `result` envelope is
  /// missing.
  Future<Map<String, dynamic>> generateSessionDescription({
    required String sessionId,
    required String firstMessage,
    String projectName = '',
  }) async {
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'session.generate_description',
        'params': {
          'session_id': sessionId,
          'first_message': firstMessage,
          'project_name': projectName,
        },
      },
    );
    // The bus/call handler wraps the RPC result in {"result": ...}.
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    // Some daemon configurations return the result inline (no envelope).
    if (envelope.containsKey('name') || envelope.containsKey('description')) {
      return envelope;
    }
    throw StateError(
      'generateSessionDescription: unexpected envelope shape: $envelope',
    );
  }

  /// Returns the raw `plans` array for `/api/v1/sessions/{sessionId}/plans`.
  Future<List<Map<String, dynamic>>> listPlansBySession(
    String sessionId,
  ) async {
    try {
      final raw = await _get('/api/v1/sessions/$sessionId/plans');
      final plansRaw = raw['plans'] as List?;
      if (plansRaw == null) return [];
      return plansRaw
          .whereType<Map>()
          .map((p) => Map<String, dynamic>.from(p))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Agents =====

  /// Returns the raw `agents` array.  Callers deserialize via `Agent.fromJson`.
  Future<List<Map<String, dynamic>>> listAgents() async {
    try {
      final raw = await _get('/api/v1/config/agents');
      final agentsRaw = raw['agents'] as List?;
      if (agentsRaw == null) return [];
      return agentsRaw
          .whereType<Map>()
          .map((a) => Map<String, dynamic>.from(a))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Fetches a single agent by id.
  ///
  /// Mirrors [getTask]/[getPlan]: a thin wrapper around the per-id REST
  /// endpoint that callers pair with `Agent.fromJson`. Endpoint follows the
  /// agents collection at `/api/v1/config/agents` (see [listAgents]).
  Future<Map<String, dynamic>> getAgent(String id) async {
    try {
      return await _get('/api/v1/config/agents/$id');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Updates an agent and returns the raw JSON.
  Future<Map<String, dynamic>> updateAgent(
    String id,
    Map<String, dynamic> config,
  ) async {
    final raw = await _post('/api/v1/config/agents/$id', body: config);
    return raw;
  }

  /// Employee definitions: `GET /api/v1/agents` → `{agents: [...]}`.
  ///
  /// Rows come from the employee RPC handler (internal/employee/handler.go
  /// handleList; the HTTP handler dispatches through unchanged), so each
  /// entry may carry `executor_agent` — the acp-employees phase-3 acp
  /// executor reference. The agents tab renders it as an 'acp' tile badge
  /// plus a detail line. Empty array when the employee subsystem is off
  /// (the route 404s — callers must catch).
  Future<List<Map<String, dynamic>>> listEmployees() async {
    try {
      final raw = await _get('/api/v1/agents');
      final agentsRaw = raw['agents'] as List?;
      if (agentsRaw == null) return [];
      return agentsRaw
          .whereType<Map>()
          .map((a) => Map<String, dynamic>.from(a))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Employee goals: `GET /api/v1/agents/{id}/goals` → `{goals: [...]}`.
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async {
    try {
      final raw = await _get('/api/v1/agents/$employeeId/goals');
      final goalsRaw = raw['goals'] as List?;
      if (goalsRaw == null) return [];
      return goalsRaw
          .whereType<Map>()
          .map((g) => Map<String, dynamic>.from(g))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Set or clear a goal completion gate.
  /// `PUT /api/v1/agents/{id}/goals/{gid}/gate`
  Future<Map<String, dynamic>> setEmployeeGoalGate({
    required String employeeId,
    required String goalId,
    String? command,
    int timeoutSeconds = 300,
    bool skipWhenUnchanged = true,
  }) async {
    return _put(
      '/api/v1/agents/$employeeId/goals/$goalId/gate',
      body: {
        'command': command ?? '',
        'timeout_seconds': timeoutSeconds,
        'skip_when_unchanged': skipWhenUnchanged,
      },
    );
  }

  // ===== Tasks =====

  /// Returns the raw `tasks` array.  Callers deserialize via `Task.fromJson`.
  ///
  /// [includeLineage] adds `include_lineage=true` so the daemon walks the
  /// session's ancestors and returns tasks linked to any ancestor too
  /// (session-fidelity C-E2/C-E4).
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async {
    try {
      final query = <String, dynamic>{};
      if (sessionId != null) query['session_id'] = sessionId;
      if (includeLineage) query['include_lineage'] = 'true';
      final raw = await _get('/api/v1/tasks', query: query);
      final tasksRaw = raw['tasks'] as List?;
      if (tasksRaw == null) return [];
      return tasksRaw
          .whereType<Map>()
          .map((t) => Map<String, dynamic>.from(t))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw task JSON.  Callers deserialize via `Task.fromJson`.
  Future<Map<String, dynamic>> getTask(String id) async {
    try {
      return await _get('/api/v1/tasks/$id');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw `steps` array for GET /api/v1/tasks/{id}/steps
  /// (existing daemon route, internal/comm/http/api_handlers.go
  /// handleTaskSteps). Callers deserialize via [TaskStepDetail.fromJson].
  /// The task document embeds no steps on the wire — this is the only
  /// steps-bearing read.
  Future<List<Map<String, dynamic>>> getTaskSteps(String id) async {
    try {
      final raw = await _get('/api/v1/tasks/$id/steps');
      final stepsRaw = raw['steps'] as List?;
      if (stepsRaw == null) return const [];
      return stepsRaw
          .whereType<Map>()
          .map((s) => Map<String, dynamic>.from(s))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Per-step tool-call ledger (IC1, tasks-visualization-fidelity):
  /// GET `/api/v1/tasks/steps/{step_id}/tool-calls` ->
  /// `{step_id, conversation_id, calls: [{tool, args_summary, result_size,
  /// duration_ms, error, timestamp}], source}`. `calls` is always an array
  /// (empty when the step recorded none); an unknown step answers 404 and
  /// surfaces as the client's standard error.
  Future<Map<String, dynamic>> getStepToolCalls(String stepId) async {
    try {
      return await _get('/api/v1/tasks/steps/$stepId/tool-calls');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ----- C2 task-gate twins (06-planning/02) -----
  //
  // Strategic APPROVAL gate lives in tasks.db, not plans.db: these hit
  // the C2 HTTP twins (POST /api/v1/tasks/{id}/approve|reject,
  // internal/comm/http/task_approval.go) which dispatch to the SAME
  // task.approve / task.reject RPC seams. They are deliberately distinct
  // from [approvePlan]/[rejectPlan] (the plans.db gate) - reject here
  // can never reach the approve endpoint on any transport.

  /// Approve a task at the strategic gate: POST
  /// `/api/v1/tasks/{id}/approve` (C2 HTTP twin of task.approve).
  Future<Map<String, dynamic>> approveTask(String id) async {
    try {
      return await _post('/api/v1/tasks/$id/approve');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Reject a task at the strategic gate with the full reason forwarded:
  /// POST `/api/v1/tasks/{id}/reject` (C2 HTTP twin of task.reject).
  Future<Map<String, dynamic>> rejectTask(String id, {String? reason}) async {
    try {
      return await _post(
        '/api/v1/tasks/$id/reject',
        body: {'reason': reason ?? ''},
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ----- plan.draft / plan.seal HTTP twins (06-planning/02 T2) -----
  //
  // Mirror the internal/rpc/plan_seal.go RPC semantics: getDraft is the
  // GET side of plan.draft (markdown + version); sealTask is plan.seal
  // (compile + persist + execute). A compile WITH problems is a RESULT
  // ({status:"problems", problems:[{line,message}]}), not an error - the
  // draft stays a draft.

  /// Fetch a task's compiler draft: GET `/api/v1/tasks/{id}/draft`
  /// (HTTP twin of plan.draft, get shape).
  Future<Map<String, dynamic>> getDraft(String id) async {
    try {
      return await _get('/api/v1/tasks/$id/draft');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Seal + compile a task's draft: POST `/api/v1/tasks/{id}/seal`
  /// (HTTP twin of plan.seal). Returns {status:"sealed",hash,mode,
  /// warnings} on a clean compile or {status:"problems",problems} when
  /// the compiler refuses - problems render inline, never as a toast.
  Future<Map<String, dynamic>> sealTask(String id) async {
    try {
      return await _post('/api/v1/tasks/$id/seal');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// C5 dispatch-trace route: `GET /api/v1/sessions/{id}/dispatch-trace`.
  ///
  /// Returns the raw `{entries: [...], count: N}` payload; each row is
  /// the frozen C5 shape (session_id, turn_id, input_summary,
  /// intent_type, agent_id, confidence, classifier_method, handler_case,
  /// task_id). The GUI "why this route" popover renders these directly.
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async {
    try {
      return await _get('/api/v1/sessions/$sessionId/dispatch-trace');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Session lineage (session-fidelity C-E2/C-E4):
  /// `GET /api/v1/sessions/{id}/lineage` ->
  /// `{ancestors: [SessionRef], children: [SessionRef]}` where each ref is
  /// `{id, name, description, origin, parent_kind, created_at,
  /// last_activity}`. Unknown ids surface as the client's standard error.
  Future<Map<String, dynamic>> getSessionLineage(String id) async {
    try {
      return await _get('/api/v1/sessions/$id/lineage');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Creates a task and returns the raw JSON.
  Future<Map<String, dynamic>> createTask({
    required String title,
    String? sessionId,
  }) async {
    final req = sdk.CreateTaskRequest(
      (b) => b
        ..name = title
        ..sessionId = sessionId,
    );

    final raw = await _post('/api/v1/tasks', body: _toJson(req));
    return raw;
  }

  /// Updates a task and returns the raw JSON.
  ///
  /// Inline JSON avoids the historical `name,omitempty` /
  /// `state,omitempty` OpenAPI-generator bug that affected
  /// [createSession]. Only fields that are explicitly non-null are
  /// sent, which matches PATCH semantics anyway.
  Future<Map<String, dynamic>> updateTask(
    String id, {
    String? name,
    String? state,
  }) async {
    final body = <String, dynamic>{};
    if (name != null) body['name'] = name;
    if (state != null) body['state'] = state;
    return _put('/api/v1/tasks/$id', body: body);
  }

  Future<void> deleteTask(String id) async {
    await _delete('/api/v1/tasks/$id');
  }

  // ===== Filesystem Browse =====

  /// Browse directories on the daemon's filesystem.
  ///
  /// Returns the subdirectories of [path] (defaults to the daemon's home
  /// directory when empty). This is a daemon-side listing so remote clients
  /// can navigate the server's filesystem to pick a project root.
  Future<Map<String, dynamic>> browseDirectories({String? path}) async {
    final query = <String, dynamic>{};
    if (path != null && path.isNotEmpty) {
      query['path'] = path;
    }
    return _get('/api/v1/filesystem/browse', query: query);
  }

  Future<void> cancelTask(String id) async {
    try {
      final req = sdk.CancelTaskRequest((b) => b..id = id);
      await _post('/api/v1/tasks/$id/cancel', body: _toJson(req));
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Queue / Jobs =====

  /// Returns the raw `jobs` array.  Callers deserialize via `Job.fromJson`.
  Future<List<Map<String, dynamic>>> listJobs({String? agentId}) async {
    try {
      final query = <String, dynamic>{};
      if (agentId != null) query['agent_id'] = agentId;
      final raw = await _get('/api/v1/queue/jobs', query: query);
      final jobsRaw = raw['jobs'] as List?;
      if (jobsRaw == null) return [];
      return jobsRaw
          .whereType<Map>()
          .map((j) => Map<String, dynamic>.from(j))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> getQueueStats() async {
    final raw = await _get('/api/v1/queue/stats');
    return raw;
  }

  /// Enqueues a job (`POST /api/v1/queue/jobs`) and returns the created job.
  ///
  /// The daemon requires a non-empty prompt (`services.EnqueueRequest`);
  /// `type`, `task_id`, `session_id` and `priority` are optional.
  Future<Map<String, dynamic>> enqueueQueueJob({
    required String type,
    required String prompt,
    String? taskId,
    String? sessionId,
    int? priority,
  }) async {
    try {
      final body = <String, dynamic>{'type': type, 'prompt': prompt};
      if (taskId != null && taskId.isNotEmpty) {
        body['task_id'] = taskId;
      }
      if (sessionId != null && sessionId.isNotEmpty) {
        body['session_id'] = sessionId;
      }
      if (priority != null) {
        body['priority'] = priority;
      }
      return await _post('/api/v1/queue/jobs', body: body);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Re-queues a failed / dead job (`POST /api/v1/queue/jobs/{id}/retry`).
  Future<void> retryQueueJob(String jobId) async {
    try {
      await _post('/api/v1/queue/jobs/$jobId/retry');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Force-terminates a job (`POST /api/v1/queue/jobs/{id}/fail`).
  ///
  /// The queue state machine has no `cancelled` state and the HTTP surface has
  /// no cancel verb (routes: enqueue/list/get/claim/complete/fail/retry), so
  /// the queue surface's "cancel" is this fail with an operator reason. The
  /// store refuses terminal jobs (completed / dead) with 409.
  Future<void> failQueueJob(String jobId, {required String error}) async {
    try {
      await _post('/api/v1/queue/jobs/$jobId/fail', body: {'error': error});
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Automations (scheduler) =====

  /// Returns the raw scheduler job array from
  /// `GET /api/v1/scheduler/jobs` (envelope `{jobs: [...], count: n}`,
  /// 04/01). Callers deserialize via `AutomationJobView.fromJson`.
  Future<List<Map<String, dynamic>>> listSchedulerJobs() async {
    try {
      final raw = await _get('/api/v1/scheduler/jobs');
      final jobsRaw = raw['jobs'] as List?;
      if (jobsRaw == null) return [];
      return jobsRaw
          .whereType<Map>()
          .map((j) => Map<String, dynamic>.from(j))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// `POST /api/v1/scheduler/jobs` -> the created job (`AddJobResponse`).
  ///
  /// The daemon's create path (`handleSchedulerAddJob` + `AddJobRequest`)
  /// requires `name`, `schedule` and `type`; `agent_config.prompt` is
  /// mandatory for `type: agent` and `shell_config` for `type: shell`. Today
  /// the automations surface's `+ new automation` dialog only creates agent
  /// jobs, so only that branch is exposed here.
  Future<Map<String, dynamic>> addSchedulerJob({
    required String name,
    required String schedule,
    required String prompt,
    String type = 'agent',
    bool enabled = true,
  }) async {
    try {
      return await _post(
        '/api/v1/scheduler/jobs',
        body: {
          'name': name,
          'schedule': schedule,
          'type': type,
          'enabled': enabled,
          if (type == 'agent') 'agent_config': {'prompt': prompt},
        },
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// `GET /api/v1/scheduler/jobs/{id}` -> `{job, config}` (C5 single GET).
  Future<Map<String, dynamic>> getSchedulerJob(String id) async {
    try {
      return await _get('/api/v1/scheduler/jobs/$id');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// `POST /api/v1/scheduler/jobs/{id}/run` -> `{success, job_id, error}`.
  /// A 409 floor refusal (200-shaped envelope via `_handleError`'s
  /// badResponse path carries the body) is surfaced to callers as an
  /// exception whose message embeds the server's verbatim error text.
  Future<Map<String, dynamic>> runSchedulerJob(String id) async {
    try {
      final response = await _dio.post(
        '/api/v1/scheduler/jobs/$id/run',
        data: const <String, dynamic>{},
      );
      final data = response.data;
      if (data is Map<String, dynamic>) return data;
      return {};
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// History page for one job (C5; the 04/03 records tab consumes it —
  /// declared here because 03 may not edit this file).
  /// `GET /api/v1/scheduler/jobs/{id}/history?limit=&before=` ->
  /// `{success, job_id, deliveries: [...], error, next_before,
  /// earlier_records_unavailable}`.
  Future<List<Map<String, dynamic>>> getSchedulerJobHistory(
    String id, {
    int limit = 50,
    String? before,
  }) async {
    try {
      final query = <String, dynamic>{'limit': limit};
      if (before != null && before.isNotEmpty) query['before'] = before;
      final raw = await _get(
        '/api/v1/scheduler/jobs/$id/history',
        query: query,
      );
      final deliveriesRaw = raw['deliveries'] as List?;
      if (deliveriesRaw == null) return [];
      return deliveriesRaw
          .whereType<Map>()
          .map((d) => Map<String, dynamic>.from(d))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> pauseSchedulerJob(String id) async {
    try {
      await _post('/api/v1/scheduler/jobs/$id/pause', body: {});
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> resumeSchedulerJob(String id) async {
    try {
      await _post('/api/v1/scheduler/jobs/$id/resume', body: {});
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> deleteSchedulerJob(String id) async {
    await _delete('/api/v1/scheduler/jobs/$id');
  }

  // ===== Metrics =====

  Future<Map<String, dynamic>> getLiveMetrics() async {
    final raw = await _get('/api/v1/metrics/live');
    return raw;
  }

  /// GET /api/v1/usage/session/{id}?days= — the C-D4 per-session usage
  /// shape: `{session_id, totals{calls,input_tokens,output_tokens,
  /// cached_tokens,reasoning_tokens,cost_usd,estimated,provider_reported,
  /// unpriced}, by_model[...]}`. Unknown sessions answer 200 with zero
  /// totals and an empty by_model array.
  Future<Map<String, dynamic>> getUsageSession(String sessionId) async {
    try {
      return await _get(
        '/api/v1/usage/session/$sessionId',
        query: {'days': 30},
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// GET /api/v1/metrics/reviews — per-group review-verdict grades.
  ///
  /// [window] is one of `24h` | `7d` | `30d` | `all`; [groupBy] one of
  /// `model` | `judge` | `category` | `rubric`. The daemon degrades store
  /// errors to a 200 with empty rows, so this never intentionally throws
  /// on the "no data" path.
  Future<Map<String, dynamic>> getReviewMetrics({
    String window = '30d',
    String groupBy = 'model',
  }) async {
    final raw = await _get(
      '/api/v1/metrics/reviews',
      query: {'window': window, 'group_by': groupBy},
    );
    return raw;
  }

  /// GET /api/v1/metrics/reviews?group_by=model_category — the model x
  /// category `breakdown` array (issue #168 follow-up). [window] is one of
  /// `24h` | `7d` | `30d` | `all`. In this mode the plain `rows` array
  /// stays empty; the breakdown is always present and degrades to empty on
  /// store errors, so this never intentionally throws on the "no data"
  /// path.
  Future<List<ReviewBreakdownRow>> getReviewBreakdown({
    String window = '24h',
  }) async {
    final raw = await _get(
      '/api/v1/metrics/reviews',
      query: {'window': window, 'group_by': 'model_category'},
    );
    return ReviewBreakdownRow.parseList(raw['breakdown']) ?? const [];
  }

  // ===== Memory =====

  Future<List<sdk.MemoryResult>> queryMemory({
    required String query,
    int limit = 10,
    String? category,
  }) async {
    final req = sdk.MemoryQueryRequest(
      (b) => b
        ..query = query
        ..limit = limit
        ..category = category,
    );

    final raw = await _post('/api/v1/memory/query', body: _toJson(req));
    final memoriesRaw = raw['memories'] as List?;
    if (memoriesRaw == null) return [];
    final results = <sdk.MemoryResult>[];
    for (final m in memoriesRaw) {
      if (m is Map) {
        final parsed = _fromJson<sdk.MemoryResult>(
          Map<String, dynamic>.from(m),
        );
        if (parsed != null) results.add(parsed);
      }
    }
    return results;
  }

  Future<List<sdk.MemoryResult>> getRecentMemories({int limit = 10}) async {
    try {
      final raw = await _get('/api/v1/memory/recent', query: {'limit': limit});
      final memoriesRaw = raw['memories'] as List?;
      if (memoriesRaw == null) return [];
      final results = <sdk.MemoryResult>[];
      for (final m in memoriesRaw) {
        if (m is Map) {
          final parsed = _fromJson<sdk.MemoryResult>(
            Map<String, dynamic>.from(m),
          );
          if (parsed != null) results.add(parsed);
        }
      }
      return results;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw `memories` array for callers that need to deserialize
  /// via a local model whose shape differs from [sdk.MemoryResult]
  /// (e.g. the local `MemoryResultModel` with its nested `memory` Map).
  Future<List<Map<String, dynamic>>> queryMemoryRaw({
    required String query,
    int limit = 10,
    String? category,
  }) async {
    final body = <String, dynamic>{
      'query': query,
      'limit': limit,
      if (category != null) 'category': category,
    };
    final raw = await _post('/api/v1/memory/query', body: body);
    final memoriesRaw = raw['memories'] as List? ?? [];
    return memoriesRaw
        .whereType<Map>()
        .map((m) => Map<String, dynamic>.from(m))
        .toList();
  }

  /// Returns the raw `memories` array for callers that need to deserialize
  /// via a local model whose shape differs from [sdk.MemoryResult].
  Future<List<Map<String, dynamic>>> getRecentMemoriesRaw({
    int limit = 10,
  }) async {
    final raw = await _get('/api/v1/memory/recent', query: {'limit': limit});
    final memoriesRaw = raw['memories'] as List? ?? [];
    return memoriesRaw
        .whereType<Map>()
        .map((m) => Map<String, dynamic>.from(m))
        .toList();
  }

  // ===== Epistemic Memory Destructive Actions =====
  //
  // These methods drive the two-phase confirmation protocol per the
  // epistemic-memory spec: phase 1 returns a preview from the daemon-side
  // tool, phase 2 performs the mutation when `confirmed: true`.  The Flutter
  // UI renders DestructiveConfirmationDialog between phases.

  /// mark_superseded — flip is_current=0 on oldId, redirect edges to newId.
  Future<Map<String, dynamic>> markSuperseded({
    required String oldId,
    required String newId,
    bool confirmed = false,
  }) async {
    return _post(
      '/api/v1/memory/supersede',
      body: {'old_id': oldId, 'new_id': newId, 'confirmed': confirmed},
    );
  }

  /// mark_resolved — close a prediction with the given outcome.
  Future<Map<String, dynamic>> markResolved({
    required String predictionId,
    required String outcome,
    bool confirmed = false,
  }) async {
    return _post(
      '/api/v1/memory/predictions/$predictionId/resolve',
      body: {'outcome': outcome, 'confirmed': confirmed},
    );
  }

  /// record_review — close a decision with the actual outcome.
  Future<Map<String, dynamic>> recordDecisionReview({
    required String decisionId,
    required String actualOutcome,
    bool confirmed = false,
  }) async {
    return _post(
      '/api/v1/memory/decisions/$decisionId/review',
      body: {'actual_outcome': actualOutcome, 'confirmed': confirmed},
    );
  }

  /// reject_claim — mark an auto-claim as rejected.
  Future<Map<String, dynamic>> rejectClaim({
    required String id,
    bool confirmed = false,
  }) async {
    return _post(
      '/api/v1/memory/claims/$id/reject',
      body: {'confirmed': confirmed},
    );
  }

  /// purge_auto_claims — bulk delete auto claims matching the filter.  The
  /// filter body is the confirmation payload's `details` map, forwarded
  /// verbatim along with the confirmed flag.
  Future<Map<String, dynamic>> purgeAutoClaims({
    required Map<String, dynamic> body,
  }) async {
    final enriched = Map<String, dynamic>.from(body);
    enriched['action'] = 'purge_auto_claims';
    return _post('/api/v1/memory/auto-claims/purge', body: enriched);
  }

  // ===== Skills =====

  Future<List<sdk.SkillInfo>> getSkills({String? category}) async {
    try {
      final query = <String, dynamic>{};
      if (category != null) query['category'] = category;
      final raw = await _get('/api/v1/skills', query: query);
      final skillsRaw = raw['skills'] as List?;
      if (skillsRaw == null) return [];
      final results = <sdk.SkillInfo>[];
      for (final s in skillsRaw) {
        if (s is Map) {
          final parsed = _fromJson<sdk.SkillInfo>(Map<String, dynamic>.from(s));
          if (parsed != null) results.add(parsed);
        }
      }
      return results;
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<sdk.SkillUIDescriptor?> getSkillUi(String slug) async {
    try {
      final raw = await _get('/api/v1/skills/$slug/ui');
      return _fromJson<sdk.SkillUIDescriptor>(raw);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<sdk.ExecuteResult?> executeSkill({
    required String slug,
    required String prompt,
  }) async {
    final body = <String, dynamic>{'prompt': prompt};
    final raw = await _post('/api/v1/skills/$slug/execute', body: body);
    return _fromJson<sdk.ExecuteResult>(raw);
  }

  Future<sdk.ExecuteResult?> executeSkillWithParams({
    required String slug,
    required Map<String, dynamic> params,
  }) async {
    final raw = await _post('/api/v1/skills/$slug/execute', body: params);
    return _fromJson<sdk.ExecuteResult>(raw);
  }

  /// Returns the raw `skills` array for callers that need to deserialize
  /// via a local model whose shape differs from [sdk.SkillInfo]
  /// (e.g. the local `Skill` class with `tags` and `capabilities` arrays).
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async {
    final query = <String, dynamic>{};
    if (category != null) query['category'] = category;
    final raw = await _get('/api/v1/skills', query: query);
    final skillsRaw = raw['skills'] as List? ?? [];
    return skillsRaw
        .whereType<Map>()
        .map((s) => Map<String, dynamic>.from(s))
        .toList();
  }

  /// Returns the raw `/api/v1/skills/{slug}/ui` JSON for callers that
  /// need to deserialize via a local model whose shape differs from
  /// [sdk.SkillUIDescriptor].
  Future<Map<String, dynamic>> getSkillUiRaw(String slug) async {
    return _get('/api/v1/skills/$slug/ui');
  }

  /// Returns the raw `/api/v1/skills/{slug}/execute` JSON for callers
  /// that need to deserialize via the local `SkillExecuteResult` model.
  Future<Map<String, dynamic>> executeSkillWithParamsRaw({
    required String slug,
    required Map<String, dynamic> params,
  }) async {
    return _post('/api/v1/skills/$slug/execute', body: params);
  }

  // ===== Reflection =====

  /// Returns the daemon's DND state via `GET /api/v1/notifications/dnd`
  /// (`{enabled: bool}`) — the HTTP surface of the `notifications.get_dnd`
  /// RPC the TUI's /dnd reads.
  Future<Map<String, dynamic>> getDndState() async {
    return _get('/api/v1/notifications/dnd');
  }

  /// Sets daemon-side do-not-disturb via `POST /api/v1/notifications/dnd`
  /// — the HTTP surface of the `notifications.set_dnd` RPC the TUI's /dnd
  /// calls. Returns `{enabled: bool}` (the resulting state).
  Future<Map<String, dynamic>> setDnd({required bool enabled}) async {
    return _post('/api/v1/notifications/dnd', body: {'enabled': enabled});
  }

  /// Returns the raw `proposals` array from
  /// `GET /api/v1/reflection/proposals`.
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async {
    final raw = await _get('/api/v1/reflection/proposals');
    final proposalsRaw = raw['proposals'] as List? ?? [];
    return proposalsRaw
        .whereType<Map>()
        .map((p) => Map<String, dynamic>.from(p))
        .toList();
  }

  /// Applies a reflection proposal via
  /// `POST /api/v1/reflection/proposals/{id}/apply`.
  Future<Map<String, dynamic>> applyReflectionProposal(String id) async {
    return _post('/api/v1/reflection/proposals/$id/apply');
  }

  /// Skips a reflection proposal via
  /// `POST /api/v1/reflection/proposals/{id}/skip`.
  Future<Map<String, dynamic>> skipReflectionProposal(String id) async {
    return _post('/api/v1/reflection/proposals/$id/skip');
  }

  /// Queues a manual reflection via
  /// `POST /api/v1/reflection/remember`.
  Future<Map<String, dynamic>> rememberReflection({
    required String target,
    required String change,
    required String justification,
  }) async {
    return _post(
      '/api/v1/reflection/remember',
      body: {
        'target': target,
        'change': change,
        'justification': justification,
      },
    );
  }

  // ===== Pending Changes / Changes Journal =====
  //
  // Write-staging + journal surfaces (leaves 05/06). These endpoints let a
  // human review staged file diffs before they are applied and revert
  // applied changes.  Shapes mirror the daemon's HTTP contract exactly:
  //
  //   GET  /api/v1/sessions/{sid}/pending-changes
  //        200 -> [{id, file_path, diff, created_at, expires_at}]
  //   POST /api/v1/pending-changes/{id}/accept
  //        200 -> {status:"applied"} | 409 {error}
  //   POST /api/v1/pending-changes/{id}/reject
  //        200 -> {status:"rejected"}
  //   GET  /api/v1/changes/journal?session=<sid>&limit=<n>
  //        200 -> [{id, session_id, file_path, post_sha, applied_at,
  //                 change_ids, pre_image_size}]
  //   POST /api/v1/changes/journal/{id}/revert
  //        200 -> {restored_path} | 409 {error} | 400 {error}

  /// Returns the raw pending-changes array for a session (bare JSON array).
  ///
  /// Each entry should be passed to `PendingChange.fromJson`.
  ///
  /// Pass [cancelToken] when the caller can go away before the reply lands
  /// (the status-bar count provider does): cancelling aborts the request
  /// instead of leaving it — and dio's receive-timeout timer — running.
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    CancelToken? cancelToken,
  }) async {
    return _getList(
      '/api/v1/sessions/$sessionId/pending-changes',
      cancelToken: cancelToken,
    );
  }

  /// Accepts a pending change, applying its diff to the working tree.
  ///
  /// Returns `{status: "applied"}` on success. A 409 (drift between stage
  /// and apply) surfaces as [SdkApiException] carrying the daemon's error
  /// message.
  Future<Map<String, dynamic>> acceptPendingChange(String id) async {
    return _post('/api/v1/pending-changes/$id/accept');
  }

  /// Rejects a pending change, discarding its diff.
  ///
  /// Returns `{status: "rejected"}`.
  Future<Map<String, dynamic>> rejectPendingChange(String id) async {
    return _post('/api/v1/pending-changes/$id/reject');
  }

  /// Returns the raw changes-journal array (bare JSON array, newest first).
  ///
  /// Entries never include pre-image bytes — those stay server-side for
  /// revert.  Each entry should be passed to `ChangeJournalEntry.fromJson`.
  Future<List<Map<String, dynamic>>> listChangesJournal({
    String? sessionId,
    int? limit,
  }) async {
    final query = <String, dynamic>{};
    if (sessionId != null && sessionId.isNotEmpty) query['session'] = sessionId;
    if (limit != null) query['limit'] = limit;
    return _getList('/api/v1/changes/journal', query: query);
  }

  /// Reverts an applied change from the journal, restoring the pre-image.
  ///
  /// Returns `{restored_path}` on success. 409 (working-tree drift) and
  /// 400 (size-capped) surface as [SdkApiException] with the daemon's
  /// error message.
  Future<Map<String, dynamic>> revertJournalEntry(String id) async {
    return _post('/api/v1/changes/journal/$id/revert');
  }

  // ===== Custom Slash Commands (prompt templates) =====
  //
  // GUI parity with the TUI's templates.list RPC flow (MergeCommands into
  // slash autocomplete). The daemon serves the same data over HTTP at
  // GET /api/v1/templates as a bare JSON array of {name, description}.

  /// Returns the daemon's custom slash-command (prompt template) list.
  ///
  /// Each entry carries `name` and `description`; names already include the
  /// leading `/` (e.g. `/migrate`). A non-array body is tolerated as an
  /// empty list — custom commands are optional autocomplete sugar, so a
  /// wrong shape degrades silently instead of blocking chat init.
  Future<List<Map<String, dynamic>>> listCustomCommands() async {
    try {
      final response = await _dedupeGet<Response<dynamic>>(
        _inflightKey('GET', '/api/v1/templates', null),
        () => _dio.get('/api/v1/templates'),
      );
      final data = response.data;
      if (data is! List) return <Map<String, dynamic>>[];
      return data
          .whereType<Map>()
          .map((e) => Map<String, dynamic>.from(e))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Calls `session.get_child_tasks` via the bus/call RPC bridge.
  ///
  /// Returns the raw child-task list (currently the session's worker ids —
  /// mirrors the daemon-side handler's `tasks` array). Used by the GUI
  /// /stop flow to mirror the TUI's child-task confirmation modal.
  Future<List<String>> getChildTasks({required String sessionId}) async {
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'session.get_child_tasks',
        'params': {'session_id': sessionId},
      },
    );
    final inner = envelope['result'];
    if (inner is! Map) return const [];
    final tasks = inner['tasks'];
    if (tasks is! List) return const [];
    return tasks.map((t) => t.toString()).toList(growable: false);
  }

  /// Calls `session.stop` via the bus/call RPC bridge — the same RPC the
  /// TUI's StopSession flow uses. Returns `{status, session_id,
  /// workers_stopped}` on success.
  Future<Map<String, dynamic>> stopSession({required String sessionId}) async {
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'session.stop',
        'params': {'session_id': sessionId},
      },
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    if (envelope.containsKey('status')) return envelope;
    throw StateError('stopSession: unexpected envelope shape: $envelope');
  }

  /// Returns the daemon's default model via GET /api/v1/models/default.
  ///
  /// Shape (services.ModelInfo): `{provider, model, full_name, base_url,
  /// context_limit, max_output, capabilities, is_default, input_cost,
  /// output_cost}`.
  Future<Map<String, dynamic>> getDefaultModel() async {
    return _get('/api/v1/models/default');
  }

  // ===== Prompt Templates =====
  //
  // Mirrors the daemon's PromptService HTTP surface:
  //   GET    /api/v1/prompts           — list metadata
  //   GET    /api/v1/prompts/{path}    — read one with content
  //   PUT    /api/v1/prompts/{path}    — write user-local override
  //   DELETE /api/v1/prompts/{path}    — remove user-local override
  //   POST   /api/v1/prompts/validate  — validate one or all templates
  //
  // The {path} segment captures slash-separated template names
  // (e.g. "planner/decompose.md"). The daemon accepts URL-encoded
  // slashes, so callers should pass the encoded form via
  // [Uri.encodeComponent] on each segment-joined name. We URL-encode
  // the full name here to preserve any embedded `/`.

  /// Returns the raw `prompts` array from `GET /api/v1/prompts`.
  ///
  /// Each entry should be passed to `PromptSummary.fromJson`.
  ///
  /// The documented body is `{"prompts": [...]}`. A wrong-shape body (missing
  /// key, wrong value type, or a response that is neither that object nor a
  /// bare array) is raised as an [SdkApiException] instead of being coerced to
  /// an empty list: a silent `[]` is indistinguishable from "no templates",
  /// which is precisely how a broken daemon hides behind an empty panel.
  Future<List<Map<String, dynamic>>> listPromptsRaw() async {
    final Response<dynamic> response;
    try {
      response = await _dedupeGet<Response<dynamic>>(
        _inflightKey('GET', '/api/v1/prompts', null),
        () => _dio.get('/api/v1/prompts'),
      );
    } on DioException catch (e) {
      throw _handleError(e);
    }
    return _decodePromptsEnvelope(response.data);
  }

  /// Decodes the `GET /api/v1/prompts` body, accepting the documented
  /// `{"prompts": [...]}` envelope and, defensively, a bare top-level array.
  static List<Map<String, dynamic>> _decodePromptsEnvelope(Object? data) {
    final Object? list;
    if (data is Map) {
      if (!data.containsKey('prompts')) {
        throw SdkApiException(
          message:
              'malformed prompts response: missing "prompts" key '
              '(got keys ${data.keys.toList()})',
          statusCode: 0,
        );
      }
      list = data['prompts'];
    } else if (data is List) {
      list = data;
    } else {
      throw SdkApiException(
        message:
            'unexpected prompts response type ${data.runtimeType}; '
            'want an object with a "prompts" list',
        statusCode: 0,
      );
    }
    if (list is! List) {
      throw SdkApiException(
        message:
            'malformed prompts response: "prompts" is '
            '${list.runtimeType}; want a list',
        statusCode: 0,
      );
    }
    return list
        .whereType<Map>()
        .map((p) => Map<String, dynamic>.from(p))
        .toList();
  }

  /// Returns the raw template JSON (with `content`) from
  /// `GET /api/v1/prompts/{path}`.
  Future<Map<String, dynamic>> getPromptRaw(String path) async {
    final encoded = Uri.encodeComponent(path);
    try {
      return await _get('/api/v1/prompts/$encoded');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Writes a user-local override via `PUT /api/v1/prompts/{path}`.
  ///
  /// Returns the daemon's confirmation map, which includes the absolute
  /// path the override was written to.
  Future<Map<String, dynamic>> putPromptRaw(String path, String content) async {
    final encoded = Uri.encodeComponent(path);
    try {
      return await _put('/api/v1/prompts/$encoded', body: {'content': content});
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Removes the user-local override via `DELETE /api/v1/prompts/{path}`.
  /// Bundled, system, and project templates are never deleted.
  Future<void> deletePromptRaw(String path) async {
    final encoded = Uri.encodeComponent(path);
    try {
      await _delete('/api/v1/prompts/$encoded');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Validates one ([name] non-empty) or all ([name] null/empty) templates
  /// via `POST /api/v1/prompts/validate`.
  ///
  /// The response shape differs between single-template and bulk modes;
  /// callers deserialize via `PromptValidateResult.fromJson`, which
  /// normalises both.
  Future<Map<String, dynamic>> validatePromptRaw(String? name) async {
    final body = <String, dynamic>{};
    if (name != null && name.isNotEmpty) body['name'] = name;
    try {
      return await _post('/api/v1/prompts/validate', body: body);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Search =====

  /// Returns the raw search-response JSON.  The SDK only models the
  /// individual [sdk.SearchResult] item, not the top-level response,
  /// so callers deserialize the `results` array themselves.
  Future<Map<String, dynamic>> search({
    required String query,
    String? scope,
    String? mode,
  }) async {
    final req = sdk.SearchRequest(
      (b) => b
        ..query = query
        ..scope = scope,
    );

    final body = _toJson(req);
    if (mode != null && mode.isNotEmpty) {
      body['mode'] = mode;
    }
    final raw = await _post('/api/v1/search', body: body);
    return raw;
  }

  /// Convenience overload accepting the local [SearchScope] enum and
  /// returning a typed [SearchResults] for panels that prefer the local
  /// model. [mode] may be `substring` to select the FTS5 trigram index.
  ///
  /// Contract (2026-12-28, #530): the search panel intentionally omits
  /// `mode`; GUI search maps its semantic/keyword switch to the two routes
  /// (`/search/semantic` vs `/search`) and keeps the daemon default word
  /// index. A widget test pins that omission; if a substring control is
  /// added, update that test and forward `mode: 'substring'` here.
  Future<SearchResults> searchWithScope({
    required String query,
    SearchScope scope = SearchScope.all,
    String? mode,
  }) async {
    final scopeValue = scope == SearchScope.all ? null : scope.apiValue;
    final raw = await search(query: query, scope: scopeValue, mode: mode);
    return SearchResults.fromJson(raw);
  }

  /// Semantic search via `POST /api/v1/search/semantic`.
  ///
  /// The server may fall back to keyword mode and signals this via
  /// `SemanticSearchResults.mode`.  Check [SemanticSearchResults.err] for
  /// server-reported errors.
  Future<SemanticSearchResults> searchSemantic({
    required String query,
    SearchScope scope = SearchScope.all,
    int limit = 20,
    String? mode,
  }) async {
    final body = <String, dynamic>{
      'query': query,
      'scope': scope == SearchScope.all ? '' : scope.apiValue,
      'limit': limit,
    };
    if (mode != null && mode.isNotEmpty) {
      body['mode'] = mode;
    }
    final res = await _post('/api/v1/search/semantic', body: body);
    return SemanticSearchResults.fromJson(res);
  }

  // ===== Projects / Branches =====

  /// Returns the raw `projects` array.  Callers deserialize via `Project.fromJson`.
  Future<List<Map<String, dynamic>>> listProjects() async {
    try {
      final raw = await _get('/api/v1/projects');
      final projectsRaw = raw['projects'] as List? ?? [];
      return projectsRaw
          .whereType<Map>()
          .map((p) => Map<String, dynamic>.from(p))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// GET /api/v1/projects/{id}/status -- current branch + dirty state.
  ///
  /// Returns the raw status payload from the backend (shape defined by
  /// services.Project.GetProjectStatus).
  Future<Map<String, dynamic>> getProjectStatus(String projectId) async {
    return _get('/api/v1/projects/$projectId/status');
  }

  /// Returns the raw `branches` array.  Callers deserialize via `BranchInfo.fromJson`.
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async {
    try {
      final raw = await _get('/api/v1/projects/$projectId/branches');
      final branchesRaw = raw['branches'] as List? ?? [];
      return branchesRaw
          .whereType<Map>()
          .map((b) => Map<String, dynamic>.from(b))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<void> checkoutBranch(String projectId, String branch) async {
    final body = <String, dynamic>{'branch': branch};
    await _post('/api/v1/projects/$projectId/checkout', body: body);
  }

  /// Bind a project to a session via the daemon's `project.set` RPC.
  ///
  /// When [path] is provided (path-only invocation), the daemon
  /// auto-detects/registers the project via `DetectFromPath` — this is the
  /// preferred entry point for `/project <path>`.  When [projectId] is
  /// provided instead, the daemon binds the existing project to the
  /// session.
  ///
  /// Dispatched through the `POST /api/v1/bus/call` RPC bridge since
  /// `project.set` is not a dedicated REST endpoint.  The inner `result`
  /// object is unwrapped before returning (the bus/call handler wraps RPC
  /// results in `{"result": ...}`).
  Future<Map<String, dynamic>> setProject({
    required String sessionId,
    String? projectId,
    String? path,
  }) async {
    final params = <String, dynamic>{
      'session_id': sessionId,
      if (projectId != null) 'project_id': projectId,
      if (path != null) 'path': path,
    };
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {'method': 'project.set', 'params': params},
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    // Some daemon configurations return the result inline (no envelope).
    if (envelope.containsKey('status') ||
        envelope.containsKey('project_id') ||
        envelope.containsKey('path')) {
      return envelope;
    }
    throw StateError('setProject: unexpected envelope shape: $envelope');
  }

  /// Creates a session-scoped git worktree via `project.worktree.create` RPC.
  /// Returns `{worktree_id, path, branch}` on success.
  Future<Map<String, dynamic>> createWorktree({
    required String sessionId,
    String? projectId,
  }) async {
    final params = <String, dynamic>{
      'session_id': sessionId,
      if (projectId != null && projectId.isNotEmpty) 'project_id': projectId,
    };
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {'method': 'project.worktree.create', 'params': params},
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    if (envelope.containsKey('worktree_id') || envelope.containsKey('path')) {
      return envelope;
    }
    throw StateError('createWorktree: unexpected envelope shape: $envelope');
  }

  /// Removes the session's worktree via `project.worktree.remove` RPC.
  Future<void> removeWorktree({required String sessionId}) async {
    await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'project.worktree.remove',
        'params': {'session_id': sessionId},
      },
    );
  }

  /// Calls `project.rename` via the bus/call RPC bridge.
  Future<Map<String, dynamic>> renameProject({
    required String projectId,
    required String newName,
  }) async {
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'project.rename',
        'params': {'id': projectId, 'new_name': newName},
      },
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    if (envelope.containsKey('status') || envelope.containsKey('name')) {
      return envelope;
    }
    throw StateError('renameProject: unexpected envelope shape: $envelope');
  }

  /// Calls `project.readdir` via the bus/call RPC bridge.  Returns
  /// recents (top N), filesystem matches (under the expanded prefix), and
  /// discovered git roots — for `/project ` typeahead popups.
  Future<Map<String, dynamic>> readdirProject({String? prefix}) async {
    final params = <String, dynamic>{'prefix': prefix};
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {'method': 'project.readdir', 'params': params},
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    return envelope;
  }

  /// Repoints a project's directory binding via `project.rebind` RPC
  /// (POST /api/v1/projects/{id}/rebind). Metadata-only: the daemon
  /// updates the project's store row; sessions with live work bound to
  /// the project make the daemon REFUSE (error), idle bound sessions
  /// follow to the new path.
  Future<Map<String, dynamic>> rebindProject({
    required String projectId,
    required String path,
  }) async {
    return _post('/api/v1/projects/$projectId/rebind', body: {'path': path});
  }

  /// Creates a directory under the daemon's projects.base_dir via
  /// POST /api/v1/projects/mkdir (`project.mkdir` RPC). Traversal outside
  /// the base dir is rejected daemon-side; an existing directory is
  /// success (idempotent).
  Future<Map<String, dynamic>> createDirectoryUnderProjects({
    required String path,
  }) async {
    return _post('/api/v1/projects/mkdir', body: {'path': path});
  }

  // ===== Plans =====

  /// Returns the raw `plans` array.  Callers deserialize via `Plan.fromJson`.
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    try {
      final query = <String, dynamic>{'limit': limit};
      if (projectId != null) query['project_id'] = projectId;
      final raw = await _get('/api/v1/plans', query: query);
      final plansRaw = raw['plans'] as List?;
      if (plansRaw == null) return [];
      return plansRaw
          .whereType<Map>()
          .map((p) => Map<String, dynamic>.from(p))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw plan JSON.  Callers deserialize via `Plan.fromJson`.
  Future<Map<String, dynamic>> getPlan(String id) async {
    try {
      return await _get('/api/v1/plans/$id');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// GET /api/v1/usage/rollup?project_id=&days= — the PINNED leaf-01
  /// contract (plans/20261226-plans-projects-overview):
  /// `{"plans":[{plan_id,tokens,cost_usd,days:[{date,tokens,cost_usd}]}],
  /// "totals":{tokens,cost_usd},"window":{from,to},
  /// "unattributed":{tokens,cost_usd,days:[...]}}`.
  ///
  /// Returns NULL when the daemon does not serve the endpoint yet (404)
  /// so callers render the honest zeros + 'usage data unavailable'
  /// fallback — never a fabricated shape. Other failures throw.
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async {
    try {
      return await _get(
        '/api/v1/usage/rollup',
        query: {'project_id': projectId, 'days': days},
      );
    } on SdkApiException catch (e) {
      if (e.statusCode == 404) return null;
      rethrow;
    }
  }

  Future<Map<String, dynamic>> approvePlan(
    String id, {
    String? sessionID,
    String? by,
  }) async {
    final req = sdk.ApprovePlanRequest(
      (b) => b
        ..planId = id
        ..sessionId = sessionID ?? ''
        ..by = by ?? '',
    );
    try {
      return await _post('/api/v1/plans/$id/approve', body: _toJson(req));
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> rejectPlan(
    String id, {
    String? sessionID,
    String? by,
    String? reason,
  }) async {
    final req = sdk.RejectPlanRequest(
      (b) => b
        ..planId = id
        ..sessionId = sessionID ?? ''
        ..by = by ?? ''
        ..reason = reason,
    );
    try {
      return await _post('/api/v1/plans/$id/reject', body: _toJson(req));
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> confirmPlan(
    String id, {
    String? sessionID,
    String? by,
  }) async {
    final req = sdk.ConfirmPlanRequest(
      (b) => b
        ..planId = id
        ..sessionId = sessionID ?? ''
        ..by = by ?? '',
    );
    try {
      return await _post('/api/v1/plans/$id/confirm', body: _toJson(req));
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  Future<Map<String, dynamic>> revisePlan(
    String id, {
    String? sessionID,
    String? feedback,
  }) async {
    final req = sdk.RevisePlanRequest(
      (b) => b
        ..planId = id
        ..sessionId = sessionID ?? ''
        ..feedback = feedback ?? '',
    );
    try {
      return await _post('/api/v1/plans/$id/revise', body: _toJson(req));
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Config Files =====

  Future<String> getClientConfig() async {
    final raw = await _get('/api/v1/config/client');
    return raw['content'] as String? ?? '';
  }

  Future<void> saveClientConfig(String content) async {
    await _post('/api/v1/config/client', body: {'content': content});
  }

  /// PATCH /api/v1/config/client -- merge-patch a partial update into the
  /// client config. Follows RFC 7396: null deletes a key, objects recurse,
  /// scalars/arrays replace. Returns the merged config as JSON.
  ///
  /// Example: `setClientConfig({'chat': {'verbosity': 'verbose'}})`.
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    await _patch('/api/v1/config/client', body: patch);
  }

  /// GET /api/v1/config/ui-state -- the machine-owned view-state store
  /// (issue #299 fix A). Returns the raw JSON5 text ("{}" when empty).
  Future<String> getUIState() async {
    final raw = await _get('/api/v1/config/ui-state');
    return raw['content'] as String? ?? '';
  }

  /// PUT /api/v1/config/ui-state -- replaces the whole view-state file.
  /// Machine-owned volatile state: blind PUT is the contract (see
  /// route_restore.dart for the read-modify-write caller).
  Future<void> setUIState(String content) async {
    await _put('/api/v1/config/ui-state', body: {'content': content});
  }

  /// GET /api/v1/config/main -- the daemon's main config file (meept.json5).
  ///
  /// Returns the absolute [MainConfigFile.path], the raw JSON5
  /// [MainConfigFile.content], and [MainConfigFile.writable] (whether the
  /// daemon may overwrite the file). A body missing the string `path` or
  /// `content` keys is raised as an [SdkApiException] instead of being
  /// coerced to empty values: a silent empty config is indistinguishable
  /// from a daemon that returned the wrong shape, and the editor would then
  /// happily overwrite the real file with nothing.
  Future<MainConfigFile> getMainConfig() async {
    final raw = await _get('/api/v1/config/main');
    final path = raw['path'];
    final content = raw['content'];
    if (path is! String || content is! String) {
      throw SdkApiException(
        message:
            'malformed main config response: expected string "path" and '
            '"content" keys (got keys ${raw.keys.toList()})',
        statusCode: 0,
      );
    }
    return MainConfigFile(
      path: path,
      content: content,
      writable: raw['writable'] == true,
    );
  }

  /// POST /api/v1/config/main -- write the raw JSON5 text back to the
  /// daemon's main config file (meept.json5).
  ///
  /// The daemon validates the text as JSON5 before touching the file, and
  /// accepts writes from loopback clients only. A 400 (parse failure), 403
  /// (not loopback / file not writable) or 503 (no config service) surfaces
  /// as an [SdkApiException] whose [SdkApiException.message] is the daemon's
  /// own error text and whose `statusCode` preserves the HTTP status.
  Future<void> saveMainConfig(String content) async {
    await _post('/api/v1/config/main', body: {'content': content});
  }

  Future<String> getModelsConfig() async {
    final raw = await _get('/api/v1/config/models');
    return raw['content'] as String? ?? '';
  }

  Future<void> saveModelsConfig(String content) async {
    await _post('/api/v1/config/models', body: {'content': content});
  }

  Future<String> getMenubarConfig() async {
    final raw = await _get('/api/v1/config/menubar');
    return raw['content'] as String? ?? '';
  }

  Future<void> saveMenubarConfig(String content) async {
    await _post('/api/v1/config/menubar', body: {'content': content});
  }

  /// GET /api/v1/config/orchestrator — typed orchestrator settings.
  Future<Map<String, dynamic>> getOrchestratorConfig() async {
    return _get('/api/v1/config/orchestrator');
  }

  /// PUT /api/v1/config/orchestrator — write the orchestrator block back
  /// to meept.json5, preserving all other top-level keys. Atomic on the
  /// daemon side (tmp-then-rename).
  Future<Map<String, dynamic>> saveOrchestratorConfig(
    Map<String, dynamic> oc,
  ) async {
    return _put('/api/v1/config/orchestrator', body: oc);
  }

  // ===== Models configuration (structured) =====

  /// GET /api/v1/config/models/structured — the model slots, model aliases
  /// and provider overview read from the bundled + user models.json5 files.
  /// Provider API keys are never returned (only `has_api_key`).
  Future<Map<String, dynamic>> getModelsStructured() async {
    return _get('/api/v1/config/models/structured');
  }

  /// PUT /api/v1/config/models/structured — apply slot changes and per-alias
  /// upserts/deletes to the user models.json5. An alias entry of `null`
  /// removes that alias; omitted aliases stay unchanged. Returns the updated
  /// structured view.
  Future<Map<String, dynamic>> saveModelsStructured({
    Map<String, dynamic>? slots,
    Map<String, dynamic>? aliases,
  }) async {
    return _put(
      '/api/v1/config/models/structured',
      body: <String, dynamic>{
        if (slots != null) 'slots': slots,
        if (aliases != null) 'aliases': aliases,
      },
    );
  }

  // ===== MCP servers =====

  /// GET /api/v1/mcp/servers — every configured MCP client server with its
  /// runtime state. The daemon masks secret values ("***") in env, headers,
  /// URL userinfo and credential command flags.
  Future<List<Map<String, dynamic>>> listMcpServers() async {
    final raw = await _get('/api/v1/mcp/servers');
    final servers = raw['servers'];
    if (servers is! List) return const <Map<String, dynamic>>[];
    return servers
        .whereType<Map>()
        .map((e) => Map<String, dynamic>.from(e))
        .toList(growable: false);
  }

  /// PUT /api/v1/mcp/servers/{name}/enabled — toggle one server's enabled
  /// flag. Returns the updated ServerStatusEntry (masked).
  Future<Map<String, dynamic>> setMcpServerEnabled(
    String name,
    bool enabled,
  ) async {
    return _put(
      '/api/v1/mcp/servers/${Uri.encodeComponent(name)}/enabled',
      body: {'enabled': enabled},
    );
  }

  /// POST /api/v1/mcp/servers — create a new MCP server entry. Returns the
  /// created ServerStatusEntry (masked).
  Future<Map<String, dynamic>> createMcpServer(
    Map<String, dynamic> config,
  ) async {
    return _post('/api/v1/mcp/servers', body: {'config': config});
  }

  /// PUT /api/v1/mcp/servers/{name} — replace an existing server entry. Any
  /// secret-bearing value that still carries the daemon's mask sentinel
  /// ("***") keeps its stored on-disk value. Returns the updated entry.
  Future<Map<String, dynamic>> updateMcpServer(
    String name,
    Map<String, dynamic> config,
  ) async {
    return _put(
      '/api/v1/mcp/servers/${Uri.encodeComponent(name)}',
      body: {'config': config},
    );
  }

  /// DELETE /api/v1/mcp/servers/{name} — remove a server entry.
  Future<void> deleteMcpServer(String name) async {
    await _delete('/api/v1/mcp/servers/${Uri.encodeComponent(name)}');
  }

  // ===== Themes =====

  /// GET /api/v1/themes — user palette variants saved on the daemon.
  ///
  /// Response shape: `{"themes": {"<variant>": {"<role>": "#RRGGBB", ...}}}`.
  /// Malformed entries (non-map role maps, non-string role names or values,
  /// empty variant names) are dropped; an absent `themes` key returns `{}`.
  Future<Map<String, Map<String, String>>> listUserThemes() async {
    final raw = await _get('/api/v1/themes');
    final themes = raw['themes'];
    if (themes is! Map) return <String, Map<String, String>>{};
    final out = <String, Map<String, String>>{};
    for (final entry in themes.entries) {
      final name = entry.key;
      final value = entry.value;
      if (name is! String || name.isEmpty || value is! Map) continue;
      final roles = <String, String>{};
      var valid = true;
      for (final role in value.entries) {
        final roleKey = role.key;
        final hex = role.value;
        if (roleKey is! String || hex is! String) {
          valid = false;
          break;
        }
        roles[roleKey] = hex;
      }
      if (valid) out[name] = roles;
    }
    return out;
  }

  /// POST /api/v1/themes — save a user palette variant on the daemon.
  ///
  /// Body: `{"name": "<variant>", "roles": {"<role>": "#RRGGBB", ...}}`.
  /// A 400 validation error surfaces as an [SdkApiException] carrying the
  /// daemon's error message (via [_handleError]).
  Future<void> saveUserTheme({
    required String name,
    required Map<String, String> roles,
  }) async {
    await _post(
      '/api/v1/themes',
      body: <String, dynamic>{'name': name, 'roles': roles},
    );
  }

  // ===== Terminal =====

  Future<sdk.CommandHistory?> getTerminalHistory() async {
    final raw = await _get('/api/v1/terminal/history');
    // The endpoint returns a wrapped response; check for history key.
    final history = raw['history'] as Map<String, dynamic>? ?? raw;
    return _fromJson<sdk.CommandHistory>(history);
  }

  /// Returns the raw `/api/v1/terminal/history` JSON (with the
  /// `history` array) for panels that deserialize entries via the
  /// local `CommandEntry.fromJson`.  Use this when you need the
  /// array shape rather than the typed [sdk.CommandHistory] model.
  Future<Map<String, dynamic>> getTerminalHistoryRaw() async {
    return _get('/api/v1/terminal/history');
  }

  Future<sdk.ExecuteResult?> executeCommand(String command) async {
    final body = <String, dynamic>{'command': command};
    final raw = await _post('/api/v1/terminal/exec', body: body);
    return _fromJson<sdk.ExecuteResult>(raw);
  }

  /// Returns the raw `/api/v1/terminal/exec` JSON for panels that
  /// inspect fields (e.g. `success`) not modeled on [sdk.ExecuteResult].
  Future<Map<String, dynamic>> executeCommandRaw(String command) async {
    final body = <String, dynamic>{'command': command};
    return _post('/api/v1/terminal/exec', body: body);
  }

  Future<void> clearTerminalHistory() async {
    await _post('/api/v1/terminal/clear');
  }

  // ===== Capabilities =====

  /// GET /api/v1/capabilities — the daemon's own per-tool availability
  /// snapshot for the Flutter tools directory.
  ///
  /// Wire shape: `{"capabilities":[{"id","state","reason","checked_at"}]}`
  /// where `state` is one of `ready|needs_config|off|unknown`. The daemon owns
  /// the derivation (service presence, config flags, sidecar reachability);
  /// this client only renders it. An older daemon that predates the endpoint
  /// answers 404, which the caller treats as "fall back to local probes"
  /// (the [SdkApiException.statusCode] carries the 404).
  Future<List<ToolCapability>> getCapabilities() async {
    final raw = await _get('/api/v1/capabilities');
    final rows = raw['capabilities'];
    if (rows is! List) {
      throw SdkApiException(
        message:
            'malformed capabilities response: expected a "capabilities" list '
            '(got keys ${raw.keys.toList()})',
        statusCode: 0,
      );
    }
    final out = <ToolCapability>[];
    for (final row in rows) {
      if (row is! Map) continue;
      final capability = ToolCapability.fromJson(
        Map<String, dynamic>.from(row),
      );
      if (capability != null) out.add(capability);
    }
    return out;
  }

  // ===== Calendar =====

  Future<sdk.CalendarEvent?> getCalendarToday() async {
    try {
      final raw = await _get('/api/v1/calendar/today');
      // `_get` returns Map<String, dynamic>. The calendar endpoint may
      // also return a JSON array, in which case the caller would need a
      // different code path; for now we treat the response as a single
      // event payload and let the SDK's fromJson return null if the
      // shape doesn't match.
      return _fromJson<sdk.CalendarEvent>(raw);
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Returns the raw `/api/v1/calendar/today` JSON (with the `events`
  /// array) for panels that deserialize entries via the local
  /// `CalendarEvent.fromJson`.  Use this when the panel needs the
  /// wrapped list shape rather than a single typed event.
  Future<Map<String, dynamic>> getCalendarTodayRaw() async {
    return _get('/api/v1/calendar/today');
  }

  Future<void> createCalendarEvent({
    required String summary,
    required DateTime start,
    required DateTime end,
    String? description,
  }) async {
    final body = <String, dynamic>{
      'summary': summary,
      'start': start.toIso8601String(),
      'end': end.toIso8601String(),
      if (description != null) 'description': description,
    };
    await _post('/api/v1/calendar/events', body: body);
  }

  // ===== Activity =====

  /// GET /api/v1/activity ?since&until&sort&task_id&plan_id&agent_id&kinds&limit&offset
  /// Returns {"records":[ActivityRecord],"total":int}
  Future<Map<String, dynamic>> getActivity({
    String? since,
    String? until,
    String? sort,
    String? taskId,
    String? planId,
    String? agentId,
    List<String>? kinds,
    int? limit,
    int? offset,
  }) async {
    final query = <String, dynamic>{};
    if (since != null) query['since'] = since;
    if (until != null) query['until'] = until;
    if (sort != null) query['sort'] = sort;
    if (taskId != null) query['task_id'] = taskId;
    if (planId != null) query['plan_id'] = planId;
    if (agentId != null) query['agent_id'] = agentId;
    if (kinds != null) query['kinds'] = kinds.join(',');
    if (limit != null) query['limit'] = limit;
    if (offset != null) query['offset'] = offset;
    return _get('/api/v1/activity', query: query);
  }

  /// GET /api/v1/activity/recent ?limit
  /// Returns {"records":[...],"dropped":int,"total":int}
  Future<Map<String, dynamic>> getActivityRecent({int? limit}) async {
    final query = <String, dynamic>{};
    if (limit != null) query['limit'] = limit;
    return _get('/api/v1/activity/recent', query: query);
  }

  /// GET /api/v1/activity/overview
  /// Returns {"by_agent":[...],"generated_at"}
  Future<Map<String, dynamic>> getActivityOverview() async {
    return _get('/api/v1/activity/overview');
  }

  /// GET /api/v1/activity/findings ?employee_id&since&severity&resolved&limit&offset
  /// Returns {"findings":[...],"total":int}
  Future<Map<String, dynamic>> getActivityFindings({
    String? employeeId,
    String? since,
    String? severity,
    bool? resolved,
    int? limit,
    int? offset,
  }) async {
    final query = <String, dynamic>{};
    if (employeeId != null) query['employee_id'] = employeeId;
    if (since != null) query['since'] = since;
    if (severity != null) query['severity'] = severity;
    if (resolved != null) query['resolved'] = resolved;
    if (limit != null) query['limit'] = limit;
    if (offset != null) query['offset'] = offset;
    return _get('/api/v1/activity/findings', query: query);
  }

  /// GET /api/v1/agents/{id}/review
  /// Returns {"drift_score":float,"recent_findings":[...]}
  Future<Map<String, dynamic>> getAgentReview(String employeeId) async {
    return _get('/api/v1/agents/$employeeId/review');
  }

  /// GET /api/v1/executions (issue #160 follow-up): durable, poll-based
  /// execution-run history. Returns {"runs":[ExecutionRun],"total":int}.
  /// Survives client disconnect and daemon restart (server-side store).
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async {
    final query = <String, dynamic>{};
    if (agentId != null) query['agent_id'] = agentId;
    if (limit != null) query['limit'] = limit;
    if (since != null) query['since'] = since;
    return _get('/api/v1/executions', query: query);
  }

  /// GET /api/v1/executions/histogram?agent_id=...
  /// Returns {"agent_id":str,"cells":[8 ints]} - token volume per 7.5-minute
  /// cell over the last hour, oldest cell first. Drives the 8-bit bars.
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) async {
    return _get('/api/v1/executions/histogram', query: {'agent_id': agentId});
  }

  /// GET /api/v1/agents/roster - unified agent/bot/employee roster (C1).
  /// Returns {"agents":[{id,name,type,status,active_count,...}]}. The GUI
  /// reads active_count here for the per-card concurrent-run counter.
  Future<Map<String, dynamic>> getAgentsRoster() async {
    return _get('/api/v1/agents/roster');
  }

  /// GET /api/v1/intake/status (issue #109 GUI parity; bridge to the
  /// intake.status RPC). Returns the frozen cross-surface snapshot:
  /// {enabled, watch_repo, poll_interval, required_labels, done_label,
  /// default_employee, gate_command, project_number, poller_scheduled,
  /// note}. Read-only; never carries token material.
  Future<Map<String, dynamic>> getIntakeStatus() async {
    return _get('/api/v1/intake/status');
  }

  /// Fetches eval runs from GET /api/v1/eval/runs.
  /// Returns a list of raw eval run maps matching the C1 contract.
  Future<List<Map<String, dynamic>>> listEvalRuns() async {
    try {
      final raw = await _get('/api/v1/eval/runs');
      final runsRaw = raw['runs'] as List?;
      if (runsRaw == null) return [];
      return runsRaw
          .whereType<Map>()
          .map((r) => Map<String, dynamic>.from(r))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// Fetches a single eval run by id from GET /api/v1/eval/runs/{id}.
  Future<Map<String, dynamic>> getEvalRun(String runId) async {
    try {
      return await _get('/api/v1/eval/runs/$runId');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Memory Facts Endpoint Methods =====

  /// Fetches active memory facts from GET /api/v1/memory/facts.
  /// Supports optional kind filter and query substring.
  Future<List<Map<String, dynamic>>> listMemoryFacts({
    String? kind,
    String? query,
  }) async {
    try {
      final params = <String, dynamic>{};
      if (kind != null && kind.isNotEmpty) {
        params['kind'] = kind;
      }
      if (query != null && query.isNotEmpty) {
        params['query'] = query;
      }
      final raw = await _get(
        '/api/v1/memory/facts',
        query: params.isNotEmpty ? params : null,
      );
      final factsRaw = raw['facts'] as List?;
      if (factsRaw == null) return [];
      return factsRaw
          .whereType<Map>()
          .map((f) => Map<String, dynamic>.from(f))
          .toList();
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Agent Pause/Resume (agents_tab.dart parity with TUI agents panel)
  // ===== POST /api/v1/agents/{id}/pause and /resume
  // ===== (internal/employee/api_handlers.go RegisterRoutes). =====

  /// POST /api/v1/agents/{id}/pause — pause an agent. Returns the RPC
  /// result envelope ({"id": ..., "status": "paused"}).
  Future<Map<String, dynamic>> pauseAgent(String agentId) async {
    try {
      return await _post('/api/v1/agents/$agentId/pause');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  /// POST /api/v1/agents/{id}/resume — resume a paused agent. Returns the
  /// RPC result envelope ({"id": ..., "status": "resumed"}).
  Future<Map<String, dynamic>> resumeAgent(String agentId) async {
    try {
      return await _post('/api/v1/agents/$agentId/resume');
    } on DioException catch (e) {
      throw _handleError(e);
    }
  }

  // ===== Memory Review Queue (TUI memory_review_modal parity via the same
  // ===== memory.reviewQueue RPC surface the TUI and CLI `meept memory
  // ===== review` use; the GUI consumer is the overwatch attention queue
  // ===== since the duplicate review panel retired 2026-12-30). =====

  /// Fetches one page of the auto-claim review queue via the
  /// `memory.reviewQueue` RPC (POST /api/v1/bus/call).
  ///
  /// The REST alias GET /api/v1/memory/review-queue drops filter/pagination
  /// params (it forwards nil params daemon-side), so pagination rides the
  /// bus/call bridge — the same method the TUI calls. Returns the RPC
  /// result: {auto_claims: [...], total: N, pending_decisions: [...],
  /// pending_predictions: [...]}. Claim items are Memory JSON
  /// ({id, content, type, category, metadata{status,confidence},
  /// created_at}).
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async {
    final envelope = await _post(
      '/api/v1/bus/call',
      body: {
        'method': 'memory.reviewQueue',
        'params': {'limit': limit, 'offset': offset},
      },
    );
    final inner = envelope['result'];
    if (inner is Map<String, dynamic>) return inner;
    // Some daemon configurations return the result inline (no envelope).
    if (envelope.containsKey('auto_claims')) return envelope;
    throw StateError(
      'listMemoryReviewQueue: unexpected envelope shape: $envelope',
    );
  }

  /// promote_claim — accept a pending auto claim (the promote half of the
  /// review verdict; reject already exists as [rejectClaim]).
  Future<Map<String, dynamic>> promoteClaim({
    required String id,
    bool confirmed = false,
    String reason = '',
  }) async {
    return _post(
      '/api/v1/memory/claims/$id/promote',
      body: {'confirmed': confirmed, 'reason': reason},
    );
  }

  // ===== Employee hire (POST /api/v1/agents -> agents.create -> Hire) =====

  /// Hires a new employee: POST /api/v1/agents with the agents.create body
  /// (Manager.Hire shape: id, name, description, prompt, model, enabled,
  /// tools, constitution). Returns the server's RPC result map.
  Future<Map<String, dynamic>> createEmployee(Map<String, dynamic> body) {
    return _post('/api/v1/agents', body: body);
  }

  // ===== Setup engine (C4 endpoints, /api/v1/setup/*) =====
  //
  // All methods return the decoded JSON map as-is; secret material (API keys,
  // pairing codes) is never logged.

  /// GET /api/v1/setup/status — setup status snapshot.
  Future<Map<String, dynamic>> setupStatus() {
    return _get('/api/v1/setup/status');
  }

  /// GET /api/v1/setup/catalog — model sources and provider catalog.
  Future<Map<String, dynamic>> setupCatalog() {
    return _get('/api/v1/setup/catalog');
  }

  /// POST /api/v1/setup/plan — preview a plan for [options].
  Future<Map<String, dynamic>> setupPlan(Map<String, dynamic> options) {
    return _post('/api/v1/setup/plan', body: options);
  }

  /// POST /api/v1/setup/apply — apply [planId]; returns the run (run_id).
  Future<Map<String, dynamic>> setupApply(String planId) {
    return _post(
      '/api/v1/setup/apply',
      body: <String, dynamic>{'plan_id': planId},
    );
  }

  /// GET /api/v1/setup/runs/{id} — fetch a setup run.
  Future<Map<String, dynamic>> setupRun(String runId) {
    final encoded = Uri.encodeComponent(runId);
    return _get('/api/v1/setup/runs/$encoded');
  }

  /// POST /api/v1/setup/verify — run verification checks.
  Future<Map<String, dynamic>> setupVerify() {
    return _post('/api/v1/setup/verify');
  }

  /// GET /api/v1/setup/credentials/{provider} — credential status (never the
  /// secret itself; only presence/last4/source).
  Future<Map<String, dynamic>> setupCredentialGet(String provider) {
    final encoded = Uri.encodeComponent(provider);
    return _get('/api/v1/setup/credentials/$encoded');
  }

  /// PUT /api/v1/setup/credentials/{provider} — store an API key.
  Future<Map<String, dynamic>> setupCredentialPut(
    String provider,
    String apiKey,
  ) {
    final encoded = Uri.encodeComponent(provider);
    return _put(
      '/api/v1/setup/credentials/$encoded',
      body: <String, dynamic>{'api_key': apiKey},
    );
  }

  /// DELETE /api/v1/setup/credentials/{provider} — remove a stored key.
  Future<Map<String, dynamic>> setupCredentialDelete(String provider) {
    final encoded = Uri.encodeComponent(provider);
    return _deleteMap('/api/v1/setup/credentials/$encoded');
  }

  /// POST /api/v1/setup/pair/code — create a pairing code.
  Future<Map<String, dynamic>> setupPairCode() {
    return _post('/api/v1/setup/pair/code');
  }

  /// GET /api/v1/setup/devices — list paired devices.
  Future<Map<String, dynamic>> setupDevices() {
    return _get('/api/v1/setup/devices');
  }

  /// DELETE /api/v1/setup/devices/{id} — revoke a paired device.
  Future<Map<String, dynamic>> setupRevokeDevice(String id) {
    final encoded = Uri.encodeComponent(id);
    return _deleteMap('/api/v1/setup/devices/$encoded');
  }
}

/// One row of GET /api/v1/capabilities: the daemon's answer for one GUI tool
/// id. `state` is the wire vocabulary (`ready|needs_config|off|unknown`) — the
/// tools availability controller maps it onto `ToolAvailability`; `reason` is
/// the daemon's short machine-ish justification (shown verbatim beside the
/// row's panel header).
class ToolCapability {
  const ToolCapability({
    required this.id,
    required this.state,
    required this.reason,
    this.checkedAt,
  });

  /// Tool id, matching `kToolEntries` entries (`memory`, `calendar`, ...).
  final String id;

  /// `ready` | `needs_config` | `off` | `unknown` (a value from a newer daemon
  /// is ignored client-side, leaving the row `unknown`).
  final String state;

  /// Short machine-ish reason: a config flag, a 503 body, a transport error,
  /// or an `unknown: ...` explanation.
  final String reason;

  /// When the daemon's probe pass ran (null when the field is absent) — the
  /// pass time, not the request time, so a stale answer is visibly stale.
  final DateTime? checkedAt;

  /// Parses one wire row; null when `id`/`state` are missing (a malformed row
  /// is skipped rather than guessed at).
  static ToolCapability? fromJson(Map<String, dynamic> json) {
    final id = json['id'];
    final state = json['state'];
    if (id is! String || id.isEmpty || state is! String || state.isEmpty) {
      return null;
    }
    final reason = json['reason'];
    final checkedAtRaw = json['checked_at'];
    return ToolCapability(
      id: id,
      state: state,
      reason: reason is String ? reason : '',
      checkedAt: checkedAtRaw is String
          ? DateTime.tryParse(checkedAtRaw)
          : null,
    );
  }
}

/// The daemon's main config file (meept.json5) as returned by
/// GET /api/v1/config/main.
class MainConfigFile {
  const MainConfigFile({
    required this.path,
    required this.content,
    required this.writable,
  });

  /// Absolute path of the file on the daemon host.
  final String path;

  /// Raw JSON5 text (verbatim), or `''` when the file does not exist yet.
  final String content;

  /// Whether the daemon may overwrite the file. `false` means the editor
  /// renders read-only.
  final bool writable;
}

/// What kind of failure an [SdkApiException] represents.
///
/// Widgets branch on this instead of string-matching [SdkApiException.message]:
/// two different conditions (a transient rate limit and a switched-off feature)
/// can both arrive as an HTTP 503, and only the typed marker tells them apart
/// without depending on the server's exact wording.
enum SdkApiFailureKind {
  /// A specific failure: [SdkApiException.message] is the server's own text
  /// (or the transport's), and retrying may or may not help.
  failure,

  /// Transient "daemon is busy" after the retry budget was spent (429, or a
  /// 502/503/504 with no usable body). [SdkApiException.message] is the calm
  /// wording; the client already retried, so the UI should not nag.
  busy,

  /// The daemon answered 503 for a feature service it never initialised
  /// because its config gate is off (`calendar.enabled = false`).
  /// [SdkApiException.message] is the server's "… service not available"
  /// text. PERMANENT: retrying cannot help, so the UI renders a
  /// not-configured state rather than an error banner plus a retry button.
  serviceUnavailable,
}

/// Exception thrown by [SdkApiClient].
class SdkApiException implements Exception {
  final String message;
  final int statusCode;
  final dynamic response;

  /// Typed classification of the failure (see [SdkApiFailureKind]).
  final SdkApiFailureKind kind;

  /// The message the response body carried, or null when the body was
  /// empty/unparseable. Kept separate from [message] because a transient
  /// status deliberately reports calm wording even when the body has text.
  final String? serverMessage;

  SdkApiException({
    required this.message,
    required this.statusCode,
    this.response,
    this.kind = SdkApiFailureKind.failure,
    this.serverMessage,
  });

  /// The daemon has this feature switched off (`calendar.enabled = false`).
  /// Permanent - a retry button cannot succeed.
  bool get isServiceUnavailable => kind == SdkApiFailureKind.serviceUnavailable;

  /// A transient busy/rate-limit signal whose retries were already spent.
  bool get isBusy => kind == SdkApiFailureKind.busy;

  @override
  String toString() => 'SdkApiException: $message (HTTP $statusCode)';
}

/// Ack returned by POST `/api/v1/chat/submit` (async-turn-migration
/// Contract 5, leaf 01). The submit endpoint never blocks on agent work —
/// the turn's final outcome arrives later over the WebSocket as a
/// turn.terminal relay.
///
/// Key set is frozen: `turn_id`, `conversation_id`, `session_id`,
/// `accepted`, `note`. `turnId` is empty when `accepted` is false; `note`
/// then carries the human-readable rejection reason.
class ChatSubmitAck {
  final String turnId;
  final String conversationId;
  final String sessionId;
  final bool accepted;

  /// Daemon note: acceptance confirmation, or the rejection reason when
  /// [accepted] is false.
  final String note;

  const ChatSubmitAck({
    required this.turnId,
    required this.conversationId,
    required this.sessionId,
    required this.accepted,
    this.note = '',
  });

  factory ChatSubmitAck.fromParse(Map<String, dynamic> json) {
    return ChatSubmitAck(
      turnId: json['turn_id'] as String? ?? '',
      conversationId: json['conversation_id'] as String? ?? '',
      sessionId: json['session_id'] as String? ?? '',
      accepted: json['accepted'] == true,
      note: json['note'] as String? ?? '',
    );
  }
}
