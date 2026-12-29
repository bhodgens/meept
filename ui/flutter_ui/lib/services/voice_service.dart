// voice_service.dart - typed voice.local.* client for the Flutter GUI
// (voice-local-leg leaf 13b).
//
// Transport contract (reuse, do not rebuild): the daemon enables
// POST /api/v1/bus/call when its RPC server exists
// (internal/daemon/daemon.go, http.WithRPCCall(rpcServer.CallMethod));
// the route dispatches ANY registered RPC method
// (internal/comm/http/api_handlers.go handleBusCall). The GUI sends
//
//   {"method": "voice.local.open", "params": {...}}
//
// and gets back {"result": {...}} on success. Errors surface as an HTTP
// status plus {"error": "<message>"}; the message string is passed
// through VERBATIM (no GUI-side re-mapping) so the daemon's named
// refusal envelopes (e.g. "voice: local leg is disabled" for
// voice.local.enabled=false) reach the user unchanged.
//
// RPC shapes (internal/rpc/voice_local.go, CL8 verbatim):
//   voice.local.open   {employee_id, label} -> {call_id, in_path, out_path, session_id}
//   voice.local.end    {call_id}            -> {ok}
//   voice.local.status {}                   -> {calls: [{call_id, employee_id,
//                                              target_name, target_display,
//                                              since_rfc3339, leg}]}
//     (contact-display leaf 02: display pair; old servers still send the
//     raw `target` — the decode below stays tolerant of both.)
//   voice.local.events  {call_id, cursor?, limit?}
//                       -> {call_id, events: [{seq, kind, at, text?, words?,
//                          ms?, reason?}], cursor, truncated?, has_more?,
//                          found}
//     (bughunt C-12 GUI/TUI parity: the CLI prints this feed live; the GUI
//     polls it on the same cadence through VoiceEventsSubscription.)
import 'dart:async';
import 'dart:convert';
import 'dart:math';

import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart' show debugPrint;

import '../core/constants.dart';
import '../core/poll_guard.dart';
import 'storage_service.dart';

/// One live voice call row from voice.local.status (CL8 shape,
/// contact-display leaf 02/03: name + display pair; `target` is the
/// deprecated raw string an OLD server still sends — nullable, and
/// NEVER used for routing, only as the legacy render fallback).
class VoiceSessionRow {
  final String callId;
  final String employeeId;

  /// Boundary-resolved contact name (leaf 02). Absent on old servers.
  final String? targetName;

  /// Operator-safe display form (name + last-4, or "local:<label>"
  /// verbatim on local legs). Absent on old servers.
  final String? targetDisplay;

  /// Deprecated raw target; non-empty only from an old server or a
  /// local-leg label.
  final String target;
  final String sinceRfc3339;

  /// "phone" or "local" - status lists BOTH legs.
  final String leg;

  const VoiceSessionRow({
    required this.callId,
    required this.employeeId,
    this.targetName,
    this.targetDisplay,
    required this.target,
    required this.sinceRfc3339,
    required this.leg,
  });

  /// The render string for this row (contact-display leaf 03, master
  /// O1): display form first, then the name, then the legacy raw
  /// target, else 'unknown'. Pure field preference — no client-side
  /// resolution or number formatting.
  String get displayTarget {
    final display = targetDisplay;
    if (display != null && display.isNotEmpty) return display;
    final name = targetName;
    if (name != null && name.isNotEmpty) return name;
    if (target.isNotEmpty) return target;
    return 'unknown';
  }

  factory VoiceSessionRow.fromJson(Map<String, dynamic> json) {
    return VoiceSessionRow(
      callId: json['call_id'] as String? ?? '',
      employeeId: json['employee_id'] as String? ?? '',
      targetName: json['target_name'] as String?,
      targetDisplay: json['target_display'] as String?,
      // Tolerant decode: old servers still send `target`; the contact-
      // display daemon omits it entirely.
      target: json['target'] as String? ?? '',
      sinceRfc3339: json['since_rfc3339'] as String? ?? '',
      leg: json['leg'] as String? ?? '',
    );
  }
}

