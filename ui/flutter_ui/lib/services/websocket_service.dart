// NATIVE-ONLY FILE: Uses dart:io for WebSocket connections with custom headers.
// Browsers don't support custom WebSocket headers, so this code path is only
// used on desktop platforms. The web build tree-shakes this unused code.
import 'dart:async';
import 'dart:convert';
import 'dart:io' as io; // ignore: web_unsafe_import - guarded by kIsWeb checks
import 'dart:math';
import 'package:flutter/foundation.dart'
    show debugPrint, kIsWeb, kReleaseMode, visibleForTesting;
import 'package:rxdart/rxdart.dart';
import 'package:web_socket_channel/web_socket_channel.dart';
import 'package:web_socket_channel/io.dart' show IOWebSocketChannel;
import '../core/constants.dart';
import 'storage_service.dart';
import '../models/ws_events.dart';

/// Re-export of the generated WS event models (issue #48 Tier 3) so existing
/// `import '../services/websocket_service.dart'` call sites keep resolving
/// `TurnTerminalEvent`, `ChatMessageEvent`, `isTurnTerminalPayload` and
/// `WsEventTypes`.
export '../models/ws_events.dart';

import 'daemon_cert_pinner.dart';

/// WebSocket service for real-time updates
///
/// Handles the Go backend's `{type, data}` message format by flattening
/// nested `data` fields onto the top-level map so consumers can access
/// `message['session_id']`, `message['job_id']`, etc. directly.
///
/// Uses rxdart [BehaviorSubject] and [PublishSubject] for stream management,
/// and a manual reconnect loop with exponential backoff (1 s base, doubles
/// each attempt, 30 s cap).
class WebSocketService {
  WebSocketChannel? _channel;
  final String _host;
  final int _port;

  /// API key for daemon authentication. Refreshed from [_storage] on each
  /// connect attempt to avoid using a stale key captured at construction
  /// time (e.g. if keychain init was slow or the key was rotated).
  String? _apiKey;

  /// Optional storage reference for lazy API key reads.
  final StorageService? _storage;

  /// Embedded fallback credential captured by [WebSocketService.fromStorage]
  /// (the compiled-in dev key). Explicit constructors leave this null, so a
  /// storage clear drops the in-memory credential to null (SEC-3).
  final String? _embeddedFallbackApiKey;

  // rxdart subjects replace manual StreamControllers
  final PublishSubject<Map<String, dynamic>> _messageSubject =
      PublishSubject<Map<String, dynamic>>();
  final PublishSubject<String> _errorSubject = PublishSubject<String>();
  final BehaviorSubject<bool> _connectionSubject = BehaviorSubject<bool>.seeded(
    false,
  );

  bool _isConnecting = false;
  bool _wasExplicitlyDisconnected = false;
  Timer? _pingTimer;
  StreamSubscription? _wsSubscription;

  /// Diagnosis of the most recent failed connection attempt (long form).
  String? _lastConnectError;

  /// Short tag for the status line, e.g. 'auth 418', 'no daemon', 'tls cert'.
  String? _lastConnectErrorTag;

  /// Completer for the current connection's stream-done signal.
  ///
  /// When `_cleanupChannel` is called from external paths (pause, pong
  /// timeout), this completer is completed explicitly so that
  /// `_openConnection`'s `await streamDone.future` unblocks and the
  /// `_connectWithRetry` loop can proceed.  Without this, calling
  /// `_cleanupChannel` before the sink closes prevents `onDone` from
  /// firing, permanently blocking reconnection.
  Completer<void>? _streamDone;

  // Channel subscription tracking.
  //
  // Holds are refcounted per (channel, session) pair. The daemon arms and
  // releases a session filter per CHANNEL (internal/comm/http/server.go —
  // wsConnSubs/UnsubscribeSession/ShouldSend/wsEventChannel: a chat_message
  // consults the `chat` opt-out, an agent_progress the `progress` one), and a
  // subscribe re-arms the session. Three logical streams therefore need three
  // separate holds over one session id, and every one of them must be
  // released — a stream that drops its own hold without telling the daemon
  // leaves the channel armed forever.
  //
  // Per-channel counting is also the correct shape against a daemon whose
  // filter is still channel-blind (an older build): releasing all holds for a
  // session ends with the same "session suppressed" state either way, so the
  // client never depends on the daemon's half to avoid leaking a grant.
  //
  // Channels mirror the values the daemon understands: 'chat' (the
  // chat_message relay) and 'progress' (agent_progress, which also carries
  // turn.terminal).
  static const String channelChat = 'chat';
  static const String channelProgress = 'progress';

  final Map<String, Map<String, int>> _channelSessionRefs = {};
  bool _jobsSubscribed = false;
  bool _metricsSubscribed = false;
  bool _plansSubscribed = false;

  bool _disposed = false;
  int _retryCount = 0;

  /// Wall-clock start of the most recent connection attempt.
  DateTime? _lastAttemptAt;

  /// Wall-clock time of the next scheduled retry while the reconnect loop is
  /// waiting out its backoff delay; null while an attempt is running, while
  /// connected, or while explicitly disconnected.
  DateTime? _nextRetryAt;

  /// Completer a [retryNow] call completes to cut the current backoff wait
  /// short.
  Completer<void>? _backoffWake;
  Timer? _pongTimeoutTimer;
  final _random = Random();

  /// Frames queued while disconnected (issue: silent subscribe loss across
  /// reconnects). Every frame passed to [send] while offline is queued here
  /// and flushed in order on the next successful connect, so a subscribe
  /// (or data frame) issued mid-reconnect is delivered instead of dropped.
  /// Bounded by [_maxPendingFrames]; the oldest frame is dropped when full.
  final List<Map<String, dynamic>> _pendingFrames = [];
  static const int _maxPendingFrames = 256;

