import 'dart:convert';
import 'dart:typed_data';

import 'package:dio/dio.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// D-01 regression pins (bughunt 2026-12-27, scope D): `uploadFile` must
/// surface a daemon-side rejection by throwing, not by debugPrint-ing and
/// returning null. The null return made the composer's first reaction a bare
/// `return`, which sat above the SnackBar + failed-chip branch — every 413 /
/// 401 / 500 / timeout still sent the message with the image silently
/// dropped while the pending chip lingered.
class _StatusAdapter implements HttpClientAdapter {
  _StatusAdapter(this.statusCode, this.body);

  final int statusCode;
  final Object body;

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
  group('SdkApiClient.uploadFile failure surfacing (D-01)', () {
    test(
      'a 413 rejection throws SdkApiException with the server message',
      () async {
        final client = SdkApiClient(host: 'localhost', port: 8081);
        addTearDown(client.dispose);
        client.dio.httpClientAdapter = _StatusAdapter(413, {
          'message': 'image too large',
        });

        await expectLater(
          client.uploadFile(
            Uint8List.fromList(<int>[137, 80, 78, 71]),
            'huge.png',
            'image/png',
          ),
          throwsA(
            isA<SdkApiException>()
                .having((e) => e.message, 'message', 'image too large')
                .having((e) => e.statusCode, 'statusCode', 413),
          ),
        );
      },
    );

    test(
      'a 500 without a message still throws instead of returning null',
      () async {
        final client = SdkApiClient(host: 'localhost', port: 8081);
        addTearDown(client.dispose);
        client.dio.httpClientAdapter = _StatusAdapter(500, <String, dynamic>{});

        await expectLater(
          client.uploadFile(
            Uint8List.fromList(<int>[137, 80, 78, 71]),
            'shot.png',
            'image/png',
          ),
          throwsA(isA<SdkApiException>()),
        );
      },
    );

    test(
      'a 2xx envelope is returned as a typed map (positive control)',
      () async {
        final client = SdkApiClient(host: 'localhost', port: 8081);
        addTearDown(client.dispose);
        client.dio.httpClientAdapter = _StatusAdapter(201, {
          'uploads': [
            {'id': 'up-1', 'mime_type': 'image/png', 'size_bytes': 4},
          ],
        });

        final upload = await client.uploadFile(
          Uint8List.fromList(<int>[137, 80, 78, 71]),
          'ok.png',
          'image/png',
        );
        final uploads = upload['uploads'] as List<dynamic>;
        expect(uploads, hasLength(1));
        expect((uploads.first as Map<String, dynamic>)['id'], 'up-1');
      },
    );
  });
}
