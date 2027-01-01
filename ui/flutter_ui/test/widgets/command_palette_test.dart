import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/gui_section.dart';
import 'package:meept_ui/widgets/command_palette.dart';

void main() {
  testWidgets('shows all 15 items with labels', (tester) async {
    // Tall surface: 15 items must all be built/findable in the viewport
    // (the palette list is a ListView, so off-viewport rows are not
    // rendered and find.text would miss them).
    tester.view.physicalSize = const Size(800, 1600);
    tester.view.devicePixelRatio = 1.0;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: CommandPalette(
            items: CommandPalette.defaultItems,
            onSelected: (_) {},
          ),
        ),
      ),
    );
    await tester.pump();
    // 18 = five section rows (sessions, plans, tasks, agents, overwatch)
    // + the collections lane row (c, 2026-12-31 owner directive)
    // + twelve actions. Leaf 01-04 of the 20261219-gui-rail-shell tree added
    // overwatch and search and moved voice p -> w, taking it from 16.
    expect(CommandPalette.defaultItems.length, 18);
    // Wave B (2026-12-26) renamed the chat section's display label to
    // 'sessions'; stages 6-8 (2026-12-27) retired the duplicate sessions
    // section — exactly ONE 'sessions' row remains and no 'chat' row.
    expect(find.text('chat'), findsNothing);
    expect(find.text('sessions'), findsOneWidget);
    expect(find.text('collections'), findsOneWidget);
    expect(find.text('agents'), findsOneWidget);
    expect(find.text('new session'), findsOneWidget);
    expect(find.text('find…'), findsOneWidget);
    expect(find.text('memory'), findsOneWidget);
    expect(find.text('memory review'), findsOneWidget);
    expect(find.text('users'), findsOneWidget);
    expect(find.text('activity view'), findsOneWidget);
    expect(find.text('intake status'), findsOneWidget);
    expect(find.text('kanban board'), findsOneWidget);
    expect(find.text('voice'), findsOneWidget);
  });

  testWidgets('manifest parity: agents key e, edit description key r', (
    tester,
  ) async {
    final items = {
      for (final i in CommandPalette.defaultItems) i.label: i.keybinding,
    };
    // TUI ViewAgents default (internal/tui/config.go ViewAgents: 'e') and
    // the gui_inventory.json manifest — the GUI must carry identical keys.
    expect(items['agents'], 'e');
    // TUI RenameSession default ('r').
    expect(items['edit description'], 'r');
    // Manifest keys for the memory-family items.
    expect(items['memory'], 'm');
    expect(items['memory review'], 'v');
    expect(items['users'], 'u');
    // REG-03 (owner ruling 2026-12-25, F-03 amendment): the activity view row
    // no longer carries a keybinding — kSectionKeys gives 'a' to automations
    // and the shell's single-key dispatch checks kSectionKeys first, so the
    // old printed 'a' never fired for /activity. The row stays clickable.
    expect(items['activity view'], '');
    // The letter the palette no longer advertises must not be in the index:
    // pressing 'a' goes to automations and nothing else claims it.
    expect(CommandPalette.keyIndex.containsKey('a'), isFalse);
  });

  test('rail parity: section rows derive every key from kSectionKeys', () {
    // Wave B (2026-12-26): the chat section's display label is 'sessions',
    // colliding with the sessions section's label — a label-keyed map can
    // only hold one of them. Key the map by keybinding instead: each section
    // row is unique by its letter (c s l t e o), which is also the rail's
    // dispatch identity.
    final items = {
      for (final i in CommandPalette.defaultItems)
        if (i.keybinding.isNotEmpty) i.keybinding: i,
    };
    // TUI-C2 owner remap: plans l, projects p, overwatch o.
    // 2026-12-31 owner directive: sessions s, collections c on both surfaces.
    expect(items['s']!.label, 'sessions');
    expect(items['c']!.label, 'collections');
    expect(items['l']!.label, 'plans');
    expect(items['p']!.label, 'projects');
    expect(items['o']!.label, 'overwatch');
    // '/' is the TUI global-search key; 'find…' keeps 'f'.
    expect(items['/']!.label, 'search');
    expect(items['f']!.label, 'find…');
    // Voice moved off 'p' (it collided with projects).
    expect(items['w']!.label, 'voice');
    for (final section in kPaletteSections) {
      expect(
        items[kSectionKeys[section]]!.label,
        kSectionLabels[section],
        reason: 'palette row for ${section.name} disagrees with the rail',
      );
    }
  });

  test('every keybinding is unique (a duplicate silently shadows a row)', () {
    final seen = <String, String>{};
    for (final item in CommandPalette.defaultItems) {
      final previous = seen[item.keybinding];
      expect(
        previous,
        isNull,
        reason: '${item.label} and $previous both bind ${item.keybinding}',
      );
      seen[item.keybinding] = item.label;
    }
    expect(CommandPalette.keyIndex.length, CommandPalette.defaultItems.length);
  });

  test('activity view carries the existing /activity route', () {
    final activity = CommandPalette.defaultItems
        .where((item) => item.label == 'activity view')
        .toList();
    expect(activity, hasLength(1));
    expect(activity.single.label, 'activity view');
    expect(activity.single.route, '/activity');
    // Intake is the sibling pattern this fix matches.
    final intake = CommandPalette.defaultItems
        .where((item) => item.label == 'intake status')
        .toList();
    expect(intake.single.route, '/intake');
  });

  test('every palette item has a route, a page, or a host dispatch label', () {
    // Labels the home-screen switches handle without a route or page.
    // Anything else with neither is a silent no-op (issue #114).
    // Wave B (2026-12-26): the chat section's palette row is labelled
    // 'sessions' now (dispatch still resolves it via kSectionLabels), so the
    // set carries 'sessions' once and no 'chat'.
    const dispatched = {
      'sessions',
      'collections',
      'plans',
      'tasks',
      'agents',
      'overwatch',
      'find…',
      'new session',
      'edit description',
      'projects',
      'activity view',
    };
    for (final item in CommandPalette.defaultItems) {
      final wired =
          item.route != null ||
          item.page != null ||
          dispatched.contains(item.label);
      expect(
        wired,
        isTrue,
        reason: '${item.label} has no route, page, or dispatch handler',
      );
    }
  });

  testWidgets('arrow down moves selection; enter activates', (tester) async {
    CommandPaletteItem? selected;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: CommandPalette(
            items: CommandPalette.defaultItems,
            onSelected: (item) => selected = item,
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    // Index 1 = plans (stages 6-8, 2026-12-27: the list shrank to 17 rows;
    // index 0 is 'sessions' on 'c', index 1 is 'plans' on 'l').
    expect(selected?.label, 'plans');
    expect(selected?.keybinding, 'l');
  });

  testWidgets('click activates the tapped item', (tester) async {
    CommandPaletteItem? selected;
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: CommandPalette(
            items: CommandPalette.defaultItems,
            onSelected: (item) => selected = item,
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('tasks'));
    await tester.pump();
    expect(selected?.label, 'tasks');
  });

  testWidgets('empty items does not crash on key events', (tester) async {
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: CommandPalette(items: const [], onSelected: (_) {}),
        ),
      ),
    );
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    // No exception thrown — test passes if we reach here.
  });

  testWidgets('shrinking items list clamps selection without crashing', (
    tester,
  ) async {
    CommandPaletteItem? selected;
    late StateSetter setStateOuter;
    List<CommandPaletteItem> items = CommandPalette.defaultItems;

    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) {
              setStateOuter = setState;
              return CommandPalette(
                items: items,
                onSelected: (item) => selected = item,
              );
            },
          ),
        ),
      ),
    );
    await tester.pump();
    // Move selection down a few times to reach index 5.
    for (int i = 0; i < 5; i++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
    }
    // Shrink the list to 3 items.
    setStateOuter(() {
      items = CommandPalette.defaultItems.take(3).toList();
    });
    await tester.pump();
    // Now press enter — should not RangeError.
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(selected, isNotNull);
  });

  group('type-to-filter', () {
    testWidgets('typing narrows the visible items', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommandPalette(
              items: CommandPalette.defaultItems,
              onSelected: (_) {},
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'session');
      await tester.pump();

      // Matches "sessions" (the chat section's row — the only one since
      // stages 6-8, 2026-12-27) — but not plans/tasks/agents.
      expect(find.text('sessions'), findsOneWidget);
      expect(find.text('chat'), findsNothing);
      expect(find.text('plans'), findsNothing);
      expect(find.text('tasks'), findsNothing);
    });

    testWidgets('filter matches description text too', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommandPalette(
              items: CommandPalette.defaultItems,
              onSelected: (_) {},
            ),
          ),
        ),
      );
      await tester.pump();

      // "employees" only appears in the agents item's description.
      await tester.enterText(find.byType(TextField), 'employees');
      await tester.pump();

      expect(find.text('agents'), findsOneWidget);
      expect(find.text('chat'), findsNothing);
    });

    testWidgets('enter activates the filtered selection', (tester) async {
      CommandPaletteItem? selected;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommandPalette(
              items: CommandPalette.defaultItems,
              onSelected: (item) => selected = item,
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'new');
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();

      expect(selected?.label, 'new session');
    });

    testWidgets('no-match query shows empty list without crashing', (
      tester,
    ) async {
      CommandPaletteItem? selected;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommandPalette(
              items: CommandPalette.defaultItems,
              onSelected: (item) => selected = item,
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'zzzz');
      await tester.pump();
      expect(find.text('chat'), findsNothing);

      // Enter with no candidates must not crash nor select anything.
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(selected, isNull);
    });

    testWidgets('clearing the filter restores all items', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: CommandPalette(
              items: CommandPalette.defaultItems,
              onSelected: (_) {},
            ),
          ),
        ),
      );
      await tester.pump();

      await tester.enterText(find.byType(TextField), 'plans');
      await tester.pump();
      expect(find.text('chat'), findsNothing);

      await tester.enterText(find.byType(TextField), '');
      await tester.pump();
      // Wave B (2026-12-26): the chat section row is labelled 'sessions'
      // now; no 'chat' row exists in the unfiltered list either.
      expect(find.text('chat'), findsNothing);
      // Stages 6-8 (2026-12-27): one 'sessions' row (the chat section).
      expect(find.text('sessions'), findsOneWidget);
      expect(find.text('plans'), findsOneWidget);
      expect(find.text('agents'), findsOneWidget);
    });
  });

  // M15: arrow-key selection must scroll the selected row into view —
  // wrapping around the list used to leave the highlight off-screen.
  group('selection scroll-follow (M15)', () {
    Future<void> pumpBounded(WidgetTester tester) async {
      tester.view.devicePixelRatio = 1.0;
      tester.view.physicalSize = const Size(600, 320);
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Center(
              child: SizedBox(
                width: 480,
                height: 240,
                child: CommandPalette(
                  items: CommandPalette.defaultItems,
                  onSelected: (_) {},
                ),
              ),
            ),
          ),
        ),
      );
      await tester.pump();
    }

    ScrollController controllerOf(WidgetTester tester) =>
        tester.widget<ListView>(find.byType(ListView)).controller!;

    testWidgets('arrow-down past the viewport scrolls the list', (
      tester,
    ) async {
      await pumpBounded(tester);
      final controller = controllerOf(tester);
      expect(controller.offset, 0);

      // Every item but the first in a ~180px list viewport: walk to the last
      // row (17 rows since leaf 01-04 added overwatch + search; stages
      // 6-8, 2026-12-27 took it from 18 by retiring the sessions row).
      for (var i = 0; i < CommandPalette.defaultItems.length - 1; i++) {
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pumpAndSettle();
      }

      expect(
        controller.offset,
        greaterThan(0),
        reason: 'selection walked off-screen; the list must follow it',
      );
      // The selected (last) row is rendered and inside the viewport.
      final users = find.text('users');
      expect(users, findsOneWidget);
      final rowRect = tester.getRect(users);
      final listRect = tester.getRect(find.byType(ListView));
      expect(rowRect.top, greaterThanOrEqualTo(listRect.top - 1));
      expect(rowRect.bottom, lessThanOrEqualTo(listRect.bottom + 1));
    });

    testWidgets('wrap-around scrolls back to the top', (tester) async {
      await pumpBounded(tester);
      final controller = controllerOf(tester);

      for (var i = 0; i < CommandPalette.defaultItems.length - 1; i++) {
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pumpAndSettle();
      }
      expect(controller.offset, greaterThan(0));

      // One more down wraps to index 0 — the list must scroll back up.
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pumpAndSettle();
      expect(controller.offset, 0);
      // Wave B (2026-12-26) + stages 6-8 (2026-12-27): index 0 is the chat
      // section, labelled 'sessions' — the only such row.
      expect(find.text('sessions'), findsOneWidget);
    });

    testWidgets('filter change keeps the selection visible', (tester) async {
      await pumpBounded(tester);
      final controller = controllerOf(tester);

      // Walk deep into the list, then filter down to one late item.
      for (var i = 0; i < 10; i++) {
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
        await tester.pumpAndSettle();
      }
      await tester.enterText(find.byType(TextField), 'users');
      await tester.pumpAndSettle();

      // Selection clamps to the single match and stays on screen. Scope
      // to the ListView: the filter TextField also carries 'users'.
      final row = find.descendant(
        of: find.byType(ListView),
        matching: find.text('users'),
      );
      expect(row, findsOneWidget);
      final rowRect = tester.getRect(row);
      final listRect = tester.getRect(find.byType(ListView));
      expect(rowRect.top, greaterThanOrEqualTo(listRect.top - 1));
      expect(rowRect.bottom, lessThanOrEqualTo(listRect.bottom + 1));
      expect(
        controller.offset,
        lessThanOrEqualTo(controller.position.maxScrollExtent),
      );
    });
  });
}