  /// Test seam (F22 pin): when non-null, the reconnect loop calls this
  /// instead of [_diagnoseConnectFailure]. Tests inject a throwing
  /// diagnoser to prove the loop survives a diagnosis failure (on web the
  /// real one threw synchronously before the kIsWeb guard existed).
  @visibleForTesting
  static Future<String?> Function(int retryCount)?
  diagnoseConnectFailureOverride;

  /// Timestamp when the connection was last established (null when disconnected).
  DateTime? _connectedAt;

  /// Whether the current WebSocket connection uses TLS (always true in production).
  bool get usesTls => true;

  /// The host this service is connected to.
  String get host => _host;

  /// The port this service is connected to.
  int get port => _port;

  /// When the connection was established, or null if disconnected.
  DateTime? get connectedAt => _connectedAt;

  /// Format connection duration as a human-readable string.
  String get connectionDuration {
    final since = _connectedAt;
    if (since == null) return '—';
    final diff = DateTime.now().difference(since);
    final h = diff.inHours;
    final m = diff.inMinutes % 60;
    final s = diff.inSeconds % 60;
    if (h > 0) return '$h h $m m';
    if (m > 0) return '$m m $s s';
    return '$s s';
  }

  /// Re-read the bearer key from [StorageService] (SEC-3).
  ///
  /// Called on every connection attempt and exposed as a test seam so a key
  /// rotation or clear takes effect on the live service. A non-empty stored
  /// key always wins; when storage has no key, a dev/fromStorage build keeps
  /// its embedded fallback key, while an explicit constructor with no fallback
  /// clears the in-memory credential to null (SEC-3).
  @visibleForTesting
  void refreshApiKeyFromStorage() {
    final storage = _storage;
    if (storage == null) return;
    final stored = storage.getApiKey();
    if (stored != null && stored.isNotEmpty) {
      _apiKey = stored;
      return;
    }
    final fallback = _embeddedFallbackApiKey;
    _apiKey = (fallback != null && fallback.isNotEmpty) ? fallback : null;
  }

  /// Current in-memory bearer key (test pin for SEC-3 rotation/clear).
  @visibleForTesting
  String? get apiKeyForTesting => _apiKey;

  WebSocketService({
    String? host,
    int? port,
    String? apiKey,
    StorageService? storage,
    String scheme = 'wss',
    String? embeddedFallbackApiKey,
  }) : _host = host ?? AppConstants.defaultApiHost,
       _port = port ?? AppConstants.defaultApiPort,
       _scheme = scheme,
       _apiKey = apiKey,
       _storage = storage,
       _embeddedFallbackApiKey = embeddedFallbackApiKey;

  /// URL scheme for the upgrade request: 'wss' (production default) or
  /// 'ws' (test-only; the e2e stub serves plain HTTP/WS on loopback).
  final String _scheme;

  /// Create a WebSocketService using persisted host/port/API key from
  /// [storage].
  ///
  /// Note: Storage must be initialized before calling this.
  factory WebSocketService.fromStorage(StorageService storage) {
    final stored = storage.getApiKey();
    // Resolve the effective API key:
    //  - If the user configured one in Settings, use it.
    //  - Else, in debug builds, fall back to `AppConstants.defaultApiKey`
    //    (populated via --dart-define=MEEPT_DEV_API_KEY=...).
    //  - In release builds, allow null/empty API key — the app will start
    //    and show a "configure API key" prompt in the UI. Connection attempts
    //    will fail gracefully until a real key is configured.
    const fallback = AppConstants.defaultApiKey;
    final apiKey = (stored != null && stored.isNotEmpty) ? stored : fallback;
    if (apiKey.isEmpty) {
      // Do not throw — allow the app to start. Connection will fail later,
      // and the UI can show a "configure API key" prompt.
      debugPrint(
        '[warn] No API key configured — will connect without auth. '
        'Configure a real key in Settings for production.',
      );
    } else if (!kReleaseMode) {
      debugPrint(
        '[warn] Using default dev API key — configure a real key for production',
      );
    }
    return WebSocketService(
      host: storage.getApiHost(),
      port: storage.getApiPort(),
      apiKey: apiKey.isEmpty ? null : apiKey,
      storage: storage,
      embeddedFallbackApiKey: fallback.isEmpty ? null : fallback,
    );
  }

  /// Connection state stream (BehaviorSubject replays last value on listen).
  Stream<bool> get connectionStream => _connectionSubject.stream;

  /// Incoming messages stream (PublishSubject — no replay).
  Stream<Map<String, dynamic>> get messageStream => _messageSubject.stream;

  /// Test seam: deliver a frame as if it arrived on the wire, so tests
  /// can exercise the LIVE subscription filters (subscribeToAgentProgress
  /// type/session checks) without a real WebSocket connection. Frames
  /// bypass _flattenWSMessage — inject the flat relay shape directly
  /// (the shape transformBusEventToWS produces server-side).
  @visibleForTesting
  void debugInjectFrame(Map<String, dynamic> frame) {
    _messageSubject.addSafe(frame);
  }

  /// Error stream (PublishSubject — no replay).
  Stream<String> get errorStream => _errorSubject.stream;

  bool get isConnected => _connectionSubject.value;

  /// Whether disconnect() was called (subjects closed, no reconnect).
  bool get _isDisposed => _disposed;

  /// Whether currently attempting to connect or reconnect.
  bool get isConnecting => _isConnecting;

  /// Actionable reason the last connection attempt failed, or null when the
  /// last attempt succeeded (or no diagnosis could be made).
  ///
  /// A raw dart:io WebSocket failure hides the HTTP status behind
  /// "was not upgraded to websocket", so this carries the diagnosis produced
  /// by [_diagnoseConnectFailure] (auth 401/418, TLS pin, no listener).
  String? get lastConnectError => _lastConnectError;

