// Rate-limit absorb (2026-12-29): the connection indicator must show a subtle
// "reconnecting" chip while the SDK is retrying a 429/busy response, and clear
// it by itself when the retry chain ends. No new global overlay: the chip lives
// inside the existing connection indicator.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/connection_status.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/retry_interceptor.dart';

Widget _wrap(
  Widget child, {
  required ReconnectState state,
  bool connected = true,
}) {
  return ProviderScope(
    overrides: [
      reconnectStateProvider.overrideWith((ref) => state),
      connectionStateProvider.overrideWith((ref) => connected),
    ],
    child: MaterialApp(
      home: Scaffold(body: Center(child: child)),
    ),
  );
}

void main() {
  group('RL-06 reconnecting indicator', () {
    testWidgets('hidden while idle, shown during a retry, auto-clears', (
      tester,
    ) async {
      final state = ReconnectState();
      await tester.pumpWidget(
        _wrap(const ReconnectingIndicator(), state: state),
      );

      expect(find.text('reconnecting'), findsNothing);
      expect(
        find.byKey(const ValueKey('connection-reconnecting')),
        findsNothing,
      );

      state.beginRetry();
      await tester.pump();

      expect(
        find.byKey(const ValueKey('connection-reconnecting')),
        findsOneWidget,
      );
      expect(find.text('reconnecting'), findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsOneWidget);

      // Success at the end of the chain clears it without any user action.
      state.endRetry();
      await tester.pump();

      expect(find.text('reconnecting'), findsNothing);
      expect(
        find.byKey(const ValueKey('connection-reconnecting')),
        findsNothing,
      );
      state.dispose();
    });

    testWidgets(
      'nested retry chains keep the chip up until the last one ends',
      (tester) async {
        final state = ReconnectState();
        await tester.pumpWidget(
          _wrap(const ReconnectingIndicator(), state: state),
        );

        state.beginRetry();
        state.beginRetry();
        await tester.pump();
        expect(find.text('reconnecting'), findsOneWidget);

        state.endRetry();
        await tester.pump();
        expect(
          find.text('reconnecting'),
          findsOneWidget,
          reason: 'another request is still being retried',
        );

        state.endRetry();
        await tester.pump();
        expect(find.text('reconnecting'), findsNothing);
        state.dispose();
      },
    );

    testWidgets('the connection indicator renders the chip', (tester) async {
      final state = ReconnectState();
      await tester.pumpWidget(
        _wrap(const ConnectionStatusButton(), state: state),
      );

      expect(find.text('reconnecting'), findsNothing);

      state.beginRetry();
      await tester.pump();
      expect(
        find.text('reconnecting'),
        findsOneWidget,
        reason: 'chip is wired into the existing connection indicator',
      );

      state.endRetry();
      await tester.pump();
      expect(find.text('reconnecting'), findsNothing);

      // Unmount the ProviderScope so the connection-details periodic timer is
      // cancelled rather than tripping the pending-timer assertion.
      await tester.pumpWidget(const SizedBox.shrink());
      state.dispose();
    });
  });
}