/// The voice.local.open result (CL8 verbatim).
///
/// [inPath]/[outPath] are the audio-pair unix socket files under
/// $MEEPT_HOME/voice/sock the DAEMON-side clients dial. A browser cannot
/// dial unix sockets, so the GUI keeps them informational only (see
/// docs/workflows/voice.md GUI section).
class VoiceLocalOpenResult {
  final String callId;
  final String inPath;
  final String outPath;
  final String sessionId;

  const VoiceLocalOpenResult({
    required this.callId,
    required this.inPath,
    required this.outPath,
    required this.sessionId,
  });

  factory VoiceLocalOpenResult.fromJson(Map<String, dynamic> json) {
    return VoiceLocalOpenResult(
      callId: json['call_id'] as String? ?? '',
      inPath: json['in_path'] as String? ?? '',
      outPath: json['out_path'] as String? ?? '',
      sessionId: json['session_id'] as String? ?? '',
    );
  }
}

/// One per-call telemetry event row from voice.local.events (CL8
/// verbatim; bughunt C-12). [kind] is one of heard, prompt_dispatch,
/// prompt_held, prompt_released, prompt_dropped, turn_final, barge_in,
/// call_ended (a future daemon kind renders as its raw string).
/// [at] is RFC3339Nano on the daemon clock. [text] is an always-truncated
/// preview; [words]/[ms]/[reason] are kind-dependent and 0/"" when
/// omitted on the wire.
class VoiceCallEvent {
  final int seq;
  final String kind;
  final String at;
  final String text;
  final int words;
  final int ms;
  final String reason;
  // Additive speaker/voice attribution (said rows: clip | qwen3 |
  // qwen3/<voice_id>). Old daemons omit the key; '' keeps the plain
  // "said:" render (mirrors voiceEventRow.source in cmd/meept/voice.go).
  final String source;

  const VoiceCallEvent({
    required this.seq,
    required this.kind,
    required this.at,
    this.text = '',
    this.words = 0,
    this.ms = 0,
    this.reason = '',
    this.source = '',
  });

  factory VoiceCallEvent.fromJson(Map<String, dynamic> json) {
    return VoiceCallEvent(
      seq: (json['seq'] as num?)?.toInt() ?? 0,
      kind: json['kind'] as String? ?? '',
      at: json['at'] as String? ?? '',
      text: json['text'] as String? ?? '',
      words: (json['words'] as num?)?.toInt() ?? 0,
      ms: (json['ms'] as num?)?.toInt() ?? 0,
      reason: json['reason'] as String? ?? '',
      source: json['source'] as String? ?? '',
    );
  }
}

/// The voice.local.events result (CL8 verbatim; bughunt C-12).
///
/// Cursor semantics (internal/rpc/voice_local.go): the daemon returns the
/// highest seq in [events], ECHOING the request cursor when nothing new
/// was returned, so a poller advances BY ASSIGNMENT
/// (`cursor = result.cursor`) and is correct in both directions.
/// [truncated] reports genuine ring eviction (rows between the request
/// cursor and the retained window were overwritten) — the poller notes
/// the gap instead of failing. [hasMore] reports a limit-capped backlog;
/// [found] is false when the call is unknown/evicted or its ring does
/// not exist yet (rings are created lazily by the first append).
class VoiceLocalEventsResult {
  final String callId;
  final List<VoiceCallEvent> events;

  /// Highest seq returned; echoes the request cursor when the batch was
  /// empty (`internal/rpc/voice_local.go` seeds it from the request), so
  /// a poller advances monotonically — never backwards. An old daemon
  /// that omits the key parses as 0, which the poller ignores rather
  /// than treating as "rewind to the beginning".
  final int cursor;
  final bool truncated;
  final bool hasMore;
  final bool found;

  const VoiceLocalEventsResult({
    required this.callId,
    required this.events,
    required this.cursor,
    this.truncated = false,
    this.hasMore = false,
    this.found = false,
  });

  factory VoiceLocalEventsResult.fromJson(Map<String, dynamic> json) {
    final rawEvents = json['events'];
    return VoiceLocalEventsResult(
      callId: json['call_id'] as String? ?? '',
      events: (rawEvents is List ? rawEvents : const <dynamic>[])
          .whereType<Map>()
          .map((e) => VoiceCallEvent.fromJson(Map<String, dynamic>.from(e)))
          .toList(growable: false),
      cursor: (json['cursor'] as num?)?.toInt() ?? 0,
      truncated: json['truncated'] == true,
      hasMore: json['has_more'] == true,
      found: json['found'] == true,
    );
  }
}

