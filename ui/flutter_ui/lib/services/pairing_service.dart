// NATIVE+WEB: one-shot HTTP client for the daemon's first-run pairing
// handshake (issue #59). A distribution GUI build carries NO embedded API
// key; this service exchanges the daemon's one-time pairing code for the
// per-install dev key and hands it to StorageService.
//
// Security notes:
//   - Loopback pairing keeps the desktop policy: the daemon cert must match
//     the on-disk fingerprint before the code is sent.
//   - Remote pairing (C3): the exchange is the trust bootstrap. The native
//     client captures the presented cert's sha256(DER) from the TLS handshake,
//     cross-checks it against the response's `cert_sha256` when the daemon
//     reports one, and the key + endpoint are only committed after the user
//     confirms that fingerprint in the pairing gate (see
//     [commitPairing] / [confirmFingerprint]).
//   - The code is single use: a failed retry means the code was consumed or
//     expired — the user needs a fresh code from the daemon console.
//   - desktop (kIsWeb false) auto-pairing reads the local dev key file via
//     platformService (null on web); web always pairs explicitly.
import 'package:flutter/foundation.dart' show debugPrint, kIsWeb;

import '../core/constants.dart';
import 'daemon_cert_pinner.dart'
    if (dart.library.js_interop) 'daemon_cert_pinner_stub.dart'
    if (dart.library.html) 'daemon_cert_pinner_stub.dart';
import 'pairing_http_native.dart'
    if (dart.library.js_interop) 'pairing_http_web.dart'
    if (dart.library.html) 'pairing_http_web.dart';
import 'storage_service.dart';

/// Result of one pairing attempt.
class PairingResult {
  /// True when the exchange succeeded and the returned key + endpoint are
  /// ready to be committed ([PairingService.commitPairing] for loopback, or
  /// [PairingService.confirmFingerprint] once the user confirms the observed
  /// remote cert fingerprint).
  final bool success;

  /// Human-facing (lowercase) failure reason for the pairing screen.
  final String? error;

  /// SHA-256 (lowercase hex) of the TLS certificate DER the daemon presented
  /// during this exchange, as observed on the client. Null when the exchange
  /// failed or when the platform cannot observe TLS (web).
  final String? certSha256;

  const PairingResult({required this.success, this.error, this.certSha256});
}

class PairingService {
  /// Storage the obtained key is persisted into.
  final StorageService storage;

  /// Override endpoint (defaults to the configured host/port).
  final String? host;
  final int? port;

  PairingService({required this.storage, this.host, this.port});

  /// The exchanged (not yet persisted) api key and endpoint for a successful
  /// exchange awaiting the trust commit.
  String? _pendingApiKey;
  String? _pendingHost;
  int? _pendingPort;

  /// Whether an exchange succeeded and is awaiting [commitPairing] or
  /// [confirmFingerprint]. Nothing has been written to storage yet.
  bool get hasPendingPairing => _pendingApiKey != null;

  /// Whether this client needs pairing: no key in storage AND no embedded
  /// dart-define key (the legacy dev-workflow path).
  static bool needsPairing(StorageService storage) {
    final stored = storage.getApiKey();
    if (stored != null && stored.isNotEmpty) return false;
    return AppConstants.defaultApiKey.isEmpty;
  }

