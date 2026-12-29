// Riverpod seam for the kanban bridge (leaf 05/04). Kept inside
// features/kanban/ so the board view (05/05) can import it without this
// leaf touching the shared providers.dart registry — register the export
// there when 05/05 wires the view.

import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/constants.dart';
import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import 'kanban_service.dart';

/// Test/client seam for the sidecar HTTP client. Production returns null so
/// [KanbanService] builds its own loopback Dio (the gateway host/port are
/// fixed by C7); tests override this with a scripted adapter to observe the
/// exact headers sent on the cleartext loopback lane.
final kanbanSidecarDioProvider = Provider<Dio?>((ref) => null);

/// Mints a short-lived, board-only bearer token from the daemon over the
/// authenticated, cert-pinned HTTPS channel (S-04 / UAC #510).
///
/// `POST /api/v1/bus/call` carries the GUI's normal daemon credential (the
/// dev key on a local desktop install / the paired key on web) over HTTPS
/// with [DaemonCertPinner] validation in [SdkApiClient]; `kanban.token.mint`
/// answers `{result: {token, grants, expires_at}}`. That minted token — NOT
/// the dev key — is what [KanbanService] presents to the cleartext-loopback
/// kanban sidecar. The token value is never logged here.
Future<KanbanBoardToken> mintKanbanBoardToken(SdkApiClient client) async {
  Response<dynamic> resp;
  try {
    resp = await client.dio.post<dynamic>(
      '/api/v1/bus/call',
      data: const {
        'method': 'kanban.token.mint',
        'params': <String, dynamic>{},
      },
    );
  } on DioException catch (e) {
    // Deliberately omit the request headers (they carry the daemon key).
    throw KanbanConnectionException(
      'cannot mint kanban board token from daemon '
      '(${e.requestOptions.uri.host}:${e.requestOptions.uri.port}): '
      '${e.message ?? 'transport failure'}',
    );
  }
  final data = resp.data;
  final envelope = data is Map ? data : null;
  final inner = envelope?['result'];
  final result = inner is Map ? Map<String, dynamic>.from(inner) : null;
  final token = result?['token'];
  final expiresRaw = result?['expires_at'];
  if (token is! String || token.isEmpty || expiresRaw is! String) {
    throw const KanbanApiException('daemon returned no kanban board token');
  }
  final expiresAt = DateTime.tryParse(expiresRaw);
  if (expiresAt == null) {
    throw const KanbanApiException(
      'daemon returned an invalid kanban board-token expiry',
    );
  }
  return KanbanBoardToken(token: token, expiresAt: expiresAt.toUtc());
}

/// The sidecar bridge. Connect config comes from the same persisted
/// settings every other feature uses (host via StorageService). The sidecar
/// port is NOT the daemon port: C7 defaults the gateway to 127.0.0.1:8790
/// and there is no persisted override yet, so the default stands.
///
/// Security (S-04): the bridge is loopback-only (the sidecar has no TLS) and
/// authenticates with a daemon-minted, short-lived, board-only token fetched
/// through [sdkClientProvider] over the pinned HTTPS daemon channel. The
/// storage API key (dev key / paired key) is NEVER handed to [KanbanService],
/// so it never appears in sidecar REST headers or WS subprotocol frames.
/// [KanbanService] still refuses a non-loopback host itself — REST throws a
/// connection error and the event stream reports a linkError without dialing.
final kanbanServiceProvider = Provider<KanbanService>((ref) {
  final storage = ref.watch(storageProvider);
  // SEC-3 (#512): rebuild the bridge when the API key rotates or clears so a
  // captured board token never outlives the daemon credential it came from.
  ref.watch(storageIdentityRevisionProvider);
  final host = storage.getApiHost() ?? AppConstants.defaultApiHost;
  final sdk = ref.watch(sdkClientProvider);
  final service = KanbanService(
    host: host,
    port: KanbanService.defaultSidecarPort,
    tokenMinter: () => mintKanbanBoardToken(sdk),
    dio: ref.watch(kanbanSidecarDioProvider),
  );
  ref.onDispose(service.dispose);
  return service;
});