/// Error thrown by [VoiceService] when the daemon refuses a call.
///
/// [message] is the daemon's error-envelope string VERBATIM - the GUI
/// never re-maps or rewords it (leaf 13b contract).
class VoiceServiceException implements Exception {
  final String message;
  final int statusCode;

  const VoiceServiceException({
    required this.message,
    required this.statusCode,
  });

  @override
  String toString() => message;
}

/// The voice.local.* surface [VoiceService] implements. The seam the
/// voice page's notifier and widget tests depend on (leaf 13b T2: widget
/// tests run against a fake of this contract, never the network).
abstract class VoiceServiceContract {
  /// voice.local.open - open a local call for [employeeId].
  Future<VoiceLocalOpenResult> open(String employeeId, String label);

  /// voice.local.end - end one call. Double end is idempotent (ok=true).
  Future<bool> end(String callId);

  /// voice.local.status - live calls across BOTH legs.
  Future<List<VoiceSessionRow>> status();

  /// voice.local.events - one telemetry ring read for [callId] since
  /// [cursor] (bughunt C-12). [limit] is optional (the daemon defaults
  /// it). The result cursor advances BY ASSIGNMENT (daemon echo
  /// semantics); [found] is false for an unknown/evicted call or a
  /// ring that no event has created yet.
  ///
  /// [cursor] is the SAME wire field the TUI sends
  /// (`internal/tui/models/voice.go` PollHaruEvents: `"cursor": cursor`
  /// against `internal/rpc/voice_local.go`'s `Cursor uint64 \`json:"cursor"\``
  /// handler arg). It rides the params only when non-null and non-zero:
  /// the daemon's zero value IS "from the beginning", so a first poll
  /// stays byte-identical to the pre-cursor client (finding D-2) and no
  /// caller has to know that convention.
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  });

  /// The raw main-config JSON5 text (GET /api/v1/config/main), the
  /// display input for the opening status line (leaf 10 parity).
  /// Widget tests fake this seam; the network path never runs in tests.
  Future<String> mainConfigRaw();
}

/// Poll cadence for the per-call telemetry feed (bughunt C-12, retuned by
/// rl-polls): formerly the CLI's voiceEventPollInterval (500 ms).
///
/// 500 ms per live call was 120 requests/min from the GUI alone, and the
/// GUI's own polling is what exhausted the daemon's request budget. There
/// is NO WebSocket topic carrying this feed, so the poll cannot be
/// replaced by a push yet (rl-polls evidence: the ring's rows are
/// {seq, kind, at, text, words, ms, reason, source}; the only voice bus
/// topics are voice.call.progress ({call_id, employee_id, kind,
/// at} only) and voice.call.ended, and internal/comm/http/server.go's
/// relay subscription list has no `voice.*` pattern at all, so neither
/// ever reaches a WS client). The cadence is therefore 1000 ms, armed
/// ONLY while the voice page is visible, and a tick that lands while the
/// previous read is unresolved is dropped (see [VoiceEventsSubscription]
/// and lib/core/poll_guard.dart).
const Duration voiceEventsPollInterval = Duration(milliseconds: 1000);

/// One voice.local.events round-trip is bounded like the CLI's poller
/// (C-11): a wedged daemon connection cannot hold a tick past this
/// window; the tick is abandoned and retried on the next cycle.
const Duration voiceEventsCallTimeout = Duration(seconds: 5);

/// Typed client for the voice.local.* RPC plane over the bus/call bridge.
///
/// Auth/header handling matches the chat_provider/SdkApiClient pattern:
/// Bearer API key, JSON content type, HTTPS-only base URL built from
/// storage-backed host/port (see [fromDefaults]).
class VoiceService implements VoiceServiceContract {
  final Dio _dio;

