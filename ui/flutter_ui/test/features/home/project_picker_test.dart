import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/widgets/project_picker.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

class _ProjectsStub extends HermeticSdkClient {
  _ProjectsStub(this.projects) : super(host: 'localhost', port: 65432);

  final List<Map<String, dynamic>> projects;

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => projects;
}

void main() {
  testWidgets('project picker typeahead filters and selects a project', (
    tester,
  ) async {
    final stub = _ProjectsStub([
      {
        'id': 'p-alpha',
        'name': 'Alpha Site',
        'local_path': '/repo/alpha',
        'status': 'active',
      },
      {
        'id': 'p-beta',
        'name': 'Beta Site',
        'local_path': '/repo/beta',
        'status': 'active',
      },
    ]);
    final container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWith((_) => stub)],
    );
    addTearDown(container.dispose);

    await tester.pumpWidget(
      UncontrolledProviderScope(
        container: container,
        child: const MaterialApp(
          home: Scaffold(body: Center(child: ProjectPicker())),
        ),
      ),
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('topbar-project-picker')), findsOneWidget);
    expect(find.text('no project'), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('topbar-project-picker')));
    await tester.pumpAndSettle();

    expect(find.byKey(const ValueKey('project-picker-search')), findsOneWidget);
    expect(
      find.byKey(const ValueKey('project-option-p-alpha')),
      findsOneWidget,
    );
    expect(find.byKey(const ValueKey('project-option-p-beta')), findsOneWidget);

    await tester.enterText(
      find.byKey(const ValueKey('project-picker-search')),
      'beta',
    );
    await tester.pump();

    expect(find.byKey(const ValueKey('project-option-p-alpha')), findsNothing);
    expect(find.byKey(const ValueKey('project-option-p-beta')), findsOneWidget);

    await tester.tap(find.byKey(const ValueKey('project-option-p-beta')));
    await tester.pumpAndSettle();

    expect(container.read(activeProjectProvider)?.id, 'p-beta');
    final label = tester.widget<Text>(
      find.byKey(const ValueKey('topbar-project-name')),
    );
    expect(label.data, 'beta site');
  });
}
