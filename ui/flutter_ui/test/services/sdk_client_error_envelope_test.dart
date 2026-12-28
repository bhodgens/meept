import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// WDG-01 regression pins: `_handleError` must not cast the `error` envelope
/// to `String?` — the daemon relays RPC handler errors as the map envelope
/// `{"error": {code, message}}` (internal/rpc/goal_control.go), and the old
/// cast threw `_TypeError: LinkedMap<String,dynamic> is not a subtype of
/// String?` inside the SDK's own error path, replacing the server message.
/// Mirrors overwatch_provider._describe: String first, then Map -> message.
class _ErrorAdapter implements HttpClientAdapter {
  _ErrorAdapter(this.statusCode, this.body);

  final int statusCode;
  final Map<String, dynamic> body;

  @override
  Future<ResponseBody> fetch(
    RequestOptions options,
    Stream<Uint8List>? requestStream,
    Future<void>? cancelFuture,
  ) async {
    return ResponseBody.fromString(
      jsonEncode(body),
      statusCode,
      headers: {
        Headers.contentTypeHeader: [Headers.jsonContentType],
      },
    );
  }

  @override
  void close({bool force = false}) {}
}

void main() {
  group('SdkApiClient error envelope handling (WDG-01)', () {
    Future<SdkApiException> errorFor(Map<String, dynamic> body) async {
      final client = SdkApiClient(host: 'localhost', port: 8081);
      client.dio.httpClientAdapter = _ErrorAdapter(500, body);
      try {
        await client.getActivityRecent(limit: 5);
        fail('expected SdkApiException');
      } on SdkApiException catch (e) {
        return e;
      } finally {
        client.dispose();
      }
    }

    test(
      'map error envelope {error:{code,message}} yields the message',
      () async {
        final e = await errorFor({
          'error': {'code': 'goal_control', 'message': 'plan gate refused'},
        });
        expect(e.message, 'plan gate refused');
        expect(e.statusCode, 500);
      },
    );

    test('legacy string error envelope still passes through', () async {
      final e = await errorFor({'error': 'legacy failure'});
      expect(e.message, 'legacy failure');
    });

    test('flat message envelope wins over the error field', () async {
      final e = await errorFor({
        'message': 'flat message',
        'error': {'code': 'x', 'message': 'nested message'},
      });
      expect(e.message, 'flat message');
    });

    test(
      'map envelope without a message falls back to the default text',
      () async {
        final e = await errorFor({
          'error': {'code': 'x'},
        });
        expect(e.message, 'Server error: 500');
      },
    );

    // D-02 (bughunt 2026-12-27, scope D): the flat `message` key was still
    // direct-cast to String? inside the error path — the exact _TypeError
    // class the comment above records for `error`. A route answering with a
    // map or a number under `message` must not replace the real failure with
    // a cast error, and a usable nested message must survive.
    test('map-shaped message envelope yields its nested message', () async {
      final e = await errorFor({
        'message': {'code': 'uploads', 'message': 'file too large'},
      });
      expect(e.message, 'file too large');
    });

    test('non-string message does not throw out of the error path', () async {
      final e = await errorFor({'message': 42, 'error': 'real server text'});
      expect(e.message, 'real server text');
    });

    test('an empty message does not shadow the error envelope', () async {
      final e = await errorFor({
        'message': '',
        'error': {'code': 'x', 'message': 'nested message'},
      });
      expect(e.message, 'nested message');
    });
  });
}
