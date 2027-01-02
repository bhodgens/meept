// Web stub for DaemonCertPinner
// All methods are no-ops since web browsers handle TLS certificates automatically.

import 'dart:typed_data';

import 'package:flutter/foundation.dart' show debugPrint;

/// Web stub - certificate pinning is handled by the browser.
class DaemonCertPinner {
  static String? get currentFingerprint => null;

  static Future<String?> loadFingerprint() async {
    debugPrint('[cert] Web: cert pinning not available');
    return null;
  }

  static void invalidate() {}

  static bool validateCert(dynamic cert, String host) {
    // On web, we trust the browser's TLS handling
    if (host != 'localhost' && host != '127.0.0.1' && host != '::1') {
      debugPrint('[cert] Web: non-localhost connection: $host');
      return true; // Browser handles validation
    }
    return true;
  }

  // Paired (remote) fingerprint API parity (C3). Web cannot observe or pin
  // TLS certificates: the browser owns trust, nothing is persisted, and
  // verification fails closed.
  static Future<void> setPairedFingerprint(
    String host,
    String sha256Hex,
  ) async {}

  static Future<String?> pairedFingerprint(String host) async => null;

  static String? pairedFingerprintSync(String host) => null;

  static bool verifyPaired(String host, Uint8List certDer) => false;

  static Future<void> loadPairedFingerprints() async {}
}
