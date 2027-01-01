// Tests for the structured models settings section: model slots, model
// aliases and the read-only provider overview.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/settings_models_section.dart';
import 'package:meept_ui/features/settings/settings_surface_state.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/command_menu.dart';

import '../../support/hermetic_sdk_client.dart';

dynamic _deepCopy(dynamic value) {
  if (value is Map) {
    final out = <String, dynamic>{};
    value.forEach((key, item) {
      out['$key'] = _deepCopy(item);
    });
    return out;
  }
  if (value is List) return value.map(_deepCopy).toList();
  return value;
}

Map<String, dynamic> _seedModels() {
  return <String, dynamic>{
    'slots': <String, dynamic>{
      'model': 'openai/gpt-x',
      'small_model': 'local/lfm',
      'classifier_model': 'classifier',
      'summarizer_model': 'local/lfm',
      'extract_model': '',
      'memory_model': '',
      'planner_model': '',
      'critic_model': '',
      'hostile_critic_model': '',
      'vision_model': '',
      'image_model': '',
      'video_model': '',
      'decision_model': '',
      'decision_escalation_threshold': 0.85,
      'decision_gate_enabled': false,
      'decision_gate_tools': <String>['shell', 'file_write'],
      'refusal_model': '',
      'supervisor_model': '',
      'disabled_providers': <String>['gala-llama'],
    },
    'aliases': <String, dynamic>{
      'classifier': <String, dynamic>{
        'models': <String>['local/lfm', 'ollama/llama3.2'],
        'timeout': 10,
        'max_fails': 2,
        'default_model': 'local/lfm',
        'balanced_sticky_requests': false,
        'price_group': 'free',
      },
      'thinkhard': <String, dynamic>{
        'models': <String>['openai/gpt-x'],
        'timeout': 60,
        'max_fails': 1,
        'default_model': '',
        'balanced_sticky_requests': true,
        'price_group': 'paid',
      },
    },
    'providers': <dynamic>[
      <String, dynamic>{
        'name': 'openai',
        'api': 'openai',
        'base_url': 'https://api.openai.com/v1',
        'default_model': 'gpt-x',
        'no_auth': false,
        'has_api_key': true,
        'disabled': false,
        'models': <String>['gpt-x', 'gpt-y'],
        'model_meta': <String, dynamic>{
          'gpt-x': <String, dynamic>{
            'context_limit': 500000000,
            'context_source': 'config',
            'max_output': 8192,
          },
          'gpt-y': <String, dynamic>{
            'context_limit': 200000,
            'context_source': 'discovered',
            'max_output': 0,
          },
        },
      },
      <String, dynamic>{
        'name': 'local',
        'api': 'openai',
        'base_url': 'http://127.0.0.1:8080/v1',
        'default_model': 'lfm',
        'no_auth': true,
        'has_api_key': false,
        'disabled': true,
        'models': <String>['lfm'],
      },
    ],
  };
}

class _FakeModelsClient extends HermeticSdkClient {
  _FakeModelsClient() : super(host: 'localhost', port: 8081) {
    modelsStructured = _deepCopy(_seedModels());
  }

  bool failLoad = false;
  bool failSave = false;
  int loads = 0;
  int saves = 0;
  Map<String, dynamic>? lastSlots;
  Map<String, dynamic>? lastAliases;

  @override
  Future<Map<String, dynamic>> getModelsStructured() async {
    loads++;
    if (failLoad) {
      throw SdkApiException(message: 'models unavailable', statusCode: 503);
    }
    return _deepCopy(modelsStructured);
  }

  @override
  Future<Map<String, dynamic>> saveModelsStructured({
    Map<String, dynamic>? slots,
    Map<String, dynamic>? aliases,
  }) async {
    saves++;
    lastSlots = slots == null ? null : _deepCopy(slots);
    lastAliases = aliases == null ? null : _deepCopy(aliases);
    if (failSave) {
      throw SdkApiException(message: 'models refused', statusCode: 500);
    }
    return super.saveModelsStructured(slots: slots, aliases: aliases);
  }
}

Future<ProviderContainer> _pumpModels(
  WidgetTester tester,
  _FakeModelsClient client,
) async {
  tester.view.physicalSize = const Size(1600, 2200);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  final container = ProviderContainer(
    overrides: [sdkClientProvider.overrideWithValue(client)],
  );
  addTearDown(container.dispose);
  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: ModelsSection())),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return container;
}

