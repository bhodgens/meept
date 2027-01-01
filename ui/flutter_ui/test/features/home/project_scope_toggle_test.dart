// all-projects scope toggle pins (owner ruling 2026-12-30): the top bar carries a
// single `all projects` toggle (lit = global, unlit = project). Toggling sets
// the app-wide scope; clicking the project name selector while global
// de-toggles it and opens the project dropdown.
//
// R1-09 (bughunt 2026-12-31 iter-2): the legacy `overwatchAllProjectsViewProvider`
// mirror is deleted — the toggle only writes [projectScopeProvider].
// R4-10: the picker resolves the shown project through the ONE shared
// [scopedProjectProvider] (no local copy of the resolver).

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/features/home/widgets/gui_topbar.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

class _ProjectsStub extends HermeticSdkClient {
  _ProjectsStub() : super(host: 'localhost', port: 65432);

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [
    {
      'id': 'p-alpha',
      'name': 'Alpha Site',
      'local_path': '/repo/alpha',
      'status': 'active',
    },
  ];
}

Future<ProviderContainer> _pump(WidgetTester tester, {Project? active}) async {
  final stub = _ProjectsStub();
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWith((_) => stub)],
  );
  addTearDown(container.dispose);
  if (active != null) {
    container.read(activeProjectProvider.notifier).state = active;
  }
  // Wide window so the top bar's toggle renders at its 44px hit height.
  tester.view.physicalSize = const Size(1400, 900);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: GuiTopBar(section: GuiSection.chat)),
      ),
    ),
  );
  await tester.pump();
  return container;
}

void main() {
  testWidgets('single global toggle, picker de-toggles it', (tester) async {
    const alpha = Project(id: 'p-alpha', name: 'Alpha Site');
    final container = await _pump(tester, active: alpha);

    // One toggle, lowercase, 44px hit floor; no separate `project` side.
    final toggle = find.byKey(const ValueKey('project-scope-global'));
    expect(toggle, findsOneWidget);
    expect(
      tester.getSize(toggle).height,
      greaterThanOrEqualTo(44),
      reason: 'global toggle must meet the 44px hit-target floor',
    );
    expect(find.byKey(const ValueKey('project-scope-project')), findsNothing);
    expect(
      find.descendant(of: toggle, matching: find.text('all projects')),
      findsOneWidget,
      reason: 'the scope toggle uses the shared all projects wording',
    );
    expect(container.read(projectScopeProvider), ProjectScope.project);

    Text nameText() =>
        tester.widget<Text>(find.byKey(const ValueKey('topbar-project-name')));
    expect(nameText().data, 'alpha site');

    // project -> global: label becomes 'all projects' and the active project
    // pick is preserved.
    await tester.tap(toggle);
    await tester.pump();
    expect(container.read(projectScopeProvider), ProjectScope.global);
    expect(nameText().data, 'all projects');
    expect(container.read(activeProjectProvider)?.id, 'p-alpha');

    // global -> project via the toggle: back to the kept active project.
    await tester.tap(toggle);
    await tester.pump();
    expect(container.read(projectScopeProvider), ProjectScope.project);
    expect(nameText().data, 'alpha site');

    // global -> project via the project name selector: clicking the picker
    // de-toggles global and opens its dropdown.
    await tester.tap(toggle);
    await tester.pump();
    expect(container.read(projectScopeProvider), ProjectScope.global);
    await tester.tap(find.byKey(const ValueKey('topbar-project-picker')));
    await tester.pumpAndSettle();
    expect(container.read(projectScopeProvider), ProjectScope.project);
    expect(nameText().data, 'alpha site');
    expect(
      find.byKey(const ValueKey('project-picker-search')),
      findsOneWidget,
      reason: 'the picker opens its dropdown after de-toggling global',
    );
  });

  testWidgets(
    'R4-10: picker resolves the shown project via scopedProjectProvider',
    (tester) async {
      // No explicit activeProjectProvider pick: the picker must show the
      // daemon-active project resolved by the shared scoped resolver.
      final container = await _pump(tester);
      expect(container.read(scopedProjectProvider), isNull);
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('topbar-project-name')))
            .data,
        'no project',
      );

      await container.read(currentProjectProvider.notifier).refresh();
      await tester.pump();
      expect(container.read(scopedProjectProvider)?.id, 'p-alpha');
      expect(
        tester
            .widget<Text>(find.byKey(const ValueKey('topbar-project-name')))
            .data,
        'alpha site',
      );
    },
  );
}
