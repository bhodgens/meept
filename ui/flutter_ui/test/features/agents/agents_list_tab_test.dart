// UAC 2026-12-28 FQ-3 / FQ-4 / FQ-14 regression pins for AgentsListTab.
//
// FQ-3  live voice status poll: visibility-gated, single-flight,
//       change-gated, and a failed fetch renders an explicit unavailable
//       state instead of the "no calls" empty branch.
// FQ-4  a failed employee-goals fetch must not render "0 goals healthy"
//       on the overview, and the error clears once a fetch succeeds.
// FQ-14 live calls carry no session id on the wire, so the calls tab must
//       not pair them to ended voice sessions by list index; identical
//       poll rows must not schedule a rebuild.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:go_router/go_router.dart';
import 'package:meept_ui/core/poll_guard.dart';
import 'package:meept_ui/features/agents/agents_list_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/session_notifier.dart';
import 'package:meept_ui/services/voice_service.dart';

import '../../mocks/mock_websocket_service.dart';
import '../../support/hermetic_sdk_client.dart';

class _FakeSdkClient extends HermeticSdkClient {
  _FakeSdkClient({required this.roster, this.goals = const {}});

  List<Map<String, dynamic>> roster;
  final Map<String, List<Map<String, dynamic>>> goals;

  /// Employee ids whose goals fetch fails with a 500.
  final Set<String> failingGoalIds = {};
  int rosterFetches = 0;

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async {
    rosterFetches++;
    return <String, dynamic>{'agents': roster};
  }

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => roster;

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(
    String employeeId,
  ) async {
    if (failingGoalIds.contains(employeeId)) {
      throw SdkApiException(message: 'goals fetch failed', statusCode: 500);
    }
    return goals[employeeId] ?? const [];
  }

  @override
  Future<Map<String, dynamic>> getExecutionRuns({
    String? agentId,
    int? limit,
    String? since,
  }) async => <String, dynamic>{'runs': const [], 'total': 0};

  @override
  Future<Map<String, dynamic>> getExecutionHistogram(String agentId) async =>
      <String, dynamic>{'cells': const []};

  @override
  Future<Map<String, dynamic>> createEmployee(Map<String, dynamic> body) async {
    return <String, dynamic>{'id': body['id'], 'status': 'hired'};
  }
}

/// One jittered 2s poll window (rl-polls): the live-call ticker arms each
/// interval at 2s +/-15%, so pumping exactly 2s is a coin flip on whether
/// the tick fired. The upper bound guarantees AT LEAST one tick - use it
/// only where the assertion tolerates extra ticks (a dropped/baseline
/// check), never to advance "by one tick" and never where the count after
/// it matters: the leftover phase to the next tick is arbitrary. Count
/// pins drive [_pumpVoiceTick] instead.
Duration _pollWindow = maxJitteredInterval(_voicePollBase);

/// Drives exactly ONE live-call poll tick: advances the fake clock in small
/// steps until the poller actually issues its next `status()` call, then
/// stops. The number of ticks is the contract, so the assertion cannot be
/// flipped by the jitter draw - a fixed [maxJitteredInterval] window turns
/// into TWO ticks whenever it starts on a due boundary, which is what made
/// the single-flight and pause/resume count pins flake under load.
///
/// Use this only where the tick's request actually LANDS. A tick DROPPED by
/// the single-flight latch issues no request, so nothing here can see it -
/// that case needs [_pumpVoiceTick].
Future<void> _pumpNextVoicePoll(
  WidgetTester tester,
  _FakeVoiceService voice,
) async {
  const step = Duration(milliseconds: 50);
  final before = voice.statusCalls;
  var steps = 0;
  while (voice.statusCalls == before) {
    await tester.pump(step);
    if (++steps > 100) {
      fail('the live-call poller issued no request within 5s of fake time');
    }
  }
  await tester.pump();
}

