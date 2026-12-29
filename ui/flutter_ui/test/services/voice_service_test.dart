// Unit tests for VoiceService (voice-local-leg leaf 13b, T1).
//
// Runs against a fake Dio HttpClientAdapter: no network. Verifies the
// bus/call envelope handling ({"result": ...} unwrapping) and the
// VERBATIM error pass-through: the daemon's {"error": "<message>"} body
// must reach the caller unchanged (no GUI-side re-mapping), especially
// the disabled-leg refusal "voice: local leg is disabled".
import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/voice_service.dart';

class _CannedRoute {
  final int status;
  final Map<String, dynamic> body;
  const _CannedRoute(this.status, this.body);
}

void main() {
  group('VoiceService open/end/status (bus/call envelope)', () {
    test('open posts the voice.local.open shape and unwraps result', () async {
      late Map<String, dynamic> sent;
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {
            'call_id': 'c1',
            'in_path': '/sock/c1.in',
            'out_path': '/sock/c1.out',
            'session_id': 's1',
          },
        }),
        capture: (b) => sent = b,
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      final open = await service.open('eve', 'desk');

      expect(sent['method'], 'voice.local.open');
      expect(sent['params']['employee_id'], 'eve');
      expect(sent['params']['label'], 'desk');
      expect(open.callId, 'c1');
      expect(open.sessionId, 's1');
      expect(open.inPath, '/sock/c1.in');
      expect(open.outPath, '/sock/c1.out');
    });

    test('end posts call_id and returns ok', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {'ok': true},
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      final ok = await service.end('c1');

      expect(adapter.lastMethod, 'voice.local.end');
      expect(adapter.lastParams, {'call_id': 'c1'});
      expect(ok, isTrue);
    });

    test('status returns parsed rows across both legs', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {
            'calls': [
              {
                'call_id': 'c1',
                'employee_id': 'eve',
                'target': 'desk',
                'since_rfc3339': '2026-11-07T12:00:00Z',
                'leg': 'local',
              },
              {
                // contact-display leaf 03: tolerant decode of the NEW
                // wire shape — display pair present, raw target absent.
                'call_id': 'c2',
                'employee_id': 'bob',
                'target_name': 'Jane Doe',
                'target_display': 'Jane Doe (•••5567)',
                'since_rfc3339': '2026-11-07T12:01:00Z',
                'leg': 'phone',
              },
            ],
          },
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      final rows = await service.status();

      expect(adapter.lastMethod, 'voice.local.status');
      expect(rows, hasLength(2));
      expect(rows[0].leg, 'local');
      expect(rows[1].leg, 'phone');
      // leaf 03: old-server row falls back to raw target; new row
      // renders the display pair.
      expect(rows[0].displayTarget, 'desk');
      expect(rows[1].displayTarget, 'Jane Doe (•••5567)');
      expect(rows[1].target, isEmpty);
    });

    test('status tolerates a malformed calls body (empty list)', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, <String, dynamic>{
          'result': <String, dynamic>{},
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      expect(await service.status(), isEmpty);
    });
  });

  group('VoiceService error pass-through (verbatim envelopes)', () {
    test('disabled leg surfaces the daemon message VERBATIM', () async {
      // The named refusal for voice.local.enabled=false
      // (internal/rpc/voice_local.go ErrVoiceLocalDisabled), as the
      // bus/call handler returns it: HTTP 500 + {"error": ...}.
      final adapter = _CapturingAdapter(
        (body) async =>
            const _CannedRoute(500, {'error': 'voice: local leg is disabled'}),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      try {
        await service.open('eve', 'desk');
        fail('expected VoiceServiceException');
      } on VoiceServiceException catch (e) {
        expect(e.message, 'voice: local leg is disabled');
        expect(e.statusCode, 500);
      }
    });

    test('unknown employee envelope passes through verbatim', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(500, {
          'error': 'voice: unknown employee: ghost',
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      try {
        await service.open('ghost', '');
        fail('expected VoiceServiceException');
      } on VoiceServiceException catch (e) {
        expect(e.message, 'voice: unknown employee: ghost');
      }
    });

    test('busy and duplicate refusals pass through verbatim', () async {
      for (final canned in const [
        'voice: call registry busy (over capacity or employee already live)',
        'voice: a live call to this target already exists',
      ]) {
        final adapter = _CapturingAdapter(
          (body) async => _CannedRoute(409, {'error': canned}),
        );
        final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);
        try {
          await service.open('eve', 'desk');
          fail('expected VoiceServiceException');
        } on VoiceServiceException catch (e) {
          expect(e.message, canned);
        }
      }
    });

    test('method-not-found (unregistered plane) surfaces verbatim', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(500, {
          'error': 'method not found: voice.local.open',
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      try {
        await service.open('eve', 'desk');
        fail('expected VoiceServiceException');
      } on VoiceServiceException catch (e) {
        expect(e.message, 'method not found: voice.local.open');
      }
    });
  });

  // ---------------------------------------------------------------------
  // finding D-2: the events poll must transmit the cursor it advances.
  //
  // Wire contract (checked at this HEAD):
  //   - internal/rpc/voice_local.go handleEvents decodes
  //     `Cursor uint64 \`json:"cursor"\`` (zero value = "from the
  //     beginning") and seeds `res.Cursor` from the request so a poll
  //     with nothing new echoes it;
  //   - internal/tui/models/voice.go PollHaruEvents sends
  //     `"cursor": cursor` on every poll.
  // The Flutter client used to advance a cursor it never sent, so every
  // poll re-read the whole ring. These pins hold it to the same wire.
  // ---------------------------------------------------------------------
  group('VoiceService voice.local.events cursor (finding D-2)', () {
    test('first poll sends NO cursor key (byte-identical params)', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {
            'call_id': 'c1',
            'events': <dynamic>[],
            'cursor': 0,
            'found': true,
          },
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      await service.events('c1');
      // Exactly today's params: no cursor key at all, nothing to
      // distinguish this call from the pre-D-2 client on the wire.
      expect(adapter.lastParams, {'call_id': 'c1'});
      expect(adapter.lastParams!.containsKey('cursor'), isFalse);

      // An explicit null and an explicit 0 are the same "from the
      // beginning" poll: the daemon's zero value IS the absent key, so
      // neither may put the key on the wire.
      await service.events('c1', cursor: null);
      expect(adapter.lastParams, {'call_id': 'c1'});
      await service.events('c1', cursor: 0);
      expect(adapter.lastParams, {'call_id': 'c1'});
      expect(adapter.lastParams!.containsKey('cursor'), isFalse);
    });

    test('a non-zero cursor rides the daemon key verbatim', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {
            'call_id': 'c1',
            'events': [
              {
                'seq': 8,
                'kind': 'heard',
                'at': '2026-11-07T12:00:01Z',
                'text': 'hi',
              },
            ],
            'cursor': 8,
            'found': true,
          },
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      final res = await service.events('c1', cursor: 7);

      // Same key the TUI's PollHaruEvents sends and the daemon handler
      // decodes; typed as a JSON number (uint64 on the Go side).
      expect(adapter.lastParams, {'call_id': 'c1', 'cursor': 7});
      expect(adapter.lastParams!['cursor'], isA<int>());
      expect(res.cursor, 8);

      // cursor and limit are independent additive keys: adding one
      // never moves or drops the other.
      await service.events('c1', cursor: 7, limit: 50);
      expect(adapter.lastParams, {'call_id': 'c1', 'cursor': 7, 'limit': 50});
      await service.events('c1', limit: 50);
      expect(adapter.lastParams, {'call_id': 'c1', 'limit': 50});
    });

    test('an absent result cursor parses as 0 (old daemon), the echo '
        'shape parses through', () async {
      final adapter = _CapturingAdapter(
        (body) async => const _CannedRoute(200, {
          'result': {'call_id': 'c1', 'events': <dynamic>[], 'found': true},
        }),
      );
      final service = VoiceService(dio: Dio()..httpClientAdapter = adapter);

      final res = await service.events('c1', cursor: 4);

      // Absent key -> 0. The poller must treat that as "no news", never
      // as a rewind to the beginning (pinned in the subscription suite).
      expect(res.cursor, 0);
    });
  });
}

/// Adapter that captures the posted payload and answers from a builder.
class _CapturingAdapter implements HttpClientAdapter {
  final Future<_CannedRoute> Function(Map<String, dynamic> payload) _answer;
  final void Function(Map<String, dynamic> payload)? capture;

  String? lastMethod;
  Map<String, dynamic>? lastParams;

  _CapturingAdapter(this._answer, {this.capture});

  @override
  void close({bool force = false}) {}

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    final bodyBytes = await requestStream?.fold<List<int>>(
      <int>[],
      (a, b) => a..addAll(b),
    );
    final payload = bodyBytes == null
        ? <String, dynamic>{}
        : jsonDecode(utf8.decode(bodyBytes)) as Map<String, dynamic>;
    lastMethod = payload['method'] as String?;
    lastParams = payload['params'] == null
        ? null
        : Map<String, dynamic>.from(payload['params'] as Map);
    capture?.call(payload);
    final canned = await _answer(payload);
    return ResponseBody.fromString(
      jsonEncode(canned.body),
      canned.status,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }
}
