// Hosting a panel inside the tools hub must show exactly one header: the hub
// owns the back control and title, while the panel's own ToolPanelShell stays
// out of the way but keeps its extra header widget (search field, tabs, ...).
import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';

import '../../support/material_finders.dart';

import 'package:meept_ui/widgets/tool_panel_shell.dart';

Widget _host({required bool embedded, Widget? header}) => MaterialApp(
  home: Scaffold(
    body: Builder(
      builder: (context) {
        final shell = ToolPanelShell(
          title: 'memory',
          icon: Icons.memory,
          header: header,
          child: const Center(child: Text('panel body marker')),
        );
        return embedded
            ? ToolPanelEmbedded(embedded: true, child: shell)
            : shell;
      },
    ),
  ),
);

void main() {
  testWidgets('embedded shell hides its own title and back control', (
    tester,
  ) async {
    await tester.pumpWidget(
      _host(embedded: true, header: const Text('search field marker')),
    );
    await tester.pumpAndSettle();

    expect(find.text('panel body marker'), findsOneWidget);
    expect(find.text('search field marker'), findsOneWidget);
    expect(findByTooltip('back (esc)'), findsNothing);
    expect(find.text('memory'), findsNothing);
  });

  testWidgets('standalone shell keeps its back control and title', (
    tester,
  ) async {
    await tester.pumpWidget(_host(embedded: false));
    await tester.pumpAndSettle();

    expect(findByTooltip('back (esc)'), findsOneWidget);
    expect(find.text('memory'), findsOneWidget);
    expect(find.text('panel body marker'), findsOneWidget);
  });
}
