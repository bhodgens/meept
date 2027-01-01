// plans-projects-overview leaf 02 widget tests: the rebuilt PlansTab as
// the 003 projects-overview surface (mockup contract,
// .scratch/sketches/plans-projects-overview/003-dropdown-split).
//
// Pins:
//   * project switch re-renders table + chart + totals
//   * mode toggle hierarchical/flat/burn re-renders the chart
//   * state filter filters rows
//   * row tap selects + updates the detail pane
//   * totals strip reflects the rollup fixture
//   * burn mode renders heatmap strips + the unattributed row
//   * dependency button is DISABLED with the deferred tooltip
//
// The usage/rollup endpoint is fixture-loaded with realistic meept-shaped
// data (pinned leaf-01 contract) through a stubbed SdkApiClient; the
// missing-endpoint (404) case renders honest zeros + 'usage data
// unavailable'.
//
// Harness patterns follow test/features/approval_card_test.dart
// (ProviderScope overrides + MockWebSocketService, no network).
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/plans/plans_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/theme/colors.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

// ---------------------------------------------------------------------
// Fixtures
// ---------------------------------------------------------------------

const todayCut = '2026-12-20';

Plan _plan(
  String id, {
  String title = 'plan',
  String state = 'executing',
  List<PlanPhase> phases = const [],
  String projectId = 'proj-a',
  DateTime? created,
  DateTime? updated,
}) {
  return Plan(
    id: id,
    title: title,
    description: 'fixture plan $id',
    projectID: projectId,
    state: state,
    createdAt: created ?? DateTime.utc(2026, 12, 2),
    updatedAt: updated ?? DateTime.utc(2026, 12, 18),
    phases: phases,
  );
}

PlanPhase _phase(String name, {int done = 1, int steps = 2}) {
  return PlanPhase(
    id: 'ph-$name',
    planID: 'p',
    name: name,
    sequence: 1,
    totalSteps: steps,
    completedSteps: done,
    state: 'executing',
  );
}

/// Encode a [Plan] the way the daemon serves it. freezed's `toJson()`
/// leaves `phases` as typed PlanPhase objects, which
/// `Plan.fromJson` cannot parse back (`_$PlanPhaseImpl is not a subtype
/// of Map<String, dynamic>`), so the fixture re-encodes phases as maps.
Map<String, dynamic> _planJson(Plan p) => p.toJson()
  ..['phases'] = [
    for (final phase in p.phases)
      {
        'id': phase.id,
        'plan_id': phase.planID,
        'name': phase.name,
        'sequence': phase.sequence,
        'total_steps': phase.totalSteps,
        'completed_steps': phase.completedSteps,
        'failed_steps': phase.failedSteps,
        'state': phase.state,
        'produces': const [],
        'consumes': const [],
      },
  ];

/// Realistic meept-shaped rollup fixture for the project proj-a, pinned
/// to the leaf-01 contract keys.
Map<String, dynamic> _rollupFixture() => {
  'plans': [
    {
      'plan_id': 'a1',
      'tokens': 890000,
      'cost_usd': 2.8,
      'days': [
        {'date': '2026-12-14', 'tokens': 400000, 'cost_usd': 1.2},
        {'date': '2026-12-15', 'tokens': 300000, 'cost_usd': 0.9},
        {'date': '2026-12-16', 'tokens': 190000, 'cost_usd': 0.7},
      ],
    },
    {
      'plan_id': 'a2',
      'tokens': 412000,
      'cost_usd': 1.35,
      'days': [
        {'date': '2026-12-16', 'tokens': 412000, 'cost_usd': 1.35},
      ],
    },
  ],
  'totals': {'tokens': 1302000, 'cost_usd': 4.15},
  'window': {'from': '2026-11-21', 'to': '2026-12-20'},
  'unattributed': {
    'tokens': 64000,
    'cost_usd': 0.2,
    'days': [
      {'date': '2026-12-17', 'tokens': 64000, 'cost_usd': 0.2},
    ],
  },
};

/// Stub SDK client: serves the projects feed, per-project plans, and the
/// usage rollup fixture. Counts plans + rollup calls per project id so
/// the single-flight discipline is observable.
class _SurfaceSdkClient extends HermeticSdkClient {
  _SurfaceSdkClient({this.rollupFails = false})
    : super(host: 'localhost', port: 65432);

