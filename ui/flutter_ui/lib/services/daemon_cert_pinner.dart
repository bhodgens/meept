// NATIVE-ONLY FILE: Reads TLS certificate fingerprints from filesystem.
// Web has no filesystem access; certificate pinning is handled by the browser.
import 'dart:convert';
import 'dart:io';

import 'package:crypto/crypto.dart';
import 'package:flutter/foundation.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import '../core/constants.dart';

/// Validates the daemon's self-signed TLS certificate.
///
/// The daemon serves a self-signed certificate whose fingerprint is read from
/// disk (`$MEEPT_HOME` / `$HOME/.meept` cert layouts). There is no other trust
/// anchor for it, so the only safe policy is: loopback hosts only, pinned to
/// the on-disk fingerprint, and FAIL CLOSED when no fingerprint is available.
///
/// Strategy:
/// 1. Loopback hosts (`localhost`, `127.0.0.1`, `::1`) keep the desktop
///    policy unchanged — pinned to the on-disk fingerprint, fail closed when
///    it is missing.
/// 2. Remote (C3): a non-loopback host is accepted ONLY when the user paired
///    with it and confirmed its certificate fingerprint in the pairing gate.
///    The confirmed fingerprint ([setPairedFingerprint]) is stored per host in
///    the platform keychain (flutter_secure_storage) when available and must
///    match the presented cert's `sha256(DER)`; any other non-loopback host
///    fails closed.
/// 3. If the desktop fingerprint could not be loaded (missing/unreadable cert
///    file, sandbox denial), a loopback certificate is REJECTED. Accepting an
///    arbitrary loopback certificate would let any local process that wins the
///    loopback bind race impersonate the daemon and harvest credentials
///    (pairing code, API key). The macOS release entitlements intentionally
///    keep the cert files readable (`macos/Runner/*.entitlements`), so this
///    fallback is only reached when the daemon cert genuinely does not exist
///    yet.
class DaemonCertPinner {
  static String? _cachedFingerprint;
  static bool _loadAttempted = false;

  /// Paired (remote) certificate fingerprints keyed by normalized host.
  static final Map<String, String> _paired = <String, String>{};

  /// Secure-storage key prefix for paired fingerprints. One entry per host so
  /// a host's trust anchor can be rotated or revoked independently.
  static const String _pairedKeyPrefix = 'meept.paired_cert_sha256.';

