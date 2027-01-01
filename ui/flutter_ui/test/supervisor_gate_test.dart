// supervisor_gate_test.dart — TEST-GATE ONLY
// (docs/plans/20261202-refusal-supervisor/03-fleet-surfaces/
// 00T-gate-tests.md, T4 Flutter supervisor status widget). RED by
// design until the UI-parity implementation leaf lands: the run fails
// on the MISSING meept_ui symbol (SupervisorStatusLine), never on a
// harness error. No build-tag convention exists for Dart — this file
// follows the existing ui/flutter_ui/test/ shape (quota_status_test.dart,
// widgets/status_bar_test.dart) and imports the mirror that leaf 02
// lands.
//
// R9 parity: this test renders the SAME fixture map the Go TUI gate
// (internal/tui/supervisor_gate_test.go, supervisorParityFixture /
// fleetFixtureJSON) pins — the C-RS5 escalation payload with the
// additive supervisor_category key riding the existing agent_progress
// lane. Element text is lowercase (repo UI rule), and the widget wraps
// the label in a clickable tappable surface.
//
// dart:io guard (repo rule): the mirror under test is shared code and
// must guard dart:io with kIsWeb. The source-level pin below fails the
// suite if the mirror imports dart:io unconditionally WITHOUT a
// kIsWeb guard comment — same source-grep posture as the Go side's
// no-new-bus-topics pin.
import 'dart:convert';
import 'dart:io';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/supervisor_status.dart';

/// THE shared C-RS5 payload fixture — byte-identical to
/// fleetFixtureJSON in internal/tui/supervisor_gate_test.go. Do not
/// edit one side without the other: a divergence fails this suite AND
/// the Go suite.
const String supervisorParityFixtureJson =
    '{"supervisor_category":"soft_decline","reason":"refusal_fallback","from_model":"classifier","to_model":"fb-model","fix_loops":1}';

Map<String, dynamic> _fixture() =>
    jsonDecode(supervisorParityFixtureJson) as Map<String, dynamic>;

/// Same fixture with the additive key absent — a plain escalation
/// (fix_loops_exhausted from the verification hook). The element must
/// render the off shape, never throw on absent state.
Map<String, dynamic> _fixtureNoCategory() => const {
  'reason': 'fix_loops_exhausted',
  'from_model': 'classifier',
  'to_model': 'escalation-model',
  'fix_loops': 3,
};

Widget _wrap(Widget child) => MaterialApp(home: Scaffold(body: child));

/// Source-level kIsWeb/dart:io guard pin (repo rule: Flutter shared
/// code avoids top-level dart:io; guard with kIsWeb). Mirrors the Go
/// gate's source-grep posture: parity pins live at source level
/// because Go tests cannot invoke the Dart runtime.
void _pinMirrorGuardsDartIo() {
  final f = File('lib/features/agents/supervisor_status.dart');
  if (!f.existsSync()) {
    // RED reason: the mirror file itself is the missing impl symbol —
    // fail with a message naming it (never a harness crash).
    fail(
      'missing mirror lib/features/agents/supervisor_status.dart (leaf 02 lands it)',
    );
  }
  final src = f.readAsStringSync();
  if (src.contains('dart:io') &&
      !src.contains('kIsWeb') &&
      !src.contains('// dart:io ok:')) {
    fail(
      'supervisor_status.dart imports dart:io without a kIsWeb guard '
      '(repo rule: guard with kIsWeb, or mark "// dart:io ok:" with a reason)',
    );
  }
}

void main() {
  setUpAll(_pinMirrorGuardsDartIo);

  group('SupervisorStatusLine (T4, R9 parity with TUI T3)', () {
    test('same fixture renders the category text (parity literal)', () {
      final line = supervisorStatusLine(_fixture());
      expect(line, equals('supervisor: soft_decline'));
      expect(line, equals(line.toLowerCase()));
    });

    test('absent supervisor_category renders off (unknown-state rule)', () {
      final line = supervisorStatusLine(_fixtureNoCategory());
      expect(line, equals('supervisor: off'));
    });

    test('uppercase category is lowercased (parity with Go row)', () {
      final line = supervisorStatusLine({
        'supervisor_category': 'Soft_Decline',
      });
      expect(line, equals('supervisor: soft_decline'));
    });
  });

  group('SupervisorStatusWidget (T4 widget rows)', () {
    testWidgets('renders the category text from the shared fixture', (
      WidgetTester tester,
    ) async {
      await tester.pumpWidget(
        _wrap(SupervisorStatusWidget(payload: _fixture())),
      );
      await tester.pumpAndSettle();

      expect(find.text('supervisor: soft_decline'), findsOneWidget);
    });

    testWidgets('renders off shape for a non-supervisor escalation', (
      WidgetTester tester,
    ) async {
      await tester.pumpWidget(
        _wrap(SupervisorStatusWidget(payload: _fixtureNoCategory())),
      );
      await tester.pumpAndSettle();

      expect(find.text('supervisor: off'), findsOneWidget);
    });

    testWidgets('element is tappable (clickable parity with TUI zone id)', (
      WidgetTester tester,
    ) async {
      await tester.pumpWidget(
        _wrap(SupervisorStatusWidget(payload: _fixture())),
      );
      await tester.pumpAndSettle();

      // Clickable: the label sits inside an InkWell/GestureDetector
      // (tap target parity with the TUI zone-id contract).
      final finder = find.ancestor(
        of: find.text('supervisor: soft_decline'),
        matching: find.byWidgetPredicate(
          (w) => w is InkWell || w is GestureDetector,
        ),
      );
      expect(finder, findsWidgets);
    });
  });
}
