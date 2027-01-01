// GUI fork contract C5 (ruling 3a): the message bubble carries a context menu
// whose `fork session` item is enabled only when the message has a persisted
// backend id (int-parseable). Live/unpersisted bubbles carry synthetic ids
// (`tmp-...`); the item stays visible but disabled rather than hidden.
//
// Gate test for leaf 04-gui-fork/02-fork-thread-actions (T4). RED before the
// bubble menu exists.
import 'package:flutter/gestures.dart' show kSecondaryButton;
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_message_bubble.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/widgets/command_menu.dart';

ChatMessage _message({required String id, required String content}) =>
    ChatMessage(
      id: id,
      role: 'assistant',
      content: content,
      timestamp: DateTime(2026, 12, 30, 10, 15),
    );

Widget _buildApp(ChatMessage message) => ProviderScope(
  child: MaterialApp(
    theme: ThemeData.dark(),
    home: Scaffold(
      body: SizedBox(width: 600, child: ChatMessageBubble(message: message)),
    ),
  ),
);

/// Right-clicks the message content — the bubble's secondary-tap entry point
/// for the context menu — and waits for the menu route.
Future<void> _openBubbleMenu(WidgetTester tester, String content) async {
  await tester.tap(find.text(content), buttons: kSecondaryButton);
  await tester.pumpAndSettle();
}

/// The popup menu item that renders `fork session`.
MeeptMenuOption<Object?> _forkMenuItem(WidgetTester tester) {
  final finder = find.ancestor(
    of: find.text('fork session'),
    matching: find.byWidgetPredicate((w) => w is MeeptMenuRow),
  );
  expect(finder, findsOneWidget, reason: 'exactly one fork session menu item');
  final row = tester.widget<MeeptMenuRow>(finder);
  return row.option as MeeptMenuOption<Object?>;
}

void main() {
  testWidgets(
    'persisted message id: bubble menu offers an enabled fork session '
    'item',
    (tester) async {
      await tester.pumpWidget(
        _buildApp(_message(id: '42', content: 'fork from this reply')),
      );
      await tester.pump();

      await _openBubbleMenu(tester, 'fork from this reply');

      expect(
        find.text('fork session'),
        findsOneWidget,
        reason:
            'right-clicking a bubble must open a menu carrying fork session',
      );
      expect(
        _forkMenuItem(tester).enabled,
        isTrue,
        reason: 'a persisted int id is forkable',
      );
    },
  );

  testWidgets('synthetic message id: fork session is present but disabled', (
    tester,
  ) async {
    await tester.pumpWidget(
      _buildApp(_message(id: 'tmp-1', content: 'live unpersisted reply')),
    );
    await tester.pump();

    await _openBubbleMenu(tester, 'live unpersisted reply');

    expect(
      find.text('fork session'),
      findsOneWidget,
      reason:
          'ruling 3a: unpersisted bubbles show the action disabled, '
          'never hidden',
    );
    expect(
      _forkMenuItem(tester).enabled,
      isFalse,
      reason: 'a synthetic id cannot be forked at',
    );

    // Tapping the disabled item must not fork or dismiss into a prompt.
    await tester.tap(find.text('fork session'));
    await tester.pumpAndSettle();
    expect(find.byType(AlertDialog), findsNothing);
    expect(
      find.text('fork session'),
      findsOneWidget,
      reason: 'the disabled menu item leaves the menu open',
    );
  });
}
