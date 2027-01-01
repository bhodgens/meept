import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/context_drawer.dart';
import 'package:meept_ui/features/home/widgets/drawer_branches_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart'
    show SdkApiClient, SdkApiException;

import '../../support/hermetic_sdk_client.dart';

/// The drawer's branches tab: the SELECTED PLAN's project's branches, with
/// the branch the plan runs on marked.
///
/// Pins the wire-truth scope (branches are project-scoped; the plan's branch
/// comes from its source session's recorded `detection_context.git_branch`),
/// the THIS PLAN tag, the re-tag on a plan change, every empty/degraded state,
/// and the confirm gate on the one real checkout seam.
class _BranchClient extends HermeticSdkClient {
  _BranchClient({
    this.branches = const [],
    this.error,
    this.branchBySession = const {},
  }) : super(host: 'localhost', port: 8081);

  List<Map<String, dynamic>> branches;
  Object? error;

  /// sessionId -> recorded git branch ('' means "recorded none").
  final Map<String, String> branchBySession;
  final List<String> calls = <String>[];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => const [];

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async {
    calls.add('listBranches:$projectId');
    if (error != null) throw error!;
    return branches;
  }

  @override
  Future<Map<String, dynamic>> getSession(String id) async {
    calls.add('getSession:$id');
    final branch = branchBySession[id];
    if (branch == null || branch.isEmpty) return const <String, dynamic>{};
    return <String, dynamic>{
      'detection_context': <String, dynamic>{'git_branch': branch},
    };
  }

  @override
  Future<void> checkoutBranch(String projectId, String branch) async {
    calls.add('checkoutBranch:$projectId:$branch');
  }
}

/// `planProvider` is a StateNotifierProvider, so the seeded roster is a
/// notifier seeded at construction — the real [drawerActivePlanProvider]
/// derivation then runs over it.
class _SeededPlans extends PlanNotifier {
  _SeededPlans(List<Plan> plans, SdkApiClient client)
    : super(sdkClient: client) {
    state = PlanState(plans: plans);
  }
}

Session _session(String id) => Session(
  id: id,
  title: 'branch tab probe',
  createdAt: DateTime(2026, 12, 20),
);

PlanPhase _phase(String planId) => PlanPhase(
  id: '$planId-phase',
  planID: planId,
  name: 'phase one',
  sequence: 1,
  totalSteps: 2,
  completedSteps: 0,
  state: 'pending',
);

/// A NON-live plan: the drawer's selection rule then follows the active
/// session, which is what lets a plan switch re-tag the branches pane.
Plan _draftPlan({
  required String id,
  required String title,
  required String session,
  String? projectId = 'proj-1',
  String? worktreeBranch,
}) => Plan(
  id: id,
  title: title,
  projectID: projectId,
  state: 'draft',
  sourceSession: session,
  worktreeBranch: worktreeBranch,
  createdAt: DateTime(2026, 12, 20),
  updatedAt: DateTime(2026, 12, 21),
  phases: [_phase(id)],
);

List<Map<String, dynamic>> _branches() => const [
  {'name': 'main', 'is_current': false, 'is_head': false},
  {'name': 'feat/branches', 'is_current': true, 'is_head': false},
  {'name': 'release/1.0', 'is_current': false, 'is_head': false},
];

