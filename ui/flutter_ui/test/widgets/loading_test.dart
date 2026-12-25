// Loading-state system pins (owner ask 2026-12-25): the shared widgets in
// lib/widgets/loading.dart — LoadBar, InlineSpinner, LoadingNote,
// LoadingOrContent's three states, and TransientStatusLine (the visible
// feedback channel the 'new'-button contract renders through).
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/widgets/error_banner.dart';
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

  group('LoadingOrContent three-state contract', () {
    testWidgets('first load: bar + spinner, content NOT rendered', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(
          const LoadingOrContent(
            isLoading: true,
            hasContent: false,
            loadingLabel: 'loading sessions',
            content: Text('data'),
          ),
        ),
      );
      await tester.pump();

      expect(find.byKey(const ValueKey('load-bar')), findsOneWidget);
      expect(find.text('loading sessions'), findsOneWidget);
      expect(
        find.text('data'),
        findsNothing,
        reason: 'no content until the first fetch lands',
      );
    });

    testWidgets('refresh-in-place: content STAYS with a top bar', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(
          const LoadingOrContent(
            isLoading: true,
            hasContent: true,
            content: Text('stale data'),
          ),
        ),
      );
      await tester.pump();

      expect(
        find.text('stale data'),
        findsOneWidget,
        reason: 'a poll never blanks the pane',
      );
      expect(find.byKey(const ValueKey('load-bar')), findsOneWidget);
    });

    testWidgets('error without content: ErrorText + retry, not a bare '
        'exception or a blank pane', (tester) async {
      var retried = false;
      await tester.pumpWidget(
        _host(
          LoadingOrContent(
            isLoading: false,
            hasContent: false,
            error: 'http 429',
            onRetry: () => retried = true,
            content: const Text('data'),
          ),
        ),
      );
      await tester.pump();

      expect(find.byType(ErrorText), findsOneWidget);
      expect(find.textContaining('http 429'), findsOneWidget);
      expect(find.text('data'), findsNothing);

      await tester.tap(find.text('retry'));
      expect(retried, isTrue);
    });

    testWidgets('error WITH stale content: content stays visible', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(
          const LoadingOrContent(
            isLoading: false,
            hasContent: true,
            error: 'http 500',
            content: Text('stale data'),
          ),
        ),
      );
      await tester.pump();

      expect(find.text('stale data'), findsOneWidget);
    });

    testWidgets('idle with content renders just the content', (tester) async {
      await tester.pumpWidget(
        _host(
          const LoadingOrContent(
            isLoading: false,
            hasContent: true,
            content: Text('data'),
          ),
        ),
      );
      await tester.pump();

      expect(find.text('data'), findsOneWidget);
      expect(find.byKey(const ValueKey('load-bar')), findsNothing);
    });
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