  /// Short form of [lastConnectError] suitable for a status line.
  String? get lastConnectErrorTag => _lastConnectErrorTag;

  /// Consecutive failed connection attempts since the last success.
  int get connectAttempts => _retryCount;

  /// When the most recent connection attempt started (null before the first).
  DateTime? get lastAttemptAt => _lastAttemptAt;

  /// When the reconnect loop wakes for its next attempt; null while an
  /// attempt is running, while connected, or while explicitly disconnected.
  DateTime? get nextRetryAt => _nextRetryAt;

  /// Connect to WebSocket.
  ///
  /// Uses a manual reconnect loop with exponential backoff (1 s base,
  /// doubles each failure, 30 s cap, resets on success).  On each
  /// successful connection the backoff resets to 1 s.  When the
  /// WebSocket closes, the `onDone` handler triggers a new reconnection
  /// attempt automatically.
  Future<void> connect({String? path}) async {
    _wasExplicitlyDisconnected = false;
    if (_isDisposed || isConnected || _isConnecting) return;
    _isConnecting = true;

    // Capture path for the connection loop.
    final wsPath = path ?? AppConstants.defaultWsPath;

    // Kick off the manual reconnect loop.  _connectWithRetry runs
    // asynchronously and handles its own retry scheduling.
    _connectWithRetry(wsPath);
  }

  /// Manual reconnect loop: try [wsPath], on failure wait with exponential
  /// backoff and retry.  Exits only when [_disposed] or
  /// [_wasExplicitlyDisconnected] is set.
  ///
  /// Circuit-breaker: after 5+ consecutive failures, retries occur every
  /// ~30 seconds (with jitter). On HTTP 401 errors, shows a helpful message
  /// prompting the user to configure an API key in Settings.
  Future<void> _connectWithRetry(String wsPath) async {
    // try/finally ensures _isConnecting is reset on EVERY exit path,
    // including the early `return` statements when pause()/disconnect()
    // is called mid-loop. Without this, the next connect() call would
    // see _isConnecting stuck true and refuse to reconnect.
    try {
      while (!_disposed && !_wasExplicitlyDisconnected) {
        try {
          _lastAttemptAt = DateTime.now();
          _nextRetryAt = null;
          await _openConnection(wsPath);
          // Connection succeeded and the WebSocket stream ended (onDone).
          // _isConnecting was set to false in _openConnection on success.
          if (_disposed || _wasExplicitlyDisconnected) return;
          _errorSubject.addSafe('Connection closed, reconnecting...');
          final delay = _nextReconnectDelay();
          await _waitBackoff(delay);
        } catch (e) {
          if (_disposed || _wasExplicitlyDisconnected) return;

          // dart:io hides the HTTP status of a failed upgrade ("was not
          // upgraded to websocket"), so ask the daemon why with an
          // authenticated REST probe and surface an actionable message
          // instead of an opaque endless "connecting...".
          //
          // F22: the diagnosis itself must NEVER escape this catch block —
          // on Flutter Web the dart:io probe used to throw synchronously
          // (io.HttpClient is unavailable), aborting the retry loop so a
          // failed web connect never retried. The kIsWeb guard inside the
          // default diagnoser is the first layer; this try/catch is the
          // second: whatever the diagnoser does, the loop keeps retrying.
          String? diagnosis;
          try {
            final diagnoser =
                diagnoseConnectFailureOverride ?? _diagnoseConnectFailure;
            diagnosis = await diagnoser(_retryCount);
          } catch (_) {
            diagnosis = null;
          }
          _lastConnectError = diagnosis;
          _lastConnectErrorTag = diagnosis == null
              ? null
              : _tagOfFailure(diagnosis);

          // Check if this is an HTTP 401 (unauthorized) error
          // Use toString() check for robustness across DioException, WebSocketException, etc.
          final errorStr = e.toString();
          final is401 =
              errorStr.contains('401') || errorStr.contains('Unauthorized');
          if (diagnosis != null) {
            _errorSubject.addSafe(diagnosis);
          } else if (is401) {
            _errorSubject.addSafe(
              'Authentication failed (401). Configure API key in Settings.',
            );
          } else {
            _errorSubject.addSafe('Reconnecting: $e');
          }

          final delay = _nextReconnectDelay();
          await _waitBackoff(delay);
        }
      }
    } finally {
      _isConnecting = false;
    }
  }

  /// Send any frames that were queued while disconnected (oldest first),
  /// then replay the tracked subscriptions.
  ///
  /// The daemon's subscribe handling is idempotent (session filters are a
  /// set), so a queued subscribe that is also replayed from the tracking
  /// maps double-sends harmlessly — losing it entirely is the bug this
  /// prevents.
  void _flushPendingSubscriptions() {
    if (!isConnected) return;
    _flushPendingFrames();
    // One subscribe frame per (channel, session) pair the client holds. The
    // daemon's filter is keyed by session alone, so re-subscribing a session
    // already held on another channel is a harmless idempotent re-arm.
    for (final entry in _channelSessionRefs.entries) {
      for (final channel in entry.value.keys) {
        send({
          'type': 'subscribe',
          'channel': channel,
          'session_id': entry.key,
        });
      }
    }
    if (_jobsSubscribed) {
      send({'type': 'subscribe', 'channel': 'jobs'});
    }
    if (_metricsSubscribed) {
      send({'type': 'subscribe', 'channel': 'metrics'});
    }
    if (_plansSubscribed) {
      send({'type': 'subscribe', 'channel': 'plans'});
    }
  }