/// Fires exactly ONE live-call poll tick - even one the single-flight latch
/// drops - by pumping the interval the ticker actually armed
/// ([AgentsListTabState.debugVoicePollIntervals], the ticker's own audit
/// trail). One call = one tick, whatever the jitter drew.
///
/// WHY: a fixed window (e.g. 6s at a 2s base) carries a random number of
/// ticks and leaves the NEXT one due anywhere from "immediately" to 2.3s
/// out, so a following fixed settle can cross a tick boundary the test did
/// not budget for. Pumping the armed interval lands the clock ON the tick
/// and leaves the next tick exactly one armed interval away.
Future<void> _pumpVoiceTick(WidgetTester tester, AgentsListTabState tab) async {
  await tester.pump(tab.debugVoicePollIntervals.last);
  await tester.pump();
}

/// The UNJITTERED live-call cadence (agents_list_tab._voicePollInterval).
const Duration _voicePollBase = Duration(seconds: 2);

class _FakeVoiceService implements VoiceServiceContract {
  _FakeVoiceService({List<VoiceSessionRow>? rows}) : rows = rows ?? const [];

  List<VoiceSessionRow> rows;
  Object? statusError;

  /// When true, every `status()` call returns a fresh pending [Completer]
  /// that the test resolves by hand (single-flight / change-gate pins).
  bool holdStatus = false;
  int statusCalls = 0;
  final List<Completer<List<VoiceSessionRow>>> held = [];
  final List<String> endedCalls = [];

  @override
  Future<List<VoiceSessionRow>> status() {
    statusCalls++;
    if (holdStatus) {
      final completer = Completer<List<VoiceSessionRow>>();
      held.add(completer);
      return completer.future;
    }
    final error = statusError;
    if (error != null) {
      return Future<List<VoiceSessionRow>>.error(error);
    }
    return Future<List<VoiceSessionRow>>.value(rows);
  }

  @override
  Future<bool> end(String callId) async {
    endedCalls.add(callId);
    rows = rows.where((r) => r.callId != callId).toList(growable: false);
    return true;
  }

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) =>
      throw UnimplementedError();

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) => throw UnimplementedError();

  @override
  Future<String> mainConfigRaw() async => '';
}

VoiceSessionRow _voiceRow(
  String callId, {
  String employeeId = 'eve',
  String? display,
}) {
  final target = display ?? 'local:$employeeId';
  return VoiceSessionRow(
    callId: callId,
    employeeId: employeeId,
    target: target,
    targetDisplay: target,
    sinceRfc3339: '2026-12-28T10:00:00Z',
    leg: 'local',
  );
}

Map<String, dynamic> _rosterRow({
  required String id,
  required String name,
  required String type,
  String status = 'idle',
  int activeCount = 0,
  int dailyCostCents = 0,
  String role = '',
  String description = '',
}) {
  return <String, dynamic>{
    'id': id,
    'name': name,
    'type': type,
    'status': status,
    'active_count': activeCount,
    'daily_cost_cents': dailyCostCents,
    'role': role,
    'description': description,
  };
}

final _roster = <Map<String, dynamic>>[
  _rosterRow(
    id: 'eve',
    name: 'Eve',
    type: 'employee',
    status: 'running',
    activeCount: 1,
    dailyCostCents: 42,
    role: 'Secretary',
    description: 'keeps the owner day on track',
  ),
  _rosterRow(
    id: 'rex',
    name: 'Rex',
    type: 'employee',
    status: 'idle',
    dailyCostCents: 10,
    role: 'Researcher',
    description: 'reads the web',
  ),
];

