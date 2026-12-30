// Shared parsing of the daemon's HTTP error bodies.
//
// Two consumers read the same bodies and must never disagree about what the
// daemon said:
//
//   * [SdkApiClient] (services/sdk_client.dart) turns a failed response into
//     the user-facing message + the typed failure kind;
//   * [RetryInterceptor] (services/retry_interceptor.dart) decides whether a
//     status is worth retrying at all.
//
// Error body shapes the daemon actually emits:
//   {"error": "calendar service not available"}   legacy/plain string
//   {"error": {"code": ..., "message": ...}}      RPC error envelope
//   {"message": "..."}                            flat message
//   {"error": {"code": ...}}                      map envelope, no message
//
// Everything here is type-tested, never cast: a route that answers
// `{"error": 42}` (or a nested map with no message) must yield null rather
// than throw out of an error handler and replace the real failure with a
// _TypeError.
import 'dart:convert';

/// Extracts the human message from one error-envelope field.
///
/// A plain non-empty String passes through (legacy shape), the RPC map
/// envelope `{code, message}` yields its `message`, anything else is null.
String? errorEnvelopeMessage(Object? error) {
  if (error is String && error.isNotEmpty) return error;
  if (error is Map) {
    final nested = error['message'];
    if (nested is String && nested.isNotEmpty) return nested;
  }
  return null;
}

/// The message a response body carries, whichever envelope it uses.
///
/// `message` wins over `error` (the flat shape is the newer one). A raw
/// String body (non-JSON content type) is used verbatim when it is short
/// enough to be a message rather than a document; a JSON-shaped String is
/// decoded so a string-bodied envelope is judged by its message.
String? errorBodyMessage(Object? body) {
  if (body is Map) {
    return errorEnvelopeMessage(body['message']) ??
        errorEnvelopeMessage(body['error']);
  }
  if (body is String) {
    final text = body.trim();
    if (text.isEmpty) return null;
    if (text.startsWith('{') || text.startsWith('[')) {
      try {
        return errorBodyMessage(jsonDecode(text));
      } catch (_) {
        return null;
      }
    }
    return text.length <= 300 ? text : null;
  }
  return null;
}

/// Text the daemon writes when a feature service was never initialised
/// because its config gate is off - e.g.
/// `{"error": "calendar service not available"}` with HTTP 503, emitted by
/// every `handleCalendar*` route whenever the daemon booted with
/// `calendar.enabled = false` (internal/comm/http/api_handlers.go).
///
/// A 503 carrying this text is PERMANENT: nothing is busy, and retrying will
/// never help until the daemon is reconfigured and restarted. A transient
/// 503 producer must therefore not use this wording.
final RegExp _serviceUnavailablePattern = RegExp(
  r'\bservice not available\b',
  caseSensitive: false,
);

/// True when [message] is the daemon's "feature is switched off" text.
bool isServiceUnavailableMessage(String? message) =>
    message != null && _serviceUnavailablePattern.hasMatch(message);

/// True when a 503 [body] reports a feature service that is switched off.
///
/// Distinguished from a transient busy 503 on purpose: the caller that maps
/// this to user-facing text must say what the server said (or render a
/// not-configured state) instead of "daemon is busy -- try again in a
/// moment", and the retry interceptor must not burn its budget on it.
bool isServiceUnavailableBody(int? statusCode, Object? body) =>
    statusCode == 503 && isServiceUnavailableMessage(errorBodyMessage(body));