  /// Flatten a Go backend `{type, data}` message into a flat map.
  ///
  /// If the message has a `data` field that is a map, promote all keys
  /// from `data` onto the top-level map alongside `type`.  If there
  /// is no `data` field, return the message unchanged.
  Map<String, dynamic> _flattenWSMessage(Map<String, dynamic> msg) {
    final data = msg['data'];
    if (data is Map<String, dynamic>) {
      final flat = <String, dynamic>{'type': msg['type']};
      flat.addAll(data);
      // Preserve timestamp from top level if data doesn't have one
      if (msg['timestamp'] != null && flat['timestamp'] == null) {
        flat['timestamp'] = msg['timestamp'];
      }
      return flat;
    }
    return msg;
  }

  /// Exponential backoff delay: 1 s, 2 s, 4 s, 8 s, 16 s, 30 s, 30 s, ...
  ///
  /// Jitter is added to avoid thundering-herd effects.
  Duration _nextReconnectDelay() {
    const baseDelay = Duration(seconds: 1);
    const maxDelay = Duration(seconds: 30);
    final shift = _retryCount.clamp(0, 10);
    final exponentialDelay = baseDelay * (1 << shift);
    final capped = exponentialDelay > maxDelay ? maxDelay : exponentialDelay;
    final jitter = Duration(milliseconds: _random.nextInt(1000));
    _retryCount++;
    return capped + jitter;
  }

  /// Force an immediate connection attempt: resets the exponential backoff
  /// and wakes a sleeping retry wait. No-op while connected or disposed.
  ///
  /// Safe to call while an attempt is already in flight: the in-flight
  /// attempt is not cancelled, and the next retry (if any) starts at 1 s.
  void retryNow() {
    if (_disposed || isConnected) return;
    _retryCount = 0;
    _wasExplicitlyDisconnected = false;
    _wakeBackoff();
    if (!_isConnecting) {
      connect();
    }
  }

  /// Wait out the reconnect backoff delay, but return early when [retryNow],
  /// [pause] or [disconnect] wakes the wait.
  Future<void> _waitBackoff(Duration delay) async {
    if (_isDisposed || _wasExplicitlyDisconnected) return;
    _nextRetryAt = DateTime.now().add(delay);
    final wake = Completer<void>();
    _backoffWake = wake;
    final timer = Timer(delay, () {
      if (!wake.isCompleted) wake.complete();
    });
    try {
      await wake.future;
    } finally {
      timer.cancel();
      if (identical(_backoffWake, wake)) _backoffWake = null;
      _nextRetryAt = null;
    }
  }

  /// Complete the current backoff wait (if any) so the retry loop re-checks
  /// its exit conditions immediately.
  void _wakeBackoff() {
    final wake = _backoffWake;
    _backoffWake = null;
    if (wake != null && !wake.isCompleted) wake.complete();
  }

