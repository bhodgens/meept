// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md
// (section 5).
//
// Pins GUI-C4 (change-card anatomy, field order and names), GUI-C5 (the
// zero-count empty state of the card pane) and R4 (pending changes get the
// command-center "claim" layout).
//
// GUI-C5's original projection seam (`projectPendingChanges` and its
// `pathSetHash`/`deepestCommonDir` helpers) was retired by issue #295: the
// drawer's change cards read the attention feed via
// `changeCardsFromAttention` (issue #286), so the frontend-only path
// projection has no production caller. The feed-driven card projection is
// pinned in `gui_change_cards_feed_test.dart`; this file keeps the card
// anatomy, the resolve dispatch and the pane's empty state.
//
// Two gate-pinned seams that GUI-C4/C5 leave unnamed, both needed for a
// deterministic test (recorded in the leaf report as assumptions):
//   * `ChangeCardsPane` is the composable card list the drawer's changes tab
//     renders — it owns the zero-count empty state ("never a card"),
//     so the empty state is testable without the drawer's provider graph.
// Key names: the card is `change-card-<id>`, the why line `card-why`, the
// option buttons `card-option-A` / `card-option-B`, the empty state
// `changes-empty`.
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/widgets/change_card.dart';

Key k(String name) => ValueKey(name);

ChangeCardModel twoOptionCard() => const ChangeCardModel(
  id: 'chg:session-1:3f9a',
  question: 'approve 3 changes in ui/flutter_ui/lib/theme/?',
  why: '3 files · +41/-0 · oldest 4m',
  options: [
    ChangeOption(key: 'A', label: 'approve all'),
    ChangeOption(key: 'B', label: 'review one by one'),
  ],
  recommendationKey: 'A',
  recommendationRationale: 'three edits in one directory',
  ageSecs: 240,
);

void main() {
  group('ChangeCard anatomy (R4 / GUI-C4)', () {
    testWidgets('TestChangeCardAnatomy: kind tag, question, why line and both '
        'option rows render in order', (tester) async {
      final card = twoOptionCard();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChangeCard(card: card, onResolve: (_) {}),
          ),
        ),
      );

      expect(find.byKey(k('change-card-${card.id}')), findsOneWidget);

      // Kind tag: GUI-C4 render order starts with `[kind tag: file change]`.
      expect(
        find.descendant(
          of: find.byKey(k('change-card-${card.id}')),
          matching: find.text('file change'),
        ),
        findsOneWidget,
        reason: 'GUI-C4: the kind tag reads "file change"',
      );

      // Question, one operator-facing line, verbatim.
      expect(find.text(card.question), findsOneWidget);

      // Why line: dim, left rule, prefixed `why:`.
      expect(
        find.textContaining('why:'),
        findsOneWidget,
        reason: 'GUI-C4: the facts line is the `why:` line of the card',
      );
      expect(find.textContaining('3 files'), findsOneWidget);

      // Option rows: key chip | label, both present.
      expect(find.byKey(k('card-option-A')), findsOneWidget);
      expect(find.byKey(k('card-option-B')), findsOneWidget);
      expect(find.text('approve all'), findsOneWidget);
      expect(find.text('review one by one'), findsOneWidget);

      // Render order: kind tag above question above why above options.
      final tagY = tester.getTopLeft(find.text('file change')).dy;
      final questionY = tester.getTopLeft(find.text(card.question)).dy;
      final whyY = tester.getTopLeft(find.textContaining('why:')).dy;
      final optionY = tester.getTopLeft(find.byKey(k('card-option-A'))).dy;
      expect(tagY, lessThan(questionY));
      expect(questionY, lessThan(whyY));
      expect(whyY, lessThan(optionY));
    });

    testWidgets('TestChangeCardEmptyState: zero pending renders the empty '
        'text and no card', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChangeCardsPane(cards: const [], onResolve: (_) {}),
          ),
        ),
      );

      expect(
        find.byType(ChangeCard),
        findsNothing,
        reason: 'GUI-C5: a zero count never renders a card',
      );
      final empty = find.byKey(k('changes-empty'));
      expect(empty, findsOneWidget, reason: 'GUI-C5: empty state renders');
      final text = tester.widget<Text>(
        find.descendant(of: empty, matching: find.byType(Text)).first,
      );
      expect(text.data, isNotEmpty);
      expect(
        text.data,
        text.data!.toLowerCase(),
        reason: 'repo rule: all UI text is lowercase',
      );
    });

    testWidgets('TestChangeCardEmptyStateAbsentWithCards: one card means no '
        'empty state', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChangeCardsPane(cards: [twoOptionCard()], onResolve: (_) {}),
          ),
        ),
      );

      expect(find.byType(ChangeCard), findsOneWidget);
      expect(find.byKey(k('changes-empty')), findsNothing);
    });

    testWidgets('TestChangeCardResolve: tapping option A calls onResolve(A) '
        'exactly once', (tester) async {
      final calls = <String>[];
      final card = twoOptionCard();
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: ChangeCard(card: card, onResolve: calls.add),
          ),
        ),
      );

      await tester.tap(find.byKey(k('card-option-A')));
      await tester.pump();

      expect(
        calls,
        equals(<String>['A']),
        reason: 'GUI-C4/C5: option A resolves through the approve path once',
      );
    });
  });
}
