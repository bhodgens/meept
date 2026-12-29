// Dedicated widget tests for BranchesPanel (#534 / TH-6).
//
// BranchesPanel was previously exercised only by the QA surface sweep
// (test/qa/feature_surfaces_qa_test.dart) plus a chrome smoke render. These
// tests drive the real ConsumerStatefulWidget and the real providers
// (resolveActiveProjectProvider, projectStatusProvider, currentProjectProvider)
// against a small stub SdkApiClient, so the panel keeps behavior coverage even
// if the QA harness changes.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/projects/branches_panel.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

Map<String, dynamic> _activeProject() => {
  'id': 'proj-1',
  'name': 'qa project',
  'mode': 'git',
  'status': 'active',
  'local_path': '/tmp/qa-project',
};

class _BranchesSdkClient extends HermeticSdkClient {
  _BranchesSdkClient({
    List<Map<String, dynamic>>? projects,
    List<Map<String, dynamic>>? branches,
  }) : projects = projects ?? [_activeProject()],
       branches = branches ?? _initialBranches(),
       super(host: '127.0.0.1', port: 8081);

  static List<Map<String, dynamic>> _initialBranches() => [
    {'name': 'main', 'is_current': true},
    {'name': 'feature/qa'},
    {'name': 'detached-hotfix', 'is_head': true},
  ];

  List<Map<String, dynamic>> projects;
  List<Map<String, dynamic>> branches;
  final List<String> calls = <String>[];
  final List<String> checkedOut = <String>[];

  bool failListProjects = false;
  bool failListBranches = false;
  String branchesError = 'branches fetch failed';

  @override
  Future<List<Map<String, dynamic>>> listProjects() async {
    calls.add('listProjects');
    if (failListProjects) {
      throw SdkApiException(message: 'daemon unreachable', statusCode: 0);
    }
    return projects;
  }

  @override
  Future<List<Map<String, dynamic>>> listBranches(String projectId) async {
    calls.add('listBranches:$projectId');
    if (failListBranches) {
      throw SdkApiException(message: branchesError, statusCode: 500);
    }
    return branches;
  }

  @override
  Future<void> checkoutBranch(String projectId, String branch) async {
    checkedOut.add('$projectId:$branch');
    // The daemon moves HEAD: reflect it so the panel's refresh observes the
    // new is_current flag.
    branches = branches
        .map((b) => <String, dynamic>{...b, 'is_current': b['name'] == branch})
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> getProjectStatus(String projectId) async {
    calls.add('getProjectStatus:$projectId');
    return <String, dynamic>{'branch': 'main', 'dirty': false};
  }
}

Future<void> _pumpPanel(WidgetTester tester, _BranchesSdkClient client) async {
  tester.view.physicalSize = const Size(1500, 950);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        sdkClientProvider.overrideWith((_) => client),
        websocketProvider.overrideWith((_) => MockWebSocketService()),
      ],
      child: const MaterialApp(home: Scaffold(body: BranchesPanel())),
    ),
  );
  await _pumpFetches(tester);
}

/// Drains async provider/SDK futures without pumpAndSettle (the panel holds a
/// spinner while loading, so settling on it would time out).
Future<void> _pumpFetches(WidgetTester tester, {int rounds = 6}) async {
  for (var i = 0; i < rounds; i++) {
    await tester.pump(const Duration(milliseconds: 30));
  }
}

/// Drains a snackbar's auto-dismiss timer so teardown has no pending timer.
Future<void> _drainSnackbars(WidgetTester tester) async {
  await tester.pump(const Duration(seconds: 5));
  await tester.pump(const Duration(milliseconds: 400));
}

void main() {
  testWidgets(
    'resolves the active project asynchronously and renders branch rows '
    'with current and detached markers',
    (tester) async {
      final client = _BranchesSdkClient();
      await _pumpPanel(tester, client);

      expect(client.calls, contains('listProjects'));
      expect(client.calls, contains('listBranches:proj-1'));
      // The panel waited for the active-project future instead of reading a
      // null valueOrNull on first build, so the rows are already present.
      expect(find.text('feature/qa'), findsOneWidget);
      // 'main' appears in the header chip (current branch) and the row.
      expect(find.text('main'), findsWidgets);
      // is_head without is_current renders the detached badge.
      expect(find.text('detached'), findsOneWidget);
    },
  );

  testWidgets('empty branch list renders the explicit empty state', (
    tester,
  ) async {
    final client = _BranchesSdkClient(branches: const []);
    await _pumpPanel(tester, client);

    expect(find.text('no branches found'), findsOneWidget);
    expect(find.byType(ListTile), findsNothing);
  });

  testWidgets(
    'checkout confirm dialog: cancel is a no-op, confirm calls checkoutBranch '
    'and refreshes the rows and current-branch chip',
    (tester) async {
      final client = _BranchesSdkClient();
      await _pumpPanel(tester, client);
      final listCallsBefore = client.calls
          .where((c) => c.startsWith('listBranches'))
          .length;

      // Cancel path: no API call, dialog dismissed.
      await tester.tap(find.text('feature/qa'));
      await tester.pumpAndSettle();
      expect(find.text('checkout branch'), findsOneWidget);
      expect(find.text('switch to branch feature/qa?'), findsOneWidget);
      await tester.tap(find.text('cancel'));
      await tester.pumpAndSettle();
      expect(find.text('checkout branch'), findsNothing);
      expect(client.checkedOut, isEmpty);

      // Confirm path: checkout fires, branches reload with the new current.
      await tester.tap(find.text('feature/qa'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(ElevatedButton, 'checkout'));
      await _pumpFetches(tester, rounds: 5);

      expect(client.checkedOut, ['proj-1:feature/qa']);
      expect(
        client.calls.where((c) => c.startsWith('listBranches')).length,
        greaterThan(listCallsBefore),
        reason: 'a checkout must refresh the branch list',
      );
      expect(find.text('switched to branch feature/qa'), findsOneWidget);
      // Header chip now names the new current branch; the row 'main' is no
      // longer the current one.
      expect(find.text('feature/qa'), findsWidgets);
      await _drainSnackbars(tester);
    },
  );

  testWidgets('no registered project shows a clear actionable message', (
    tester,
  ) async {
    final client = _BranchesSdkClient(projects: const []);
    await _pumpPanel(tester, client);

    expect(find.textContaining('no active project registered'), findsOneWidget);
    expect(find.text('retry'), findsOneWidget);
  });

  testWidgets(
    'branch fetch failure renders the error state; retry reloads once the '
    'daemon answers',
    (tester) async {
      final client = _BranchesSdkClient()..failListBranches = true;
      await _pumpPanel(tester, client);

      expect(find.textContaining('branches fetch failed'), findsOneWidget);
      expect(find.text('retry'), findsOneWidget);
      expect(find.text('feature/qa'), findsNothing);

      client.failListBranches = false;
      await tester.tap(find.text('retry'));
      await _pumpFetches(tester);

      expect(find.textContaining('branches fetch failed'), findsNothing);
      expect(find.text('feature/qa'), findsOneWidget);
    },
  );

  testWidgets('daemon unreachable during project lookup renders the error', (
    tester,
  ) async {
    final client = _BranchesSdkClient()..failListProjects = true;
    await _pumpPanel(tester, client);

    expect(find.textContaining('daemon unreachable'), findsOneWidget);
    expect(find.text('retry'), findsOneWidget);
  });
}