  /// Open a single WebSocket connection (no retry logic).
  ///
  /// Establishes the WebSocket, starts listening for messages, and
  /// returns a [Future] that completes when the connection is confirmed
  /// (first message received) and the stream subsequently ends (onDone).
  /// Throws on connection failure or if explicitly disconnected during
  /// the handshake.  The caller ([_connectWithRetry]) is responsible for
  /// re-invoking this method after the future completes.
  Future<void> _openConnection(String wsPath) async {
    if (_isDisposed || _wasExplicitlyDisconnected) {
      throw StateError('Service disposed');
    }

    // Refresh API key from storage on every connection attempt. This fixes
    // the race where the keychain read hadn't completed when the service was
    // constructed, leaving _apiKey null for all subsequent retries. The stored
    // value is applied unconditionally: a cleared key (null/empty) must drop
    // the in-memory credential too, not keep presenting the old one (SEC-3).
    refreshApiKeyFromStorage();

    try {
      final uri = Uri.parse('$_scheme://$_host:$_port$wsPath');

      // Use Authorization header for WebSocket authentication on
      // desktop/mobile platforms.  Flutter Web's underlying browser
      // WebSocket API does not support custom headers, so we fall
      // back to the `token` query parameter only on web.
      // Use custom HTTP client with certificate pinning for all non-web
      // connections. This ensures self-signed certs are accepted for localhost.
      if (!kIsWeb) {
        // Apply a connection timeout to prevent indefinite hangs when the
        // daemon's TLS handshake stalls (e.g. daemon partially initialized,
        // trustd slow, network stack quirk).
        final ws =
            await io.WebSocket.connect(
              uri.toString(),
              headers: {
                if (_apiKey != null && _apiKey!.isNotEmpty)
                  'Authorization': 'Bearer $_apiKey',
                'Origin': 'https://localhost:$_port',
              },
              customClient: _createHttpClient(),
            ).timeout(
              AppConstants.connectionTimeout,
              onTimeout: () =>
                  throw TimeoutException('WebSocket connect timeout'),
            );
        final channel = IOWebSocketChannel(ws);
        if (_isDisposed || _wasExplicitlyDisconnected) {
          await channel.sink.close();
          throw StateError('Service disposed');
        }
        _channel = channel;
      } else {
        // Web platform: browsers cannot set custom WebSocket headers, so
        // we authenticate via the Sec-WebSocket-Protocol subprotocol,
        // which the daemon's middleware extracts as bearer.<key>. This
        // keeps the credential out of server access logs (unlike the
        // legacy ?token= query param).
        final protocols = <String>[];
        if (_apiKey != null && _apiKey!.isNotEmpty) {
          protocols.add('bearer.$_apiKey');
        }
        final channel = WebSocketChannel.connect(
          uri,
          protocols: protocols.isNotEmpty ? protocols : null,
        );
        // On web, WebSocketChannel.connect() returns immediately without
        // waiting for the handshake. Await `ready` so that connection
        // failures (e.g. browser rejecting a self-signed cert) propagate
        // to the catch block instead of silently marking as connected.
        await channel.ready;
        _channel = channel;
      }

      // Completer that resolves once the connection is confirmed.
      // We mark as connected immediately when the socket opens (not waiting
      // for first message) so the UI shows "connected" right away.
      final ready = Completer<void>();
      _streamDone = Completer<void>();
      final streamDone = _streamDone!;

      // Mark as connected as soon as the socket is established
      // This fixes the "connecting..." stuck status issue
      if (!isConnected) {
        _isConnecting =
            false; // Stop showing "connecting..." once we're connected
        _lastConnectError = null;
        _lastConnectErrorTag = null;
        _nextRetryAt = null;
        _connectedAt = DateTime.now();
        _connectionSubject.add(true);
        _startPingTimer();
        _retryCount = 0;
        _flushPendingSubscriptions();
        if (!ready.isCompleted) ready.complete();
      }

      _wsSubscription = _channel!.stream.listen(
        (data) {
          try {
            final message = jsonDecode(data as String) as Map<String, dynamic>;
            final flatMessage = _flattenWSMessage(message);
            final type = flatMessage['type'] as String?;

            if (type == 'error') {
              _errorSubject.addSafe(flatMessage['message'] ?? 'Server error');
            }

            if (type == 'pong') {
              _pongTimeoutTimer?.cancel();
              _pongTimeoutTimer = null;
            }

            if (type == 'subscribed') {
              debugPrint('WebSocket subscribed: ${flatMessage['channel']}');
            }

            _messageSubject.addSafe(flatMessage);
          } catch (e) {
            _errorSubject.addSafe('Failed to parse message: $e');
          }
        },
        onError: (error) {
          _connectionSubject.add(false);
          _cleanupChannel();
          if (!ready.isCompleted) ready.completeError(error);
          if (!streamDone.isCompleted) streamDone.completeError(error);
        },
        onDone: () {
          _connectionSubject.add(false);
          _cleanupChannel();
          // If we never received a first message, signal the handshake
          // as failed so _connectWithRetry retries.
          if (!ready.isCompleted) {
            ready.completeError(StateError('WebSocket closed before ready'));
          }
          // Signal the stream is done so _connectWithRetry re-enters
          // its loop and reconnects.
          if (!streamDone.isCompleted) streamDone.complete();
        },
      );

      // Wait for the connection to be confirmed by the first message, or
      // for an error during the handshake.  A timeout prevents hanging
      // forever if the server accepts the socket but never sends data.
      await ready.future.timeout(
        const Duration(seconds: 30),
        onTimeout: () {
          // Timeout is not fatal — the connection may still be usable.
          // Mark as connected so the caller proceeds.
          if (!isConnected) {
            _isConnecting = false;
            _connectedAt = DateTime.now();
            _connectionSubject.add(true);
            _startPingTimer();
            _retryCount = 0;
            _flushPendingSubscriptions();
          }
        },
      );

      // Now wait for the stream to end (onDone).  This blocks
      // _connectWithRetry until the connection drops, at which point
      // it will loop back and reconnect.
      await streamDone.future;
    } catch (e) {
      _connectionSubject.add(false);
      _cleanupChannel();
      _errorSubject.addSafe('Connection failed: $e');
      rethrow;
    }
  }

  /// Tear down the current channel and subscription without disposing
  /// the subjects.  Used between reconnect attempts.
  ///
  /// Completes [_streamDone] explicitly so that any caller awaiting the
  /// stream-done future in [_openConnection] unblocks, even if the
  /// `onDone` callback was prevented from firing (which happens when the
  /// subscription is cancelled before the sink closes).
  void _cleanupChannel() {
    _wsSubscription?.cancel();
    _wsSubscription = null;
    _pingTimer?.cancel();
    _pingTimer = null;
    _pongTimeoutTimer?.cancel();
    _pongTimeoutTimer = null;
    _channel?.sink.close();
    _channel = null;
    _connectedAt = null;
    // Explicitly complete streamDone for callers like pause() and pong
    // timeout that bypass the natural onDone path.
    if (_streamDone != null && !_streamDone!.isCompleted) {
      _streamDone!.complete();
    }
  }

  /// Pause the WebSocket connection for lifecycle events (e.g. app
  /// backgrounded).
  ///
  /// Like [disconnect] but preserves subscription state and keeps the
  /// rxdart subjects open so [connect] can re-establish the channel.
  void pause() {
    _wasExplicitlyDisconnected = true;
    _nextRetryAt = null;
    _wakeBackoff();
    _cleanupChannel();
    _retryCount = 0;
    _connectionSubject.add(false);
  }

  /// Disconnect from WebSocket and dispose resources.
  void disconnect() {
    if (_disposed) return;
    _disposed = true;
    _wasExplicitlyDisconnected = true;
    _nextRetryAt = null;
    _wakeBackoff();
    _cleanupChannel();
    _pendingFrames.clear();
    _channelSessionRefs.clear();
    _jobsSubscribed = false;
    _metricsSubscribed = false;
    _plansSubscribed = false;
    _retryCount = 0;
    _connectionSubject.add(false);

    // Close rxdart subjects to prevent memory leaks.
    _messageSubject.close();
    _errorSubject.close();
    _connectionSubject.close();
  }

  /// Queue a frame sent while disconnected, bounded at
  /// [_maxPendingFrames] (oldest dropped). Explicit teardown
  /// ([disconnect]) clears the queue; [pause] preserves it.
  void _queuePendingFrame(Map<String, dynamic> message) {
    if (_disposed) return;
    while (_pendingFrames.length >= _maxPendingFrames) {
      _pendingFrames.removeAt(0);
    }
    _pendingFrames.add(message);
  }

