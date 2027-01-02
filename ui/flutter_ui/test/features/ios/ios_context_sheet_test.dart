// Gate tests for the iOS context bottom sheet: showIosContextSheet(context)
// opens a modal sheet with the five ContextTab tabs (session, plans,
// branches, trace, changes) and tapping a tab switches the body to that
// tab's shared drawer body.
//
// Frozen handles:
//   the sheet title reads 'context'; the five tab labels are the lowercase
//   ContextTab names; the bodies are the shared drawer bodies, so their
//   existing keys hold inside the sheet: drawer-session-overview,
//   drawer-branches-no-plan, drawer-trace-empty, drawer-changes-body.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/home/widgets/context_drawer.dart'
    show ContextTab;
import 'package:meept_ui/features/ios/ios_context_sheet.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 65445);

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async =>
      const <String, dynamic>{};
}

Session _session(String id) => Session(
  id: id,
  title: 'probe',
  createdAt: DateTime(2026, 12, 20, 10),
  lastActivity: DateTime(2026, 12, 20, 11),
);

class _SheetHost extends StatelessWidget {
  const _SheetHost();

  @override
  Widget build(BuildContext context) {
    return Scaffold(
      body: Center(
        child: Builder(
          builder: (context) => TextButton(
            key: const ValueKey('open-ios-context-sheet'),
            onPressed: () => showIosContextSheet(context),
            child: const Text('open sheet'),
          ),
        ),
      ),
    );
  }
}

Future<ProviderContainer> _pumpHost(WidgetTester tester) async {
  final client = _StubSdkClient();
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      activeSessionProvider.overrideWith((ref) => _session('s1')),
      // Seeded empty plan notifier (no websocket): the plans and branches
      // tabs resolve to their empty states deterministically.
      planProvider.overrideWith((ref) => PlanNotifier(sdkClient: client)),
    ],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: _SheetHost()),
    ),
  );
  await tester.pump();
  return container;
}

/// Opens the sheet and lets the modal transition finish (bounded pumps: never
/// pumpAndSettle on a page that may mount a timer or blinking composer).
Future<void> _openSheet(WidgetTester tester) async {
  await tester.tap(find.byKey(const ValueKey('open-ios-context-sheet')));
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

/// Tears the tree down so the trace/changes activation timers are cancelled
/// by dispose, then flushes a few seconds of fake time.
Future<void> _tearDownSheet(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox());
  await tester.pumpAndSettle(const Duration(seconds: 3));
  expect(tester.takeException(), isNull);
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('ContextTab exposes session, plans, branches, trace, changes', () {
    expect(ContextTab.values.map((t) => t.name).toList(), [
      'session',
      'plans',
      'branches',
      'trace',
      'changes',
    ]);
  });

  testWidgets('showIosContextSheet opens a modal sheet titled context with '
      'all five tabs and the session body first', (tester) async {
    await _pumpHost(tester);
    await _openSheet(tester);

    expect(find.text('context'), findsOneWidget);
    for (final tab in ContextTab.values) {
      expect(
        find.text(tab.name),
        findsOneWidget,
        reason: 'ContextTab.${tab.name} tab label must be visible',
      );
    }
    expect(
      find.byKey(const ValueKey('drawer-session-overview')),
      findsOneWidget,
      reason: 'the default tab renders the shared session body',
    );

    await _tearDownSheet(tester);
  });

  testWidgets('tapping a tab switches the sheet body', (tester) async {
    await _pumpHost(tester);
    await _openSheet(tester);
    expect(
      find.byKey(const ValueKey('drawer-session-overview')),
      findsOneWidget,
    );

    // plans: shared plan body, empty state (no active plan).
    await tester.tap(find.text('plans'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.byKey(const ValueKey('drawer-session-overview')), findsNothing);
    expect(find.text('no active plan'), findsOneWidget);

    // branches: shared branches body with no active plan.
    await tester.tap(find.text('branches'));
    await tester.pump();
    expect(find.text('no active plan'), findsNothing);
    expect(
      find.byKey(const ValueKey('drawer-branches-no-plan')),
      findsOneWidget,
    );

    // trace: shared trace body, pre-fetch empty state.
    await tester.tap(find.text('trace'));
    await tester.pump();
    expect(find.byKey(const ValueKey('drawer-branches-no-plan')), findsNothing);
    expect(find.byKey(const ValueKey('drawer-trace-empty')), findsOneWidget);

    // changes: shared changes body.
    await tester.tap(find.text('changes'));
    await tester.pump();
    expect(find.byKey(const ValueKey('drawer-trace-empty')), findsNothing);
    expect(find.byKey(const ValueKey('drawer-changes-body')), findsOneWidget);

    await _tearDownSheet(tester);
  });
}