  VoiceService({Dio? dio, String? host, int? port, String? apiKey})
    : _dio =
          dio ??
          Dio(
            BaseOptions(
              baseUrl:
                  'https://${host ?? AppConstants.defaultApiHost}:'
                  '${port ?? AppConstants.defaultApiPort}',
              connectTimeout: AppConstants.connectionTimeout,
              receiveTimeout: AppConstants.connectionTimeout,
              headers: {
                'Content-Type': 'application/json',
                if (apiKey != null && apiKey.isNotEmpty)
                  'Authorization': 'Bearer $apiKey',
              },
            ),
          );

  /// Storage-backed construction, mirroring SdkApiClient.storage: host,
  /// port and API key come from persisted settings with the compiled-in
  /// defaults as fallback.
  factory VoiceService.fromDefaults({StorageService? storage}) {
    String host = AppConstants.defaultApiHost;
    int port = AppConstants.defaultApiPort;
    String? apiKey;
    if (storage != null) {
      host = storage.getApiHost() ?? host;
      port = storage.getApiPort() ?? port;
      apiKey = storage.getApiKey();
    }
    if ((apiKey == null || apiKey.isEmpty) &&
        AppConstants.defaultApiKey.isNotEmpty) {
      apiKey = AppConstants.defaultApiKey;
    }
    return VoiceService(host: host, port: port, apiKey: apiKey);
  }

  void dispose() {
    _dio.close(force: true);
  }

  /// One bus/call round trip. Returns the inner `result` object.
  ///
  /// Error handling: a non-2xx response carries {"error": "<message>"} -
  /// the message is surfaced verbatim inside [VoiceServiceException]. A
  /// 200 envelope with an `error` key (defensive) is surfaced the same
  /// way. Network-level failures keep Dio's own message.
  Future<Map<String, dynamic>> _call(
    String method,
    Map<String, dynamic> params,
  ) async {
    final Response<dynamic> response;
    try {
      response = await _dio.post(
        '/api/v1/bus/call',
        data: {'method': method, 'params': params},
      );
    } on DioException catch (e) {
      throw _envelopeError(e);
    }
    final data = response.data;
    if (data is Map) {
      // Defensive: some daemon paths answer 200 with an error field.
      final err = data['error'];
      if (err is String && err.isNotEmpty) {
        throw VoiceServiceException(
          message: err,
          statusCode: response.statusCode ?? 0,
        );
      }
      final inner = data['result'];
      if (inner is Map<String, dynamic>) return inner;
      if (inner is Map) return Map<String, dynamic>.from(inner);
    }
    throw VoiceServiceException(
      message: 'unexpected bus/call envelope: $data',
      statusCode: response.statusCode ?? 0,
    );
  }

  /// Map a DioException onto the verbatim daemon error envelope.
  VoiceServiceException _envelopeError(DioException e) {
    final raw = e.response?.data;
    final status = e.response?.statusCode ?? 0;
    if (raw is Map) {
      final err = raw['error'];
      if (err is String && err.isNotEmpty) {
        return VoiceServiceException(message: err, statusCode: status);
      }
    }
    debugPrint('[voice] bus/call transport failure: $e');
    return VoiceServiceException(
      message: e.message ?? 'voice: request failed (HTTP $status)',
      statusCode: status,
    );
  }

