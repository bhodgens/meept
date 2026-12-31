// bughunt 2026-12-27 E-4 / E-12 + iter-2 R1-02 / R1-06 pins for the plans
// surface providers.
//
// E-4: the surface's default project must be the app-wide ACTIVE project
// (providers.dart resolveActiveProjectProvider), not "first project in the
// daemon's list". Plans follow the same single source the shell top bar
// writes — there is no plans-local project override.
// R1-02 (bughunt 2026-12-31 iter-2, relaxed): resolveActiveProjectProvider
// delegates to scopedProjectProvider first, and keeps the catalog's active
// row as a pre-connect fallback (the shell has not yet mirrored the
// daemon-active project; 46 plans surface tests stub only the catalog). The
// fallback is disabled in global scope and never overrides a scoped pick.
// R1-06: a plans page saturated at the daemon's 1000-row max carries a
// `plans limited to 1000` disclosure (plansLimitNoteProvider).
// E-12: the state-filter predicates must be case-insensitive like their
// sibling `doneLike`, so a capitalised daemon state never silently drops a
// row.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart';
import '../support/hermetic_sdk_client.dart';

class _ProjectsStub extends HermeticSdkClient {
  _ProjectsStub(this.projects, {this.plans = const []})
    : super(host: 'localhost', port: 65432);

  final List<Map<String, dynamic>> projects;
  final List<Map<String, dynamic>> plans;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => projects;

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => plans;

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => null;
}

Map<String, dynamic> _planJson(String id, {String projectId = 'proj-a'}) => {
  'id': id,
  'title': 'plan $id',
  'description': '',
  'project_id': projectId,
  'state': 'executing',
  'created_at': DateTime.utc(2026, 12, 2).toIso8601String(),
  'updated_at': DateTime.utc(2026, 12, 18).toIso8601String(),
  'phases': <dynamic>[],
};

ProviderContainer _container(_ProjectsStub stub) {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => stub)],
  );
  addTearDown(container.dispose);
  return container;
}

void main() {
  group('E-4 / R1-02: the plans surface follows the app-wide active project', () {
    test(
      'R1-02: a catalog-only active row is the pre-connect fallback (not global)',
      () async {
        // currentProjectProvider is empty (no daemon-active project) and no
        // explicit pick exists: the catalog's active row stands in so plans
        // still have a project before the shell's first mirror; global scope
        // turns the fallback off.
        final stub = _ProjectsStub([
          {'id': 'proj-first', 'name': 'first-listed', 'status': 'archived'},
          {'id': 'proj-active', 'name': 'active-one', 'status': 'active'},
        ]);
        final container = _container(stub);
        await container.read(projectsListProvider.future);

        final resolved = await container.read(
          resolveActiveProjectProvider.future,
        );
        expect(
          resolved?.id,
          'proj-active',
          reason: 'the catalog active row fills in before the shell connects',
        );
        expect(container.read(scopedProjectProvider), isNull);
        expect(container.read(effectivePlansProjectIdProvider), 'proj-active');

        container.read(projectScopeProvider.notifier).state =
            ProjectScope.global;
        expect(
          await container.read(resolveActiveProjectProvider.future),
          isNull,
          reason: 'global scope disables the catalog fallback',
        );
        expect(container.read(effectivePlansProjectIdProvider), isNull);
      },
    );

    test(
      'the daemon-active project (currentProjectProvider) resolves',
      () async {
        final stub = _ProjectsStub([
          {'id': 'proj-first', 'name': 'first-listed', 'status': 'archived'},
          {
            'id': 'proj-active',
            'name': 'active-one',
            'status': 'active',
            'local_path': '/repo/active',
          },
        ]);
        final container = _container(stub);

        await container.read(currentProjectProvider.notifier).refresh();
        await container.read(resolveActiveProjectProvider.future);

        expect(container.read(effectivePlansProjectIdProvider), 'proj-active');
      },
    );

    test(
      'an explicit activeProjectProvider (session-column pick) wins',
      () async {
        final stub = _ProjectsStub([
          {'id': 'proj-first', 'name': 'first-listed', 'status': 'active'},
          {'id': 'proj-second', 'name': 'second', 'status': 'active'},
        ]);
        final container = _container(stub);
        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'proj-second',
          name: 'second',
        );
        await container.read(resolveActiveProjectProvider.future);

        expect(
          container.read(effectivePlansProjectIdProvider),
          'proj-second',
          reason:
              'the app-wide explicit active project must beat the daemon list '
              'order on the plans surface too',
        );
      },
    );

    test(
      'an app-wide project switch re-points the effective project',
      () async {
        final stub = _ProjectsStub([
          {'id': 'proj-a', 'name': 'a', 'status': 'active'},
          {'id': 'proj-b', 'name': 'b', 'status': 'active'},
        ]);
        final container = _container(stub);
        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'proj-a',
          name: 'a',
        );
        await container.read(resolveActiveProjectProvider.future);
        expect(container.read(effectivePlansProjectIdProvider), 'proj-a');

        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'proj-b',
          name: 'b',
        );
        await container.read(resolveActiveProjectProvider.future);

        expect(container.read(effectivePlansProjectIdProvider), 'proj-b');
      },
    );

    test('global scope resolves to null (all projects)', () async {
      final stub = _ProjectsStub([
        {'id': 'proj-a', 'name': 'a', 'status': 'active'},
      ]);
      final container = _container(stub);
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'proj-a',
        name: 'a',
      );
      container.read(projectScopeProvider.notifier).state = ProjectScope.global;

      expect(container.read(effectivePlansProjectIdProvider), isNull);
    });

    test(
      'no projects resolves to null (no fabricated first project)',
      () async {
        final stub = _ProjectsStub(const []);
        final container = _container(stub);

        await container.read(resolveActiveProjectProvider.future);

        expect(container.read(effectivePlansProjectIdProvider), isNull);
      },
    );
  });

  group('R1-06: saturated plans page carries a limit disclosure', () {
    test('a page at the daemon max renders the limited note', () async {
      final stub = _ProjectsStub(
        [
          {'id': 'proj-a', 'name': 'a', 'status': 'active'},
        ],
        plans: [
          for (var i = 0; i < kListEndpointMaxLimit; i++)
            _planJson('p-$i', projectId: 'proj-a'),
        ],
      );
      final container = _container(stub);
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'proj-a',
        name: 'a',
      );
      // Keep the autoDispose plans provider alive while reading the derived
      // disclosure providers.
      final sub = container.listen(plansForProjectProvider, (_, _) {});
      addTearDown(sub.close);
      await container.read(plansForProjectProvider.future);

      expect(container.read(plansCatalogSaturatedProvider), isTrue);
      expect(
        container.read(plansLimitNoteProvider),
        'plans limited to $kListEndpointMaxLimit',
      );
    });

    test('a short page has no note', () async {
      final stub = _ProjectsStub(
        [
          {'id': 'proj-a', 'name': 'a', 'status': 'active'},
        ],
        plans: [_planJson('p-1', projectId: 'proj-a')],
      );
      final container = _container(stub);
      container.read(activeProjectProvider.notifier).state = const Project(
        id: 'proj-a',
        name: 'a',
      );
      final sub = container.listen(plansForProjectProvider, (_, _) {});
      addTearDown(sub.close);
      await container.read(plansForProjectProvider.future);

      expect(container.read(plansCatalogSaturatedProvider), isFalse);
      expect(container.read(plansLimitNoteProvider), isNull);
    });
  });
}
