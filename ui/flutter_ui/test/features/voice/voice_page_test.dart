// Widget tests for the voice page (voice-local-leg leaf 13b, T2+T3).
//
// The page runs against a FAKE VoiceService (the notifier takes the
// service as a constructor seam) and a fake employee lister, so no
// network is touched. Covers: start -> open flow, the 2s live status
// poll rendering rows from both legs, end per session, and the VERBATIM
// disabled-leg envelope surfacing.
//
// NOTE on timers: the page starts a periodic 2s poll. Each test ends by
// disposing the ProviderScope (pumping a fresh empty widget tree), which
// cancels the notifier's timer, so no pending-timer flakes.
import 'dart:async';
import 'dart:math';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/poll_guard.dart';
import 'package:meept_ui/features/voice/voice_page.dart';
import 'package:meept_ui/services/voice_audio.dart';
import 'package:meept_ui/services/voice_service.dart';
import 'package:meept_ui/widgets/command_menu.dart';

class _FakeVoiceService implements VoiceServiceContract {
  _FakeVoiceService();

  List<VoiceSessionRow> statusRows = const [];
  VoiceServiceException? openError;
  VoiceLocalOpenResult? openResult;

  /// When true, every `status()` returns a fresh pending [Completer] the
  /// test resolves by hand (rl-polls single-flight pin).
  bool holdStatus = false;
  final List<Completer<List<VoiceSessionRow>>> heldStatus = [];

  // Telemetry (bughunt C-12): batches returned per call, in order; the
  // fake pops one batch per events() call, then repeats the last entry.
  final Map<String, List<VoiceLocalEventsResult>> eventBatches = {};
  int openCalls = 0;
  int endCalls = 0;
  int statusCalls = 0;
  int eventsCalls = 0;
  int mainConfigCalls = 0;
  String? lastOpenedEmployee;
  String? lastOpenedLabel;
  final List<String> endedCallIds = <String>[];
  final List<String> eventsCallIds = <String>[];

  /// Cursor received by the seam per events() call (null = key omitted).
  /// The poller must send the cursor it advanced (finding D-2).
  final List<int?> eventsCursors = <int?>[];

  @override
  Future<VoiceLocalOpenResult> open(String employeeId, String label) async {
    openCalls++;
    lastOpenedEmployee = employeeId;
    lastOpenedLabel = label;
    final err = openError;
    if (err != null) throw err;
    return openResult ??
        const VoiceLocalOpenResult(
          callId: 'c1',
          inPath: '/sock/c1.in',
          outPath: '/sock/c1.out',
          sessionId: 's1',
        );
  }

  @override
  Future<bool> end(String callId) async {
    endCalls++;
    endedCallIds.add(callId);
    return true;
  }

  @override
  Future<List<VoiceSessionRow>> status() {
    statusCalls++;
    if (holdStatus) {
      final completer = Completer<List<VoiceSessionRow>>();
      heldStatus.add(completer);
      return completer.future;
    }
    return Future<List<VoiceSessionRow>>.value(statusRows);
  }

  @override
  Future<VoiceLocalEventsResult> events(
    String callId, {
    int? cursor,
    int? limit,
  }) async {
    eventsCalls++;
    eventsCallIds.add(callId);
    eventsCursors.add(cursor);
    final batches = eventBatches[callId];
    if (batches == null || batches.isEmpty) {
      return VoiceLocalEventsResult(
        callId: callId,
        events: const [],
        cursor: 0,
        found: false,
      );
    }
    if (batches.length == 1) return batches.first;
    return batches.removeAt(0);
  }

  String? configRaw;

  @override
  Future<String> mainConfigRaw() async {
    mainConfigCalls++;
    final raw = configRaw;
    if (raw == null) throw const FormatException('no config');
    return raw;
  }
}

Widget _host({
  required _FakeVoiceService service,
  Future<List<Map<String, dynamic>>> Function()? employeeLister,
  VoiceAudio? audio,
}) {
  return ProviderScope(
    overrides: [
      voiceProvider.overrideWith(
        (ref) => VoicePageNotifier(
          voiceService: service,
          employeeLister: employeeLister,
        ),
      ),
      if (audio != null) voiceAudioProvider.overrideWithValue(audio),
    ],
    child: const MaterialApp(home: Scaffold(body: VoicePage())),
  );
}

