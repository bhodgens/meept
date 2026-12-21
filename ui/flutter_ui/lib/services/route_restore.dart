// Route persistence + startup restore (ui-view-restore leaf 02; issue #299
// fix A moved the volatile route state out of client.json5 into the
// machine-owned ui-state.json5, served by the daemon at
// /api/v1/config/ui-state).
//
// Wire contract:
//   GET /api/v1/config/client   -> {content: "<json5 text>"}  (restore GATE:
//                                  ui.restore.flutter, bool, absent = enabled)
//   GET /api/v1/config/ui-state -> {content: "<json5 text>"}  (saved views:
//                                  {"last_view": {"tui": ..., "flutter": "<route>"}})
//   PUT  /api/v1/config/ui-state <- {"content": "<json5 text>"} (whole-file
//                                  replace; the file is machine-owned, so a
//                                  read-modify-write PUT is lossless and the
//                                  tui sibling key survives)
//
// The saved route is a router path starting with "/". Resilience: restore
// returns null and persist logs-and-skips on ANY failure; neither ever
// throws into the caller.
import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';
import 'package:go_router/go_router.dart';

import '../core/router.dart' as core_router;
import 'sdk_client.dart';

// The gate tests (test/services/route_restore_test.dart) pin buildRouter on
// this module's surface; it lives in core/router.dart next to the route
// table, so re-export it here.
export '../core/router.dart' show buildRouter;

/// Module-level restore seam (C3 option A): main() seeds this from
/// [loadRestoredRoute] before the router is first built; the router's
/// initialLocation reads it, falling back to '/'.
String? gRestoredRoute;

/// Debounce window for persist-on-navigate PUTs (~500ms; the tests
/// only require the PUT to land inside a generous pump window).
const Duration _persistDebounce = Duration(milliseconds: 500);

Timer? _persistTimer;
GoRouter? _persistRouter;
SdkApiClient? _persistClient;

/// Loads the persisted Flutter route from the machine-owned ui-state store.
///
/// Returns the saved router path (e.g. "/agents"), or null when
/// `ui.restore.flutter` (from the client config) is false, the state file
/// has no `last_view.flutter`, the value is not a "/"-prefixed string, the
/// API cannot be fetched, or the text cannot be parsed. Never throws.
Future<String?> loadRestoredRoute({SdkApiClient? client}) async {
  try {
    final api = client ?? SdkApiClient.storage();

    // The restore GATE stays in the user's hand-edited client.json5.
    try {
      final content = await api.getClientConfig();
      final cfg = jsonDecode(content);
      if (cfg is Map) {
        final ui = cfg['ui'];
        if (ui is Map) {
          final restore = ui['restore'];
          // Absent = enabled; only an explicit false disables restore.
          if (restore is Map && restore['flutter'] == false) return null;
        }
      }
    } catch (e) {
      // A failed gate fetch is not fatal: fall through to the state read,
      // which may still hold a valid route. The gate only ever DISABLES.
      debugPrint('[route-restore] gate fetch skipped: $e');
    }

    final stateContent = await api.getUIState();
    final state = jsonDecode(stateContent);
    if (state is! Map) return null;
    final lastView = state['last_view'];
    if (lastView is! Map) return null;
    final route = lastView['flutter'];
    if (route is! String) return null;
    if (!route.startsWith('/')) return null;
    return route;
  } catch (e) {
    debugPrint('[route-restore] restore skipped: $e');
    return null;
  }
}

/// Starts persisting every router navigation to the machine-owned ui-state
/// store (PUT `last_view.flutter`, debounced).
///
/// [router] defaults to the app's global router; [client] defaults to the
/// storage-backed [SdkApiClient], constructed lazily on the first persist.
/// Failures are logged and swallowed.
void attachRoutePersistence({GoRouter? router, SdkApiClient? client}) {
  try {
    _persistRouter = router ?? core_router.router;
    _persistClient = client;
    // GoRouter itself is not a Listenable in go_router 14, and the
    // delegate only fires when a Router widget is mounted. The route
    // information provider notifies synchronously on every go()/push(),
    // mounted tree or not, so it is the robust listen point.
    _persistRouter!.routeInformationProvider.addListener(_onRouteChanged);
  } catch (e) {
    debugPrint('[route-restore] persist attach skipped: $e');
  }
}

/// Router listener: schedule a debounced PUT of the new route path.
void _onRouteChanged() {
  final router = _persistRouter;
  if (router == null) return;
  // Persist the route PATH only - query-param churn (e.g. a session deep
  // link landing on "/" with params) is not meaningful view state.
  String path;
  try {
    path = Uri.parse(router.routeInformationProvider.value.uri.toString()).path;
  } catch (e) {
    debugPrint('[route-restore] unpersistable location: $e');
    return;
  }
  if (path.isEmpty || !path.startsWith('/')) return;

  _persistTimer?.cancel();
  _persistTimer = Timer(_persistDebounce, () => _persistRoute(path));
}

/// Read-modify-write of the ui-state store: fetch the current file, set
/// `last_view.flutter` to [path], PUT the whole thing back. The read-modify-
/// write keeps the TUI's `last_view.tui` sibling key alive; the last-writer-
/// wins race between the two clients is accepted by the machine-owned-file
/// contract (issue #299 fix A). Failures logged + swallowed.
Future<void> _persistRoute(String path) async {
  try {
    final api = _persistClient ??= SdkApiClient.storage();

    var state = <String, dynamic>{};
    try {
      final content = await api.getUIState();
      final decoded = jsonDecode(content);
      if (decoded is Map) state = Map<String, dynamic>.from(decoded);
    } catch (e) {
      // Unreadable/absent store: start from an empty object rather than
      // skipping the persist — the write itself will create the file.
      debugPrint('[route-restore] state read skipped: $e');
    }

    final lastView = state['last_view'];
    final lv = lastView is Map
        ? Map<String, dynamic>.from(lastView)
        : <String, dynamic>{};
    lv['flutter'] = path;
    state['last_view'] = lv;

    await api.setUIState(jsonEncode(state));
  } catch (e) {
    debugPrint('[route-restore] persist failed: $e');
  }
}
