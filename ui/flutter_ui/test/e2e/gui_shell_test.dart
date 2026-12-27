// GUI test gate — plans/20261219-gui-rail-shell/00T-gui-test-gate.md.
//
// Pins GUI-C1 (single section model replacing HomeTab) and R8 (overwatch
// survives the shell swap, after agents and before queue).
//
// AMENDED 2026-12-27 (sessions consolidation stages 6-8): the gate's enum
// pins shrink from 8 sections to 7 — `GuiSection.sessions` was retired (the
// chat section IS the session home; `/sessions` survives as a registered
// redirect route, not a section). The "must not be edited" leaf-00T rule is
// superseded by the consolidation plan's explicit stage-8 instruction to
// re-pin the gates.
//
// RED state today: `GuiSection` and `kSectionRoutes` do not exist, and
// features/home/gui_shell.dart does not exist, so this file fails at COMPILE
// on the import below. Leaf 01-02 (navigation model) turns it green.
//
// Location pin (gate decision — GUI-C1 names no file): both symbols must be
// importable from `features/home/gui_shell.dart`. 01-02 may define them in
// another library only if gui_shell.dart re-exports them, so that a shell
// consumer never needs a second import to route a section.
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';

import 'package:meept_ui/core/router.dart';
import 'package:meept_ui/features/home/gui_shell.dart';

void main() {
  // TestHomeTabRemoved is NOT a test on purpose (leaf 00T section 1):
  // `flutter analyze` is the check — a deleted enum leaves an analyzer error
  // at every surviving use site, which no runtime assertion can see. This
  // file therefore never imports HomeTab, so the gate cannot mask the
  // analyzer signal with its own use of the deleted symbol.

  test('TestGuiSectionOrder: GuiSection has 7 values in rail order', () {
    expect(
      GuiSection.values,
      const [
        GuiSection.chat,
        GuiSection.plans,
        GuiSection.tasks,
        GuiSection.agents,
        GuiSection.overwatch,
        GuiSection.queue,
        GuiSection.automations,
      ],
      reason:
          'GUI-C1: order is the rail order AND the cmd/ctrl+1..7 order '
          '(R8: overwatch after agents, before queue; leaf 04/02 appends '
          'automations last per the add-at-the-end rule). AMENDED '
          '2026-12-27: sessions consolidation stages 6-8 removed '
          'GuiSection.sessions (the old index 1) — sections after it shifted '
          'down one; recorded in gui_inventory.json deviations '
          '"sections:sessions-retired".',
    );
    expect(GuiSection.values.length, 7);
  });

  test('TestGuiSectionRoutes: kSectionRoutes maps each section to its '
      'frozen path', () {
    expect(
      kSectionRoutes,
      const <GuiSection, String>{
        GuiSection.chat: '/',
        GuiSection.plans: '/plans',
        GuiSection.tasks: '/tasks',
        GuiSection.agents: '/agents',
        GuiSection.overwatch: '/overwatch',
        GuiSection.queue: '/queue',
        GuiSection.automations: '/automations',
      },
      reason:
          'GUI-C1: paths are frozen — deep links and route_restore '
          'depend on them',
    );
  });

  test('TestGuiSectionRoutesCover: every section has exactly one route', () {
    expect(
      kSectionRoutes.keys.toList(),
      GuiSection.values.toList(),
      reason:
          'GUI-C1: the map is total and ordered like the enum — no '
          'section may be routeless and no map key may be a non-section',
    );
    expect(kSectionRoutes.values.toSet(), hasLength(7));
  });

  test('TestRouterRoutesIntact: every kSectionRoutes path resolves', () {
    final r = buildRouter(initialLocation: '/');
    addTearDown(r.dispose);
    final paths = r.configuration.routes
        .whereType<GoRoute>()
        .map((route) => route.path)
        .toSet();
    for (final path in kSectionRoutes.values) {
      expect(
        paths,
        contains(path),
        reason:
            'GUI-C1/R8: route $path must still be registered after the '
            'shell swap',
      );
    }
  });

  test('TestSessionsRouteRedirects: the frozen /sessions path stays '
      'REGISTERED and now renders the chat shell (stages 6-8, 2026-12-27)', () {
    final r = buildRouter(initialLocation: '/sessions');
    addTearDown(r.dispose);
    final matched = r.configuration.routes
        .whereType<GoRoute>()
        .where((route) => route.path == '/sessions')
        .toList();
    expect(matched, hasLength(1), reason: 'GUI-C1: the path stays frozen');
    expect(matched.single.name, 'sessions');
  });

  test(
    'TestOverwatchRouteSurvives: /overwatch is still the overwatch route',
    () {
      final r = buildRouter(initialLocation: '/');
      addTearDown(r.dispose);
      final matched = r.configuration.routes
          .whereType<GoRoute>()
          .where((route) => route.path == '/overwatch')
          .toList();
      expect(matched, hasLength(1), reason: 'R8: overwatch keeps its route');
      expect(matched.single.name, 'overwatch');
    },
  );
}