  /// voice.local.open - open a local call for [employeeId].
  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    final result = await _call('voice.local.open', {
      'employee_id': employeeId,
      'label': label,
    });
    return VoiceLocalOpenResult.fromJson(result);
  }

  /// voice.local.end - end one call. Double end is idempotent (ok=true).
  @override
  Future<bool> end(String callId) async {
    final result = await _call('voice.local.end', {'call_id': callId});
    return result['ok'] == true;
  }

  /// voice.local.status - live calls across BOTH legs.
  @override
  Future<List<VoiceSessionRow>> status() async {
    final result = await _call('voice.local.status', <String, dynamic>{});
    final calls = result['calls'];
    if (calls is! List) return const <VoiceSessionRow>[];
    return calls
        .whereType<Map>()
        .map((c) => VoiceSessionRow.fromJson(Map<String, dynamic>.from(c)))
        .toList(growable: false);
  }

  /// voice.local.events - one telemetry ring read (bughunt C-12).
  /// [limit] rides the params only when set; the daemon defaults it.
  /// [cursor] rides them only when non-null and non-zero (see the
  /// contract doc: the daemon's zero value is "from the beginning", so a
  /// first poll stays byte-identical to the pre-cursor client).
  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async {
    final result = await _call('voice.local.events', <String, dynamic>{
      'call_id': callId,
      if (cursor != null && cursor > 0) 'cursor': cursor,
      if (limit != null) 'limit': limit,
    });
    return VoiceLocalEventsResult.fromJson(result);
  }

  /// GET /api/v1/config/main - the daemon's main config file (path +
  /// content + writable). Only the raw JSON5 text is consumed here (the
  /// opening status line's display input, leaf 10 parity); a malformed
  /// body raises instead of coercing to empty, matching the editor's
  /// silent-empty-config guard.
  @override
  Future<String> mainConfigRaw() async {
    final Response<dynamic> response;
    try {
      response = await _dio.get<Map<String, dynamic>>('/api/v1/config/main');
    } on DioException catch (e) {
      throw _envelopeError(e);
    }
    final data = response.data;
    if (data is Map) {
      final content = data['content'];
      if (content is String) return content;
    }
    throw VoiceServiceException(
      message: 'malformed main config response: expected string "content" key',
      statusCode: response.statusCode ?? 0,
    );
  }
}

/// Bounded per-call telemetry poller over [VoiceServiceContract.events]
/// (bughunt C-12, the GUI twin of the CLI's voiceEventTracker).
///
/// One subscription per call id: a jittered ticker at
/// [voiceEventsPollInterval] (1000 ms; it was the CLI's 500 ms, halved the
/// GUI's own request budget - see the constant) issues one
/// voice.local.events round-trip, each bounded by
/// [voiceEventsCallTimeout] (5 s, the CLI's C-11 bound) - a timed-out or
/// errored tick is abandoned silently and retried on the next cycle.
///
/// The call id is immutable, so a call-id switch is a NEW subscription
/// (the voice page keys one per live call id): [_cursor] starts at 0 and
/// the new call's first poll therefore sends NO `cursor`. Ring cursors
/// are per-call seq spaces, so reusing one across calls would be wrong
/// by construction - the reset is structural, not a mutable field.
///
/// Polling hygiene (rl-polls):
/// - VISIBILITY: the ticker is armed only while [setActive] is true. The
///   voice page drives it from `Visibility.of`, so a hidden page costs
///   zero requests. A response that resolves after the page hid is
///   dropped, and the cursor is NOT advanced, so the next visible tick
///   re-reads exactly those rows.
/// - SINGLE-FLIGHT: a tick that fires while the previous read is still
///   unresolved is dropped, never queued ([PollGuard]).
/// - JITTER: every interval is [voiceEventsPollInterval] +/- 15%
///   ([PollJitterTicker]), so several live calls on several clients do
///   not align their ticks.
///
/// Semantics mirrored from cmd/meept/voice.go:
/// - the cursor advances monotonically (max(prev, response cursor), the
///   TUI's rule) and is SENT on the next poll under the daemon's
///   `cursor` key whenever it is non-zero - the same field the TUI's
///   PollHaruEvents sends (finding D-2: this client used to advance a
///   cursor it never transmitted, so every poll re-read the whole ring);
/// - [VoiceLocalEventsResult.truncated] surfaces as one gap note row;
/// - found=false ends the subscription ONLY after at least one event
///   was consumed (cursor > 0): a fresh call's ring is created lazily
///   by the first event, so a found=false at cursor 0 is not the end —
///   the CLI's silent-if-never-seen rule; a found=false at cursor > 0
///   is real eviction/teardown and appends one `feed ended` note row;
/// - a tick that starts after [stop] appends nothing (abandoned).
///
/// Rows land on [onRows] as immutable lists; the owner renders them.
class VoiceEventsSubscription {
  VoiceEventsSubscription({
    required this.voiceService,
    required this.callId,
    required this.onRows,
    this.limit,
    Random? random,
  }) : _random = random;

  final VoiceServiceContract voiceService;
  final String callId;
  final void Function(List<VoiceEventRow> rows) onRows;

  /// Optional read limit passed through to the daemon (the CLI leaves
  /// it unset; the GUI does too by default).
  final int? limit;