Finder _key(String name) => find.byKey(ValueKey(name));

String _fieldText(WidgetTester tester, String keyName) =>
    tester.widget<TextField>(_key(keyName)).controller!.text;

Future<void> _enterVisible(
  WidgetTester tester,
  Finder finder,
  String text,
) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.enterText(finder, text);
  await tester.pumpAndSettle();
}

Future<void> _tapVisible(WidgetTester tester, Finder finder) async {
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('renders slots, aliases and the read-only provider overview', (
    tester,
  ) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    expect(_key('models-section'), findsOneWidget);
    expect(find.text('chat and work models'), findsOneWidget);
    expect(find.text('decision and safety'), findsOneWidget);
    expect(find.text('model aliases'), findsOneWidget);

    expect(_fieldText(tester, 'models-slot-model'), 'openai/gpt-x');
    expect(_fieldText(tester, 'models-slot-small_model'), 'local/lfm');
    expect(
      _fieldText(tester, 'models-slot-decision_escalation_threshold'),
      '0.85',
    );
    expect(
      _fieldText(tester, 'models-slot-decision_gate_tools'),
      'shell, file_write',
    );
    expect(_fieldText(tester, 'models-slot-disabled_providers'), 'gala-llama');
    expect(
      tester.widget<Switch>(_key('models-slot-decision_gate_enabled')).value,
      isFalse,
    );

    // Every text slot carries the provider/model or alias hint.
    final modelField = tester.widget<TextField>(_key('models-slot-model'));
    expect(modelField.decoration?.hintText, 'provider/model or alias name');

    // Aliases sorted by name.
    final classifierRow = _key('models-alias-row-classifier');
    final thinkhardRow = _key('models-alias-row-thinkhard');
    expect(classifierRow, findsOneWidget);
    expect(thinkhardRow, findsOneWidget);
    expect(
      _fieldText(tester, 'models-alias-models-classifier'),
      'local/lfm, ollama/llama3.2',
    );
    expect(
      _fieldText(tester, 'models-alias-default-model-classifier'),
      'local/lfm',
    );
    expect(_fieldText(tester, 'models-alias-timeout-classifier'), '10');
    expect(_fieldText(tester, 'models-alias-max-fails-classifier'), '2');
    expect(
      tester
          .widget<MeeptSelect<String>>(
            _key('models-alias-price-group-classifier'),
          )
          .value,
      'free',
    );
    expect(
      tester
          .widget<Switch>(_key('models-alias-balanced-sticky-classifier'))
          .value,
      isFalse,
    );
    expect(
      tester
          .widget<Switch>(_key('models-alias-balanced-sticky-thinkhard'))
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<MeeptSelect<String>>(
            _key('models-alias-price-group-thinkhard'),
          )
          .value,
      'paid',
    );

    // Provider overview rows.
    final openaiRow = _key('models-provider-row-openai');
    expect(openaiRow, findsOneWidget);
    expect(
      find.descendant(of: openaiRow, matching: find.text('api: openai')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: openaiRow,
        matching: find.text('base url: https://api.openai.com/v1'),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: openaiRow,
        matching: find.text('default model: gpt-x'),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(of: openaiRow, matching: find.text('no auth: no')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: openaiRow,
        matching: find.text('api key: configured'),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(of: openaiRow, matching: find.text('disabled: no')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: openaiRow,
        matching: find.text('models: gpt-x, gpt-y'),
      ),
      findsOneWidget,
    );

    // Effective context line per model (issue #599): config > detected > catalog.
    expect(
      find.descendant(
        of: openaiRow,
        matching: find.text(
          'context: gpt-x: 500,000,000 (config), gpt-y: 200,000 (discovered)',
        ),
      ),
      findsOneWidget,
    );

    final localRow = _key('models-provider-row-local');
    expect(localRow, findsOneWidget);
    expect(
      find.descendant(of: localRow, matching: find.text('api key: missing')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: localRow, matching: find.text('no auth: yes')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: localRow, matching: find.text('disabled: yes')),
      findsOneWidget,
    );
    expect(
      find.descendant(of: localRow, matching: find.text('models: lfm')),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: localRow,
        matching: find.text('context: lfm: unknown (unknown)'),
      ),
      findsOneWidget,
    );

    // Refs line lists provider/model refs and alias names.
    final refs = tester.widget<Text>(_key('models-slot-refs')).data ?? '';
    expect(refs, contains('openai/gpt-x'));
    expect(refs, contains('openai/gpt-y'));
    expect(refs, contains('local/lfm'));
    expect(refs, contains('alias: classifier, thinkhard'));

    // Muted provider note.
    final note = tester.widget<Text>(_key('models-providers-note')).data ?? '';
    expect(note, contains('provider credentials are managed in setup'));
    expect(note, contains('raw models.json5 editor (config files)'));

    // Clean section starts with save disabled.
    expect(
      tester.widget<FilledButton>(_key('models-save-button')).onPressed,
      isNull,
    );
  });

  testWidgets('editing one slot saves only that slot key', (tester) async {
    final client = _FakeModelsClient();
    final container = await _pumpModels(tester, client);

    await _enterVisible(tester, _key('models-slot-small_model'), 'local/other');

    expect(
      tester.widget<FilledButton>(_key('models-save-button')).onPressed,
      isNotNull,
    );
    await _tapVisible(tester, _key('models-save-button'));

    expect(client.saves, 1);
    expect(client.lastSlots, <String, dynamic>{'small_model': 'local/other'});
    expect(client.lastAliases, isNull);
    expect(find.text('model settings saved'), findsOneWidget);
    expect(_key('models-save-notice'), findsOneWidget);
    expect(
      tester.widget<FilledButton>(_key('models-save-button')).onPressed,
      isNull,
    );
    expect(container.read(settingsNestedDirtyProvider).isDirty, isFalse);
  });

  testWidgets('toggle and list slots save typed values', (tester) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    await _tapVisible(tester, _key('models-slot-decision_gate_enabled'));
    await _enterVisible(
      tester,
      _key('models-slot-decision_gate_tools'),
      'shell, file_read',
    );
    await _enterVisible(
      tester,
      _key('models-slot-disabled_providers'),
      'gala-llama, other',
    );
    await _enterVisible(
      tester,
      _key('models-slot-decision_escalation_threshold'),
      '0.9',
    );
    await _tapVisible(tester, _key('models-save-button'));

    expect(client.lastSlots, <String, dynamic>{
      'decision_escalation_threshold': 0.9,
      'decision_gate_enabled': true,
      'decision_gate_tools': <String>['shell', 'file_read'],
      'disabled_providers': <String>['gala-llama', 'other'],
    });
    expect(client.lastAliases, isNull);
  });

  testWidgets('editing one alias sends only that alias object', (tester) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    await _enterVisible(
      tester,
      _key('models-alias-default-model-classifier'),
      'ollama/llama3.2',
    );
    await _tapVisible(tester, _key('models-save-button'));

    expect(client.lastSlots, isNull);
    expect(client.lastAliases, <String, dynamic>{
      'classifier': <String, dynamic>{
        'models': <String>['local/lfm', 'ollama/llama3.2'],
        'timeout': 10,
        'max_fails': 2,
        'default_model': 'ollama/llama3.2',
        'balanced_sticky_requests': false,
        'price_group': 'free',
      },
    });
  });

  testWidgets('adding an alias sends a new alias with empty defaults', (
    tester,
  ) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    await _tapVisible(tester, _key('models-alias-add'));
    expect(find.byType(AlertDialog), findsOneWidget);
    await _enterVisible(tester, _key('models-alias-name'), 'newone');
    await _tapVisible(tester, _key('models-alias-add-confirm'));

    expect(find.byType(AlertDialog), findsNothing);
    expect(_key('models-alias-row-newone'), findsOneWidget);
    expect(_fieldText(tester, 'models-alias-timeout-newone'), '0');
    expect(_fieldText(tester, 'models-alias-max-fails-newone'), '0');

    await _enterVisible(
      tester,
      _key('models-alias-models-newone'),
      'openai/gpt-x',
    );
    await _tapVisible(tester, _key('models-save-button'));

    expect(client.lastSlots, isNull);
    expect(client.lastAliases, <String, dynamic>{
      'newone': <String, dynamic>{
        'models': <String>['openai/gpt-x'],
        'timeout': 0,
        'max_fails': 0,
        'default_model': '',
        'balanced_sticky_requests': false,
        'price_group': '',
      },
    });
  });

  testWidgets('deleting an alias confirms first and sends null', (
    tester,
  ) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    await _tapVisible(tester, _key('models-alias-delete-thinkhard'));
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(find.text('delete alias?'), findsOneWidget);
    await _tapVisible(tester, _key('models-alias-delete-cancel-thinkhard'));
    expect(_key('models-alias-row-thinkhard'), findsOneWidget);

    await _tapVisible(tester, _key('models-alias-delete-thinkhard'));
    await _tapVisible(tester, _key('models-alias-delete-confirm-thinkhard'));
    expect(_key('models-alias-row-thinkhard'), findsNothing);

    await _tapVisible(tester, _key('models-save-button'));
    expect(client.lastSlots, isNull);
    expect(client.lastAliases, <String, dynamic>{'thinkhard': null});
    expect(_key('models-alias-row-thinkhard'), findsNothing);
    final stored = client.modelsStructured['aliases'] as Map;
    expect(stored.containsKey('thinkhard'), isFalse);
  });

  testWidgets('a save failure keeps the edit dirty and names the message', (
    tester,
  ) async {
    final client = _FakeModelsClient()..failSave = true;
    final container = await _pumpModels(tester, client);

    await _enterVisible(tester, _key('models-slot-model'), 'openai/gpt-z');
    await _tapVisible(tester, _key('models-save-button'));

    final error = _key('models-save-error');
    expect(error, findsOneWidget);
    expect(tester.widget<Text>(error).data, 'models refused');
    expect(tester.widget<Text>(error).data, isNot(contains('SdkApiException')));
    expect(_fieldText(tester, 'models-slot-model'), 'openai/gpt-z');
    expect(
      tester.widget<FilledButton>(_key('models-save-button')).onPressed,
      isNotNull,
    );
    expect(container.read(settingsNestedDirtyProvider).isDirty, isTrue);
    expect(_key('models-save-notice'), findsNothing);

    client.failSave = false;
    await _tapVisible(tester, _key('models-save-button'));
    expect(_key('models-save-error'), findsNothing);
    expect(_key('models-save-notice'), findsOneWidget);
    expect(client.lastSlots, <String, dynamic>{'model': 'openai/gpt-z'});
    expect(container.read(settingsNestedDirtyProvider).isDirty, isFalse);
  });

  testWidgets('load failure shows the daemon message and retry recovers', (
    tester,
  ) async {
    final client = _FakeModelsClient()..failLoad = true;
    await _pumpModels(tester, client);

    expect(
      find.textContaining('could not load model settings: models unavailable'),
      findsOneWidget,
    );
    expect(_key('models-slot-model'), findsNothing);

    client.failLoad = false;
    await _tapVisible(tester, find.widgetWithText(OutlinedButton, 'retry'));

    expect(_key('models-slot-model'), findsOneWidget);
    expect(_fieldText(tester, 'models-slot-model'), 'openai/gpt-x');
    expect(client.loads, greaterThanOrEqualTo(2));
  });

  testWidgets('add alias dialog rejects bad names and duplicates', (
    tester,
  ) async {
    final client = _FakeModelsClient();
    await _pumpModels(tester, client);

    await _tapVisible(tester, _key('models-alias-add'));
    await _enterVisible(tester, _key('models-alias-name'), 'Bad Name');
    await _tapVisible(tester, _key('models-alias-add-confirm'));
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(
      find.textContaining('use lowercase letters, numbers, hyphens'),
      findsOneWidget,
    );

    await _enterVisible(tester, _key('models-alias-name'), 'classifier');
    await _tapVisible(tester, _key('models-alias-add-confirm'));
    expect(find.byType(AlertDialog), findsOneWidget);
    expect(
      find.text('an alias named classifier already exists'),
      findsOneWidget,
    );

    await _enterVisible(tester, _key('models-alias-name'), 'new_alias');
    await _tapVisible(tester, _key('models-alias-add-confirm'));
    expect(find.byType(AlertDialog), findsNothing);
    expect(_key('models-alias-row-new_alias'), findsOneWidget);
  });

  testWidgets('unsaved model edits set the shared nested dirty tracker', (
    tester,
  ) async {
    final client = _FakeModelsClient();
    final container = await _pumpModels(tester, client);

    await _enterVisible(tester, _key('models-slot-model'), 'openai/gpt-z');
    expect(container.read(settingsNestedDirtyProvider).isDirty, isTrue);

    await tester.pumpWidget(const SizedBox.shrink());
    await tester.pump();
    expect(container.read(settingsNestedDirtyProvider).isDirty, isFalse);
  });
}