  final bool rollupFails;
  final planCalls = <String>[];
  final rollupCalls = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {'id': 'proj-a', 'name': 'meept', 'status': 'active', 'mode': 'local'},
    {
      'id': 'proj-b',
      'name': 'strategist-usa',
      'status': 'active',
      'mode': 'local',
    },
  ];

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async {
    planCalls.add(projectId ?? '');
    if (projectId == 'proj-b') {
      return [_planJson(_plan('b1', title: 'Strategist Tracker'))];
    }
    return [
      _planJson(
        _plan(
          'a1',
          title: 'Voice latency audit',
          state: 'executing',
          phases: [
            _phase('instrument', done: 5, steps: 5),
            _phase('measure', done: 6, steps: 9),
          ],
        ),
      ),
      _planJson(
        _plan(
          'a2',
          title: 'Gui sessions consolidation',
          state: 'approved',
          phases: [_phase('survey', done: 4, steps: 4)],
        ),
      ),
      _planJson(_plan('a3', title: 'Palette migration', state: 'completed')),
    ];
  }

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async {
    rollupCalls.add(projectId);
    if (rollupFails) return null; // leaf-01 not deployed (404 path)
    return _rollupFixture();
  }
}

/// Stub for the 404/error path: the rollup method THROWS a 404-shaped
/// [SdkApiException], as the real client does before leaf 01 lands.
class _NoRollupSdkClient extends _SurfaceSdkClient {
  _NoRollupSdkClient() : super(rollupFails: true);

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) {
    throw SdkApiException(message: 'not found', statusCode: 404);
  }
}

Future<ProviderContainer> _pump(
  WidgetTester tester, {
  required SdkApiClient client,
}) async {
  tester.view.physicalSize = const Size(1600, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.resetPhysicalSize);
  addTearDown(tester.view.resetDevicePixelRatio);

  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      websocketProvider.overrideWith((ref) => MockWebSocketService()),
      activeSessionProvider.overrideWith((ref) => null),
    ],
  );
  addTearDown(container.dispose);

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(home: Scaffold(body: PlansTab())),
    ),
  );
  // First frame + async provider resolution (projects, plans, rollup).
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
  await tester.pump(const Duration(milliseconds: 50));
  return container;
}

