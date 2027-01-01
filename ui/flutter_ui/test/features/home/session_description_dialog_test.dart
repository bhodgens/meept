// D-09: the description editor owns its TextEditingController and disposes it
// when the dialog closes (the old free function leaked one per open). Pinned
// by opening, saving, and re-opening twice without errors, and by the save
// path still PATCHing the description.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/session_description_dialog.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

class _StubClient extends HermeticSdkClient {
  _StubClient() : super(host: 'localhost', port: 65442);

  final Map<String, String> updates = {};

  @override
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async {
    updates[sessionId] = description;
    return {};
  }
}

class _Harness extends ConsumerWidget {
  const _Harness({required this.session});

  final Session session;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return Scaffold(
      body: Center(
        child: ElevatedButton(
          key: const ValueKey('open-description-dialog'),
          onPressed: () => showEditSessionDescription(context, ref, session),
          child: const Text('open'),
        ),
      ),
    );
  }
}

void main() {
  testWidgets('description dialog prefills, saves, and reopens cleanly', (
    tester,
  ) async {
    final stub = _StubClient();
    final session = Session(
      id: 's1',
      title: 'target',
      createdAt: DateTime(2026, 12, 20, 10),
      lastActivity: DateTime(2026, 12, 20, 11),
      description: 'old desc',
    );
    await tester.pumpWidget(
      ProviderScope(
        overrides: [sdkClientProvider.overrideWithValue(stub)],
        child: MaterialApp(home: _Harness(session: session)),
      ),
    );

    for (var i = 0; i < 2; i++) {
      await tester.tap(find.byKey(const ValueKey('open-description-dialog')));
      await tester.pumpAndSettle();
      expect(find.text('edit description'), findsOneWidget);
      expect(find.text('old desc'), findsOneWidget);

      await tester.enterText(find.byType(TextField), 'new desc');
      await tester.tap(find.text('save'));
      await tester.pumpAndSettle();

      expect(find.text('edit description'), findsNothing);
    }
    // Drain the status-message auto-clear timer (2.5s).
    await tester.pump(const Duration(seconds: 3));
    expect(stub.updates['s1'], 'new desc');
  });
}
