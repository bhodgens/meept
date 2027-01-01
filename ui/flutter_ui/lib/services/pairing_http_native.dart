// NATIVE-ONLY half of the pairing HTTP client: dio + IOHttpClientAdapter
// with the daemon-cert trust decision every other native transport uses
// (DaemonCertPinner). Conditional-import target: never import directly;
// import pairing_service.dart.
//
// Trust rules for the pairing exchange (C3):
//   - Loopback hosts keep the desktop policy: the presented cert must match
//     the on-disk daemon fingerprint (fail closed when it is missing).
//   - Non-loopback (remote) hosts: pairing IS the bootstrap of trust. When a
//     fingerprint was already paired for the host it must match (fail closed
//     on rotation/MITM); otherwise the handshake is accepted ONCE so the
//     observed sha256(DER) can be captured, cross-checked against the
//     exchange response's cert_sha256, and shown to the user for confirmation.
//     The fingerprint is only stored after that confirmation.
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:dio/dio.dart';
import 'package:dio/io.dart';
import 'package:flutter/foundation.dart' show debugPrint;

import '../core/constants.dart';
import 'daemon_cert_pinner.dart';

/// Outcome of a pairing HTTP POST.
///
/// [body] is the decoded JSON response (null when the daemon was unreachable
/// or its certificate was rejected before the request left).
/// [certSha256] is the lowercase hex sha256 of the TLS certificate DER the
/// daemon presented during THIS exchange handshake, captured from
/// [HttpClient.badCertificateCallback] (null on web, where the browser owns
/// TLS, or when the handshake never reached the callback).
class PairingHttpResult {
  final Map<String, dynamic>? body;
  final String? certSha256;

  const PairingHttpResult({this.body, this.certSha256});
}

/// Trust decision for one presented certificate during the pairing exchange.
class PairingCertDecision {
  /// Whether the handshake is allowed to proceed.
  final bool accepted;

  /// Lowercase hex sha256(DER) of the presented cert when the handshake may
  /// proceed (and was not already pinned); null when rejected.
  final String? observedSha256;

  const PairingCertDecision({required this.accepted, this.observedSha256});
}

/// Certificate trust decision for the HTTPS pairing exchange.
///
/// Delegates to [DaemonCertPinner.validateCert], so loopback pairing enforces
/// the same policy as the daemon REST/WS transports: loopback host only, the
/// presented cert's sha256(DER) must equal the fingerprint loaded from the
/// daemon cert file, and no-fingerprint fails closed. Exported so unit tests
/// can pin the decision without a live socket.
bool pairingCertAllowed(X509Certificate cert, String host) =>
    DaemonCertPinner.validateCert(cert, host);

/// Trust decision for the exchange handshake itself.
///
/// Loopback: unchanged desktop policy via [pairingCertAllowed].
/// Non-loopback: if a paired fingerprint is already stored for the host it
/// must match; otherwise the cert is accepted once for the bootstrap exchange
/// and its observed sha256 is returned for cross-check + user confirmation.
PairingCertDecision pairingExchangeCertDecision(
  X509Certificate cert,
  String host,
) {
  if (AppConstants.isLoopbackHost(host)) {
    final ok = pairingCertAllowed(cert, host);
    return PairingCertDecision(
      accepted: ok,
      observedSha256: ok ? sha256.convert(cert.der).toString() : null,
    );
  }
  final observed = sha256.convert(cert.der).toString();
  final existing = DaemonCertPinner.pairedFingerprintSync(host);
  if (existing != null) {
    final matched = existing == observed;
    return PairingCertDecision(
      accepted: matched,
      observedSha256: matched ? observed : null,
    );
  }
  return PairingCertDecision(accepted: true, observedSha256: observed);
}

/// Shared exchange POST: accepts the cert per [pairingExchangeCertDecision]
/// and reports the observed TLS certificate fingerprint.
Future<PairingHttpResult> postJsonPairingWithCert(
  Uri uri,
  Map<String, dynamic> payload,
) async {
  // Load the daemon cert fingerprint before dialing: the callback below
  // rejects the self-signed cert when no pin is available (fail closed), and
  // the paired cache must be warm so an already-paired remote host is
  // verified against its pin instead of treated as a fresh bootstrap.
  await DaemonCertPinner.loadFingerprint();
  await DaemonCertPinner.loadPairedFingerprints();
  String? observedCertSha256;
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
      // The daemon's TLS cert is self-signed; verify per the exchange trust
      // decision and capture the presented fingerprint once.
      client.badCertificateCallback = (cert, host, port) {
        final decision = pairingExchangeCertDecision(cert, host);
        if (!decision.accepted) {
          debugPrint('[pairing] rejected daemon cert for host $host');
          return false;
        }
        observedCertSha256 ??= decision.observedSha256;
        return true;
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
    return PairingHttpResult(
      body: resp.data ?? <String, dynamic>{},
      certSha256: observedCertSha256,
    );
  } catch (e) {
    debugPrint('[pairing] exchange failed: $e');
    return const PairingHttpResult();
  }
}

/// POST [payload] as JSON to [uri]; returns the decoded JSON body, or null
/// when the daemon is unreachable or its certificate is not trusted.
Future<Map<String, dynamic>?> postJsonPairing(
  Uri uri,
  Map<String, dynamic> payload,
) async {
  final result = await postJsonPairingWithCert(uri, payload);
  return result.body;
}
