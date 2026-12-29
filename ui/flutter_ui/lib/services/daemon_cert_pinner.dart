// NATIVE-ONLY FILE: Reads TLS certificate fingerprints from filesystem.
// Web has no filesystem access; certificate pinning is handled by the browser.
import 'dart:convert';
import 'dart:io';
import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';

import '../core/constants.dart';

/// Validates the daemon's self-signed TLS certificate.
///
/// The daemon serves a self-signed certificate whose fingerprint is read from
/// disk (`$MEEPT_HOME` / `$HOME/.meept` cert layouts). There is no other trust
/// anchor for it, so the only safe policy is: loopback hosts only, pinned to
/// the on-disk fingerprint, and FAIL CLOSED when no fingerprint is available.
///
/// Strategy:
/// 1. Only loopback hosts (`localhost`, `127.0.0.1`, `::1`) are accepted at
///    all — a non-loopback host is rejected even if its cert happens to match.
/// 2. If the fingerprint was successfully loaded from disk, the presented
///    cert's `sha256(DER)` must equal it; any mismatch is rejected.
/// 3. If no fingerprint could be loaded (missing/unreadable cert file,
///    sandbox denial), the certificate is REJECTED. Accepting an arbitrary
///    loopback certificate would let any local process that wins the loopback
///    bind race impersonate the daemon and harvest credentials (pairing code,
///    API key). The macOS release entitlements intentionally keep the cert
///    files readable (`macos/Runner/*.entitlements`), so this fallback is
///    only reached when the daemon cert genuinely does not exist yet.
class DaemonCertPinner {
  static String? _cachedFingerprint;
  static bool _loadAttempted = false;

  /// Test seam: when non-null, probe exactly these cert paths instead of the
  /// `$MEEPT_HOME` / `$HOME` layout. Lets tests drive the missing-cert ->
  /// cert-appears retry path without touching the real `$HOME`.
  @visibleForTesting
  static List<String>? debugCertPathsOverride;

  /// The cached certificate SHA-256 fingerprint fingerprint, when available.
  static String? get currentFingerprint => _cachedFingerprint;

  /// Load and cache the daemon cert's SHA-256 fingerprint.
  ///
  /// Reads the PEM file, extracts the base64 DER content, and hashes
  /// the DER bytes so the fingerprint is comparable to [X509Certificate.der].
  /// Returns null if the cert file cannot be found or read (e.g. due to
  /// App Sandbox restrictions).
  ///
  /// A failed/missing read does NOT latch: the daemon may write its cert
  /// after this first runs at app startup (main.dart initCertPinning), so the
  /// next call retries the disk instead of failing closed forever (#511
  /// SEC-2). [setFingerprintForTesting] keeps its seal (`_loadAttempted`
  /// stays true) so a testing clear never falls through to the real `$HOME`.
  static Future<String?> loadFingerprint() async {
    if (_cachedFingerprint != null) return _cachedFingerprint;
    if (_loadAttempted) return _cachedFingerprint;
    _loadAttempted = true;
    _loadFingerprintSync();
    if (_cachedFingerprint == null) _loadAttempted = false;
    return _cachedFingerprint;
  }

  /// Synchronously load the fingerprint from disk.
  static void _loadFingerprintSync() {
    if (_cachedFingerprint != null) return;
    if (kIsWeb) return; // No filesystem access on web

    final homeDir = Platform.environment['HOME'];
    if (homeDir == null && debugCertPathsOverride == null) return;

    // The daemon writes its self-signed cert to one of two layouts, depending
    // on the config shape:
    //   transport.http.tls_cert_file — "~/.meept/tls/cert.pem" in the shipped
    //   template; internal/config DefaultConfig uses "~/.meept/certs/tls.crt"
    //   (schema.go HTTPTransportConfig defaults).
    // Try both under $MEEPT_HOME (when set: internal/config/home.go) and the
    // real $HOME, so pinning stays enforced for either layout instead of
    // silently degrading to localhost-only trust.
    final meeptHome = Platform.environment['MEEPT_HOME'];
    final candidates = <String>[
      if (debugCertPathsOverride != null) ...debugCertPathsOverride!,
      if (debugCertPathsOverride == null) ...<String>[
        if (meeptHome != null && meeptHome.isNotEmpty) ...<String>[
          '$meeptHome/tls/cert.pem',
          '$meeptHome/certs/tls.crt',
        ],
        '$homeDir/.meept/tls/cert.pem',
        '$homeDir/.meept/certs/tls.crt',
      ],
    ];

    for (final certPath in candidates) {
      try {
        final certFile = File(certPath);
        if (!certFile.existsSync()) continue;
        final pemContent = certFile.readAsStringSync();
        final derBytes = _pemToDer(pemContent);
        _cachedFingerprint = sha256.convert(derBytes).toString();
        debugPrint(
          '[cert] Fingerprint loaded from $certPath: $_cachedFingerprint',
        );
        return;
      } catch (e) {
        // Cert not found or unreadable (App Sandbox, permissions, etc.).
        // Leaves fingerprint null - validateCert fails closed.
        debugPrint('[cert] Failed to load fingerprint from $certPath: $e');
      }
    }
    debugPrint('[cert] No daemon cert found (tried ${candidates.join(", ")})');
  }

  /// Extract DER bytes from a PEM-encoded certificate string.
  static Uint8List _pemToDer(String pem) {
    final b64 = pem
        .split('\n')
        .where((line) => !line.startsWith('-----'))
        .join()
        .trim();
    return base64.decode(b64);
  }

  /// Clear cached fingerprint (for testing or after cert rotation).
  static void invalidate() {
    _cachedFingerprint = null;
    _loadAttempted = false;
  }

  /// Test seam: install (or clear) the cached fingerprint without touching
  /// the filesystem. Clearing keeps `_loadAttempted` true (the seal) so the
  /// next [loadFingerprint] cannot silently repopulate it from disk or the
  /// real `$HOME`.
  @visibleForTesting
  static void setFingerprintForTesting(String? fingerprint) {
    _cachedFingerprint = fingerprint;
    _loadAttempted = true;
  }

  /// Validate a presented certificate.
  ///
  /// Only allows loopback connections (`localhost`, `127.0.0.1`, `::1`).
  /// Requires a loaded fingerprint and pins to it; fails closed (returns
  /// false) when no fingerprint is available so an arbitrary loopback cert
  /// can never stand in for the daemon's.
  static bool validateCert(X509Certificate cert, String host) {
    debugPrint(
      '[cert] validateCert called: host=$host, hasFingerprint=${_cachedFingerprint != null}',
    );

    // Only allow loopback connections.
    if (!AppConstants.isLoopbackHost(host)) {
      debugPrint('[cert] REJECTED: non-loopback host=$host');
      return false;
    }

    // Fail closed: without a pinned fingerprint there is no trust anchor for
    // the daemon's self-signed cert.
    final pinned = _cachedFingerprint;
    if (pinned == null) {
      debugPrint(
        '[cert] REJECTED: no pinned fingerprint available (fail closed)',
      );
      return false;
    }

    final actual = sha256.convert(cert.der).toString();
    final match = actual == pinned;
    debugPrint('[cert] Fingerprint check: match=$match');
    if (!match) {
      debugPrint('[cert] REJECTED: fingerprint mismatch');
    }
    return match;
  }
}
