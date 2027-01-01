// GUI UI test gate — plans/20261228-collections/02-ui/00T-ui-tests.md (T2;
// master contract C5 settings card + C2 aging keys; matrix F11).
//
// Pins the Flutter session-aging settings card: the `session aging` hub
// section, `session-aging-card`, the eight C5 lowercase labels, every pinned
// control key, keep-hot-days disabled while never-archive-hot is on, and the
// save path posting content whose `session.aging` block carries the edited
// values while an unrelated top-level key (`llm`) is preserved.
//
// RED intent today: `session aging` is not a settings hub section and none of
// the `session-aging-*` keys exist, so the card assertions fail RED until
// 02-ui/03-flutter-aging-settings lands. TESTS ONLY.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/router.dart' show buildRouter;
import 'package:meept_ui/features/settings/json5_ish.dart'
    show decodeJson5Object;

import 'pump_app.dart';
import 'stub_daemon.dart';

Key k(String name) => ValueKey(name);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late ProviderContainer container;

  /// Pump the real shell at /settings inside the real provider graph.
  Future<void> pumpSettings(WidgetTester tester, StubDaemon daemon) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);

    container = ProviderContainer(overrides: stubOverrides(daemon));
    addTearDown(container.dispose);
    final router = buildRouter(initialLocation: '/settings');
    addTearDown(router.dispose);

    await tester.runAsync(() async {
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp.router(routerConfig: router),
        ),
      );
    });
    await tester.pump();
  }

  /// Wait for [finder] to resolve, letting real dio replies land between
  /// frames.
  Future<void> pumpUntilFound(
    WidgetTester tester,
    Finder finder, {
    Duration timeout = const Duration(seconds: 15),
    String? reason,
  }) async {
    final deadline = DateTime.now().add(timeout);
    while (DateTime.now().isBefore(deadline)) {
      if (finder.evaluate().isNotEmpty) return;
      await tester.runAsync(
        () => Future<void>.delayed(const Duration(milliseconds: 20)),
      );
      await tester.pump();
    }
    fail('timed out waiting for $finder${reason == null ? '' : ' ($reason)'}');
  }

  Future<void> tapAndSettle(WidgetTester tester, Finder finder) async {
    // 2026-12-31 contract delta: the aging card grew from 7 to 11 rows (the
    // aging enabled / archive dir / search archives / auto thaw keys), so
    // lower controls (the prune switch and the save button) can sit below the
    // hub's fold; scroll them into view before tapping.
    await tester.ensureVisible(finder);
    await tester.pump();
    await tester.runAsync(() async {
      await tester.tap(finder);
      await tester.pump();
      await Future<void>.delayed(const Duration(milliseconds: 250));
    });
    await tester.pump();
  }

  /// Open the `session aging` hub section: tap the `session aging` nav label
  /// (C5 lowercase section name) and wait for the pinned card key.
  Future<Finder> openSessionAging(
    WidgetTester tester,
    StubDaemon daemon,
  ) async {
    await pumpSettings(tester, daemon);
    final nav = find.textContaining('session aging');
    await pumpUntilFound(
      tester,
      nav,
      reason: 'C5: the settings hub lists a `session aging` section',
    );
    await tapAndSettle(tester, nav.first);
    final card = find.byKey(k('session-aging-card'));
    await pumpUntilFound(
      tester,
      card,
      reason: 'C5: the card key is session-aging-card',
    );
    return card;
  }

  /// True when the control keyed by [finder] is disabled: a TextField with
  /// `enabled: false`, or a pointer guard (IgnorePointer/AbsorbPointer)
  /// around it.
  bool controlDisabled(WidgetTester tester, Finder finder) {
    for (final w in tester.widgetList(finder)) {
      if (w is TextField) return !(w.enabled ?? true);
      // FormField.enabled is non-nullable (defaults to true), so there is
      // no null fallback here: the `enabled: false` argument on a
      // TextFormField lands on it.
      if (w is TextFormField) return !w.enabled;
      if (w is IgnorePointer) return w.ignoring;
      if (w is AbsorbPointer) return w.absorbing;
    }
    final field = find.descendant(
      of: finder,
      matching: find.byType(TextField),
      matchRoot: true,
    );
    if (field.evaluate().isNotEmpty) {
      return !(tester.widget<TextField>(field.first).enabled ?? true);
    }
    fail('controlDisabled: $finder is neither a text field nor a guard');
  }

  /// Toggle the switch keyed by [key] (the key may sit on the Switch, a
  /// SwitchListTile, or a wrapper row holding one).
  Future<void> toggleSwitch(WidgetTester tester, Key key) async {
    final target = find.byKey(key);
    expect(target, findsOneWidget, reason: 'pinned control $key must exist');
    final sw = find.descendant(
      of: target,
      matching: find.byType(Switch),
      matchRoot: true,
    );
    if (sw.evaluate().isNotEmpty) {
      await tapAndSettle(tester, sw.first);
      return;
    }
    final tile = find.descendant(
      of: target,
      matching: find.byType(SwitchListTile),
      matchRoot: true,
    );
    if (tile.evaluate().isNotEmpty) {
      await tapAndSettle(tester, tile.first);
      return;
    }
    await tapAndSettle(tester, target);
  }

  /// The on/off state of the switch keyed by [key].
  bool switchIsOn(WidgetTester tester, Key key) {
    final target = find.byKey(key);
    final sw = find.descendant(
      of: target,
      matching: find.byType(Switch),
      matchRoot: true,
    );
    if (sw.evaluate().isNotEmpty) {
      return tester.widget<Switch>(sw.first).value;
    }
    final tile = find.descendant(
      of: target,
      matching: find.byType(SwitchListTile),
      matchRoot: true,
    );
    if (tile.evaluate().isNotEmpty) {
      return tester.widget<SwitchListTile>(tile.first).value;
    }
    fail('switchIsOn: $key has no Switch or SwitchListTile');
  }

  /// The daemon main config fixture: an unrelated `llm` block, a `session`
  /// block, and the full `session.aging` block.
  const mainConfigFixture = '''
{
  "llm": {"default_alias": "local", "reasoning_effort": "high"},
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
''';

  group('session aging settings card (C5 / F11)', () {
    late StubDaemon daemon;

    setUp(() async {
      daemon = await StubDaemon.start();
      addTearDown(() async => daemon.dispose());
      daemon.enqueueMainConfig(mainConfigFixture);
    });

    testWidgets('TestSessionAgingCardLabelsAndControls', (tester) async {
      final card = await openSessionAging(tester, daemon);

      // C5: the eight lowercase labels, exactly as pinned.
      for (final label in <String>[
        'keep collection members hot',
        'never archive hot sessions',
        'keep hot period',
        'roll collection sessions together',
        'archived grace',
        'cold grace',
        'check interval',
        'prune instead of archive',
      ]) {
        expect(
          find.descendant(of: card, matching: find.textContaining(label)),
          findsWidgets,
          reason: 'C5: the session aging card carries the label `$label`',
        );
      }

      // C5: every pinned control key.
      for (final key in <String>[
        'session-aging-never-archive-hot',
        'session-aging-keep-hot-days',
        'session-aging-roll-together',
        'session-aging-grace-days',
        'session-aging-cold-grace-days',
        'session-aging-interval-hours',
        'session-aging-prune-instead-of-archive',
        'session-aging-save',
      ]) {
        expect(
          find.byKey(k(key)),
          findsOneWidget,
          reason: 'C5: pinned settings control `$key` must render',
        );
      }

      // C5: keep hot days is disabled while never-archive-hot is on.
      expect(
        switchIsOn(tester, k('session-aging-never-archive-hot')),
        isTrue,
        reason: 'fixture has never_archive_hot true',
      );
      expect(
        controlDisabled(tester, find.byKey(k('session-aging-keep-hot-days'))),
        isTrue,
        reason: 'C5: keep hot period is disabled while never-archive-hot is on',
      );
    });

    testWidgets('TestSessionAgingCardDefaultsWhenBlockAbsent', (tester) async {
      // No session.aging block at all: C2 defaults apply (never archive hot
      // true, keep hot days 90, prune off).
      daemon.enqueueMainConfig('''
{
  "llm": {"default_alias": "local"}
}
''');
      final card = await openSessionAging(tester, daemon);

      expect(
        switchIsOn(tester, k('session-aging-never-archive-hot')),
        isTrue,
        reason: 'C2: never_archive_hot nil defaults to true',
      );
      expect(
        switchIsOn(tester, k('session-aging-prune-instead-of-archive')),
        isFalse,
        reason: 'C2: prune_instead_of_archive defaults to false',
      );
      expect(
        controlDisabled(tester, find.byKey(k('session-aging-keep-hot-days'))),
        isTrue,
        reason: 'keep hot period is disabled while never-archive-hot is on',
      );
      expect(
        find.descendant(of: card, matching: find.text('90')),
        findsWidgets,
        reason: 'C2: keep_hot_days defaults to 90',
      );
    });

    testWidgets('TestSessionAgingCardSavePostsEditedAgingBlock', (
      tester,
    ) async {
      final card = await openSessionAging(tester, daemon);

      // Turn never-archive-hot OFF -> keep-hot-days enables.
      await toggleSwitch(tester, k('session-aging-never-archive-hot'));
      expect(
        switchIsOn(tester, k('session-aging-never-archive-hot')),
        isFalse,
        reason: 'tapping the toggle turns never_archive_hot off',
      );
      final keepHot = find.byKey(k('session-aging-keep-hot-days'));
      await pumpUntilFound(
        tester,
        keepHot,
        reason: 'keep hot days control stays rendered after the toggle',
      );
      expect(
        controlDisabled(tester, keepHot),
        isFalse,
        reason: 'keep hot period enables once never-archive-hot is off',
      );

      await tester.runAsync(() async {
        await tester.enterText(keepHot, '90');
        await tester.pump();
      });
      await tester.pump();

      // Turn prune-instead-of-archive ON.
      await toggleSwitch(tester, k('session-aging-prune-instead-of-archive'));
      expect(
        switchIsOn(tester, k('session-aging-prune-instead-of-archive')),
        isTrue,
      );

      expect(
        find.descendant(
          of: card,
          matching: find.byKey(k('session-aging-save')),
        ),
        findsOneWidget,
      );
      await tapAndSettle(tester, find.byKey(k('session-aging-save')));

      final deadline = DateTime.now().add(const Duration(seconds: 10));
      while (DateTime.now().isBefore(deadline) &&
          daemon.mainConfigBodies.isEmpty) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
        await tester.pump();
      }
      expect(
        daemon.mainConfigBodies,
        hasLength(1),
        reason: 'C5: save POSTs /api/v1/config/main exactly once',
      );
      final posted = daemon.mainConfigBodies.single['content'];
      expect(
        posted,
        isA<String>(),
        reason: 'POST /api/v1/config/main carries {content: <json5 text>}',
      );

      final doc = decodeJson5Object(posted as String);
      final session = doc['session'];
      expect(session, isA<Map>(), reason: 'session block preserved');
      final aging = (session as Map)['aging'];
      expect(aging, isA<Map>(), reason: 'session.aging block written');
      final ag = aging as Map;
      expect(
        ag['keep_hot_days'],
        90,
        reason: 'C5: edited keep hot period round-trips',
      );
      expect(
        ag['never_archive_hot'],
        isFalse,
        reason: 'C5: toggled never_archive_hot round-trips',
      );
      expect(
        ag['roll_together'],
        isTrue,
        reason: 'C2: untouched roll_together keeps its fixture value',
      );
      expect(
        ag['prune_instead_of_archive'],
        isTrue,
        reason: 'C5: toggled prune_instead_of_archive round-trips',
      );
      expect(ag['grace_days'], 45, reason: 'archived grace round-trips');
      expect(ag['cold_grace_days'], 365, reason: 'cold grace round-trips');
      expect(ag['interval_hours'], 24, reason: 'check interval round-trips');

      final llm = doc['llm'];
      expect(llm, isA<Map>(), reason: 'unrelated top-level key preserved');
      expect(
        (llm as Map)['default_alias'],
        'local',
        reason: 'unrelated llm block is not rewritten by the aging card',
      );
      expect(
        llm['reasoning_effort'],
        'high',
        reason: 'unrelated llm block keeps every key',
      );
    });
  });
}