  /// Seed seam for the jitter RNG (tests inject a seeded Random).
  final Random? _random;

  int _cursor = 0;
  bool _consumedAny = false;
  bool _stopped = false;
  bool _active = false;

  final PollGuard _guard = PollGuard();

  late final PollJitterTicker _ticker = PollJitterTicker(
    interval: voiceEventsPollInterval,
    onTick: () => unawaited(_tick()),
    random: _random,
  );

  /// Whether found=false at cursor > 0 has ended this feed.
  bool get ended => _ended;
  bool _ended = false;

  /// True while the ticker is armed (test pin).
  bool get isActive => _active && !_stopped && !_ended;

  /// The jittered intervals scheduled so far (test pin for the cadence
  /// and its +/-15% bounds).
  List<Duration> get scheduledIntervals => _ticker.scheduledIntervals;

  /// Arms the poller (equivalently `setActive(true)`).
  void start() => setActive(true);

  /// Visibility seam: false pauses the ticker while KEEPING the cursor,
  /// the consumed-any flag and the ended state; true resumes the cadence.
  /// Idempotent, and a no-op after [stop].
  void setActive(bool active) {
    if (_stopped || _ended || _active == active) return;
    _active = active;
    if (active) {
      _ticker.start();
    } else {
      _ticker.pause();
    }
  }

  /// Stops the poller. A tick already in flight finishes its RPC but
  /// appends nothing after this returns.
  void stop() {
    _stopped = true;
    _active = false;
    _ticker.dispose();
  }

  Future<void> _tick() async {
    if (_stopped || _ended || !_active) return;
    await _guard.run(() async {
      try {
        // Thread the advanced cursor (finding D-2): the same value the
        // TUI sends. null at 0 keeps the first poll's params identical to
        // the pre-cursor client.
        final result = await voiceService
            .events(callId, cursor: _cursor == 0 ? null : _cursor, limit: limit)
            .timeout(voiceEventsCallTimeout);
        // Abandoned window (page hid, feed ended/stopped mid-flight):
        // print nothing and leave the cursor untouched.
        if (_stopped || _ended || !_active) return;
        _apply(result);
      } on Exception {
        // Best-effort like the CLI: error/timeout retries on the next tick.
      }
    });
  }

  /// One good round-trip: append rows, note gaps, advance the cursor,
  /// and transition to the found=false end state (C-20) only after the
  /// feed was ever seen.
  void _apply(VoiceLocalEventsResult result) {
    if (_ended) return;
    final rows = <VoiceEventRow>[
      for (final ev in result.events) VoiceEventRow.fromEvent(ev),
    ];
    if (result.truncated) {
      rows.add(
        const VoiceEventRow(
          kind: VoiceEventRow.gapKind,
          line:
              'note: telemetry backlog truncated (poller fell behind; '
              'rows were lost)',
        ),
      );
    }
    if (rows.isNotEmpty) onRows(List.unmodifiable(rows));
    _consumedAny = _consumedAny || result.events.isNotEmpty;
    // Advance monotonically (max), exactly like the TUI
    // (internal/tui/models/voice.go PollHaruEvents:
    // `if res.Cursor > m.eventsCursor`). Identical to plain assignment
    // against a well-behaved daemon, which echoes the request cursor
    // (internal/rpc/voice_local.go handleEvents seeds `res.Cursor` from
    // `req.Cursor`) when nothing new came back - and it never lets an
    // absent/zero `cursor` key (an old daemon, or a mangled envelope)
    // rewind the poller into re-reading rows it already consumed.
    if (result.cursor > _cursor) _cursor = result.cursor;
    if (!result.found && _consumedAny) {
      _ended = true;
      stop();
      onRows(const [
        VoiceEventRow(
          kind: VoiceEventRow.endedKind,
          line: 'telemetry feed ended (call no longer tracked)',
        ),
      ]);
    }
  }

  /// Current cursor (exposed for tests).
  int get cursor => _cursor;
}

/// One rendered telemetry line for the voice page (bughunt C-12): the
/// fully formatted operator line plus the raw kind (a UI-side color /
/// attention marker picks barge_in and the synthetic gap/ended kinds).
/// [VoiceEventRow.fromEvent] mirrors the CLI's voiceEventRender
/// (cmd/meept/voice.go) so both surfaces read the same.
class VoiceEventRow {
  static const gapKind = '_gap';
  static const endedKind = '_ended';

