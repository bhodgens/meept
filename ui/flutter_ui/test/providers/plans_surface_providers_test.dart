// bughunt 2026-12-27 E-4 / E-12 pins for the plans surface providers.
//
// E-4: the surface's default project must be the app-wide ACTIVE project
// (providers.dart resolveActiveProjectProvider), not "first project in the
// daemon's list".
// E-12: the state-filter predicates must be case-insensitive like their
// sibling `doneLike`, so a capitalised daemon state never silently drops a
// row.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/plans_surface_providers.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

class _ProjectsStub extends SdkApiClient {
  _ProjectsStub(this.projects) : super(host: 'localhost', port: 65432);

  final List<Map<String, dynamic>> projects;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => projects;

  @override
  Future<List<Map<String, dynamic>>> listPlans({
    String? projectId,
    int limit = 50,
  }) async => const [];

  @override
  Future<Map<String, dynamic>?> getUsageRollup({
    required String projectId,
    int days = 30,
  }) async => null;
}

ProviderContainer _container(_ProjectsStub stub) {
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => stub)],
  );
  addTearDown(container.dispose);
  return container;
}

void main() {
  group('E-4: the plans surface follows the app-wide active project', () {
    test('defaults to the ACTIVE project, not the first listed one', () async {
      // The daemon list is not ordered by status: the first entry here is
      // an archived project, exactly the shape that made the old
      // `projects.first.id` default show the wrong project's plans.
      final stub = _ProjectsStub([
        {'id': 'proj-first', 'name': 'first-listed', 'status': 'archived'},
        {'id': 'proj-active', 'name': 'active-one', 'status': 'active'},
      ]);
      final container = _container(stub);

      await container.read(resolveActiveProjectProvider.future);
      // Resolve the dropdown list too, so the comparison is against the
      // old fallback's actual answer ('proj-first') rather than a null
      // from an unstarted autoDispose fetch.
      await container.read(planProjectsListProvider.future);

      expect(
        container.read(effectivePlansProjectIdProvider),
        'proj-active',
        reason:
            'resolveActiveProjectProvider picks the first project with '
            'status == active; the plans surface must use the same answer',
      );
    });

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

    test('an explicit dropdown pick still wins', () async {
      final stub = _ProjectsStub([
        {'id': 'proj-a', 'name': 'a', 'status': 'active'},
        {'id': 'proj-b', 'name': 'b', 'status': 'active'},
      ]);
      final container = _container(stub);
      await container.read(resolveActiveProjectProvider.future);
      container.read(selectedProjectIdProvider.notifier).state = 'proj-b';

      expect(container.read(effectivePlansProjectIdProvider), 'proj-b');
    });
  });
}
