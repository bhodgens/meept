import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

import 'package:meept_ui/features/home/surface_kit.dart';
import 'package:meept_ui/services/sdk_client.dart' show SdkApiException;
import 'package:meept_ui/theme/colors.dart';

/// Widget coverage for the shared surface primitives. The three surfaces are
/// written against this exact API, so these tests pin the contract: the
/// eyebrow form, the pill labels/values/tones, the action button, the chip
/// grammar + pick callback, and the inline empty-state escape.
Widget _host(Widget child) => MaterialApp(home: Scaffold(body: child));

void main() {
  group('SurfaceTopbar', () {
    testWidgets('renders RAIL › SECTION, title, pills and the action', (
      tester,
    ) async {
      var enqueued = 0;
      await tester.pumpWidget(
        _host(
          SurfaceTopbar(
            eyebrow: 'queue',
            title: 'job queue',
            pills: const [
              SurfacePill('depth', '3'),
              SurfacePill('running', '2', tone: SurfaceTone.warn),
              SurfacePill('failed', '1', tone: SurfaceTone.bad),
              SurfacePill('done', '148', tone: SurfaceTone.ok),
            ],
            primaryAction: SurfaceTopbarAction(
              label: '+ enqueue',
              onPressed: () => enqueued++,
            ),
          ),
        ),
      );

      // Eyebrow form: `RAIL › <SECTION>`, uppercased from the bare name.
      expect(find.text('RAIL › QUEUE'), findsOneWidget);
      expect(find.text('job queue'), findsOneWidget);
      expect(find.byKey(const ValueKey('surface-topbar')), findsOneWidget);

      // Pills: label + value per pill, each findable by its own key so a
      // surface's e2e can scope a number to its pill.
      for (final (slug, label, value) in [
        ('depth', 'depth', '3'),
        ('running', 'running', '2'),
        ('failed', 'failed', '1'),
        ('done', 'done', '148'),
      ]) {
        final pill = find.byKey(ValueKey('surface-pill-$slug'));
        expect(pill, findsOneWidget, reason: 'pill $slug exists');
        expect(
          find.descendant(of: pill, matching: find.text(label)),
          findsOneWidget,
        );
        expect(
          find.descendant(of: pill, matching: find.text(value)),
          findsOneWidget,
        );
      }

      // The tone colours the value, never the label (mockup `.pill b`).
      final warn = tester.widget<Text>(
        find.byKey(const ValueKey('surface-pill-value-running')),
      );
      expect(warn.style?.color, isNotNull);

      await tester.tap(find.byKey(const ValueKey('surface-topbar-action')));
      expect(enqueued, 1);
    });

    testWidgets('a full eyebrow is used verbatim', (tester) async {
      await tester.pumpWidget(
        _host(
          const SurfaceTopbar(
            eyebrow: 'rail › AUTOMATIONS',
            title: 'automations',
          ),
        ),
      );
      expect(find.text('RAIL › AUTOMATIONS'), findsOneWidget);
      // No double prefix.
      expect(find.textContaining('RAIL › RAIL'), findsNothing);
      // No primary action renders nothing extra.
      expect(find.byKey(const ValueKey('surface-topbar-action')), findsNothing);
    });
  });

  group('SurfaceFilterStrip', () {
    testWidgets('chips pick through the callback and mark the active one', (
      tester,
    ) async {
      final picked = <String>[];
      String active = 'all';
      await tester.pumpWidget(
        StatefulBuilder(
          builder: (context, setState) => _host(
            SurfaceFilterStrip(
              chips: const [
                SurfaceFilterChip('all', 'all'),
                SurfaceFilterChip('running', 'running'),
                SurfaceFilterChip('dead', 'dead letter'),
              ],
              active: active,
              onPick: (id) {
                picked.add(id);
                setState(() => active = id);
              },
              searchHint: 'filter…',
              onSearch: (_) {},
            ),
          ),
        ),
      );

      expect(find.byKey(const ValueKey('surface-filter')), findsOneWidget);
      // Chip labels, including the two-word one.
      expect(find.text('all'), findsOneWidget);
      expect(find.text('dead letter'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('surface-chip-running')));
      await tester.pump();
      expect(picked, ['running']);

      await tester.tap(find.byKey(const ValueKey('surface-chip-dead')));
      await tester.pump();
      expect(picked, ['running', 'dead']);

      // Chips carry `filter <label>` button semantics and report selection,
      // so the active one is announced, not just coloured.
      final semantics = tester.getSemantics(
        find.byKey(const ValueKey('surface-chip-dead')),
      );
      expect(semantics.label, contains('filter dead letter'));

      // Active = accent text, inactive = muted (the tasks strip grammar).
      Color chipText(String id) => tester
          .widget<Text>(
            find.descendant(
              of: find.byKey(ValueKey('surface-chip-$id')),
              matching: find.byType(Text),
            ),
          )
          .style!
          .color!;
      expect(chipText('dead'), CyberpunkColors.active.accent);
      expect(chipText('all'), CyberpunkColors.active.textMuted);
    });

    testWidgets('search reports every keystroke', (tester) async {
      final queries = <String>[];
      await tester.pumpWidget(
        _host(
          SurfaceFilterStrip(
            chips: const [SurfaceFilterChip('all', 'all')],
            active: 'all',
            onPick: (_) {},
            searchHint: 'filter by id',
            onSearch: queries.add,
          ),
        ),
      );

      await tester.enterText(
        find.byKey(const ValueKey('surface-filter-search')),
        'job-8f',
      );
      expect(queries.last, 'job-8f');
      expect(find.text('filter by id'), findsOneWidget);
    });

    testWidgets('a controller lets the surface clear the field', (
      tester,
    ) async {
      final controller = TextEditingController(text: 'stale');
      addTearDown(controller.dispose);
      await tester.pumpWidget(
        _host(
          SurfaceFilterStrip(
            chips: const [SurfaceFilterChip('all', 'all')],
            active: 'all',
            onPick: (_) {},
            searchHint: 'filter…',
            onSearch: (_) {},
            searchController: controller,
          ),
        ),
      );
      expect(find.text('stale'), findsOneWidget);
      controller.clear();
      await tester.pump();
      expect(find.text('stale'), findsNothing);
    });
  });

  group('SurfaceEmptyState', () {
    testWidgets('one line plus the inline escape hatch', (tester) async {
      var escaped = 0;
      await tester.pumpWidget(
        _host(
          SurfaceEmptyState(
            message: 'no jobs match this filter',
            escapeLabel: 'show all',
            onEscape: () => escaped++,
          ),
        ),
      );

      expect(find.byKey(const ValueKey('surface-empty')), findsOneWidget);
      expect(find.text('no jobs match this filter'), findsOneWidget);
      expect(find.text('show all'), findsOneWidget);
      // Inline: message and escape share one line (one Row, one text run
      // apart), never a bordered box.
      expect(find.byType(Container), findsNothing);

      await tester.tap(find.byKey(const ValueKey('surface-empty-escape')));
      expect(escaped, 1);
    });

    testWidgets('omits the escape when there is nothing to escape to', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(const SurfaceEmptyState(message: 'no jobs')),
      );
      expect(find.text('no jobs'), findsOneWidget);
      expect(find.byKey(const ValueKey('surface-empty-escape')), findsNothing);
    });
  });

  group('surfaceErrorLine', () {
    test('an SdkApiException yields the daemon sentence, not the repr', () {
      final line = surfaceErrorLine(
        SdkApiException(
          message: 'file changed since apply — refusing to overwrite',
          statusCode: 409,
        ),
      );
      expect(line, 'file changed since apply — refusing to overwrite');
      expect(line, isNot(contains('SdkApiException')));
      expect(line, isNot(contains('409')));
    });

    test('a multi-line body keeps its first line only', () {
      final line = surfaceErrorLine(
        SdkApiException(
          message: 'journal list exploded\nsecond line\nthird line',
          statusCode: 500,
        ),
      );
      expect(line, 'journal list exploded');
    });

    test('a long body is bounded and marked as truncated', () {
      final long = 'x' * 400;
      final line = surfaceErrorLine(long);
      expect(line.length, 140);
      expect(line.endsWith('…'), isTrue);
      expect(surfaceErrorLine(long, maxChars: 20).length, 20);
    });

    test('a plain Object is used as-is (no class name to strip)', () {
      expect(surfaceErrorLine(StateError('boom')), 'Bad state: boom');
      expect(
        surfaceErrorLine('SdkApiException: unwrapped message'),
        'unwrapped message',
      );
      expect(
        surfaceErrorLine('SdkApiException: queue down (HTTP 500)'),
        'queue down',
      );
    });
  });

  group('SurfaceKebab / chip hit targets (C-12/R2-12)', () {
    testWidgets('kebab is at least 44x44 and carries its tooltip', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(
          SurfaceKebab(
            tooltip: 'actions for job-1',
            items: const [SurfaceMenuItem('retry', 'retry')],
            onSelected: (_) {},
          ),
        ),
      );

      final size = tester.getSize(find.byType(SurfaceKebab));
      expect(size.width, greaterThanOrEqualTo(44));
      expect(size.height, greaterThanOrEqualTo(44));
      expect(findByTooltip('actions for job-1'), findsOneWidget);
    });

    testWidgets('filter chips meet the 44px minimum hit target (R2-12)', (
      tester,
    ) async {
      await tester.pumpWidget(
        _host(
          SurfaceFilterStrip(
            chips: const [SurfaceFilterChip('all', 'all')],
            active: 'all',
            onPick: (_) {},
          ),
        ),
      );
      final chip = find.byKey(const ValueKey('surface-chip-all'));
      expect(tester.getSize(chip).height, greaterThanOrEqualTo(44));
    });
  });

  group('SurfacePill slug', () {
    test('keys derive from the label', () {
      expect(const SurfacePill('done 24h', '148').slug, 'done-24h');
      expect(const SurfacePill('depth', '3').slug, 'depth');
      expect(const SurfacePill('dead letter', '1').slug, 'dead-letter');
    });
  });
}