VoiceSessionRow _row(
  String callId, {
  String employeeId = 'eve',
  String target = 'desk',
  String? targetName,
  String? targetDisplay,
  String leg = 'local',
}) {
  return VoiceSessionRow(
    callId: callId,
    employeeId: employeeId,
    targetName: targetName,
    targetDisplay: targetDisplay,
    target: target,
    sinceRfc3339: '2026-11-07T12:00:00Z',
    leg: leg,
  );
}

/// Pump past the initial employee/status/config fetches. POL-03: those
/// ride the visibility gate's 1s first-tick timer, not mount time.
Future<void> _settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 20));
  await tester.pump(const Duration(seconds: 1));
  await tester.pump(const Duration(milliseconds: 50));
}

/// One jittered poll window (rl-polls): the pollers arm each interval at
/// `base +/-15%` ([PollJitterTicker]), so pumping [base] is a coin flip on
/// whether the tick fired. Pumping the upper bound guarantees AT LEAST one
/// tick — use it only where the assertion tolerates extra ticks.
Duration _tick(Duration base) => maxJitteredInterval(base);

/// Fires exactly ONE status-poll tick, by pumping the interval the ticker
/// actually armed ([VoicePageNotifier.statusPollIntervals], the ticker's
/// own audit trail). One call = one tick, whatever the jitter drew.
///
/// WHY THIS EXISTS: a fixed window of `maxJitteredInterval(base)` can
/// deliver TWO ticks when it starts on an already-due boundary (the second
/// tick is only `base * 0.85` behind the first), which turned the POL-03
/// cadence pin into `Expected: <3> Actual: <4>` under parallel load. The
/// tick COUNT is the contract here, so the test drives ticks one at a time
/// instead of hoping a window width lines up with a random draw.
Future<void> _pumpStatusTick(
  WidgetTester tester,
  VoicePageNotifier notifier,
) async {
  await tester.pump(notifier.statusPollIntervals.last);
  await tester.pump();
}

/// Pump past an action's futures WITHOUT crossing the 1s first-tick /
/// 2s poll boundary: a poll tick that lands here would clear a transient
/// error envelope the test is asserting on (the status surface shows an
/// error only until the next good snapshot).
Future<void> _settleAction(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 20));
}