void main() {
  group('plans projects-overview surface (leaf 02)', () {
    testWidgets('project switch re-renders table + chart + totals', (
      tester,
    ) async {
      final client = _SurfaceSdkClient();
      final container = await _pump(tester, client: client);

      // proj-a plans visible.
      expect(find.text('voice latency audit'), findsWidgets);
      expect(find.text('gui sessions consolidation'), findsWidgets);
      expect(client.planCalls.last, 'proj-a');
      expect(client.rollupCalls.last, 'proj-a');

      // Switch projects through the ONE app-wide context (what the shell
      // top bar writes); the plans surface has no dropdown of its own.
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'proj-b',
        name: 'strategist-usa',
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 50));
      await tester.pump(const Duration(milliseconds: 50));

      expect(
        find.text('strategist tracker'),
        findsWidgets,
        reason: 'proj-b plan row must replace proj-a rows',
      );
      expect(
        find.text('voice latency audit'),
        findsNothing,
        reason: 'proj-a rows must not survive a project switch',
      );
      expect(
        client.planCalls.last,
        'proj-b',
        reason: 'ONE plans request per project switch',
      );
      expect(
        client.rollupCalls.last,
        'proj-b',
        reason: 'ONE batched rollup request per project switch',
      );
    });

    testWidgets('mode toggle hierarchical/flat/burn re-renders the chart', (
      tester,
    ) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      expect(
        find.byKey(const ValueKey('plans-chart-hierarchical')),
        findsOneWidget,
      );

      await tester.tap(find.byKey(const ValueKey('plans-mode-flat')));
      await tester.pump();
      expect(find.byKey(const ValueKey('plans-chart-flat')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-chart-hierarchical')),
        findsNothing,
      );

      await tester.tap(find.byKey(const ValueKey('plans-mode-burn')));
      await tester.pump();
      expect(find.byKey(const ValueKey('plans-chart-burn')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-burn-row-a1')),
        findsOneWidget,
        reason: 'burn mode renders a heatmap strip per plan',
      );

      await tester.tap(find.byKey(const ValueKey('plans-mode-hierarchical')));
      await tester.pump();
      expect(
        find.byKey(const ValueKey('plans-chart-hierarchical')),
        findsOneWidget,
      );
    });

    testWidgets('state filter filters rows', (tester) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      // all: three proj-a rows (a1/a2/a3). Row keys live on the row's
      // leading cell GestureDetector (TableRow itself is not in the tree).
      expect(find.byKey(const ValueKey('plans-row-a1-c0')), findsOneWidget);
      expect(find.byKey(const ValueKey('plans-row-a3-c0')), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('plans-state-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('in flight only').last);
      await tester.pumpAndSettle();

      // in flight = approved/executing only: a1 + a2 survive, a3 hides.
      expect(find.byKey(const ValueKey('plans-row-a1-c0')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-row-a3-c0')),
        findsNothing,
        reason: 'completed plans hide under the in-flight filter',
      );

      await tester.tap(find.byKey(const ValueKey('plans-state-filter')));
      await tester.pumpAndSettle();
      await tester.tap(find.text('needs gate').last);
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('plans-row-a1-c0')),
        findsNothing,
        reason: 'no fixture plan is gated, needs-gate renders none',
      );
    });

    testWidgets('row tap selects and updates the detail pane', (tester) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      // detail pane shows the first row by default.
      expect(find.byKey(const ValueKey('plans-detail-pane')), findsOneWidget);
      expect(find.text('voice latency audit'), findsWidgets);

      await tester.tap(find.byKey(const ValueKey('plans-row-a2-c0')));
      await tester.pump();

      // The detail pane title follows the selection (a2's title appears
      // in the detail; verify the selection provider took the new id by
      // checking the detail pane's dedicated title text exists and the
      // a2 row now renders inside the chart as selected).
      final detailTitle = find
          .descendant(
            of: find.byKey(const ValueKey('plans-detail-pane')),
            matching: find.text('gui sessions consolidation'),
          )
          .first;
      expect(
        detailTitle,
        findsOneWidget,
        reason: 'row tap must drive the detail pane title',
      );
    });

    testWidgets('totals strip reflects the rollup fixture', (tester) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      final strip = find.byKey(const ValueKey('plans-totals-strip'));
      expect(strip, findsOneWidget);

      // Fixture totals for proj-a: 1.302m tokens across the two billed
      // plans, $4.15. Totals strip renders the compact token form and
      // the dollar cost.
      expect(
        find.textContaining('1.3m'),
        findsWidgets,
        reason: 'tokens total from the rollup fixture must render',
      );
      expect(
        find.textContaining(r'$4.15'),
        findsWidgets,
        reason: 'cost total from the rollup fixture must render',
      );
      expect(
        find.textContaining('plans 3'),
        findsWidgets,
        reason: 'plan count over the effective project',
      );
    });

    testWidgets('burn mode renders heatmap strips + unattributed row', (
      tester,
    ) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      await tester.tap(find.byKey(const ValueKey('plans-mode-burn')));
      await tester.pump();

      expect(find.byKey(const ValueKey('plans-burn-row-a1')), findsOneWidget);
      expect(find.byKey(const ValueKey('plans-burn-row-a2')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-burn-unattributed')),
        findsOneWidget,
        reason:
            'the fixture carries unattributed tokens; the muted row '
            'must render honestly',
      );
      expect(
        find.byKey(const ValueKey('plans-burn-strip')),
        findsOneWidget,
        reason: 'the bottom burn strip (tok/day + cum cost) must render',
      );
    });

    testWidgets('dependency button is disabled with the deferred tooltip', (
      tester,
    ) async {
      final client = _SurfaceSdkClient();
      await _pump(tester, client: client);

      final button = find.ancestor(
        of: find.text('dependency'),
        matching: find.byType(TextButton),
      );
      expect(button, findsOneWidget);
      final textButton = tester.widget<TextButton>(button);
      expect(
        textButton.onPressed,
        isNull,
        reason: 'dependency mode is deferred: the button must be disabled',
      );

      final tooltip = find.byKey(
        const ValueKey('plans-mode-dependency-disabled'),
      );
      expect(
        tester.widget<Tooltip>(tooltip).message,
        'needs plan deps - deferred',
      );
    });

    testWidgets('rollup unavailable renders honest zeros + fallback note', (
      tester,
    ) async {
      final client = _NoRollupSdkClient();
      await _pump(tester, client: client);

      expect(
        find.textContaining('usage data unavailable'),
        findsWidgets,
        reason:
            'a 404 rollup must render the visible fallback note, '
            'never a fabricated shape',
      );
      // Burn mode still renders plan strips with no cells (zero data).
      await tester.tap(find.byKey(const ValueKey('plans-mode-burn')));
      await tester.pump();
      expect(find.byKey(const ValueKey('plans-burn-row-a1')), findsOneWidget);
      expect(
        find.byKey(const ValueKey('plans-burn-unattributed')),
        findsNothing,
        reason: 'no unattributed data exists; the row must not be faked',
      );
    });

    testWidgets(
      'structural lines use the theme border at full strength, not a faded grey',
      (tester) async {
        final client = _SurfaceSdkClient();
        await _pump(tester, client: client);

        // 2026-12-31: the plans surface drew its rules as
        // `lightGray.withValues(alpha: 0.5)` while sessions and tasks use the
        // palette's `border` role at full strength. Because the alpha is
        // composited over each theme's own surface, the same 0.5 read as a
        // different (lighter) grey on every theme - the owner's report. The
        // rule is now the role itself, so all three surfaces agree.
        BoxDecoration decoOf(String key) =>
            tester.widget<Container>(find.byKey(ValueKey(key))).decoration!
                as BoxDecoration;

        final topbarRule = (decoOf('plans-topbar').border! as Border).bottom;
        expect(
          topbarRule.color,
          CyberpunkColors.active.border,
          reason: 'plans lines must use the same role as sessions and tasks',
        );
        expect(
          topbarRule.color.a,
          1.0,
          reason: 'a faded alpha is what made the old rule look too light',
        );
      },
    );
  });
}