  static FlutterSecureStorage? _secureStore;
  static bool _pairedLoaded = false;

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
  ///
  /// Also clears the in-memory paired-fingerprint cache so tests stay
  /// isolated; keychain entries written by [setPairedFingerprint] are left in
  /// place (they are reloaded by [loadPairedFingerprints]).
  static void invalidate() {
    _cachedFingerprint = null;
    _loadAttempted = false;
    _paired.clear();
    _pairedLoaded = false;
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

  // ------ Paired (remote) fingerprints (C3) ------

  static String _normalizeHost(String host) {
    var h = host.trim().toLowerCase();
    if (h.startsWith('[') && h.endsWith(']')) {
      h = h.substring(1, h.length - 1);
    }
    return h;
  }

  static String _pairedStoreKey(String normalizedHost) =>
      '$_pairedKeyPrefix$normalizedHost';

  static FlutterSecureStorage _secureStorage() =>
      _secureStore ??= const FlutterSecureStorage(
        aOptions: AndroidOptions(encryptedSharedPreferences: true),
        iOptions: IOSOptions(
          accessibility: KeychainAccessibility.first_unlock_this_device,
        ),
        mOptions: MacOsOptions(
          accessibility: KeychainAccessibility.first_unlock_this_device,
        ),
      );

  /// Load paired fingerprints from secure storage into the in-memory cache so
  /// the synchronous TLS callbacks ([validateCert] / [verifyPaired]) can verify
  /// a remote daemon after an app relaunch.
  ///
  /// Never throws: when secure storage is unavailable (plugin missing, test
  /// process without a channel handler, locked keychain) the cache simply
  /// stays whatever [setPairedFingerprint] put in it and verification fails
  /// closed.
  static Future<void> loadPairedFingerprints() async {
    if (_pairedLoaded || kIsWeb) return;
    try {
      final all = await _secureStorage().readAll();
      for (final entry in all.entries) {
        if (entry.key.startsWith(_pairedKeyPrefix)) {
          final host = entry.key.substring(_pairedKeyPrefix.length);
          _paired[host] = entry.value.trim().toLowerCase();
        }
      }
      _pairedLoaded = true;
    } catch (e) {
      debugPrint('[cert] paired fingerprint load failed: $e');
    }
  }

  /// Pin [sha256Hex] as the trusted certificate fingerprint for [host].
  ///
  /// Called ONLY after the pairing gate showed the observed TLS fingerprint
  /// to the user and the user confirmed it. The fingerprint is cached in
  /// memory and persisted to the platform keychain via flutter_secure_storage
  /// when available (iOS/macOS). There is deliberately NO plaintext
  /// SharedPreferences fallback: if the keychain is unavailable the pin lives
  /// for this process only and the host must be re-confirmed next launch.
  static Future<void> setPairedFingerprint(
    String host,
    String sha256Hex,
  ) async {
    final normalized = _normalizeHost(host);
    final fingerprint = sha256Hex.trim().toLowerCase();
    _paired[normalized] = fingerprint;
    if (kIsWeb) return;
    try {
      await _secureStorage().write(
        key: _pairedStoreKey(normalized),
        value: fingerprint,
      );
      debugPrint('[cert] paired fingerprint stored for $normalized');
    } catch (e) {
      debugPrint('[cert] paired fingerprint write failed for $normalized: $e');
    }
  }

  /// The stored paired fingerprint for [host], or null when the host has not
  /// been paired. Reads the in-memory cache first, then the platform keychain.
  static Future<String?> pairedFingerprint(String host) async {
    final normalized = _normalizeHost(host);
    final cached = _paired[normalized];
    if (cached != null) return cached;
    await loadPairedFingerprints();
    return _paired[normalized];
  }

  /// Synchronous view of the in-memory paired-fingerprint cache (no I/O).
  /// Null when [host] has no paired fingerprint loaded in this process.
  static String? pairedFingerprintSync(String host) =>
      _paired[_normalizeHost(host)];

  /// Whether [certDer] is the certificate pinned for [host] during pairing.
  ///
  /// Fail closed: returns false when no paired fingerprint is stored for the
  /// host, when the host has no entry, or when the sha256(DER) differs.
  static bool verifyPaired(String host, Uint8List certDer) {
    final pinned = _paired[_normalizeHost(host)];
    if (pinned == null) {
      debugPrint('[cert] verifyPaired: no paired fingerprint for $host');
      return false;
    }
    final actual = sha256.convert(certDer).toString();
    final match = actual == pinned;
    debugPrint('[cert] verifyPaired match=${match.toString()} for $host');
    return match;
  }

  /// Validate a presented certificate.
  ///
  /// Loopback hosts (`localhost`, `127.0.0.1`, `::1`): requires the on-disk
  /// fingerprint and pins to it; fails closed when it is unavailable so an
  /// arbitrary loopback cert can never stand in for the daemon's.
  ///
  /// Non-loopback hosts: accepted ONLY when a paired fingerprint was stored
  /// for the host via [setPairedFingerprint] and it matches the presented
  /// cert; fails closed otherwise.
  static bool validateCert(X509Certificate cert, String host) {
    debugPrint(
      '[cert] validateCert called: host=$host, hasFingerprint=${_cachedFingerprint != null}',
    );

    if (!AppConstants.isLoopbackHost(host)) {
      final ok = verifyPaired(host, cert.der);
      debugPrint(
        '[cert] ${ok ? 'ACCEPTED' : 'REJECTED'}: non-loopback host=$host (paired pin ${ok ? 'match' : 'missing/mismatch'})',
      );
      return ok;
    }

    // Loopback keeps the desktop policy unchanged. Fail closed: without a
    // pinned fingerprint there is no trust anchor for the daemon's self-signed
    // cert.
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
