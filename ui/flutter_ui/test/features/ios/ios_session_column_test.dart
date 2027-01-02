// iOS session column touch parity (leaf 02-ios-shell/06-session-column-touch;
// master C1 isIosPlatform, C7 kIosTouchTarget 44).
//
// Pins the touch adaptations on SessionColumn + CollectionsLane:
//   * iOS: every header control (sessions|collections lane tabs, search, +,
//     <<, filter summary line, group +/- collapse, group `i`) is at least
//     44x44;
//   * no RenderFlex overflow at 390pt or the 280pt landscape column width,
//     and long row titles stay on one ellipsized line;
//   * lane tab switch shows the collections lane, its rows are 44pt tall, and
//     picking a collection filters the feed to its members;
//   * the filter summary line still opens the filter popover (44pt controls);
//   * group collapse still hides the group's session rows;
//   * desktop (macOS) keeps the compact lane-tab height (no 44pt floor).
import 'package:flutter/foundation.dart'
    show TargetPlatform, debugDefaultTargetPlatformOverride;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/features/ios/ios_shell_state.dart'
    show kIosTouchTarget;
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/models/collection.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/session_notifier.dart' show SessionNotifier;

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _StubClient extends HermeticSdkClient {
  _StubClient({this.collections = const <Collection>[]})
    : super(host: 'localhost', port: 65443);

  final List<Collection> collections;

  @override
  Future<List<Collection>> listCollections() async => collections;
}

const String _longTitle =
    'a very long session title that must ellipsize at narrow widths';

/// Three sessions in two projects: alpha carries two (one long title), beta
/// carries one. Two collections: `work` holds s1, `side project` holds s3.
List<Session> _sessions() => [
  Session(
    id: 's1',
    title: _longTitle,
    createdAt: DateTime(2026, 12, 25, 9),
    lastActivity: DateTime(2026, 12, 25, 10),
    projectId: 'proj-alpha',
    projectPath: '/repo/alpha',
    messageCount: 4,
  ),
  Session(
    id: 's2',
    title: 'alpha second session',
    createdAt: DateTime(2026, 12, 25, 8),
    lastActivity: DateTime(2026, 12, 25, 8, 30),
    projectId: 'proj-alpha',
    projectPath: '/repo/alpha',
    messageCount: 0,
  ),
  Session(
    id: 's3',
    title: 'beta first session',
    createdAt: DateTime(2026, 12, 24, 9),
    lastActivity: DateTime(2026, 12, 24, 10),
    projectId: 'proj-beta',
    projectPath: '/repo/beta',
  ),
];

List<Collection> _collections() => const [
  Collection(
    id: 'c1',
    name: 'work',
    description: 'active work',
    memberIds: ['s1'],
  ),
  Collection(id: 'c2', name: 'side project', memberIds: ['s3']),
];

/// Mounts [SessionColumn] at [width] with the platform override scoped to the
/// testWidgets body (addTearDown runs before binding.postTest's invariant
/// check on flutter 3.50.1).
Future<ProviderContainer> _pumpColumn(
  WidgetTester tester, {
  required double width,
  TargetPlatform platform = TargetPlatform.iOS,
  List<Session>? sessions,
  Map<String, SessionRunStatus> runStates = const {},
}) async {
  debugDefaultTargetPlatformOverride = platform;
  addTearDown(() {
    debugDefaultTargetPlatformOverride = null;
  });
  tester.view.physicalSize = Size(width, 844);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final client = _StubClient(collections: _collections());
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
      ),
      activeProjectProvider.overrideWith(
        (_) => const Project(
          id: 'proj-alpha',
          name: 'alpha',
          localPath: '/repo/alpha',
        ),
      ),
    ],
  );
  addTearDown(container.dispose);

  container
      .read(sessionProvider.notifier)
      .updateSessions(sessions ?? _sessions());
  await container.read(sessionProvider.notifier).loadCollections();
  if (runStates.isNotEmpty) {
    container.read(sessionRunStatusProvider.notifier).state = runStates;
  }

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(width: width, child: const SessionColumn()),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