  /// Flush queued frames in order. Only call while connected — each frame
  /// goes through [send], so a frame racing a mid-flush disconnect is
  /// re-queued instead of lost.
  void _flushPendingFrames() {
    if (_pendingFrames.isEmpty) return;
    final frames = List<Map<String, dynamic>>.of(_pendingFrames);
    _pendingFrames.clear();
    for (final frame in frames) {
      send(frame);
    }
  }

  void send(Map<String, dynamic> message) {
    if (!isConnected) {
      // Queue instead of dropping: a subscribe issued while disconnected
      // (or racing a reconnect) must be delivered after reconnect.
      _queuePendingFrame(message);
      return;
    }
    _channel?.sink.add(jsonEncode(message));
  }

  void _startPingTimer() {
    _pingTimer?.cancel();
    _pongTimeoutTimer?.cancel();
    _pingTimer = Timer.periodic(AppConstants.pingInterval, (_) {
      send({'type': 'ping', 'timestamp': DateTime.now().toIso8601String()});
      _pongTimeoutTimer = Timer(const Duration(seconds: 10), () {
        if (isConnected) {
          _connectionSubject.add(false);
          _cleanupChannel();
          // onDone in _openConnection will fire, completing streamDone,
          // which causes _connectWithRetry to reconnect.
        }
      });
    });
  }

  /// Session-scoped chat subscription.
  ///
  /// Returns a stream that emits only chat messages matching the given
  /// [sessionId]. The Flutter client manages the server-side subscription
  /// request internally.
  Stream<Map<String, dynamic>> subscribeToChat(String sessionId) {
    _retainSessionChannel(channelChat, sessionId);

    return _messageSubject.stream.where((m) {
      final type = m['type'] as String?;
      final sid = m['session_id'] as String?;
      return type == WsEventTypes.chatMessage && sid == sessionId;
    });
  }

  /// Unsubscribe from a chat session.
  ///
  /// Drops this caller's chat-channel hold. The wire `unsubscribe` frame is
  /// sent only when NO other logical stream still needs the session filter —
  /// the daemon cannot distinguish channels, so a chat unsubscribe sent while
  /// progress/turn-terminal still hold the session would suppress those too.
  void unsubscribeFromChat(String sessionId) {
    _releaseSessionChannel(channelChat, sessionId);
  }

  /// Subscribe to job queue updates via WebSocket.
  ///
  /// Returns a stream emitting [Map] entries for all job_update messages.
  Stream<Map<String, dynamic>> subscribeToJobs() {
    if (!_jobsSubscribed) {
      _jobsSubscribed = true;
      send({'type': 'subscribe', 'channel': 'jobs'});
    }
    return _messageSubject.stream.where((m) {
      return m['type'] == WsEventTypes.jobUpdate;
    });
  }

  /// Subscribe to metrics updates via WebSocket.
  ///
  /// Returns a stream emitting [Map] entries for all metrics_update messages.
  Stream<Map<String, dynamic>> subscribeToMetrics() {
    if (!_metricsSubscribed) {
      _metricsSubscribed = true;
      send({'type': 'subscribe', 'channel': 'metrics'});
    }
    return _messageSubject.stream.where((m) {
      return m['type'] == WsEventTypes.metricsUpdate;
    });
  }

  /// Subscribe to plan updates via WebSocket.
  ///
  /// Returns a stream emitting [Map] entries for all plan_update messages.
  Stream<Map<String, dynamic>> subscribeToPlans() {
    if (!_plansSubscribed) {
      _plansSubscribed = true;
      send({'type': 'subscribe', 'channel': 'plans'});
    }
    return _messageSubject.stream.where((m) {
      return m['type'] == WsEventTypes.planUpdate;
    });
  }