Future<ProviderContainer> _pump(
  WidgetTester tester, {
  required _BranchClient client,
  required List<Plan> plans,
  Session? session,
}) async {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWith((ref) => client),
      planProvider.overrideWith(
        (ref) => _SeededPlans(plans, ref.watch(sdkClientProvider)),
      ),
      if (session != null) activeSessionProvider.overrideWith((ref) => session),
    ],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp(
        home: Scaffold(
          body: SizedBox(
            width: 340,
            child: ContextDrawer(
              tab: ContextTab.branches,
              onTab: (_) {},
              onClose: () {},
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

void main() {
  test('Plan decodes the worktree binding and tolerates its absence', () {
    final bound = Plan.fromJson({
      'id': 'p-bound',
      'title': 'bound',
      'state': 'draft',
      'created_at': '2026-12-20T00:00:00Z',
      'updated_at': '2026-12-20T00:00:00Z',
      'worktree_path': '/state/phase-worktrees/task-x-build',
      'worktree_branch': 'feat/planwt',
    });
    expect(bound.worktreePath, '/state/phase-worktrees/task-x-build');
    expect(bound.worktreeBranch, 'feat/planwt');

    final legacy = Plan.fromJson({
      'id': 'p-legacy',
      'title': 'legacy',
      'state': 'draft',
      'created_at': '2026-12-20T00:00:00Z',
      'updated_at': '2026-12-20T00:00:00Z',
    });
    expect(legacy.worktreePath, isNull);
    expect(legacy.worktreeBranch, isNull);
  });

  testWidgets('a plan\'s recorded worktree branch wins over the session '
      'branch', (tester) async {
    // The session recorded feat/branches, but the plan itself is bound to
    // release/1.0 — the plan's own binding must win and no fallback line
    // may render.
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'feat/branches'},
    );
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(
          id: 'p-a',
          title: 'Bound Plan',
          session: 'sess-a',
          worktreeBranch: 'release/1.0',
        ),
      ],
      session: _session('sess-a'),
    );

    expect(find.byKey(branchPlanTagKey('release/1.0')), findsOneWidget);
    expect(find.byKey(branchPlanTagKey('feat/branches')), findsNothing);
    expect(find.text('THIS PLAN'), findsOneWidget);
    expect(
      find.textContaining("the plan's branch release/1.0 is marked THIS PLAN"),
      findsOneWidget,
    );
    expect(find.text("shows the project's current branch"), findsNothing);
  });

  testWidgets('a phase worktree branch — the normal binding — is a real '
      'project branch tagged THIS PLAN', (tester) async {
    // Phase worktrees live on meept/phase/<task>/<phase> now, so the plan's
    // recorded binding names a branch that really is in the project's list:
    // it must be taggable, not reported as missing and not spoken of as
    // detached.
    const phaseBranch =
        'meept/phase/task-20261231120000-000000000-0001/implementation-phase-9f2c1a';
    final client = _BranchClient(
      branches: const [
        {'name': 'main', 'is_current': true, 'is_head': false},
        {'name': phaseBranch, 'is_current': false, 'is_head': false},
      ],
      branchBySession: const {'sess-a': 'main'},
    );
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(
          id: 'p-a',
          title: 'Phase Branch Plan',
          session: 'sess-a',
          worktreeBranch: phaseBranch,
        ),
      ],
      session: _session('sess-a'),
    );

    expect(find.byKey(branchRowKey(phaseBranch)), findsOneWidget);
    expect(find.byKey(branchPlanTagKey(phaseBranch)), findsOneWidget);
    // The plan's own binding wins: the session's branch is not claimed.
    expect(find.byKey(branchPlanTagKey('main')), findsNothing);
    expect(find.text('THIS PLAN'), findsOneWidget);
    expect(
      find.textContaining("the plan's branch $phaseBranch is marked THIS PLAN"),
      findsOneWidget,
    );
    expect(find.textContaining('works detached at'), findsNothing);
    expect(find.textContaining('is not in this project'), findsNothing);
  });

  testWidgets('a detached binding is stated as a word and tags no branch', (
    tester,
  ) async {
    // The plan's worktree is a detached HEAD (the daemon records
    // "detached at <sha>"). The session named feat/branches and that branch
    // exists in the project list, but claiming it would be a lie: the plan
    // is on no branch. No row may be tagged THIS PLAN, and the header must
    // say "detached" in words.
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'feat/branches'},
    );
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(
          id: 'p-a',
          title: 'Detached Plan',
          session: 'sess-a',
          worktreeBranch: 'detached at a1b2c3d4',
        ),
      ],
      session: _session('sess-a'),
    );

    expect(
      find.textContaining('the plan works detached at a1b2c3d4'),
      findsOneWidget,
    );
    expect(find.textContaining('no branch checked out'), findsOneWidget);
    expect(find.text('THIS PLAN'), findsNothing);
    expect(find.byKey(branchPlanTagKey('feat/branches')), findsNothing);
    expect(find.byKey(branchPlanTagKey('main')), findsNothing);
    expect(find.text("shows the project's current branch"), findsNothing);
    // The branch rows themselves still render: only the claim is withheld.
    expect(find.byKey(branchRowKey('feat/branches')), findsOneWidget);
    expect(find.byKey(branchRowKey('main')), findsOneWidget);
  });

  testWidgets('a plan with no binding and a branchless session still shows '
      'the honest fallback line', (tester) async {
    final client = _BranchClient(branches: _branches());
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(
          id: 'p-a',
          title: 'Unbound Plan',
          session: 'sess-a',
          worktreeBranch: '   ',
        ),
      ],
      session: _session('sess-a'),
    );

    // Blank binding is "none": never tagged, honest line renders.
    expect(find.text('THIS PLAN'), findsNothing);
    expect(find.text("shows the project's current branch"), findsOneWidget);
  });

  testWidgets('rows render and the plan branch is tagged THIS PLAN', (
    tester,
  ) async {
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'main'},
    );
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(id: 'p-a', title: 'Branches Tab Plan', session: 'sess-a'),
      ],
      session: _session('sess-a'),
    );

    // Scope header names project + plan.
    expect(find.byKey(const ValueKey('drawer-branches-scope')), findsOneWidget);
    expect(find.text('branches tab plan'), findsOneWidget);
    expect(find.text('project'), findsOneWidget);
    expect(find.text('proj-1'), findsOneWidget);

    // Rows.
    expect(find.byKey(branchRowKey('main')), findsOneWidget);
    expect(find.byKey(branchRowKey('feat/branches')), findsOneWidget);
    expect(find.byKey(branchRowKey('release/1.0')), findsOneWidget);

    // Never colour-only: the checked-out branch carries the WORD.
    expect(find.text('current'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byKey(branchRowKey('feat/branches')),
        matching: find.text('current'),
      ),
      findsOneWidget,
    );

    // The plan's recorded branch is tagged, and only that one.
    expect(find.byKey(branchPlanTagKey('main')), findsOneWidget);
    expect(find.byKey(branchPlanTagKey('feat/branches')), findsNothing);
    expect(find.text('THIS PLAN'), findsOneWidget);
    expect(
      find.textContaining("the plan's branch main is marked THIS PLAN"),
      findsOneWidget,
    );

    // The project's branches are read from the project-scoped endpoint.
    expect(client.calls, contains('listBranches:proj-1'));
  });

  testWidgets('selecting a different plan re-tags the branch', (tester) async {
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'main', 'sess-b': 'release/1.0'},
    );
    final container = await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(id: 'p-a', title: 'Plan A', session: 'sess-a'),
        _draftPlan(id: 'p-b', title: 'Plan B', session: 'sess-b'),
      ],
      session: _session('sess-a'),
    );
    expect(find.byKey(branchPlanTagKey('main')), findsOneWidget);
    expect(find.byKey(branchPlanTagKey('release/1.0')), findsNothing);

    // The drawer's plan selection follows the active session for non-live
    // plans: pointing it at plan B's session moves the tag.
    container.read(activeSessionProvider.notifier).state = _session('sess-b');
    await tester.pumpAndSettle();

    expect(find.byKey(branchPlanTagKey('release/1.0')), findsOneWidget);
    expect(find.byKey(branchPlanTagKey('main')), findsNothing);
    expect(find.text('plan b'), findsOneWidget);
  });

  testWidgets('a plan with no recorded branch says it shows the project '
      'current branch', (tester) async {
    final client = _BranchClient(branches: _branches());
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(id: 'p-a', title: 'No Branch Plan', session: 'sess-a'),
      ],
      session: _session('sess-a'),
    );

    // No session branch on the wire: never guess one.
    expect(find.text('THIS PLAN'), findsNothing);
    expect(find.byKey(branchPlanTagKey('main')), findsNothing);
    expect(find.text("shows the project's current branch"), findsOneWidget);
    // The project's current branch is still spelled out.
    expect(find.text('current'), findsOneWidget);
  });

  testWidgets('a recorded branch missing from the project list is reported, '
      'not tagged', (tester) async {
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'feat/gone'},
    );
    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(id: 'p-a', title: 'Stale Branch Plan', session: 'sess-a'),
      ],
      session: _session('sess-a'),
    );

    expect(find.text('THIS PLAN'), findsNothing);
    expect(
      find.textContaining("plan's branch feat/gone is not in this project's"),
      findsOneWidget,
    );
  });

  testWidgets('empty branch list renders its own state', (tester) async {
    final client = _BranchClient(branches: const []);
    await _pump(
      tester,
      client: client,
      plans: [_draftPlan(id: 'p-a', title: 'Empty Plan', session: 'sess-a')],
      session: _session('sess-a'),
    );
    expect(find.byKey(const ValueKey('drawer-branches-empty')), findsOneWidget);
    expect(find.text('no branches'), findsOneWidget);
  });

  testWidgets('a failing branch read renders one bounded error line', (
    tester,
  ) async {
    final client = _BranchClient(
      error: SdkApiException(
        message:
            'git branch: not a git repository\n'
            'and a second line that must never reach the pane',
        statusCode: 500,
      ),
    );
    await _pump(
      tester,
      client: client,
      plans: [_draftPlan(id: 'p-a', title: 'Error Plan', session: 'sess-a')],
      session: _session('sess-a'),
    );
    expect(find.byKey(const ValueKey('drawer-branches-error')), findsOneWidget);
    final text = tester
        .widget<Text>(find.byKey(const ValueKey('drawer-branches-error')))
        .data!;
    expect(text, startsWith('branches unavailable: '));
    // C-11: the error line goes through the kit's surfaceErrorLine — the
    // SdkApiException prefix and HTTP suffix are stripped, first line only.
    expect(text, 'branches unavailable: git branch: not a git repository');
    expect(text.contains('SdkApiException'), isFalse);
    expect(text.contains('HTTP'), isFalse);
    expect(text.contains('\n'), isFalse);
    expect(text.contains('second line'), isFalse);
  });

  testWidgets('no plan and a plan without a project each say so', (
    tester,
  ) async {
    final client = _BranchClient(branches: _branches());
    await _pump(
      tester,
      client: client,
      plans: const [],
      session: _session('sess-a'),
    );
    expect(
      find.byKey(const ValueKey('drawer-branches-no-plan')),
      findsOneWidget,
    );
    expect(find.text('no active plan'), findsOneWidget);
    // No project to scope: no branch request is made.
    expect(client.calls.where((c) => c.startsWith('listBranches')), isEmpty);

    await _pump(
      tester,
      client: client,
      plans: [
        _draftPlan(
          id: 'p-a',
          title: 'Unbound Plan',
          session: 'sess-a',
          projectId: null,
        ),
      ],
      session: _session('sess-a'),
    );
    expect(
      find.byKey(const ValueKey('drawer-branches-no-project')),
      findsOneWidget,
    );
  });

  testWidgets('checkout is confirm-gated: cancel is a no-op, confirm calls '
      'the real seam', (tester) async {
    final client = _BranchClient(
      branches: _branches(),
      branchBySession: const {'sess-a': 'main'},
    );
    await _pump(
      tester,
      client: client,
      plans: [_draftPlan(id: 'p-a', title: 'Checkout Plan', session: 'sess-a')],
      session: _session('sess-a'),
    );

    // Only non-current rows offer checkout.
    expect(
      find.byKey(const ValueKey('drawer-branch-checkout:main')),
      findsOneWidget,
    );
    expect(
      find.byKey(const ValueKey('drawer-branch-checkout:feat/branches')),
      findsNothing,
    );

    await tester.tap(find.byKey(const ValueKey('drawer-branch-checkout:main')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('cancel'));
    await tester.pumpAndSettle();
    expect(client.calls.where((c) => c.startsWith('checkoutBranch')), isEmpty);

    await tester.tap(find.byKey(const ValueKey('drawer-branch-checkout:main')));
    await tester.pumpAndSettle();
    await tester.tap(
      find.byKey(const ValueKey('drawer-branch-checkout-confirm')),
    );
    await tester.pumpAndSettle();
    expect(client.calls, contains('checkoutBranch:proj-1:main'));
    // The list is re-read after a checkout (is_current moved).
    expect(
      client.calls.where((c) => c == 'listBranches:proj-1').length,
      greaterThanOrEqualTo(2),
    );
  });
}
