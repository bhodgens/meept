// C6 gate tests: the shared surface kit (SurfaceFilterStrip / SurfaceTopbar)
// stays responsive at phone widths via LayoutBuilder width checks - never a
// platform check that would alter desktop rendering at desktop widths.
//
// Pins:
//   * SurfaceFilterStrip at 340pt: no horizontal overflow; the fixed 220pt
//     search field (surface_kit.dart _SurfaceSearch SizedBox) shrinks or
//     stacks so the filter chips keep usable width (chip wrap >= 120pt);
//   * SurfaceFilterStrip at desktop width (900pt): the search field stays
//     220pt (C6: desktop rendering identical at desktop widths);
//   * SurfaceTopbar at 340pt with pills + primaryAction: no overflow, pills
//     wrap inside the bar, and the primary action is >=44pt tall on iOS
//     (kIosTouchTarget);
//   * SurfaceTopbarAction on desktop keeps its compact height (the 44pt iOS
//     floor must be platform-gated, never applied at desktop widths).
//
// Gate fixture law: debugDefaultTargetPlatformOverride is set inside the
// pump helper and cleared with addTearDown; bounded pumps only.
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/home/surface_kit.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart'
    show kIosTouchTarget;

const double _phoneWidth = 340;
const double _desktopWidth = 900;

const Key _searchKey = ValueKey('surface-filter-search');
const Key _chipAllKey = ValueKey('surface-chip-all');
const Key _actionKey = ValueKey('surface-topbar-action');

/// Mounts [child] left-aligned in a [width]-wide box under [platform].
Future<void> _run(
  WidgetTester tester, {
  required double width,
  required Widget child,
  required TargetPlatform platform,
  required Future<void> Function() body,
}) async {
  debugDefaultTargetPlatformOverride = platform;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = const Size(1200, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    MaterialApp(
      home: Scaffold(
        body: Align(
          alignment: Alignment.topLeft,
          child: SizedBox(width: width, child: child),
        ),
      ),
    ),
  );
  for (var i = 0; i < 4; i++) {
    await tester.pump(const Duration(milliseconds: 50));
  }
  await body();
}

Widget _filterStrip() => SurfaceFilterStrip(
  chips: const [
    SurfaceFilterChip('all', 'all'),
    SurfaceFilterChip('running', 'running'),
    SurfaceFilterChip('pending', 'pending'),
    SurfaceFilterChip('failed', 'failed'),
    SurfaceFilterChip('dead', 'dead letter'),
  ],
  active: 'all',
  onPick: (_) {},
  searchHint: 'filter by id, kind, agent…',
  trailing: [
    IconButton(
      tooltip: 'refresh',
      icon: const Icon(Icons.refresh, size: 16),
      padding: EdgeInsets.zero,
      constraints: const BoxConstraints(minWidth: 28, minHeight: 28),
      onPressed: () {},
    ),
  ],
);