  final String kind;
  final String line;

  const VoiceEventRow({required this.kind, required this.line});

  factory VoiceEventRow.fromEvent(VoiceCallEvent ev) {
    return VoiceEventRow(kind: ev.kind, line: voiceEventLine(ev));
  }

  /// Whether this row is a barge-in (the page renders an attention
  /// marker for it).
  bool get isBargeIn => kind == 'barge_in';
}

/// The CLI-shaped one-line render of one telemetry event (mirrors
/// voiceEventRender in cmd/meept/voice.go). Unknown kinds render the raw
/// kind so a future daemon-side kind never disappears silently.
String voiceEventLine(VoiceCallEvent ev) {
  var at = ev.at;
  if (at.length >= 19) at = at.substring(11, 19);
  switch (ev.kind) {
    case 'heard':
      return '$at heard: ${ev.text}';
    case 'said':
      // Speaker attribution (additive): source names the voice that
      // spoke — "said (clip):" / "said (qwen3):" / "said
      // (qwen3/<voice_id>):". Old daemons omit the key ('' source) and
      // keep the plain shape.
      if (ev.source.isNotEmpty) {
        return '$at said (${ev.source}): ${ev.text}';
      }
      return '$at said: ${ev.text}';
    case 'prompt_dispatch':
      return '$at thinking (${ev.words} words): ${ev.text}';
    case 'turn_final':
      return '$at replied (${ev.words} words, ${ev.ms}ms)';
    case 'barge_in':
      return '$at >> barge-in';
    case 'call_ended':
      return '$at call ended: ${ev.reason}';
    case 'prompt_held':
      return '$at held (peer speaking): ${ev.text}';
    case 'prompt_released':
      return '$at released: ${ev.text}';
    case 'prompt_dropped':
      return '$at dropped (${ev.reason}): ${ev.text}';
    // Haru leg kinds (plan docs/plans/20261129-haru-voice-leg, leaf 06
    // T2 parity): these ride the child process log today (C4 — names
    // only, never text/paths/card material), and the daemon's ring
    // does not append them yet. The cases pin the TUI parity strings
    // (internal/tui/haru_status.go) so a future ring row renders
    // identically on both surfaces; unknown haru kinds fall through to
    // the default branch and still render (raw kind, never lost).
    case 'haru_leg_attached':
      return '$at haru: leg attached';
    case 'haru_duck_start':
      return '$at haru: duck start (employee speaking)';
    case 'haru_duck_end':
      return '$at haru: duck end';
    case 'haru_inject_done':
      return '$at haru: inject done';
    case 'haru_duck_cap_reengaged':
      return '$at haru: duck cap hit, haru re-engaged';
    case 'haru_resume':
      final reason = ev.reason;
      if (reason.isNotEmpty) {
        return '$at haru: resumed (${reason.toLowerCase()})';
      }
      return '$at haru: resumed';
    case 'haru_pool_unavailable':
      return '$at haru: pool unavailable, call continues on cascade leg';
    // Omni leg degrade (bughunt 2026-12-11 F5/M25): the hosted session
    // reached terminal close mid-call; the call continues on the
    // cascade fallback. Parity strings mirror internal/tui/omni_status.go
    // (Go parity test: omni_status_test.go).
    case 'omni_leg_closed':
      final omniReason = ev.reason;
      if (omniReason.isNotEmpty) {
        return '$at omni: leg closed (${omniReason.toLowerCase()})';
      }
      return '$at omni: leg closed, call continues on cascade';
    case 'haru_said':
      // Haru's self-text speech (additive attribution kind): rendered
      // with the [haru] speaker tag so the operator sees WHO spoke.
      return '$at [haru] said: ${ev.text}';
    case 'stt_deaf':
      // Permanent STT-stream failure: the call is DEAF (no heard/stt
      // lines will ever appear) — surface the reason instead of silence.
      final why = ev.reason.isNotEmpty
          ? ev.reason
          : 'stt stream open permanently failed';
      return '$at STT UNAVAILABLE (deaf call): ${why.toLowerCase()}';
    default:
      return '$at ${ev.kind}';
  }
}

