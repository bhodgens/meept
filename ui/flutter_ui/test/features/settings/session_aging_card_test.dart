// Widget tests for the session aging card's four newer AgingConfig keys:
// enabled, archive_dir, search_archives and auto_thaw. Covers the daemon
// defaults when the block is absent, prefill from a stored block and the
// save round-trip through session.aging while other blocks are preserved.

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/settings/json5_ish.dart';
import 'package:meept_ui/features/settings/session_aging_card.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../support/hermetic_sdk_client.dart';

class _AgingClient extends HermeticSdkClient {
  _AgingClient({required this.mainText}) : super(host: 'localhost', port: 8081);

  String mainText;
  bool writable = true;
  final List<String> saved = <String>[];

  @override
  Future<MainConfigFile> getMainConfig() async => MainConfigFile(
    path: '/tmp/meept.json5',
    content: mainText,
    writable: writable,
  );

  @override
  Future<void> saveMainConfig(String content) async {
    saved.add(content);
    mainText = content;
  }
}

Future<void> _pumpCard(WidgetTester tester, _AgingClient client) async {
  tester.view.physicalSize = const Size(1400, 1400);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [sdkClientProvider.overrideWithValue(client)],
      child: const MaterialApp(
        home: Scaffold(body: SingleChildScrollView(child: SessionAgingCard())),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> _tapKey(WidgetTester tester, String key) async {
  final finder = find.byKey(ValueKey(key));
  expect(finder, findsOneWidget, reason: 'control "$key" must exist');
  await tester.ensureVisible(finder);
  await tester.pumpAndSettle();
  await tester.tap(finder);
  await tester.pumpAndSettle();
}

String _fieldText(WidgetTester tester, String key) {
  return tester.widget<TextField>(find.byKey(ValueKey(key))).controller?.text ??
      '';
}

void main() {
  testWidgets('absent aging block renders the daemon defaults for the four '
      'new keys', (tester) async {
    final client = _AgingClient(
      mainText: '{"llm": {"default_alias": "local"}}',
    );
    await _pumpCard(tester, client);

    expect(find.byKey(const ValueKey('session-aging-card')), findsOneWidget);
    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('session-aging-enabled')))
          .value,
      isFalse,
      reason: 'enabled defaults to false (aging is opt in)',
    );
    expect(_fieldText(tester, 'session-aging-archive-dir'), '');
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('session-aging-search-archives')),
          )
          .value,
      isFalse,
    );
    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('session-aging-auto-thaw')))
          .value,
      isTrue,
    );
    // Existing defaults still hold.
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('session-aging-never-archive-hot')),
          )
          .value,
      isTrue,
    );
    expect(find.text('session aging ready'), findsOneWidget);
  });

  testWidgets('prefills the four new keys from the stored block', (
    tester,
  ) async {
    final client = _AgingClient(
      mainText: '''
{
  "session": {
    "aging": {
      "enabled": true,
      "archive_dir": "/data/archives",
      "search_archives": true,
      "auto_thaw": false,
      "keep_hot_days": 45,
      "never_archive_hot": true,
      "roll_together": true,
      "grace_days": 45,
      "cold_grace_days": 365,
      "interval_hours": 24,
      "prune_instead_of_archive": false
    }
  }
}
''',
    );
    await _pumpCard(tester, client);

    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('session-aging-enabled')))
          .value,
      isTrue,
    );
    expect(_fieldText(tester, 'session-aging-archive-dir'), '/data/archives');
    expect(
      tester
          .widget<Switch>(
            find.byKey(const ValueKey('session-aging-search-archives')),
          )
          .value,
      isTrue,
    );
    expect(
      tester
          .widget<Switch>(find.byKey(const ValueKey('session-aging-auto-thaw')))
          .value,
      isFalse,
    );
    expect(find.text('session aging ready'), findsOneWidget);
  });

  testWidgets('edits to enabled, archive_dir, search_archives and auto_thaw '
      'round-trip on save and preserve other blocks', (tester) async {
    final client = _AgingClient(
      mainText: '''
{
  "llm": {"default_alias": "local"},
  "session": {
    "aging": {
      "keep_hot_days": 45,
      "never_archive_hot": true,
      "roll_together": true,
      "grace_days": 45,
      "cold_grace_days": 365,
      "interval_hours": 24,
      "prune_instead_of_archive": false
    }
  }
}
''',
    );
    await _pumpCard(tester, client);

    await _tapKey(tester, 'session-aging-enabled');
    await _tapKey(tester, 'session-aging-search-archives');
    await _tapKey(tester, 'session-aging-auto-thaw');
    final dir = find.byKey(const ValueKey('session-aging-archive-dir'));
    await tester.ensureVisible(dir);
    await tester.pumpAndSettle();
    await tester.enterText(dir, '/var/archive');
    await tester.pumpAndSettle();

    expect(find.text('unsaved session aging changes'), findsOneWidget);
    await _tapKey(tester, 'session-aging-save');

    expect(client.saved, hasLength(1));
    final doc = decodeJson5Object(client.saved.single);
    final session = doc['session'] as Map;
    final aging = session['aging'] as Map;
    expect(aging['enabled'], isTrue);
    expect(aging['archive_dir'], '/var/archive');
    expect(aging['search_archives'], isTrue);
    expect(aging['auto_thaw'], isFalse);
    // Existing keys keep their values.
    expect(aging['keep_hot_days'], 45);
    expect(aging['grace_days'], 45);
    expect(aging['cold_grace_days'], 365);
    expect(aging['interval_hours'], 24);
    expect(aging['never_archive_hot'], isTrue);
    expect(aging['roll_together'], isTrue);
    expect(aging['prune_instead_of_archive'], isFalse);
    // Unrelated top-level block preserved.
    expect((doc['llm'] as Map)['default_alias'], 'local');
  });
}
