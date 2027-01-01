// Loading-state system pins (owner ask 2026-12-25): the shared widgets in
// lib/widgets/loading.dart — LoadBar, InlineSpinner, LoadingNote and
// TransientStatusLine (the visible feedback channel the 'new'-button contract
// renders through).
//
// AMENDED 2026-12-28 (issue #501 / FQ-8): the LoadingOrContent group was
// removed with the widget. It had zero production callers (a tested helper,
// dead widget); the production-call-site gate lives in
// test/e2e/gui_legacy_removal_test.dart.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/widgets/loading.dart';

Widget _host(Widget child) => ProviderScope(
  child: MaterialApp(home: Scaffold(body: child)),
);

void main() {
  testWidgets('LoadBar renders the thin indeterminate strip', (tester) async {
    await tester.pumpWidget(
      _host(const SizedBox(width: 300, child: LoadBar())),
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('load-bar')), findsOneWidget);
    final bar = tester.widget<LinearProgressIndicator>(
      find.byType(LinearProgressIndicator),
    );
    expect(bar.value, isNull, reason: 'indeterminate while in flight');
  });

  testWidgets('InlineSpinner renders the small square spinner', (tester) async {
    await tester.pumpWidget(_host(const InlineSpinner(size: 12)));
    await tester.pump();

    final spinner = tester.widget<SizedBox>(
      find.byKey(const ValueKey('inline-spinner')),
    );
    expect(spinner.width, 12);
    expect(spinner.height, 12);
  });

  testWidgets('LoadingNote renders spinner + lowercase label', (tester) async {
    await tester.pumpWidget(_host(const LoadingNote('loading plans')));
    await tester.pump();

    expect(find.text('loading plans'), findsOneWidget);
    expect(find.byKey(const ValueKey('inline-spinner')), findsOneWidget);
  });

  testWidgets('TransientStatusLine renders the message, hides when null', (
    tester,
  ) async {
    await tester.pumpWidget(_host(const TransientStatusLine()));
    await tester.pump();
    expect(find.byKey(const ValueKey('transient-status-line')), findsNothing);
  });

  testWidgets('TransientStatusLine shows an armed message', (tester) async {
    await tester.pumpWidget(
      ProviderScope(
        overrides: [
          statusMessageProvider.overrideWith(
            (ref) => 'create failed: http 429',
          ),
        ],
        child: const MaterialApp(home: Scaffold(body: TransientStatusLine())),
      ),
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('transient-status-line')), findsOneWidget);
    expect(find.text('create failed: http 429'), findsOneWidget);
  });
}