void main() {
  testWidgets('renders empty status and no live calls on first build', (
    tester,
  ) async {
    final service = _FakeVoiceService();
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    expect(find.text('live calls (both legs, 2s poll)'), findsOneWidget);
    expect(find.text('no live calls'), findsOneWidget);
    expect(find.text('start a local call'), findsOneWidget);

    // The opening status fetch ran and its failure left NO line and NO
    // error row (display-only surface, never invents state).
    expect(service.mainConfigCalls, 1);
    expect(find.textContaining('opening:'), findsNothing);
    expect(find.textContaining('voice:'), findsNothing);

    // Dispose the poll timer.
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('renders the opening status line from the main config', (
    tester,
  ) async {
    final service = _FakeVoiceService()
      ..configRaw = '''
{
  // JSON5 comment, trailing comma below.
  "voice": {
    "opening": { "enabled": true, "class": "ephemeral" },
    "inbound": { "answer_hold_ms": 3000 },
  },
}
''';
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    // Byte-exact leaf-10 parity line: empty cached/total, hold from the
    // config, class from the config - identical to the TUI's render.
    expect(
      find.text('opening: cached 0/0 · hold 3000ms · class ephemeral'),
      findsOneWidget,
    );

    // Dispose the poll timer.
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('disabled opening renders the off line', (tester) async {
    final service = _FakeVoiceService()
      ..configRaw = '{"voice": {"opening": {"enabled": false}}}';
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    expect(find.text('opening: off'), findsOneWidget);

    // Dispose the poll timer.
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('start button opens a call via voice.local.open', (tester) async {
    final service = _FakeVoiceService();
    await tester.pumpWidget(
      _host(
        service: service,
        employeeLister: () async => [
          {'id': 'eve', 'name': 'eve'},
        ],
      ),
    );
    await _settle(tester);

    await tester.enterText(find.byType(TextField).first, 'eve');
    await tester.tap(find.text('start'));
    await _settle(tester);

    expect(service.openCalls, 1);
    expect(service.lastOpenedEmployee, 'eve');
    expect(find.textContaining('call c1 open'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('live sessions render from the status poll with an end button '
      'per row; end calls voice.local.end', (tester) async {
    final service = _FakeVoiceService()
      ..statusRows = [
        // Legacy-fallback pin (contact-display leaf 03, O1): a row from
        // an OLD server carries only raw `target` -> renders verbatim.
        _row('c1'),
        // New wire shape (leaf 02): the display pair renders, no raw
        // target on the row.
        _row(
          'c2',
          employeeId: 'bob',
          target: '',
          targetName: 'Jane Doe',
          targetDisplay: 'Jane Doe (•••5567)',
          leg: 'phone',
        ),
      ];
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    expect(find.text('eve -> desk'), findsOneWidget);
    expect(find.text('bob -> Jane Doe (•••5567)'), findsOneWidget);
    expect(find.text('local - since 2026-11-07T12:00:00Z'), findsOneWidget);
    expect(find.text('phone - since 2026-11-07T12:00:00Z'), findsOneWidget);
    // end button per row
    expect(find.widgetWithText(TextButton, 'end'), findsNWidgets(2));

    // End the first row.
    await tester.tap(find.widgetWithText(TextButton, 'end').first);
    await _settle(tester);

    expect(service.endCalls, 1);
    expect(service.endedCallIds, ['c1']);
    expect(find.textContaining('call c1 ended'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('the disabled-leg envelope surfaces VERBATIM', (tester) async {
    // ErrVoiceLocalDisabled (voice.local.enabled=false), exactly as the
    // daemon's error envelope words it. The GUI must not re-map it.
    final service = _FakeVoiceService()
      ..openError = const VoiceServiceException(
        message: 'voice: local leg is disabled',
        statusCode: 500,
      );
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    await tester.enterText(find.byType(TextField).first, 'eve');
    await tester.tap(find.text('start'));
    await _settleAction(tester);

    expect(find.text('voice: local leg is disabled'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('status poll refreshes on its 2s cadence', (tester) async {
    final service = _FakeVoiceService();
    await tester.pumpWidget(_host(service: service));
    await _settle(tester);

    final callsAfterInit = service.statusCalls;
    expect(callsAfterInit, greaterThanOrEqualTo(1));

    // Advance one poll interval; the periodic timer fires.
    await tester.pump(_tick(voiceStatusPollInterval));
    expect(service.statusCalls, greaterThan(callsAfterInit));

    // A new live row appears on the next snapshot without any action.
    service.statusRows = [_row('c9')];
    await tester.pump(_tick(voiceStatusPollInterval));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.textContaining('c9'), findsNothing); // rows show employee
    service.statusRows = [_row('c9', employeeId: 'zoe', target: 'lab')];
    await tester.pump(_tick(voiceStatusPollInterval));
    await tester.pump(const Duration(milliseconds: 50));
    expect(find.text('zoe -> lab'), findsOneWidget);

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  testWidgets('empty roster degrades to the manual-id hint', (tester) async {
    final service = _FakeVoiceService();
    await tester.pumpWidget(
      _host(service: service, employeeLister: () async => []),
    );
    await _settle(tester);

    // Picker renders with no items; the manual id field is present.
    expect(find.text('employee...'), findsOneWidget);
    await tester.enterText(find.byType(TextField).first, 'eve');
    await tester.tap(find.text('start'));
    await _settle(tester);
    expect(service.lastOpenedEmployee, 'eve');

    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 3));
  });

  group('voice telemetry feed (bughunt C-12)', () {
    testWidgets('live call renders telemetry lines from the events poll', (
      tester,
    ) async {
      final service = _FakeVoiceService()
        ..statusRows = [_row('c1')]
        ..eventBatches['c1'] = [
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [
              VoiceCallEvent(
                seq: 1,
                kind: 'heard',
                at: '2026-11-07T12:00:01.5Z',
                text: 'hello there',
              ),
              VoiceCallEvent(
                seq: 2,
                kind: 'turn_final',
                at: '2026-11-07T12:00:02.5Z',
                words: 12,
                ms: 850,
              ),
            ],
            cursor: 2,
            found: true,
          ),
        ];
      await tester.pumpWidget(_host(service: service));
      await _settle(tester);
      // Let the 500ms telemetry timer fire and its future complete
      // (fake async: each await needs its own pump).
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();

      // One subscription started for the live call; the batch rendered.
      expect(service.eventsCalls, greaterThanOrEqualTo(1));
      expect(service.eventsCallIds, contains('c1'));
      // CLI-shaped lines (voiceEventRender parity).
      expect(find.text('12:00:01 heard: hello there'), findsOneWidget);
      expect(find.text('12:00:02 replied (12 words, 850ms)'), findsOneWidget);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('barge-in renders as an attention row', (tester) async {
      final service = _FakeVoiceService()
        ..statusRows = [_row('c1')]
        ..eventBatches['c1'] = [
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [
              VoiceCallEvent(
                seq: 1,
                kind: 'barge_in',
                at: '2026-11-07T12:00:03Z',
              ),
            ],
            cursor: 1,
            found: true,
          ),
        ];
      await tester.pumpWidget(_host(service: service));
      await _settle(tester);
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();

      expect(find.text('12:00:03 >> barge-in'), findsOneWidget);
      // The attention marker rides the row: a bolt icon next to it.
      expect(find.byIcon(Icons.bolt), findsOneWidget);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('finding D-2: the telemetry poll sends its cursor and a new '
        'call id starts from none', (tester) async {
      final service = _FakeVoiceService()
        ..statusRows = [_row('c1')]
        ..eventBatches['c1'] = [
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [
              VoiceCallEvent(
                seq: 4,
                kind: 'heard',
                at: '2026-11-07T12:00:04Z',
                text: 'cursor probe',
              ),
            ],
            cursor: 4,
            found: true,
          ),
        ];
      await tester.pumpWidget(_host(service: service));
      await _settle(tester);

      // First poll for c1: the key is absent at the seam, so the service
      // puts nothing on the wire (byte-identical to the pre-cursor
      // client).
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();
      expect(service.eventsCallIds, contains('c1'));
      expect(service.eventsCursors.first, isNull);

      // Second poll: it carries the cursor the response gave (4) - the
      // value the pre-D-2 client advanced and then threw away.
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();
      expect(service.eventsCursors.whereType<int>(), contains(4));

      // The live set switches to a different call: its poller is fresh,
      // so its first poll sends NO cursor (ring seq spaces are per-call).
      service.statusRows = [_row('c2')];
      await tester.pump(_tick(voiceStatusPollInterval));
      await tester.pump();
      final c2Index = service.eventsCallIds.indexOf('c2');
      expect(c2Index, isNot(-1), reason: 'c2 poller started');
      expect(
        service.eventsCursors[c2Index],
        isNull,
        reason: 'a new call id must not inherit the old call cursor',
      );

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('call leaving the status snapshot drops its feed', (
      tester,
    ) async {
      final service = _FakeVoiceService()
        ..statusRows = [_row('c1')]
        ..eventBatches['c1'] = [
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [
              VoiceCallEvent(
                seq: 1,
                kind: 'heard',
                at: '2026-11-07T12:00:01Z',
                text: 'hi',
              ),
            ],
            cursor: 1,
            found: true,
          ),
        ];
      await tester.pumpWidget(_host(service: service));
      await _settle(tester);
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();
      expect(find.textContaining('heard: hi'), findsOneWidget);

      // Call ends -> status no longer lists it -> feed row disappears
      // and the poller stops (no further events() calls). Ticks that
      // fire in the same pump window as the status refresh are legal;
      // the counter resets only after the reconcile has run.
      service.statusRows = const [];
      await tester.pump(_tick(voiceStatusPollInterval));
      await tester.pump();
      service.eventsCallIds.clear();
      await tester.pump(_tick(voiceEventsPollInterval) * 3);
      await tester.pump();
      expect(find.textContaining('heard: hi'), findsNothing);
      expect(service.eventsCallIds, isEmpty);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets(
      'bughunt C-4/G-4: haru_leg_attached flips the leg column to "local haru"',
      (tester) async {
        final service = _FakeVoiceService()
          ..statusRows = [_row('c1')]
          ..eventBatches['c1'] = [
            const VoiceLocalEventsResult(
              callId: 'c1',
              events: [
                VoiceCallEvent(
                  seq: 1,
                  kind: 'haru_leg_attached',
                  at: '2026-11-07T12:00:01Z',
                ),
              ],
              cursor: 1,
              found: true,
            ),
          ];
        await tester.pumpWidget(_host(service: service));
        await _settle(tester);

        // Before the ring row lands: the snapshot leg renders verbatim.
        expect(find.text('local - since 2026-11-07T12:00:00Z'), findsOneWidget);

        await tester.pump(_tick(voiceEventsPollInterval));
        await tester.pump();

        // The attach row lands in the feed AND the leg column flips to
        // the haru leg name — the TUI status token's leg column,
        // mirrored (parity pin, bughunt C-4/G-4).
        expect(find.text('12:00:01 haru: leg attached'), findsOneWidget);
        expect(
          find.text('local haru - since 2026-11-07T12:00:00Z'),
          findsOneWidget,
        );
        expect(find.text('local - since 2026-11-07T12:00:00Z'), findsNothing);

        await tester.pumpWidget(const SizedBox());
        await tester.pump(const Duration(seconds: 3));
      },
    );
  });

  group('audio capture/playback lifecycle (T4, behind a fake)', () {
    testWidgets(
      'unsupported platform degrades: no capture button, note shown',
      (tester) async {
        final service = _FakeVoiceService();
        final audio = _FakeVoiceAudio(supported: false);
        await tester.pumpWidget(_host(service: service, audio: audio));
        await _settle(tester);

        expect(find.text('mic idle'), findsOneWidget);
        expect(
          find.text('capture unavailable on this platform'),
          findsOneWidget,
        );
        expect(find.text('start capture'), findsNothing);

        await tester.pumpWidget(const SizedBox());
        await tester.pump(const Duration(seconds: 3));
      },
    );

    testWidgets('start capture -> mic capturing; stop capture -> bytes note', (
      tester,
    ) async {
      final service = _FakeVoiceService();
      final audio = _FakeVoiceAudio(supported: true);
      await tester.pumpWidget(_host(service: service, audio: audio));
      await _settle(tester);

      await tester.tap(find.text('start capture'));
      await _settle(tester);

      expect(audio.startCalls, 1);
      expect(find.text('mic capturing...'), findsOneWidget);
      expect(find.text('stop capture'), findsOneWidget);

      await tester.tap(find.text('stop capture'));
      await _settle(tester);

      expect(audio.stopCalls, 1);
      expect(find.text('mic idle'), findsOneWidget);
      expect(find.textContaining('captured 4 bytes'), findsOneWidget);
      // Returned bytes ride through the fake's canned result.
      expect(audio.stopResult.bytes, [1, 2, 3, 4]);

      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets(
      'capture permission refusal surfaces the named error verbatim',
      (tester) async {
        final service = _FakeVoiceService();
        final audio = _FakeVoiceAudio(supported: true);
        await tester.pumpWidget(_host(service: service, audio: audio));
        await _settle(tester);

        audio.startError = const VoiceAudioException(
          'voice: mic permission denied or unavailable',
        );
        await tester.tap(find.text('start capture'));
        await _settle(tester);

        expect(
          find.text('voice: mic permission denied or unavailable'),
          findsOneWidget,
        );
        expect(find.text('mic idle'), findsOneWidget);

        await tester.pumpWidget(const SizedBox());
        await tester.pump(const Duration(seconds: 3));
      },
    );
  });
  // POL-03 (qa-functional-findings.md): the voice status poll is
  // visibility-gated. The constructor starts NO requests and arms NO
  // timers; setPollingActive drives the cadence. Pins: no polling until
  // active, activation fires the 1s first tick then the 2s cadence,
  // deactivation stops the timer, re-activation resumes.
  group('voice status polling visibility gate (POL-03)', () {
    testWidgets(
      'notifier constructed without activation performs no requests',
      (tester) async {
        final service = _FakeVoiceService();
        final notifier = VoicePageNotifier(
          voiceService: service,
          employeeLister: () async => [],
        );
        addTearDown(notifier.dispose);

        await tester.pumpWidget(const SizedBox());
        expect(notifier.isPollingActive, isFalse);
        // 30s of clock with no activation = zero requests of any kind: the
        // never-opened page never pays the status/config/roster cadence.
        await tester.pump(const Duration(seconds: 30));
        expect(service.statusCalls, 0);
        expect(service.mainConfigCalls, 0);

        // Leave no pending timer for teardown.
        notifier.setPollingActive(false);
      },
    );

    testWidgets('activation fires the first tick + cadence, deactivate stops, '
        're-activate resumes', (tester) async {
      final service = _FakeVoiceService();
      var employeeListCalls = 0;
      final notifier = VoicePageNotifier(
        voiceService: service,
        employeeLister: () async {
          employeeListCalls++;
          return const [];
        },
      );
      addTearDown(notifier.dispose);
      await tester.pumpWidget(const SizedBox());

      // Activation does NOT fetch synchronously: the first tick is a 1s
      // timer (a mount-time HTTP call would leave a Dio timeout timer
      // pending at teardown — overwatch_provider's documented contract).
      notifier.setPollingActive(true);
      expect(notifier.isPollingActive, isTrue);
      expect(service.statusCalls, 0);
      await tester.pump(const Duration(milliseconds: 500));
      expect(service.statusCalls, 0);

      // First tick at 1s: one status fetch + the one-time bootstrap
      // (employees + opening status), then the 2s cadence resumes.
      await tester.pump(const Duration(milliseconds: 500));
      expect(service.statusCalls, 1);
      expect(service.mainConfigCalls, 1);
      expect(employeeListCalls, 1);
      await _pumpStatusTick(tester, notifier);
      expect(service.statusCalls, 2);
      await _pumpStatusTick(tester, notifier);
      expect(service.statusCalls, 3);
      // TICK COUNT, not elapsed wall clock: the 1s first tick plus two
      // ticker ticks = three armed intervals on the audit trail.
      expect(notifier.statusPollIntervals, hasLength(3));

      // Deactivation: idempotent no-op aside, the timer is cancelled and
      // the clock no longer produces fetches.
      notifier.setPollingActive(true);
      notifier.setPollingActive(false);
      expect(notifier.isPollingActive, isFalse);
      final frozen = service.statusCalls;
      await tester.pump(const Duration(seconds: 30));
      expect(service.statusCalls, frozen);

      // Re-entry: first tick fires again, but the one-time bootstrap
      // (employees/config) does NOT re-run.
      notifier.setPollingActive(true);
      await tester.pump(const Duration(seconds: 1));
      expect(service.statusCalls, frozen + 1);
      expect(employeeListCalls, 1);
      expect(service.mainConfigCalls, 1);
      await _pumpStatusTick(tester, notifier);
      expect(service.statusCalls, frozen + 2);

      // Leave the gate closed for teardown (dispose also cancels, but
      // be explicit: no pending timer when the widget tree goes away).
      notifier.setPollingActive(false);
    });

    testWidgets(
      'page visibility drives activation, hiding, and unmount pause',
      (tester) async {
        final service = _FakeVoiceService();
        final container = ProviderContainer(
          overrides: [
            voiceProvider.overrideWith(
              (ref) => VoicePageNotifier(
                voiceService: service,
                employeeLister: () async => [],
              ),
            ),
          ],
        );
        addTearDown(container.dispose);
        // Hold the provider past the page's unmount so the dispose-time
        // pause stays observable (the notifier is non-autoDispose: it
        // outlives the widget by design; keepAlive makes that explicit).
        final keepAlive = container.listen(voiceProvider, (_, __) {});
        addTearDown(keepAlive.close);
        bool pollingActive() =>
            container.read(voiceProvider.notifier).isPollingActive;

        Future<void> host({
          required int index,
          required bool includePage,
        }) async {
          await tester.pumpWidget(
            UncontrolledProviderScope(
              container: container,
              child: MaterialApp(
                home: Scaffold(
                  body: IndexedStack(
                    index: index,
                    children: [
                      const SizedBox(key: Key('host-first')),
                      if (includePage) const VoicePage() else const SizedBox(),
                    ],
                  ),
                ),
              ),
            ),
          );
          // Flush the initState post-frame sync + the deferred activation.
          await tester.pump();
          await tester.pump();
        }

        // 1. Mounted but hidden (IndexedStack keeps it alive): the gate
        // stays shut - zero fetches.
        await host(index: 0, includePage: true);
        expect(pollingActive(), isFalse);
        expect(service.statusCalls, 0);
        await tester.pump(const Duration(seconds: 30));
        expect(service.statusCalls, 0);

        // 2. Switched to the voice page: activation arms the cadence and
        // the 1s first tick fires.
        await host(index: 1, includePage: true);
        expect(pollingActive(), isTrue);
        await tester.pump(const Duration(seconds: 1));
        expect(service.statusCalls, greaterThanOrEqualTo(1));
        final afterShow = service.statusCalls;

        // 3. Hidden again: the timer stops, the fetch count freezes.
        await host(index: 0, includePage: true);
        expect(pollingActive(), isFalse);
        final frozen = service.statusCalls;
        expect(frozen, greaterThanOrEqualTo(afterShow));
        await tester.pump(const Duration(seconds: 30));
        expect(service.statusCalls, frozen);

        // 4. Visible, then unmounted while active: dispose pauses the
        // surviving notifier so no orphan cadence keeps polling.
        await host(index: 1, includePage: true);
        expect(pollingActive(), isTrue);
        await tester.pump();
        await host(index: 0, includePage: false);
        expect(pollingActive(), isFalse);
        final afterUnmount = service.statusCalls;
        await tester.pump(const Duration(seconds: 30));
        expect(service.statusCalls, afterUnmount);
      },
    );
  });

  // F8 (00T) / leaf 07 T3: the start row carries ONE employee dropdown
  // (roster entries + "manual id...") and the manual id text field only
  // appears once "manual id..." is chosen.
  group('single employee picker (F8)', () {
    testWidgets('picker is one dropdown; manual id reveals the id field', (
      tester,
    ) async {
      final service = _FakeVoiceService();
      await tester.pumpWidget(
        _host(
          service: service,
          employeeLister: () async => [
            {'id': 'agnes', 'name': 'agnes'},
            {'id': 'haru', 'name': 'haru'},
          ],
        ),
      );
      await _settle(tester);

      // One dropdown for the employee; no always-visible employee id field.
      expect(find.byType(MeeptSelect<String>), findsOneWidget);
      expect(
        find.widgetWithText(TextField, 'employee id'),
        findsNothing,
        reason:
            'the manual id field must stay hidden until manual id... is '
            'chosen',
      );

      await tester.tap(find.byType(MeeptSelect<String>));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      // The roster entries and the manual id escape hatch are offered.
      expect(find.text('manual id...'), findsWidgets);
      await tester.tap(find.text('manual id...').last);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      final idField = find.widgetWithText(TextField, 'employee id');
      expect(
        idField,
        findsOneWidget,
        reason: 'choosing manual id... reveals the employee id text field',
      );
      await tester.enterText(idField, 'zoe');
      await tester.pump();

      await tester.tap(find.text('start'));
      await _settle(tester);
      expect(service.lastOpenedEmployee, 'zoe');

      // Dispose the poll timer.
      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(seconds: 3));
    });
  });

  // F8 (00T) / leaf 07 T3 rl-polls: the page's own poll load on the
  // daemon's request budget — hidden means zero requests (status AND the
  // per-call telemetry ring), a tick never stacks on its own unresolved
  // request, and the cadence stays inside the +/-15% jitter band.
  group('rl-polls: poll load', () {
    testWidgets('hidden page runs neither the status poll nor any telemetry '
        'poll; showing arms both, hiding pauses both', (tester) async {
      final service = _FakeVoiceService()
        ..statusRows = [_row('c1')]
        ..eventBatches['c1'] = [
          const VoiceLocalEventsResult(
            callId: 'c1',
            events: [
              VoiceCallEvent(
                seq: 1,
                kind: 'heard',
                at: '2026-11-07T12:00:01Z',
                text: 'hi',
              ),
            ],
            cursor: 1,
            found: true,
          ),
        ];
      final container = ProviderContainer(
        overrides: [
          voiceProvider.overrideWith(
            (ref) => VoicePageNotifier(
              voiceService: service,
              employeeLister: () async => [],
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      final keepAlive = container.listen(voiceProvider, (_, __) {});
      addTearDown(keepAlive.close);

      Future<void> host({required int index, required bool includePage}) async {
        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: MaterialApp(
              home: Scaffold(
                body: IndexedStack(
                  index: index,
                  children: [
                    const SizedBox(key: Key('host-first')),
                    if (includePage) const VoicePage() else const SizedBox(),
                  ],
                ),
              ),
            ),
          ),
        );
        await tester.pump();
        await tester.pump();
      }

      // Mounted but hidden: the 2s status cadence AND the 1s per-call ring
      // cadence stay cold (10s of wall clock = 0 requests).
      await host(index: 0, includePage: true);
      await tester.pump(const Duration(seconds: 10));
      expect(service.statusCalls, 0);
      expect(service.eventsCalls, 0);

      // Shown: the first tick reconciles the live call set and arms its
      // telemetry subscription.
      await host(index: 1, includePage: true);
      await tester.pump(const Duration(seconds: 1));
      await tester.pump();
      await tester.pump(_tick(voiceEventsPollInterval));
      await tester.pump();
      expect(service.statusCalls, greaterThanOrEqualTo(1));
      final armed = service.eventsCalls;
      expect(armed, greaterThanOrEqualTo(1));

      // Hidden again: both cadences freeze (paused, not merely slowed).
      await host(index: 0, includePage: true);
      await tester.pump(const Duration(seconds: 10));
      expect(service.eventsCalls, armed);
    });

    testWidgets('status poll is single-flight: ticks landing on an '
        'unresolved request are dropped', (tester) async {
      final service = _FakeVoiceService()..holdStatus = true;
      final container = ProviderContainer(
        overrides: [
          voiceProvider.overrideWith(
            (ref) => VoicePageNotifier(
              voiceService: service,
              employeeLister: () async => [],
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      final notifier = container.read(voiceProvider.notifier);

      notifier.setPollingActive(true);
      await tester.pump(const Duration(seconds: 1)); // first tick
      await tester.pump();
      expect(service.statusCalls, 1);
      expect(service.heldStatus, hasLength(1));

      // Three poll ticks with the request still open: every tick is
      // dropped instead of stacking a second GET. Each pump fires exactly
      // one tick (the armed interval), so the count here is tick-driven.
      for (var i = 0; i < 3; i++) {
        await _pumpStatusTick(tester, notifier);
      }
      // The activation arm + the three arms that fired = four intervals.
      expect(notifier.statusPollIntervals, hasLength(4));
      expect(service.statusCalls, 1);
      expect(service.heldStatus, hasLength(1));

      // Resolving reopens the latch: the next tick goes through.
      service.heldStatus.single.complete(const []);
      await tester.pump();
      await _pumpStatusTick(tester, notifier);
      expect(service.statusCalls, 2);

      // Drain the second (held) request and close the gate so teardown
      // leaves no pending timer.
      service.holdStatus = false;
      for (final pending in service.heldStatus) {
        if (!pending.isCompleted) pending.complete(const []);
      }
      notifier.setPollingActive(false);
      await tester.pump();
    });

    testWidgets('status cadence holds at 2s inside the +/-15% jitter band', (
      tester,
    ) async {
      final service = _FakeVoiceService();
      final container = ProviderContainer(
        overrides: [
          voiceProvider.overrideWith(
            (ref) => VoicePageNotifier(
              voiceService: service,
              employeeLister: () async => [],
              random: Random(6),
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      final notifier = container.read(voiceProvider.notifier);

      notifier.setPollingActive(true);
      await tester.pump(const Duration(seconds: 20));

      final scheduled = notifier.statusPollIntervals;
      // 20s at a 1.7-2.3s cadence: 8..11 scheduled intervals.
      expect(scheduled.length, greaterThanOrEqualTo(8));
      expect(scheduled.length, lessThanOrEqualTo(11));
      final low = (voiceStatusPollInterval.inMicroseconds * 0.85).floor();
      final high = (voiceStatusPollInterval.inMicroseconds * 1.15).ceil();
      for (final d in scheduled) {
        expect(d.inMicroseconds, greaterThanOrEqualTo(low));
        expect(d.inMicroseconds, lessThanOrEqualTo(high));
      }
      // Non-degenerate jitter (identical intervals would re-align clients).
      expect(scheduled.toSet().length, greaterThan(1));
      // The requests kept flowing on that cadence.
      expect(service.statusCalls, greaterThanOrEqualTo(8));

      // Close the gate so no timer survives the body (the framework's
      // pending-timer invariant runs before addTearDown).
      notifier.setPollingActive(false);
      await tester.pump();
    });
  });
}

/// Fake [VoiceAudio] for widget tests: no getUserMedia anywhere.
class _FakeVoiceAudio implements VoiceAudio {
  _FakeVoiceAudio({required this.supported});

  final bool supported;
  int startCalls = 0;
  int stopCalls = 0;
  int playCalls = 0;
  VoiceAudioException? startError;
  VoiceCaptureResult stopResult = const VoiceCaptureResult(
    bytes: [1, 2, 3, 4],
    mimeType: 'audio/webm',
  );
  List<int>? lastPlayed;

  @override
  bool get isSupported => supported;

  @override
  Future<void> startCapture() async {
    startCalls++;
    final err = startError;
    if (err != null) throw err;
  }

  @override
  Future<VoiceCaptureResult> stopCapture() async {
    stopCalls++;
    return stopResult;
  }

  @override
  Future<void> playWav(List<int> wavBytes) async {
    playCalls++;
    lastPlayed = wavBytes;
  }

  @override
  Future<void> dispose() async {}
}
