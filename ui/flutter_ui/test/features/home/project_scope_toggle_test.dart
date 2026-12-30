// project | global scope toggle pins: the top-bar segmented toggle switches
// the app-wide scope, the project picker disables (shows 'all projects' and
// never opens its dropdown) in global scope, switching back keeps the
// active project selection, and overwatch's ALL view stays coherent.

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/features/home/widgets/gui_topbar.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart'
    show overwatchAllProjectsViewProvider;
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
  testWidgets('toggle switches scope and disables the picker in global', (
    tester,
  ) async {
    const alpha = Project(id: 'p-alpha', name: 'Alpha Site');
    final container = await _pump(tester, active: alpha);

    // Both sides exist, are labelled lowercase, and meet the 44px floor.
    for (final key in ['project-scope-project', 'project-scope-global']) {
      final finder = find.byKey(ValueKey(key));
      expect(finder, findsOneWidget, reason: key);
      expect(
        tester.getSize(finder).height,
        greaterThanOrEqualTo(44),
        reason: '$key must meet the 44px hit-target floor',
      );
    }
    expect(find.text('project'), findsOneWidget);
    expect(find.text('global'), findsOneWidget);
    expect(container.read(projectScopeProvider), ProjectScope.project);

    Text nameText() =>
        tester.widget<Text>(find.byKey(const ValueKey('topbar-project-name')));
    expect(nameText().data, 'alpha site');

    // project -> global: label becomes 'all projects', the picker stops
    // opening, overwatch's ALL view turns on, and the active project pick
    // is preserved for the switch back.
    await tester.tap(find.byKey(const ValueKey('project-scope-global')));
    await tester.pump();
    expect(container.read(projectScopeProvider), ProjectScope.global);
    expect(nameText().data, 'all projects');
    expect(container.read(overwatchAllProjectsViewProvider), isTrue);
    expect(container.read(activeProjectProvider)?.id, 'p-alpha');
    final pickerTap = tester
        .widget<InkWell>(find.byKey(const ValueKey('topbar-project-picker')))
        .onTap;
    expect(
      pickerTap,
      isNull,
      reason: 'the project picker must not open its dropdown in global scope',
    );
    await tester.tap(find.byKey(const ValueKey('topbar-project-picker')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('project-picker-search')), findsNothing);

    // global -> project: label returns to the kept active project, the
    // picker is live again, and overwatch's local ALL view is cleared.
    await tester.tap(find.byKey(const ValueKey('project-scope-project')));
    await tester.pump();
    expect(container.read(projectScopeProvider), ProjectScope.project);
    expect(nameText().data, 'alpha site');
    expect(container.read(activeProjectProvider)?.id, 'p-alpha');
    expect(container.read(overwatchAllProjectsViewProvider), isFalse);
    expect(
      tester
          .widget<InkWell>(find.byKey(const ValueKey('topbar-project-picker')))
          .onTap,
      isNotNull,
    );
  });
}