/// The control behind [key] exists and is at least [kIosTouchTarget] in both
/// axes.
void _expectTouchTarget(WidgetTester tester, String key) {
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget, reason: 'control $key must exist');
  final size = tester.getSize(finder);
  expect(
    size.width,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: '$key width ${size.width} < $kIosTouchTarget',
  );
  expect(
    size.height,
    greaterThanOrEqualTo(kIosTouchTarget),
    reason: '$key height ${size.height} < $kIosTouchTarget',
  );
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  test('C7 touch target constant is 44', () {
    expect(kIosTouchTarget, 44);
  });

  for (final width in const [390.0, 280.0]) {
    final label = '${width.toInt()}pt';

    group('iOS session column at $label', () {
      testWidgets('header controls are 44x44 and build without overflow', (
        tester,
      ) async {
        await _pumpColumn(tester, width: width);
        expect(
          tester.takeException(),
          isNull,
          reason: 'no RenderFlex overflow at $label',
        );

        _expectTouchTarget(tester, 'session-lane-sessions');
        _expectTouchTarget(tester, 'session-lane-collections');
        _expectTouchTarget(tester, 'session-search');
        _expectTouchTarget(tester, 'session-new');
        _expectTouchTarget(tester, 'session-column-collapse');
        _expectTouchTarget(tester, 'session-filter-button');
        _expectTouchTarget(tester, 'session-group-alpha-collapse');
        _expectTouchTarget(tester, 'session-group-alpha-info');

        // Rows stay tappable and long titles stay on one ellipsized line.
        final row = find.byKey(const ValueKey('session-row-s1'));
        expect(row, findsOneWidget);
        expect(
          tester.getSize(row).height,
          greaterThanOrEqualTo(kIosTouchTarget),
        );
        final title = tester.widget<Text>(
          find.descendant(of: row, matching: find.text(_longTitle)),
        );
        expect(title.maxLines, 1);
        expect(title.overflow, TextOverflow.ellipsis);
      });

      testWidgets('collections lane tab shows the collections lane with 44pt '
          'rows', (tester) async {
        await _pumpColumn(tester, width: width);

        await tester.tap(
          find.byKey(const ValueKey('session-lane-collections')),
        );
        await tester.pumpAndSettle();

        expect(
          tester.takeException(),
          isNull,
          reason: 'no RenderFlex overflow on the collections lane at $label',
        );
        expect(find.byKey(const ValueKey('collections-lane')), findsOneWidget);
        expect(find.byKey(const ValueKey('collection-row-c1')), findsOneWidget);
        expect(find.byKey(const ValueKey('collection-row-c2')), findsOneWidget);
        _expectTouchTarget(tester, 'collection-row-c1');
        _expectTouchTarget(tester, 'collection-row-c2');

        // Picking a collection filters the feed to its members.
        await tester.tap(find.byKey(const ValueKey('collection-row-c1')));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('session-row-s1')), findsOneWidget);
        expect(find.byKey(const ValueKey('session-row-s2')), findsNothing);

        // Switching back to the sessions lane shows the whole feed again.
        await tester.tap(find.byKey(const ValueKey('session-lane-sessions')));
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('collections-lane')), findsNothing);
        expect(find.byKey(const ValueKey('session-row-s2')), findsOneWidget);
      });

      testWidgets('filter summary opens the popover with 44pt controls', (
        tester,
      ) async {
        await _pumpColumn(tester, width: width);

        expect(
          find.byKey(const ValueKey('session-filter-panel')),
          findsNothing,
        );
        await tester.tap(find.byKey(const ValueKey('session-filter-button')));
        await tester.pumpAndSettle();

        expect(
          tester.takeException(),
          isNull,
          reason: 'no RenderFlex overflow in the popover at $label',
        );
        expect(
          find.byKey(const ValueKey('session-filter-panel')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-origin-filter')),
          findsOneWidget,
        );
        expect(find.byKey(const ValueKey('session-grouping')), findsOneWidget);
        _expectTouchTarget(tester, 'session-filter-needs-review');
        _expectTouchTarget(tester, 'session-origin-filter');
        _expectTouchTarget(tester, 'session-grouping');
        _expectTouchTarget(tester, 'session-filter-close');

        await tester.tap(find.byKey(const ValueKey('session-filter-close')));
        await tester.pumpAndSettle();
        expect(
          find.byKey(const ValueKey('session-filter-panel')),
          findsNothing,
        );
      });

      testWidgets('group collapse hides its rows without overflowing', (
        tester,
      ) async {
        await _pumpColumn(
          tester,
          width: width,
          runStates: const {
            's1': SessionRunStatus.running,
            's2': SessionRunStatus.error,
          },
        );
        expect(find.byKey(const ValueKey('session-row-s1')), findsOneWidget);
        expect(find.byKey(const ValueKey('session-row-s2')), findsOneWidget);

        await tester.tap(
          find.byKey(const ValueKey('session-group-alpha-collapse')),
        );
        await tester.pumpAndSettle();

        expect(
          tester.takeException(),
          isNull,
          reason: 'collapsed header must not overflow at $label',
        );
        final header = find.byKey(const ValueKey('session-group-alpha'));
        expect(header, findsOneWidget);
        expect(tester.getSize(header).width, lessThanOrEqualTo(width));
        expect(
          find.byKey(const ValueKey('session-group-alpha-badge-running')),
          findsOneWidget,
        );
        expect(
          find.byKey(const ValueKey('session-group-alpha-badge-error')),
          findsOneWidget,
        );
        expect(find.byKey(const ValueKey('session-row-s1')), findsNothing);
        expect(find.byKey(const ValueKey('session-row-s2')), findsNothing);
        // Other groups stay visible.
        expect(find.byKey(const ValueKey('session-row-s3')), findsOneWidget);

        // Expanding restores the rows.
        await tester.tap(
          find.byKey(const ValueKey('session-group-alpha-collapse')),
        );
        await tester.pumpAndSettle();
        expect(find.byKey(const ValueKey('session-row-s1')), findsOneWidget);
      });
    });
  }

  group('desktop keeps the compact header', () {
    testWidgets('macOS lane tabs are not forced to the 44pt iOS floor', (
      tester,
    ) async {
      await _pumpColumn(
        tester,
        width: kSessionColumnWidth,
        platform: TargetPlatform.macOS,
      );
      expect(tester.takeException(), isNull);

      final tab = find.byKey(const ValueKey('session-lane-sessions'));
      expect(tab, findsOneWidget);
      expect(
        tester.getSize(tab).height,
        lessThan(kIosTouchTarget),
        reason: 'desktop lane tabs keep their compact height',
      );
    });
  });
}