List<Session> _sessions() {
  final now = DateTime.now();
  return [
    Session(
      id: 's-voice',
      title: 'inbound call · +1 605 555 0100',
      createdAt: now.subtract(const Duration(minutes: 10)),
      lastActivity: now.subtract(const Duration(minutes: 5)),
      origin: 'voice',
      employeeId: 'eve',
      messageCount: 4,
    ),
    Session(
      id: 's-voice-old',
      title: 'outbound call · +1 605 555 0199',
      createdAt: now.subtract(const Duration(minutes: 50)),
      lastActivity: now.subtract(const Duration(minutes: 45)),
      origin: 'voice',
      employeeId: 'eve',
      messageCount: 2,
    ),
    Session(
      id: 's-voice-rex',
      title: 'outbound call · +1 605 555 0123',
      createdAt: now.subtract(const Duration(minutes: 40)),
      lastActivity: now.subtract(const Duration(minutes: 35)),
      origin: 'voice',
      employeeId: 'rex',
      messageCount: 6,
    ),
    Session(
      id: 's-chat',
      title: 'standing chat',
      createdAt: now.subtract(const Duration(minutes: 30)),
      lastActivity: now.subtract(const Duration(minutes: 25)),
      origin: 'employee',
      employeeId: 'eve',
      messageCount: 2,
    ),
  ];
}

Map<String, List<Map<String, dynamic>>> _goals() => {
  'eve': [
    {
      'id': 'goal-1',
      'title': 'keep the owner day on track',
      'health': 'healthy',
      'active_plan_id': 'plan-1',
      'gate': {'command': 'make test'},
    },
  ],
  'rex': [
    {
      'id': 'goal-2',
      'title': 'ship the weekly report',
      'health': 'healthy',
      'active_plan_id': 'plan-2',
    },
  ],
};

class _Harness {
  _Harness({
    required this.client,
    required this.voice,
    required this.container,
  });

  final _FakeSdkClient client;
  final _FakeVoiceService voice;
  final ProviderContainer container;
}

ProviderContainer _containerFor(
  _FakeSdkClient client,
  _FakeVoiceService voice,
) {
  final container = ProviderContainer(
    overrides: [
      sdkClientProvider.overrideWithValue(client),
      voiceServiceProvider.overrideWithValue(voice),
      websocketProvider.overrideWithValue(MockWebSocketService()),
      sessionProvider.overrideWith(
        (ref) => SessionNotifier(
          sdkClient: client,
          websocket: MockWebSocketService(),
        ),
      ),
    ],
  );
  addTearDown(container.dispose);
  container.read(sessionProvider.notifier).updateSessions(_sessions());
  return container;
}

Future<_Harness> _pumpTab(
  WidgetTester tester, {
  _FakeSdkClient? client,
  _FakeVoiceService? voice,
  VoidCallback? onBuild,
}) async {
  tester.view.physicalSize = const Size(1400, 1000);
  tester.view.devicePixelRatio = 1.0;
  addTearDown(tester.view.reset);

  final fakeClient = client ?? _FakeSdkClient(roster: _roster, goals: _goals());
  final fakeVoice = voice ?? _FakeVoiceService();
  final container = _containerFor(fakeClient, fakeVoice);

  final router = GoRouter(
    initialLocation: '/agents',
    routes: [
      GoRoute(
        path: '/agents',
        builder: (context, state) =>
            Scaffold(body: AgentsListTab(debugOnBuild: onBuild)),
      ),
      GoRoute(
        path: '/',
        builder: (context, state) => const Scaffold(body: Text('chat home')),
      ),
    ],
  );

  await tester.pumpWidget(
    UncontrolledProviderScope(
      container: container,
      child: MaterialApp.router(routerConfig: router),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
  return _Harness(client: fakeClient, voice: fakeVoice, container: container);
}

Future<void> _settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 50));
}

