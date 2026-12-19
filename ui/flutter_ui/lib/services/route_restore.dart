// Route persistence + startup restore (ui-view-restore leaf 02; master
// contracts C1 wire schema + C3 Flutter ownership; features F3 restore,
// F4 persist).
//
// Wire contract (C1):
//   GET   /api/v1/config/client -> {content: "<json5 text>"}
//   PATCH /api/v1/config/client carries the merge-patch
//       {"ui": {"last_view": {"flutter": "<route>"}}}
//   ui.restore.flutter    (bool, ABSENT = enabled)
//   ui.last_view.flutter  (string, a router path starting with "/")
//
// Resilience: restore returns null and persist logs-and-skips on ANY
// failure; neither ever throws into the caller.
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

/// Debounce window for persist-on-navigate PATCHes (~500ms; the gate tests
/// only require the PATCH to land inside a generous 700ms pump window).
const Duration _persistDebounce = Duration(milliseconds: 500);

Timer? _persistTimer;
GoRouter? _persistRouter;
SdkApiClient? _persistClient;

/// Loads the persisted Flutter route from the daemon client config.
///
/// Returns the saved router path (e.g. "/agents"), or null when
/// `ui.restore.flutter` is false, the key is absent, the value is not a
/// "/"-prefixed string, the config cannot be fetched, or the config text
/// cannot be parsed. Never throws.
Future<String?> loadRestoredRoute({SdkApiClient? client}) async {
  try {
    final api = client ?? SdkApiClient.storage();
    final content = await api.getClientConfig();
    final cfg = jsonDecode(content);
    if (cfg is! Map) return null;

    final ui = cfg['ui'];
    if (ui is! Map) return null;

    // Absent = enabled; only an explicit false disables restore.
    final restore = ui['restore'];
    if (restore is Map && restore['flutter'] == false) return null;

    final lastView = ui['last_view'];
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

/// Starts persisting every router navigation to the daemon client config
/// (PATCH `ui.last_view.flutter`, debounced).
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

/// Router listener: schedule a debounced PATCH of the new route path.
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

/// Sends the PATCH `{"ui": {"last_view": {"flutter": <path>}}}` through the
/// existing SDK client. Failures logged + swallowed.
Future<void> _persistRoute(String path) async {
  try {
    final api = _persistClient ??= SdkApiClient.storage();
    await api.setClientConfig({
      'ui': {
        'last_view': {'flutter': path},
      },
    });
  } catch (e) {
    debugPrint('[route-restore] persist failed: $e');
  }
}
