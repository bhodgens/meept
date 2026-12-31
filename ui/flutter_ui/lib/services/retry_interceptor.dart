// Transparent absorption of daemon "busy" responses (429 / 502 / 503 / 504).
//
// Owner contract (2026-12-29): a 429 from the daemon is a short in-UI delay
// that resolves itself - it must NEVER surface as a user-facing error toast
// ("Rate limited (HTTP 429) -- slow down"). The same holds for the transient
// gateway/overload family 502/503/504.
//
// One 503 is NOT transient: a feature whose config gate is off (e.g.
// `calendar.enabled = false`) answers `{"error": "<feature> service not
// available"}` on every request, forever. Retrying it burns three backoffs
// and returns the same permanent answer, so this interceptor refuses to retry
// it (see `isServiceUnavailableBody` in api_error_envelope.dart) and the
// client surfaces the server text as `SdkApiFailureKind.serviceUnavailable`.
//
// Two pieces live here:
//
//  * [RetryInterceptor] - a dio [Interceptor] that retries the failed request
//    in place (up to [RetryInterceptor.maxRetries]) and, when a retry finally
//    succeeds, resolves the caller's future with the normal response. The
//    caller sees no exception at all.
//
//  * [ReconnectState] - a tiny [ChangeNotifier] the interceptor bumps while a
//    retry chain is in flight, so the connection indicator can show a subtle
//    "reconnecting" chip that auto-clears. It counts *chains*, not attempts:
//    one begin on the first retry of a chain, one end when that chain finally
//    succeeds or gives up.
//
// Backoff precedence (highest first):
//   1. `retry_after_ms` in the response JSON body (daemon hint),
//   2. the `Retry-After` response header, in seconds,
//   3. jittered exponential backoff: 200 ms x2 per attempt, +-20% jitter,
//      capped at [RetryInterceptor.maxDelay].
// Hints are clamped to [RetryInterceptor.maxDelay] so a hostile hint can
// never hold the UI for longer than the backoff cap.
import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';

import 'api_error_envelope.dart';

/// Observable state of the daemon retry ("reconnecting") machinery.
///
/// `isReconnecting` is true from the moment a retry chain starts until it
/// ends - either because a retry succeeded or because the chain exhausted its
/// attempts. It is safe to read from a widget via `ListenableBuilder`.
class ReconnectState extends ChangeNotifier {
  int _inFlight = 0;
  bool _disposed = false;

  /// Number of retry chains currently waiting on the daemon.
  int get inFlightRetries => _inFlight;

  /// True while at least one request is being retried in the background.
  bool get isReconnecting => _inFlight > 0;

  /// Called by the interceptor when a retry chain starts.
  void beginRetry() {
    if (_disposed) return;
    _inFlight++;
    notifyListeners();
  }

  /// Called when a retry chain ends (success, give-up, or a non-retryable
  /// error on the retried request).
  void endRetry() {
    if (_disposed || _inFlight == 0) return;
    _inFlight--;
    notifyListeners();
  }

  /// Drop every in-flight count - e.g. on client disposal.
  void reset() {
    if (_disposed || _inFlight == 0) return;
    _inFlight = 0;
    notifyListeners();
  }

  @override
  void dispose() {
    _disposed = true;
    super.dispose();
  }
}

/// Injection seam for the retry wait so tests can record (or fake) the delay
/// instead of sleeping for real.
typedef RetrySleep = Future<void> Function(Duration duration);

/// Retries [Dio] requests that the daemon answered with a transient "busy"
/// status, so callers never see a rate-limit error for a recoverable delay.
class RetryInterceptor extends Interceptor {
  RetryInterceptor({
    required Dio dio,
    this.maxRetries = 3,
    this.retryStatusCodes = const <int>{429, 502, 503, 504},
    this.baseDelay = const Duration(milliseconds: 200),
    this.maxDelay = const Duration(seconds: 2),
    this.jitterRatio = 0.2,
    ReconnectState? reconnectState,
    RetrySleep? sleep,
    Random? random,
  }) : _dio = dio,
       _reconnect = reconnectState,
       _sleep = sleep,
       _random = random ?? Random();

  /// Attempt counter carried on [RequestOptions.extra] across retries.
  static const String attemptKey = 'meept_retry_attempt';

  /// Marks a request as being inside a retry chain on [RequestOptions.extra].
  static const String activeKey = 'meept_retry_active';

  /// Hard cap on retries per request (so one request makes at most
  /// `maxRetries + 1` transport calls).
  final int maxRetries;

  /// Statuses that mean "daemon is busy, try again shortly".
  final Set<int> retryStatusCodes;

  /// HTTP methods safe to replay. A mutating request (POST/PATCH) whose
  /// response was lost behind a 502/504 may already have been applied by the
  /// daemon, so replaying it can duplicate the mutation; those are never
  /// retried. GET/HEAD/OPTIONS/PUT/DELETE are idempotent by contract.
  static const Set<String> idempotentMethods = {
    'GET',
    'HEAD',
    'OPTIONS',
    'PUT',
    'DELETE',
  };