Future<void> _unmount(WidgetTester tester) async {
  await tester.pumpWidget(const SizedBox());
  await tester.pump();
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('FQ-3 voice status poll', () {
    testWidgets('voice status failure renders an explicit unavailable state', (
      tester,
    ) async {
      final voice = _FakeVoiceService()
        ..statusError = const VoiceServiceException(
          message: 'voice: local leg is disabled',
          statusCode: 503,
        );
      await _pumpTab(tester, voice: voice);
      await _settle(tester);

      // Overview "now" card: unavailable, not idle/running.
      expect(
        find.byKey(const ValueKey('agent-now-unavailable')),
        findsOneWidget,
      );
      expect(find.text('voice status unavailable'), findsOneWidget);

      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-calls')));
      await _settle(tester);
      expect(
        find.byKey(const ValueKey('agent-calls-unavailable')),
        findsOneWidget,
      );
      expect(find.text('voice status unavailable'), findsOneWidget);
      expect(find.text('voice: local leg is disabled'), findsOneWidget);
      expect(find.text('no calls'), findsNothing);

      // Recovery: a later successful poll clears the unavailable state and
      // renders the live call card.
      voice.statusError = null;
      voice.rows = [_voiceRow('call-1')];
      await tester.pump(_pollWindow);
      await _settle(tester);
      expect(
        find.byKey(const ValueKey('agent-calls-unavailable')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('agent-call-card-live-call-1')),
        findsOneWidget,
      );

      await _unmount(tester);
    });

    testWidgets('voice poll is single-flight', (tester) async {
      final voice = _FakeVoiceService()..holdStatus = true;
      await _pumpTab(tester, voice: voice);
      await _settle(tester);
      final tab = tester.state<AgentsListTabState>(find.byType(AgentsListTab));

      // The initial refresh is open on a Completer.
      expect(voice.statusCalls, 1);
      expect(voice.held, hasLength(1));
      expect(find.byKey(const ValueKey('agent-live-badge')), findsNothing);

      // Three ticks land while it is still open: all are DROPPED. Each
      // advance is exactly ONE armed tick ([_pumpVoiceTick]) - a fixed
      // window carries a random 2..3 ticks and leaves the next one due
      // anywhere from immediately to 2.3s out, which is what flaked the
      // post-release count below ("Expected: <1> Actual: <2>") when the
      // leftover phase fell inside the following settle.
      for (var i = 0; i < 3; i++) {
        await _pumpVoiceTick(tester, tab);
        expect(voice.statusCalls, 1);
        expect(voice.held, hasLength(1));
      }
      // Exactly one request is in flight and it is unresolved: the dropped
      // ticks were swallowed by the latch, not queued behind it.
      expect(voice.held.single.isCompleted, isFalse);
      expect(tab.debugVoicePollInFlight, isTrue);

      // The ticker is still alive at the CONFIGURED cadence, pinned by the
      // armed intervals themselves (mount arm + one per tick) rather than
      // by sleeping a window: every armed interval sits in the +/-15% band
      // of the unjittered 2s base, which is what makes "one pump = one
      // tick" true.
      final armed = tab.debugVoicePollIntervals;
      expect(armed, hasLength(4));
      final low = (_voicePollBase.inMicroseconds * 0.85).floor();
      final high = (_voicePollBase.inMicroseconds * 1.15).ceil();
      for (final d in armed) {
        expect(d.inMicroseconds, greaterThanOrEqualTo(low));
        expect(d.inMicroseconds, lessThanOrEqualTo(high));
      }

      // Completing the open request applies its rows and reopens the latch.
      voice.held.single.complete([_voiceRow('call-1')]);
      await _settle(tester);
      expect(voice.statusCalls, 1);
      expect(tab.debugVoicePollInFlight, isFalse);
      expect(find.byKey(const ValueKey('agent-live-badge')), findsOneWidget);

      // Exactly ONE further tick goes through: driven by the armed tick
      // firing (not by a window width), and only after the release.
      await _pumpVoiceTick(tester, tab);
      expect(voice.statusCalls, 2);
      expect(voice.held, hasLength(2));
      expect(tab.debugVoicePollInFlight, isTrue);

      // Leave no held request or timer behind at teardown.
      voice.holdStatus = false;
      for (final pending in voice.held) {
        if (!pending.isCompleted) pending.complete(voice.rows);
      }
      await _unmount(tester);
    });

    testWidgets('voice poll pauses while hidden and resumes when shown', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1400, 1000);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final client = _FakeSdkClient(roster: _roster, goals: _goals());
      final voice = _FakeVoiceService(rows: [_voiceRow('call-1')]);
      final container = _containerFor(client, voice);

      Future<void> host({required int index, required bool includeTab}) async {
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: MaterialApp(
              home: Scaffold(
                body: IndexedStack(
                  index: index,
                  children: [
                    const SizedBox(key: Key('host-first')),
                    if (includeTab) const AgentsListTab() else const SizedBox(),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 50));
      }

      // Mounted but hidden: the poll never starts.
      await host(index: 0, includeTab: true);
      await tester.pump(const Duration(seconds: 5));
      expect(voice.statusCalls, 0);

      // Shown: one immediate refresh, then the 2s cadence - exactly one
      // tick per advance, driven by the poll landing (jitter-proof).
      await host(index: 1, includeTab: true);
      expect(voice.statusCalls, 1);
      await _pumpNextVoicePoll(tester, voice);
      expect(voice.statusCalls, 2);

      // Hidden again: the timer is cancelled and the count freezes.
      await host(index: 0, includeTab: true);
      final frozen = voice.statusCalls;
      await tester.pump(const Duration(seconds: 6));
      expect(voice.statusCalls, frozen);

      // Re-shown: an immediate refresh resumes the cadence.
      await host(index: 1, includeTab: true);
      expect(voice.statusCalls, frozen + 1);

      // Unmounted while active: dispose cancels the timer.
      await host(index: 0, includeTab: false);
      final afterUnmount = voice.statusCalls;
      await tester.pump(const Duration(seconds: 6));
      expect(voice.statusCalls, afterUnmount);
    });
  });

  group('FQ-4 goals error state', () {
    testWidgets('overview renders goals unavailable on a failed goals fetch', (
      tester,
    ) async {
      final client = _FakeSdkClient(roster: _roster, goals: _goals())
        ..failingGoalIds.add('eve');
      await _pumpTab(tester, client: client);
      await _settle(tester);

      expect(
        find.byKey(const ValueKey('agent-overview-goals-status')),
        findsOneWidget,
      );
      expect(find.text('goals unavailable'), findsOneWidget);
      expect(find.text('0 goals healthy'), findsNothing);
      expect(find.text('loading goals…'), findsNothing);

      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-goals')));
      await _settle(tester);
      expect(
        find.byKey(const ValueKey('agent-goals-unavailable')),
        findsOneWidget,
      );
      expect(find.text('goals unavailable'), findsOneWidget);
      expect(find.textContaining('goals fetch failed'), findsOneWidget);
      expect(find.text('no goals'), findsNothing);

      await _unmount(tester);
    });

    testWidgets('overview clears a previous goals error after a success', (
      tester,
    ) async {
      final client = _FakeSdkClient(roster: _roster, goals: _goals())
        ..failingGoalIds.add('eve');
      await _pumpTab(tester, client: client);
      await _settle(tester);
      expect(find.text('goals unavailable'), findsOneWidget);

      // rex's goals fetch succeeds: the error is replaced by real data.
      await tester.tap(find.byKey(const ValueKey('agent-roster-row-rex')));
      await _settle(tester);
      expect(find.text('goals unavailable'), findsNothing);
      expect(find.text('1 goals healthy'), findsOneWidget);

      // eve's fetch now succeeds too: the stale error does not reappear.
      client.failingGoalIds.remove('eve');
      await tester.tap(find.byKey(const ValueKey('agent-roster-row-eve')));
      await _settle(tester);
      expect(find.text('goals unavailable'), findsNothing);
      expect(find.text('1 goals healthy'), findsOneWidget);

      // The goals tab renders the goals, not the old error.
      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-goals')));
      await _settle(tester);
      expect(
        find.byKey(const ValueKey('agent-goal-card-goal-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-goals-unavailable')),
        findsNothing,
      );

      await _unmount(tester);
    });
  });

  group('FQ-14 live call pairing and rebuild gate', () {
    testWidgets('calls tab live cards never pair to a voice session by index', (
      tester,
    ) async {
      final voice = _FakeVoiceService(
        rows: [_voiceRow('call-1'), _voiceRow('call-2')],
      );
      final h = await _pumpTab(tester, voice: voice);

      await tester.tap(find.byKey(const ValueKey('agent-dash-tab-calls')));
      await _settle(tester);

      expect(
        find.byKey(const ValueKey('agent-call-card-live-call-1')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-call-card-live-call-2')),
        findsOneWidget,
      );
      // Two ended eve voice sessions exist; the old positional pairing
      // attached them to the live cards in list order.
      expect(
        find.byKey(const ValueKey('agent-call-card-session-s-voice')),
        findsOneWidget,
      );
      expect(
        find.byKey(const ValueKey('agent-call-card-session-s-voice-old')),
        findsOneWidget,
      );
      // No live card offers "open call": a live status row carries no
      // session id on the wire, so any pairing would be a positional guess.
      expect(
        find.byKey(const ValueKey('agent-call-open-call-1')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('agent-call-open-call-2')),
        findsNothing,
      );

      // Ended cards open their own session.
      await tester.tap(
        find.byKey(const ValueKey('agent-call-open-s-voice-old')),
      );
      await _settle(tester);
      expect(h.container.read(activeSessionProvider)?.id, 's-voice-old');
      expect(find.text('chat home'), findsOneWidget);
    });

    testWidgets('voice poll with identical rows triggers no rebuild', (
      tester,
    ) async {
      final voice = _FakeVoiceService(rows: [_voiceRow('call-1')]);
      var builds = 0;
      await _pumpTab(tester, voice: voice, onBuild: () => builds++);
      await _settle(tester);
      expect(find.byKey(const ValueKey('agent-live-badge')), findsOneWidget);
      expect(find.text('call · local:eve'), findsOneWidget);

      // From here only the poll can rebuild the tab.
      builds = 0;
      voice.holdStatus = true;
      await tester.pump(_pollWindow);
      expect(voice.held, hasLength(1));

      // Fresh VoiceSessionRow instances with identical field values: no
      // setState, so no build.
      voice.held.single.complete([_voiceRow('call-1')]);
      await _settle(tester);
      expect(builds, 0);

      // A changed row does rebuild and reaches the overview card.
      voice.holdStatus = false;
      voice.rows = [_voiceRow('call-2', display: 'local:call-2')];
      await tester.pump(_pollWindow);
      await _settle(tester);
      expect(builds, greaterThan(0));
      expect(find.text('call · local:call-2'), findsOneWidget);

      await _unmount(tester);
    });
  });

  // rl-polls: the live-call poll keeps its 2s cadence but jitters it, so
  // several tabs/clients do not align ticks on the same millisecond.
  group('rl-polls voice poll cadence', () {
    testWidgets('cadence holds at the 2s base (jittered, not collapsed and '
        'not doubled)', (tester) async {
      final voice = _FakeVoiceService(rows: [_voiceRow('call-1')]);
      await _pumpTab(tester, voice: voice);
      await _settle(tester);

      // The activation refresh already ran once; count from there.
      final base = voice.statusCalls;
      // 10s of wall clock at a 1.7-2.3s cadence: 4..6 polls. A 500ms-style
      // pile-up (or a double-fire per tick) would blow the upper bound; a
      // dead cadence would miss the lower one.
      for (var i = 0; i < 5; i++) {
        await tester.pump(_pollWindow);
      }
      final polls = voice.statusCalls - base;
      expect(polls, greaterThanOrEqualTo(4));
      expect(polls, lessThanOrEqualTo(6));

      await _unmount(tester);
    });
  });
}
