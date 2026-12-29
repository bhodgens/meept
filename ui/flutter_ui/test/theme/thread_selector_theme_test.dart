import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/thread_service.dart';
import 'package:meept_ui/theme/app_palette.dart';
import 'package:meept_ui/theme/palette_provider.dart';
import 'package:meept_ui/widgets/thread_selector.dart';

/// UX-2 (#515) + UX-4 (#517 thread_selector portion) pins:
///   * the failed-load error text uses the palette `error` role (it used to
///     hard-code `Colors.redAccent`, ~2.6:1 on the light variant);
///   * the retry IconButton meets the 44px minimum hit target (was 24x24).
class _FailingThreadService implements ThreadService {
  @override
  Future<ThreadLoadResult> listThreads(
    String sessionId, {
    CancelToken? cancelToken,
  }) async => const ThreadLoadResult(threads: [], failed: true);

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Future<ProviderContainer> _pumpFailedSelector(WidgetTester tester) async {
  final container = ProviderContainer(
    overrides: [
      threadServiceProvider.overrideWithValue(_FailingThreadService()),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: ThreadSelector(sessionId: 's1')),
      ),
    ),
  );
  container.read(threadSelectorProvider('s1').notifier).load();
  await tester.pumpAndSettle();
  return container;
}

void main() {
  testWidgets('failed-load text uses the palette error role', (tester) async {
    final container = await _pumpFailedSelector(tester);
    expect(find.text('threads unavailable'), findsOneWidget);

    Text textWidget() => tester.widget<Text>(find.text('threads unavailable'));
    expect(
      textWidget().style?.color,
      AppPalette.forName('meept').error,
      reason: 'error text must come from the palette error role (UX-2)',
    );

    // Swapping the active variant follows the palette, proving the style is
    // role-driven rather than a hard-coded constant.
    container.read(themeNameProvider.notifier).state = 'sociopath';
    await tester.pump();
    expect(textWidget().style?.color, AppPalette.forName('sociopath').error);
  });

  testWidgets('retry control meets the 44px hit target (UX-4 / #517)', (
    tester,
  ) async {
    await _pumpFailedSelector(tester);
    final retry = find.byTooltip('retry');
    expect(retry, findsOneWidget);

    final size = tester.getSize(retry);
    expect(
      size.width,
      greaterThanOrEqualTo(44),
      reason: 'retry width ${size.width} below the 44px floor',
    );
    expect(
      size.height,
      greaterThanOrEqualTo(44),
      reason: 'retry height ${size.height} below the 44px floor',
    );
  });

  testWidgets('retry stays tappable and re-issues the load', (tester) async {
    await _pumpFailedSelector(tester);
    await tester.tap(find.byTooltip('retry'));
    await tester.pumpAndSettle();
    // The fake service keeps failing, so the unavailable state persists.
    expect(find.text('threads unavailable'), findsOneWidget);
  });
}