  /// Backoff base: `baseDelay * 2^attempt`.
  final Duration baseDelay;

  /// Cap for both the backoff and any server hint.
  final Duration maxDelay;

  /// Fractional jitter applied to the backoff (+-this much).
  final double jitterRatio;

  final Dio _dio;
  final ReconnectState? _reconnect;
  final RetrySleep? _sleep;
  final Random _random;

  @override
  Future<void> onResponse(
    Response<dynamic> response,
    ResponseInterceptorHandler handler,
  ) async {
    _endChainIfActive(response.requestOptions);
    handler.next(response);
  }

  @override
  Future<void> onError(
    DioException err,
    ErrorInterceptorHandler handler,
  ) async {
    final options = err.requestOptions;
    final attempt = _attemptOf(options);
    final status = err.response?.statusCode;

    final retryable =
        err.type == DioExceptionType.badResponse &&
        status != null &&
        retryStatusCodes.contains(status) &&
        idempotentMethods.contains(options.method.toUpperCase()) &&
        !CancelToken.isCancel(err) &&
        // A 503 that says a feature service is switched off is permanent
        // (the daemon booted with that feature's config gate false). Retrying
        // it just holds the caller for three backoffs to return the same
        // answer, so it fails straight through as a typed service-unavailable.
        !isServiceUnavailableBody(status, err.response?.data) &&
        // Multipart bodies are one-shot streams: a retry would throw while
        // re-finalizing them, which is worse than surfacing the status.
        options.data is! FormData;

    if (!retryable || attempt >= maxRetries) {
      // Chain over: a retried request that failed for another reason, or an
      // exhausted chain, still has to clear the reconnecting indicator.
      _endChainIfActive(options);
      handler.next(err);
      return;
    }

    final delay = _delayFor(err.response, attempt);
    _beginChainIfNeeded(options);
    options.extra[attemptKey] = attempt + 1;

    final sleep = _sleep;
    if (sleep != null) {
      await sleep(delay);
    } else {
      await Future<void>.delayed(delay);
    }

    try {
      // `fetch` re-enters the interceptor chain, so the nested retries are
      // driven by this same interceptor with the incremented attempt count.
      final response = await _dio.fetch<dynamic>(options);
      // The nested chain already cleared the indicator on success.
      handler.resolve(response);
    } on DioException catch (e) {
      handler.next(e);
    } catch (e) {
      handler.next(err);
    }
  }

  // ---------------------------------------------------------------- helpers

  int _attemptOf(RequestOptions options) {
    final raw = options.extra[attemptKey];
    return raw is int ? raw : 0;
  }

  void _beginChainIfNeeded(RequestOptions options) {
    if (options.extra[activeKey] == true) return;
    options.extra[activeKey] = true;
    _reconnect?.beginRetry();
  }

  void _endChainIfActive(RequestOptions options) {
    if (options.extra[activeKey] != true) return;
    options.extra[activeKey] = false;
    _reconnect?.endRetry();
  }

  /// Wait before retry number `attempt` (0-based).
  Duration _delayFor(Response<dynamic>? response, int attempt) {
    final hintedMs = _retryAfterMs(response);
    if (hintedMs != null) return _clampHint(hintedMs);
    final hintedSeconds = _retryAfterHeaderSeconds(response);
    if (hintedSeconds != null) return _clampHint(hintedSeconds * 1000);
    return _backoff(attempt);
  }

  Duration _clampHint(int milliseconds) {
    final ms = milliseconds < 0 ? 0 : milliseconds;
    return Duration(milliseconds: min(ms, maxDelay.inMilliseconds));
  }

  /// Daemon hint: `retry_after_ms` in the JSON body.
  int? _retryAfterMs(Response<dynamic>? response) {
    Object? raw = response?.data;
    if (raw is String && raw.isNotEmpty) {
      try {
        raw = jsonDecode(raw);
      } catch (_) {
        return null;
      }
    }
    if (raw is Map) raw = raw['retry_after_ms'];
    if (raw is num) return raw.round();
    if (raw is String) return int.tryParse(raw.trim());
    return null;
  }

  /// HTTP hint: `Retry-After` in seconds. HTTP-date forms are ignored (they
  /// need the server clock to interpret; the backoff then applies).
  int? _retryAfterHeaderSeconds(Response<dynamic>? response) {
    final raw = response?.headers.value('retry-after');
    if (raw == null) return null;
    return int.tryParse(raw.trim());
  }

  /// Jittered exponential backoff: `baseDelay * 2^attempt * (1 +- jitter)`.
  Duration _backoff(int attempt) {
    final exponential = baseDelay.inMilliseconds * pow(2, attempt).toDouble();
    final capped = min<double>(exponential, maxDelay.inMilliseconds.toDouble());
    final spread = capped * jitterRatio;
    final jittered = capped + (_random.nextDouble() * 2 - 1) * spread;
    final ms = jittered.round().clamp(0, maxDelay.inMilliseconds);
    return Duration(milliseconds: ms);
  }
}
