// NATIVE-ONLY half of the pairing HTTP client: dio + IOHttpClientAdapter
// with the same daemon-cert trust decision every other native transport
// uses (DaemonCertPinner: loopback-only, fingerprint-pinned, fail closed
// when no fingerprint is readable). Conditional-import target: never import
// directly; import pairing_service.dart.
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart';
import 'package:dio/io.dart';
import 'package:flutter/foundation.dart' show debugPrint;

import 'daemon_cert_pinner.dart';

/// Certificate trust decision for the HTTPS pairing exchange.
///
/// Delegates to [DaemonCertPinner.validateCert], so pairing enforces the
/// same policy as the daemon REST/WS transports: loopback host only, the
/// presented cert's sha256(DER) must equal the fingerprint loaded from the
/// daemon cert file, and no-fingerprint fails closed. Exported so unit tests
/// can pin the decision without a live socket.
bool pairingCertAllowed(X509Certificate cert, String host) =>
    DaemonCertPinner.validateCert(cert, host);

/// POST [payload] as JSON to [uri]; returns the decoded JSON body, or null
/// when the daemon is unreachable or its certificate is not trusted.
Future<Map<String, dynamic>?> postJsonPairing(
  Uri uri,
  Map<String, dynamic> payload,
) async {
  // Load the daemon cert fingerprint before dialing: the callback below
  // rejects the self-signed cert when no pin is available (fail closed).
  await DaemonCertPinner.loadFingerprint();
  final dio = Dio(
    BaseOptions(
      connectTimeout: const Duration(seconds: 10),
      validateStatus: (status) => status != null && status < 500,
    ),
  );
  dio.httpClientAdapter = IOHttpClientAdapter(
    createHttpClient: () {
      final client = HttpClient()
        ..connectionTimeout = const Duration(seconds: 10);
      // The daemon's TLS cert is self-signed; verify it against the pinned
      // daemon fingerprint for loopback hosts only.
      client.badCertificateCallback = (cert, host, port) {
        final ok = pairingCertAllowed(cert, host);
        if (!ok) {
          debugPrint('[pairing] rejected daemon cert for host $host');
        }
        return ok;
      };
      return client;
    },
  );
  try {
    final resp = await dio.post<Map<String, dynamic>>(
      uri.toString(),
      data: jsonEncode(payload),
      options: Options(headers: {'Content-Type': 'application/json'}),
    );
    return resp.data ?? <String, dynamic>{};
  } catch (e) {
    debugPrint('[pairing] exchange failed: $e');
    return null;
  }
}