  /// Session-scoped agent progress subscription.
  ///
  /// Returns a stream that emits only [Map] entries matching the given
  /// [sessionId] and having type `agent_progress`.  The caller is
  /// responsible for managing the server-side subscription (typically
  /// by sending a `subscribe` message with `channel: 'progress'`).
  ///
  /// Raw `agent.progress` bus frames — including the ACP-harness updates
  /// (internal/agent/acp_executor.go publishACPUpdate, stage=acp) — are
  /// classified `agent_progress` by the daemon itself since the 2026-10-24
  /// legacy-table fix (transformBusEventToWS gained an exact
  /// `agent.progress -> agent_progress` case), so they flow through the
  /// primary type check above. The earlier workaround here passed them
  /// through on `type == 'event' && source_topic == 'agent.progress'`
  /// because the legacy table had no agent.progress case; it is retired.
  /// Back-compat note: against an OLDER daemon (built before the
  /// 2026-10-24 classification fix) raw progress frames still arrive as
  /// the generic `event` type and are silently filtered out — the
  /// session loses only the live progress line/turn-liveness refresh, and
  /// the turn still completes via the `turn.terminal` agent_progress frame
  /// (older daemons already classify `turn.*` correctly).
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) {
    _retainSessionChannel(channelProgress, sessionId);

    return _messageSubject.stream.where((m) {
      final type = m['type'] as String?;
      if (type != WsEventTypes.agentProgress) return false;
      // Dual-ID invariant: raw agent.progress payloads carry only
      // conversation_id (the loop publishes progress before a session_id is
      // normalized), so accept either identifier — mirrors the daemon's
      // session_id->conversation_id WS filter fallback.
      final sid = m['session_id'] as String?;
      final cid = m['conversation_id'] as String?;
      if (sid == sessionId || cid == sessionId) return true;
      // Session-less mid-turn task events (bughunt wave2, finding 1):
      // task.error and the review_completed pair are published WITHOUT a
      // session_id/conversation_id (tactical.go / review_manager.go), so
      // the daemon broadcasts them to every connection (empty-session
      // bypass) and the session match above can never hit. Let them reach
      // ChatNotifier._handleTaskEventFrame, whose own scoping treats a
      // missing session key as best-effort legacy — the TUI renders these
      // globally too, so this keeps parity. Any OTHER session-less frame
      // still drops here.
      if (sid == null && cid == null) {
        final topic = m['source_topic'] as String?;
        return topic == 'task.error' ||
            topic == 'task.review_completed' ||
            topic == 'step.review_completed';
      }
      return false;
    });
  }

  /// Subscribe to ACP human-relay permission frames
  /// (acp-human-permission-relay leaf 05, Contract E).
  ///
  /// The daemon classifies `acp.permission.requested` /
  /// `acp.permission.resolved` bus frames as `agent_progress`
  /// (internal/bus ACPPermissionEvent.WSClass) and tags them with
  /// `source_topic`. Permission frames are RELAY-global, not per-chat-session:
  /// a frame whose payload carries a session_id is delivered by the hub only
  /// to connections that granted that session; a frame without one broadcasts
  /// to every connection (handleWSEvent bypass). So this stream filters
  /// globally by `source_topic` and takes NO (channel, session) hold — the
  /// surfaces (status bar badge, permission dialog) live outside any one
  /// session's subscription lifecycle.
  Stream<Map<String, dynamic>> subscribeToAcpPermissions() {
    return _messageSubject.stream.where((m) {
      if (m['type'] != WsEventTypes.agentProgress) return false;
      final topic = m['source_topic'] as String?;
      return topic == 'acp.permission.requested' ||
          topic == 'acp.permission.resolved';
    });
  }

  /// Subscribe to execution-result events (issue #160).
  ///
  /// Execution-result frames ride the `agent_progress` classification and
  /// carry NO session_id of their own when the bus message was session-less
  /// (bot/employee rounds are not tied to the caller's session), so this
  /// stream filters GLOBALLY by `source_topic`, takes no (channel, session)
  /// hold, and delivers to the panel that lives outside any chat session's
  /// lifecycle. A frame WITH a session_id is still relayed by the hub to
  /// connections that granted it; either shape lands here.
  Stream<Map<String, dynamic>> subscribeToExecutionResults() {
    return _messageSubject.stream.where((m) {
      if (m['type'] != WsEventTypes.agentProgress) return false;
      return isExecutionResultPayload(m);
    });
  }

  /// Unsubscribe from agent progress updates for a session.
  ///
  /// Drops ONE progress-channel hold. The wire frame is deferred while the
  /// chat channel or a second progress stream still holds the session filter.
  void unsubscribeFromAgentProgress(String sessionId) {
    _releaseSessionChannel(channelProgress, sessionId);
  }

  /// Subscribe to session title updates via WebSocket.
  ///
  /// Returns a stream emitting [Map] entries for all session.title_updated messages.
  /// The Flutter client does not need to send a subscribe message to the server
  /// for title updates - it's a broadcast event that all clients receive.
  Stream<Map<String, dynamic>> subscribeToSessionTitles() {
    return _messageSubject.stream.where((m) {
      return m['type'] == 'session.title_updated' ||
          m['topic'] == 'session.title_updated';
    });
  }

  /// Subscribe to turn terminal events for a session (async-turn-migration
  /// leaf 05, Task 2).
  ///
  /// The daemon relays each chat turn's final outcome on the `turn.terminal`
  /// bus topic; the WS classifier labels those frames `agent_progress`
  /// (internal/comm/http/server.go transformBusEventToWS: `turn.*` prefix).
  /// A terminal frame is identified by payload shape — it carries BOTH
  /// `turn_id` AND `handler_case`; ordinary progress events carry neither.
  ///
  /// The session filter mirrors [subscribeToAgentProgress]: server-side
  //  `subscribe` with `channel: 'progress'` is shared, so the client-side
  //  `where` here re-checks `session_id` exactly like the existing filter
  //  (falling back to `conversation_id` like the daemon's own
  //  session→conversation correlation, which never reaches the client —
  //  the client keys turns by session).
  Stream<Map<String, dynamic>> subscribeToTurnTerminal(String sessionId) {
    // turn.terminal rides the progress channel, so this is a SECOND hold on
    // the same (channel, session) pair that subscribeToAgentProgress takes —
    // which is exactly why the pair is refcounted: dropping one stream must
    // not tear down the session filter the other still needs.
    _retainSessionChannel(channelProgress, sessionId);

    return _messageSubject.stream.where((m) {
      final type = m['type'] as String?;
      if (type != WsEventTypes.agentProgress) return false;
      // Dual-ID invariant (AGENTS.md): turn-terminal frames may carry only
      // conversation_id — TurnTerminalEvent.SessionID is omitempty and the
      // GUI's own chat.submit body sends conversation_id, never session_id.
      // Fall back like the daemon's WS filter does; a strict session_id
      // match drops the GUI's own replies and the turn false-stalls.
      final sid = m['session_id'] as String?;
      final cid = m['conversation_id'] as String?;
      if (sid != sessionId && cid != sessionId) return false;
      return isTurnTerminalPayload(m);
    });
  }

  /// Unsubscribe from turn terminal updates for a session.
  ///
  /// Drops the turn-terminal stream's own hold (see
  /// [subscribeToTurnTerminal]); the session filter survives while the
  /// progress or chat stream still holds it.
  void unsubscribeFromTurnTerminal(String sessionId) {
    _releaseSessionChannel(channelProgress, sessionId);
  }

  /// Record one more holder of the ([channel], [sessionId]) filter and arm it
  /// on the daemon when connected.
  ///
  /// Refcounted per (channel, session) pair because the daemon's session
  /// filter is channel-blind: it can only be armed or disarmed for a whole
  /// session, never for one channel of it (see the note on
  /// [_channelSessionRefs]).
  void _retainSessionChannel(String channel, String sessionId) {
    // Track the hold even if not connected yet; it is flushed once the
    // connection is established (see _flushPendingSubscriptions).
    final channels = _channelSessionRefs.putIfAbsent(
      sessionId,
      () => <String, int>{},
    );
    channels[channel] = (channels[channel] ?? 0) + 1;
    if (isConnected) {
      send({'type': 'subscribe', 'channel': channel, 'session_id': sessionId});
    }
  }

  /// Drop one holder of the ([channel], [sessionId]) filter.
  ///
  /// The wire `unsubscribe` frame is emitted once the LAST holder of THAT
  /// channel goes away — the daemon scopes an opt-out to one channel, so
  /// releasing `chat` must not silence the `progress` stream that still holds
  /// the same session. Releasing a session's final hold overall is reported in
  /// [hasSessionChannelHolds] for tests and diagnostics.
  void _releaseSessionChannel(String channel, String sessionId) {
    final channels = _channelSessionRefs[sessionId];
    if (channels == null) return;
    final remaining = (channels[channel] ?? 0) - 1;
    if (remaining > 0) {
      channels[channel] = remaining;
      return;
    }
    channels.remove(channel);
    if (channels.isEmpty) _channelSessionRefs.remove(sessionId);
    if (isConnected) {
      send({
        'type': 'unsubscribe',
        'channel': channel,
        'session_id': sessionId,
      });
    }
  }

  /// Typed turn-terminal stream (leaf 05 interface contract): same source
  /// as [subscribeToTurnTerminal] with each frame parsed into a
  /// [TurnTerminalEvent].
  Stream<TurnTerminalEvent> turnTerminalStream(String sessionId) =>
      subscribeToTurnTerminal(sessionId).map(TurnTerminalEvent.fromParse);

  /// Typed stream of `chat_message` frames for a session, parsed by the
  /// generated [ChatMessageEvent] model (issue #48 Tier 3).
  Stream<ChatMessageEvent> chatMessageEventStream(String sessionId) =>
      subscribeToChat(sessionId).map(ChatMessageEvent.fromParse);

  /// Dispose all resources
  void dispose() {
    disconnect();
  }

  /// Create an HttpClient with certificate pinning for the daemon's
  /// self-signed TLS cert.
  io.HttpClient _createHttpClient() {
    final client = io.HttpClient();
    client.badCertificateCallback =
        (io.X509Certificate cert, String host, int port) =>
            DaemonCertPinner.validateCert(cert, host);
    return client;
  }

  /// Ask the daemon why the WebSocket upgrade failed.
  ///
  /// Re-issues an authenticated REST request with the same host/port/key and
  /// TLS pinning the WebSocket path uses, then maps the outcome to a
  /// user-facing diagnosis:
  ///   401 -> missing API key, 418 -> daemon rejected the key,
  ///   socket error -> nothing listening / transport.http disabled,
  ///   handshake error -> certificate pin mismatch.
  /// Returns null when the probe cannot tell (REST disabled, other status).
  ///
  /// F22: on Flutter Web this MUST return null early — the dart:io
  /// HttpClient below does not exist on the web platform. Constructing it
  /// here threw synchronously inside the reconnect loop's catch block,
  /// escaping the retry (the thrown error aborted _connectWithRetry before
  /// its backoff/`await Future.delayed` could run), so a failed web connect
  /// never retried.
  Future<String?> _diagnoseConnectFailure(int retryCount) async {
    if (kIsWeb) return null;

    // The reconnect loop backs off to 30 s and the diagnosis is identical each
    // time, so probe the first few attempts and then only occasionally.
    if (retryCount > 3 && retryCount % 5 != 0) return _lastConnectError;

    final client = _createHttpClient();
    try {
      final request = await client
          .getUrl(Uri.parse('https://$_host:$_port/api/v1/config/client'))
          .timeout(AppConstants.connectionTimeout);
      if (_apiKey != null && _apiKey!.isNotEmpty) {
        request.headers.set(
          io.HttpHeaders.authorizationHeader,
          'Bearer ${_apiKey!}',
        );
      }
      final response = await request.close().timeout(
        AppConstants.connectionTimeout,
      );
      final status = response.statusCode;
      await response.drain<void>();
      switch (status) {
        case 401:
          return 'auth: no API key configured - add one in settings';
        case 418:
          return 'auth: daemon rejected this API key (HTTP 418) - it does not '
              'match ~/.meept/dev_key; rebuild with `make build-gui` or paste '
              'the key in settings';
        case 404:
          return 'http: REST API disabled - set transport.http.rest=true in '
              '~/.meept/meept.json5';
      }
      return null;
    } on io.HandshakeException {
      return 'tls: certificate rejected (does not match ~/.meept/tls/cert.pem)';
    } on io.SocketException catch (e) {
      return 'net: no daemon listening at $_host:$_port '
          '(${e.osError?.message ?? e.message}) - check '
          'transport.http.enabled in ~/.meept/meept.json5';
    } catch (_) {
      return null;
    } finally {
      client.close(force: true);
    }
  }

  /// Short status-line tag for a [lastConnectError] message.
  static String _tagOfFailure(String message) {
    if (message.startsWith('auth')) {
      return message.contains('418') ? 'auth 418' : 'auth 401';
    }
    if (message.startsWith('net')) return 'no daemon';
    if (message.startsWith('tls')) return 'tls cert';
    if (message.startsWith('http')) return 'no REST';
    return 'error';
  }
}

/// Extension to add a value to a [Subject] only when it has not been
/// closed, avoiding the need for isClosed guards at every call site.
extension _SafeAdd<T> on Subject<T> {
  void addSafe(T value) {
    if (!isClosed) add(value);
  }
}
