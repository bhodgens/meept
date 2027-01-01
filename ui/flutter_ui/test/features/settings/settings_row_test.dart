// F2 (00T): shared settings row + InfoTip tooltip.
//
// Gate tests for plan 20261226-settings-tools-command-hub, master Test Gate
// F2 and contract C3 (lib/features/settings/settings_row.dart):
//   - SettingsRow renders label, hint and trailing control,
//   - the controls are Material Switch / DropdownButton / TextField,
//   - every row carries an InfoTip whose message is the plain-words help,
//   - the tooltip text becomes visible on mouse hover.
//
// RED until leaf 01 creates settings_row.dart.

import 'dart:ui' show PointerDeviceKind;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

import 'package:meept_ui/features/settings/settings_row.dart';

const String _markdownHelp =
    'render replies as markdown, turn off to read the raw text';

const String _escapeHelp =
    'what the escape key does in the composer, once clears the input';

Widget _host(Widget child) => MaterialApp(
  home: Scaffold(
    body: Center(child: SizedBox(width: 640, child: child)),
  ),
);

void main() {
  testWidgets('renders label, hint and a trailing switch', (tester) async {
    await tester.pumpWidget(
      _host(
        SettingsRow(
          label: 'markdown rendering',
          help: _markdownHelp,
          hint: 'headings, lists, code blocks and tables',
          trailing: Switch(value: true, onChanged: (_) {}),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('markdown rendering'), findsOneWidget);
    expect(
      find.text('headings, lists, code blocks and tables'),
      findsOneWidget,
    );
    expect(find.byType(Switch), findsOneWidget);
    expect(find.byType(InfoTip), findsWidgets);
  });

  testWidgets('renders a trailing choice dropdown', (tester) async {
    await tester.pumpWidget(
      _host(
        SettingsRow(
          label: 'escape behavior',
          help: _escapeHelp,
          trailing: DropdownButton<String>(
            value: 'once',
            items: const [
              DropdownMenuItem(value: 'once', child: Text('once')),
              DropdownMenuItem(value: 'twice', child: Text('twice')),
              DropdownMenuItem(value: 'off', child: Text('off')),
            ],
            onChanged: (_) {},
          ),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('escape behavior'), findsOneWidget);
    expect(find.byType(DropdownButton<String>), findsOneWidget);
    expect(find.text('once'), findsOneWidget);
  });

  testWidgets('renders a trailing text field', (tester) async {
    await tester.pumpWidget(
      _host(
        const SettingsRow(
          label: 'default session name',
          help: 'the name given to new sessions when you open one',
          trailing: TextField(),
        ),
      ),
    );
    await tester.pump();

    expect(find.text('default session name'), findsOneWidget);
    expect(find.byType(TextField), findsOneWidget);
  });

  testWidgets('every row carries an InfoTip with the plain-words help text', (
    tester,
  ) async {
    await tester.pumpWidget(
      _host(
        Column(
          mainAxisSize: MainAxisSize.min,
          children: [
            SettingsRow(
              label: 'markdown rendering',
              help: _markdownHelp,
              trailing: Switch(value: true, onChanged: (_) {}),
            ),
            const SettingsRow(
              label: 'escape behavior',
              help: _escapeHelp,
              trailing: TextField(),
            ),
          ],
        ),
      ),
    );
    await tester.pump();

    final tips = tester.widgetList<InfoTip>(find.byType(InfoTip)).toList();
    expect(
      tips,
      isNotEmpty,
      reason: 'each SettingsRow must render an InfoTip for its help text',
    );
    for (final tip in tips) {
      final message = tip.message.trim();
      expect(
        message.length,
        greaterThanOrEqualTo(8),
        reason: 'InfoTip messages must be plain-words help, not a stub',
      );
    }
    final messages = tips.map((t) => t.message).toSet();
    expect(messages, contains(_markdownHelp));
    expect(messages, contains(_escapeHelp));
  });

  testWidgets('InfoTip shows its tooltip text on hover', (tester) async {
    await tester.pumpWidget(
      _host(const Center(child: InfoTip(message: _markdownHelp))),
    );
    await tester.pump();

    // Exposed through the Tooltip widget before hover...
    expect(findByTooltip(_markdownHelp), findsOneWidget);
    // ...but the tooltip text itself is not painted yet.
    expect(find.text(_markdownHelp), findsNothing);

    final gesture = await tester.createGesture(kind: PointerDeviceKind.mouse);
    await gesture.addPointer(location: Offset.zero);
    addTearDown(gesture.removePointer);
    await gesture.moveTo(tester.getCenter(find.byType(InfoTip)));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 500));

    expect(
      find.text(_markdownHelp),
      findsOneWidget,
      reason: 'hovering the info badge must show the plain-words tooltip',
    );
  });

  testWidgets('InfoTip carries a Semantics label or tooltip', (tester) async {
    final handle = tester.ensureSemantics();
    await tester.pumpWidget(
      _host(const Center(child: InfoTip(message: _markdownHelp))),
    );
    await tester.pump();

    final data = tester.getSemantics(find.byType(InfoTip)).getSemanticsData();
    expect(
      data.label.isNotEmpty || data.tooltip.isNotEmpty,
      isTrue,
      reason: 'InfoTip must expose its help text to accessibility semantics',
    );
    handle.dispose();
  });
}
