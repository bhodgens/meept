// Gate T-G2 / F3 (plans/20261218-overwatch-tab/master.md): the HomeTab enum
// gains `overwatch` positioned IMMEDIATELY AFTER `agents` — R3 "call it
// Overwatch, another tab next to Agents". Order pinned by OW-C3:
//   chat, sessions, plans, tasks, agents, overwatch, queue
//
// RED state (test-first gate): `HomeTab.overwatch` is an undefined
// name today (home_screen.dart:100 declares
// `enum HomeTab { chat, sessions, plans, tasks, agents, queue }`), so this
// file fails at COMPILE. Leaf 03 (fe-tab-shell) makes it green by adding the
// enum value in that position; this file must not be edited after that.
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/home/home_screen.dart';

void main() {
  test('HomeTab.values contains overwatch', () {
    expect(HomeTab.values, contains(HomeTab.overwatch));
  });

  test('overwatch sits immediately after agents (next-to-Agents pin)', () {
    final agentsIdx = HomeTab.values.indexOf(HomeTab.agents);
    final overwatchIdx = HomeTab.values.indexOf(HomeTab.overwatch);
    expect(
      overwatchIdx,
      agentsIdx + 1,
      reason: 'OW-C3 order: ..., agents, overwatch, queue',
    );
  });

  test(
    'full tab order is chat, sessions, plans, tasks, agents, overwatch, queue',
    () {
      expect(HomeTab.values, const [
        HomeTab.chat,
        HomeTab.sessions,
        HomeTab.plans,
        HomeTab.tasks,
        HomeTab.agents,
        HomeTab.overwatch,
        HomeTab.queue,
      ]);
    },
  );
}