Widget _topbar() => SurfaceTopbar(
  eyebrow: 'queue',
  title: 'job queue',
  pills: const [
    SurfacePill('depth', '5'),
    SurfacePill('running', '1', tone: SurfaceTone.warn),
    SurfacePill('pending', '2'),
    SurfacePill('done', '148', tone: SurfaceTone.ok),
  ],
  primaryAction: SurfaceTopbarAction(label: '+ enqueue', onPressed: () {}),
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('C6 SurfaceFilterStrip', () {
    testWidgets('at 340pt the search shrinks/stacks and the chips keep '
        'usable width (no horizontal overflow)', (tester) async {
      await _run(
        tester,
        width: _phoneWidth,
        platform: TargetPlatform.iOS,
        child: _filterStrip(),
        body: () async {
          expect(
            tester.takeException(),
            isNull,
            reason: 'no RenderFlex overflow in SurfaceFilterStrip @340',
          );
          final strip = find.byKey(const ValueKey('surface-filter'));
          expect(strip, findsOneWidget);
          final search = find.byKey(_searchKey);
          expect(search, findsOneWidget, reason: 'search field renders');
          final stripRect = tester.getRect(strip);
          final searchRect = tester.getRect(search);
          expect(
            searchRect.right,
            lessThanOrEqualTo(stripRect.right + 0.5),
            reason: 'the search field stays inside the strip',
          );

          final chipsWrap = find
              .ancestor(
                of: find.byKey(_chipAllKey),
                matching: find.byType(Wrap),
              )
              .first;
          final chipsWidth = tester.getSize(chipsWrap).width;
          expect(
            chipsWidth,
            greaterThanOrEqualTo(120.0),
            reason:
                'C6: below ~420pt the search field (fixed 220pt today) '
                'must shrink or stack so the filter chips keep usable width '
                '(chip wrap was ${chipsWidth}pt)',
          );
        },
      );
    });

    testWidgets('at desktop width 900pt the fixed 220pt search stays and '
        'nothing overflows', (tester) async {
      await _run(
        tester,
        width: _desktopWidth,
        platform: TargetPlatform.macOS,
        child: _filterStrip(),
        body: () async {
          expect(
            tester.takeException(),
            isNull,
            reason: 'no RenderFlex overflow in SurfaceFilterStrip @900',
          );
          final search = find.byKey(_searchKey);
          expect(search, findsOneWidget);
          expect(
            tester.getSize(search).width,
            closeTo(220.0, 0.5),
            reason: 'C6: desktop width keeps the current 220pt search field',
          );
          final chipsWrap = find
              .ancestor(
                of: find.byKey(_chipAllKey),
                matching: find.byType(Wrap),
              )
              .first;
          expect(
            tester.getSize(chipsWrap).width,
            greaterThan(200.0),
            reason: 'desktop keeps the chips on their own flexible row',
          );
        },
      );
    });
  });

  group('C6 SurfaceTopbar', () {
    testWidgets('at 340pt pills wrap without overflow and the topbar action '
        'is >=44pt on iOS', (tester) async {
      await _run(
        tester,
        width: _phoneWidth,
        platform: TargetPlatform.iOS,
        child: _topbar(),
        body: () async {
          expect(
            tester.takeException(),
            isNull,
            reason: 'no RenderFlex overflow in SurfaceTopbar @340',
          );
          final bar = find.byKey(const ValueKey('surface-topbar'));
          expect(bar, findsOneWidget);
          final barRect = tester.getRect(bar);

          for (final pill in const ['depth', 'running', 'pending', 'done']) {
            final pillFinder = find.byKey(ValueKey('surface-pill-$pill'));
            expect(pillFinder, findsOneWidget, reason: 'pill $pill renders');
            final rect = tester.getRect(pillFinder);
            expect(
              rect.right,
              lessThanOrEqualTo(barRect.right + 0.5),
              reason: 'C6: pill $pill must wrap inside the 340pt topbar',
            );
          }

          final action = find.byKey(_actionKey);
          expect(action, findsOneWidget, reason: 'primary action renders');
          final actionSize = tester.getSize(action);
          expect(
            actionSize.height,
            greaterThanOrEqualTo(kIosTouchTarget),
            reason:
                'C4: SurfaceTopbarAction height ${actionSize.height} < '
                '$kIosTouchTarget on iOS',
          );
        },
      );
    });

    testWidgets('on desktop the topbar action keeps its 28pt height and the '
        'bar lays out unchanged', (tester) async {
      await _run(
        tester,
        width: _desktopWidth,
        platform: TargetPlatform.macOS,
        child: _topbar(),
        body: () async {
          expect(
            tester.takeException(),
            isNull,
            reason: 'no RenderFlex overflow in SurfaceTopbar @900',
          );
          final action = find.byKey(_actionKey);
          expect(action, findsOneWidget);
          final desktopHeight = tester.getSize(action).height;
          expect(
            desktopHeight,
            lessThanOrEqualTo(28.0),
            reason:
                'C5/C6: desktop keeps the compact topbar action '
                '(height $desktopHeight must not be raised to the 44pt iOS '
                'target)',
          );
          expect(
            desktopHeight,
            lessThan(kIosTouchTarget),
            reason: 'the iOS 44pt touch floor must be isIosPlatform-gated',
          );
          expect(find.text('RAIL › QUEUE'), findsOneWidget);
          expect(find.text('job queue'), findsOneWidget);
        },
      );
    });
  });
}
