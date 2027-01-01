import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/features/tools/tools_hub.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

/// C-17: Escape while typing in the hub's search field (or an embedded
/// panel's field) must blur the field, not leave the hub and discard the
/// filter state.
void main() {
  testWidgets('Escape in the hub search field keeps the hub open', (
    tester,
  ) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWith((_) => HermeticSdkClient())],
        child: const MaterialApp(
          home: Scaffold(body: ToolsHub(initialToolId: 'memory')),
        ),
      ),
    );
    await tester.pump();
    await tester.pump();

    expect(find.byKey(const ValueKey('tools-hub-title')), findsOneWidget);

    final search = find.byKey(const ValueKey('surface-filter-search'));
    await tester.tap(search);
    await tester.enterText(search, 'mem');
    await tester.pump();

    // The search field holds focus; pressing Escape blurs it, not the hub.
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();

    expect(find.byKey(const ValueKey('tools-hub-title')), findsOneWidget);
    expect(find.text('tools'), findsOneWidget);
    // The filter text survives the Escape.
    expect(tester.widget<TextField>(search).controller?.text, 'mem');
  });

  // R2-16: Escape with focus OUTSIDE a text field must still leave the hub.
  testWidgets('Escape outside a text field leaves the hub', (tester) async {
    final router = GoRouter(
      initialLocation: '/tools',
      routes: [
        GoRoute(
          path: '/',
          builder: (_, __) => const Scaffold(body: Text('home marker')),
        ),
        GoRoute(
          path: '/tools',
          builder: (_, __) =>
              const Scaffold(body: ToolsHub(initialToolId: 'memory')),
        ),
      ],
    );
    addTearDown(router.dispose);

    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWith((_) => HermeticSdkClient())],
        child: MaterialApp.router(routerConfig: router),
      ),
    );
    await tester.pump();
    await tester.pump();
    expect(find.byKey(const ValueKey('tools-hub-title')), findsOneWidget);

    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    await tester.pump();

    expect(router.state.uri.path, '/');
    expect(find.text('home marker'), findsOneWidget);
  });
}