/// The opening-lane / inbound-hold status element (plan
/// docs/plans/20261130-voice-opening-prewarm, leaf 10). Mirrors
/// internal/tui/voice_opening_status.go (VoiceOpeningStatusView)
/// BYTE-EXACTLY: same field order, same labels, same middle-dot
/// separator. Pure string function over plain values so both surfaces
/// render the same line from the same state; change one side and change
/// the other in the same commit (the Go test
/// TestVoiceOpeningStatusDartParitySource greps this file).
///
/// Rendered by the voice page header (voice_page.dart) from the daemon
/// main config fetched through [VoiceServiceContract.mainConfigStatus] -
/// the GUI counterpart of the TUI's construction-time config read. Not
/// event-fed: the TUI/GUI parity contract (leaf 10) is display-only,
/// one config-snapshot line, no bus topic, no refresh loop.
///
/// Disabled or absent state renders "opening: off" - it never throws.
/// An empty [cls] resolves to "keyed", matching clipstore's
/// EffectiveClass (a clip with no class reads as keyed).
///
/// UNKNOWN STATE (mirrors the TUI's documented shape): Cached/Total
/// carry the store counts once a status snapshot exposes them. Neither
/// client surface has such a field yet (voice.local.status carries no
/// store count), so both sides render 0/0, which reads as "not
/// reported" - never a fabricated cache hit rate.
String voiceOpeningStatusLine({
  required bool enabled,
  int cached = 0,
  int total = 0,
  int holdMs = 0,
  String cls = '',
}) {
  if (!enabled) return 'opening: off';
  final resolved = cls.isEmpty ? 'keyed' : cls.toLowerCase();
  return 'opening: cached $cached/$total · hold ${holdMs}ms · class $resolved';
}

/// Display input for [voiceOpeningStatusLine], resolved from the
/// daemon's main config (voice.opening + voice.inbound) - the Dart
/// counterpart of the TUI's OpeningStatusInput.
class VoiceOpeningStatusInput {
  final bool enabled;
  final int holdMs;
  final String cls;

  const VoiceOpeningStatusInput({
    required this.enabled,
    this.holdMs = 0,
    this.cls = '',
  });
}

/// Parse `voice.opening.enabled` / `voice.opening.class` /
/// `voice.inbound.answer_hold_ms` out of the raw main-config JSON5
/// text served by GET /api/v1/config/main. Comments and trailing
/// commas are stripped with the same regex cleanup users_panel uses
/// before a plain jsonDecode; any failure (missing keys, wrong shape,
/// unparseable text) returns null, which the caller renders as
/// "opening: off". Only the global flag is visible here - a
/// per-employee opening pool (which enables the lane without the
/// global flag) is not client-visible (same scope limit as the TUI's
/// loadVoiceOpeningStatus).
VoiceOpeningStatusInput? parseVoiceOpeningStatusInput(String raw) {
  Map<String, dynamic>? cfg;
  try {
    var cleaned = raw
        .replaceAll(RegExp(r'/\*.*?\*/', dotAll: true), '')
        .replaceAll(RegExp(r'//[^\n]*'), '');
    cleaned = cleaned.replaceAllMapped(
      RegExp(r',\s*([}\]])'),
      (m) => m.group(1)!,
    );
    final v = jsonDecode(cleaned);
    if (v is Map) {
      cfg = v.map((k, val) => MapEntry('$k', val));
    }
  } catch (_) {
    return null;
  }
  final voice = cfg?['voice'];
  if (voice is! Map) return null;
  final opening = voice['opening'];
  if (opening is! Map) return const VoiceOpeningStatusInput(enabled: false);
  final enabled = opening['enabled'] == true;
  if (!enabled) return const VoiceOpeningStatusInput(enabled: false);
  final inbound = voice['inbound'];
  final hold = inbound is Map && inbound['answer_hold_ms'] is int
      ? inbound['answer_hold_ms'] as int
      : 0;
  final rawCls = opening['class'];
  final cls = rawCls is String ? rawCls.toLowerCase() : '';
  return VoiceOpeningStatusInput(enabled: true, holdMs: hold, cls: cls);
}
