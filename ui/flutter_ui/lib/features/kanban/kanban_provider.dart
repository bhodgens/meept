// Riverpod seam for the kanban bridge (leaf 05/04). Kept inside
// features/kanban/ so the board view (05/05) can import it without this
// leaf touching the shared providers.dart registry — register the export
// there when 05/05 wires the view.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../core/constants.dart';
import '../../providers/providers.dart';
import 'kanban_service.dart';

/// The sidecar bridge. Connect config comes from the same persisted
/// settings every other feature uses (host + bearer/api key via
/// StorageService; pairing and dev-key plumbing live elsewhere and this
/// service only ever accepts an injected token). The sidecar port is NOT
/// the daemon port: C7 defaults the gateway to 127.0.0.1:8790 and there is
/// no persisted override yet, so the default stands.
///
/// Security: the bridge is loopback-only (the sidecar has no TLS and the
/// bearer token is the installation dev key). [KanbanService] refuses a
/// non-loopback host itself — REST throws a connection error and the event
/// stream reports a linkError without dialing — so a LAN host set in
/// settings can never receive the key.
final kanbanServiceProvider = Provider<KanbanService>((ref) {
  final storage = ref.watch(storageProvider);
  // SEC-3 (#512): rebuild the bridge when the API key rotates or clears so a
  // captured bearer token never outlives the credential it came from.
  ref.watch(storageIdentityRevisionProvider);
  final host = storage.getApiHost() ?? AppConstants.defaultApiHost;
  final token = storage.getApiKey();
  final service = KanbanService(
    host: host,
    port: KanbanService.defaultSidecarPort,
    bearerToken: (token == null || token.isEmpty) ? null : token,
  );
  ref.onDispose(service.dispose);
  return service;
});