  /// Exchange [code] for the dev key.
  ///
  /// Does NOT persist the key on success: the caller commits it with
  /// [commitPairing] (loopback, already trusted via the on-disk pin) or
  /// [confirmFingerprint] (remote, after the user confirmed [certSha256]).
  ///
  /// Returns a [PairingResult]; on failure [PairingResult.error] names the
  /// reason in lowercase for the pairing screen.
  Future<PairingResult> exchange(String code) async {
    final trimmed = code.trim();
    if (trimmed.isEmpty) {
      return const PairingResult(
        success: false,
        error: 'enter the one-time pairing code from the daemon console',
      );
    }

    final h = (host ?? storage.getApiHost() ?? AppConstants.defaultApiHost)
        .trim();
    final p = port ?? storage.getApiPort() ?? AppConstants.defaultApiPort;
    _clearPending();
    final uri = Uri.parse('https://$h:$p/api/v1/pair/exchange');

    final resp = await postJsonPairingWithCert(uri, {'code': trimmed});
    final body = resp.body;
    if (body == null) {
      return const PairingResult(
        success: false,
        error:
            'cannot reach the daemon - is it running on this machine, and is '
            'its certificate readable?',
      );
    }

    final error = body['error'] as String?;
    if (error != null) {
      final msg = body['message'] as String? ?? 'pairing rejected';
      return PairingResult(success: false, error: msg.toLowerCase());
    }

    final apiKey = body['api_key'] as String?;
    if (apiKey == null || apiKey.isEmpty) {
      return const PairingResult(
        success: false,
        error: 'daemon returned no key - restart the daemon and retry',
      );
    }

    final observed = resp.certSha256?.trim().toLowerCase();
    final reported = (body['cert_sha256'] as String?)?.trim().toLowerCase();
    if (reported != null && reported.isNotEmpty) {
      // The daemon reported its cert fingerprint: it MUST agree with the TLS
      // certificate this client actually saw, or something is impersonating
      // the daemon.
      if (observed == null || reported != observed) {
        debugPrint('[pairing] cert_sha256 mismatch - refusing to pair');
        return const PairingResult(
          success: false,
          error:
              'daemon certificate fingerprint mismatch - refusing to pair, '
              'check you are on the right network',
        );
      }
    }

    final loopback = AppConstants.isLoopbackHost(h);
    if (!loopback && observed == null) {
      // Remote hosts are only trusted by pinned fingerprint. Without an
      // observed TLS fingerprint there is nothing to confirm, so fail closed.
      return const PairingResult(
        success: false,
        error:
            'could not read the daemon certificate fingerprint - remote '
            'pairing needs a direct tls connection to the daemon',
      );
    }

    _pendingApiKey = apiKey;
    _pendingHost = h;
    _pendingPort = p;
    debugPrint(
      '[pairing] exchange ok (host=$h, fingerprint=${observed != null})',
    );
    return PairingResult(success: true, certSha256: observed);
  }

  /// Commit the exchanged key and endpoint to storage.
  ///
  /// Used for loopback pairing, where the daemon cert was already verified
  /// against the on-disk fingerprint during the exchange. No paired
  /// fingerprint is stored (the disk pin stays the loopback trust anchor).
  Future<void> commitPairing() async {
    final key = _pendingApiKey;
    if (key == null) return;
    final h = _pendingHost;
    final p = _pendingPort;
    await storage.setApiKey(key);
    if (h != null) await storage.setApiHost(h);
    if (p != null) await storage.setApiPort(p);
    _clearPending();
    debugPrint('[pairing] key obtained and stored');
  }

  /// Store the user-confirmed [certSha256] as the trust anchor for the paired
  /// host, then commit the exchanged key and endpoint.
  ///
  /// Called only after the pairing gate showed the observed fingerprint to
  /// the user and the user confirmed it. On iOS/macOS the fingerprint lands
  /// in the platform keychain (flutter_secure_storage via [DaemonCertPinner]).
  Future<void> confirmFingerprint(String certSha256) async {
    final h = _pendingHost;
    if (h == null) return;
    await DaemonCertPinner.setPairedFingerprint(h, certSha256);
    await commitPairing();
  }

  /// Drop a pending exchange without storing anything (user declined the
  /// fingerprint, or the gate was dismissed).
  Future<void> discardPendingPairing() async {
    _clearPending();
  }

  void _clearPending() {
    _pendingApiKey = null;
    _pendingHost = null;
    _pendingPort = null;
  }

  /// Auto-pair on desktop by reading the daemon's local dev key file
  /// ($HOME/.meept/dev_key, honoring MEEPT_HOME). NEVER on web: the browser
  /// has no filesystem, so web clients always pair explicitly with a code.
  ///
  /// Returns true when a key was found and stored.
  Future<bool> autoPairFromLocalKeyFile() async {
    if (kIsWeb) return false;
    // Delegate to the storage layer's existing dev-key-file read
    // (platformService returns null home on web).
    final key = await storage.tryReadDevKeyFile();
    if (key == null || key.isEmpty) return false;
    await storage.setApiKey(key);
    debugPrint('[pairing] paired from local dev key file');
    return true;
  }
}

// The minimal POST lives in the conditional-import split files
// (pairing_http_native.dart / pairing_http_web.dart) so no dart:io import
// lands in the web build.
