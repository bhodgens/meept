// F8 (00T): skill panel boolean field renders a Switch (leaf 07).
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F8 (skill_panel_test.dart):
//   - a skill descriptor boolean field renders a Material Switch (never the
//     old check_box box),
//   - toggling the Switch changes the execute payload.
//
// RED today: _buildBooleanField renders a GestureDetector + check_box icons.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/skills/skill_panel.dart';
import 'package:meept_ui/providers/providers.dart';

import '../../support/hermetic_sdk_client.dart';

class _StubSkillsClient extends HermeticSdkClient {
  _StubSkillsClient() : super(host: 'localhost', port: 8081);

  final List<Map<String, dynamic>> executed = [];

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async => [
    {
      'slug': 'demo',
      'name': 'demo',
      'description': 'demo skill for the boolean switch gate',
      'enabled': true,
    },
  ];

  @override
  Future<Map<String, dynamic>> getSkillUiRaw(String slug) async => {
    'ui_type': 'form',
    'form_fields': [
      {
        'name': 'dry_run',
        'label': 'dry run',
        'type': 'boolean',
        'default_value': 'false',
      },
      {
        'name': 'target',
        'label': 'target',
        'type': 'text',
        'default_value': 'staging',
      },
    ],
  };

  @override
  Future<Map<String, dynamic>> executeSkillWithParamsRaw({
    required String slug,
    required Map<String, dynamic> params,
  }) async {
    executed.add({'slug': slug, 'params': params});
    return {'output': 'ok', 'success': true};
  }
}

Future<void> _openDemoForm(
  WidgetTester tester,
  _StubSkillsClient client,
) async {
  tester.view.physicalSize = const Size(1200, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(home: Scaffold(body: SkillPanel())),
    ),
  );
  await tester.pumpAndSettle();

  await tester.tap(find.text('demo'));
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a boolean skill field renders a Switch, not a checkbox', (
    tester,
  ) async {
    final client = _StubSkillsClient();
    await _openDemoForm(tester, client);

    expect(find.text('dry run'), findsWidgets);
    expect(
      find.byType(Switch),
      findsOneWidget,
      reason: 'boolean skill options render as a Switch',
    );
    expect(
      tester.widget<Switch>(find.byType(Switch)).value,
      isFalse,
      reason: 'default_value "false" starts the switch off',
    );
    // The retired check_box control is gone.
    expect(find.byIcon(Icons.check_box), findsNothing);
    expect(find.byIcon(Icons.check_box_outline_blank), findsNothing);
  });

  testWidgets('toggling the boolean Switch changes the execute payload', (
    tester,
  ) async {
    final client = _StubSkillsClient();
    final handle = tester.ensureSemantics();
    await _openDemoForm(tester, client);

    final sw = find.byType(Switch);
    expect(sw, findsOneWidget);
    final data = tester.getSemantics(sw).getSemanticsData();
    expect(
      data.label.isNotEmpty || data.tooltip.isNotEmpty || data.value.isNotEmpty,
      isTrue,
      reason: 'the boolean Switch must carry a Semantics label or tooltip',
    );
    handle.dispose();

    await tester.tap(sw);
    await tester.pumpAndSettle();
    expect(tester.widget<Switch>(sw).value, isTrue);

    await tester.tap(find.text('execute'));
    await tester.pumpAndSettle();

    expect(client.executed, hasLength(1));
    expect(client.executed.single['slug'], 'demo');
    final params = client.executed.single['params'] as Map<String, dynamic>;
    expect(params['dry_run'], isTrue);
  });
}
