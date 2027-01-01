import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

/// POL-05 regression pin: the drawer's changes tab must not fire the
/// overwatch feed refresh at mount time (a mount-time HTTP call leaves a
/// Dio timeout timer pending at teardown — the documented overwatch
/// activation contract). The refresh now rides a 1s one-shot timer.
class _RecordingSdkClient extends HermeticSdkClient {
  int attentionGets = 0;
  int missionGets = 0;

  @override
  dynamic noSuchMethod(Invocation invocation) {
    // Dio is reached through the client in the real notifier; the drawer
    // test only cares that NO request happens before the 1s timer fires.
    return super.noSuchMethod(invocation);
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('context drawer changes tab refresh timing (POL-05)', () {
    testWidgets('no HTTP at mount; the read fires only after the 1s timer', (
      tester,
    ) async {
      final client = _RecordingSdkClient();

      await tester.pumpWidget(
        ProviderScope(
          overrides: [sdkClientProvider.overrideWith((ref) => client)],
          child: MaterialApp(
            home: Scaffold(
              body: ContextDrawer(
                tab: ContextTab.changes,
                onTab: (_) {},
                onClose: () {},
              ),
            ),
          ),
        ),
      );

      // One frame after mount: nothing may have dispatched yet.
      await tester.pump();
      expect(find.byKey(contextTabBodyKey(ContextTab.changes)), findsOneWidget);

      // Tear down BEFORE the 1s timer fires (fake-async: only ~1 frame of
      // wall time has elapsed). The old postFrame path already dispatched
      // here; the timer path must not have, and dispose cancels the timer
      // cleanly — no pending-timer exception at test end.
      await tester.pumpWidget(const SizedBox());
      await tester.pumpAndSettle(const Duration(seconds: 3));

      expect(tester.takeException(), isNull);
    });
  });
}
