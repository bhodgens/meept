import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/agents/agents_tab.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/providers/agent_provider.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

/// Gate tests for plan voice-agent-visibility, contract C3 (GUI voice
/// badge) — leaf 00T-dart. These pin, in executable form, what 03-gui
/// must ship:
///
/// * Wire keys on RAW daemon JSON maps: `voice_legs` / `leg` /
///   `tts_voice` / `haru` (snake_case, C1-owned).
/// * `VoiceLeg` freezed model with defaults leg '' / ttsVoice '' /
///   haru null (haru is tri-state: ABSENT decodes to null, never false).
/// * `Agent.voiceLegs` (`@JsonKey(name: 'voice_legs')`, default
///   `const []`) — an absent key decodes to empty and leaves every
///   pre-existing field byte-identical (R5).
/// * Card: exactly one trailing `Icons.mic` badge with Tooltip message
///   `voice: vc_nicodemus·local (+haru)` (C2 token format, middle dot
///   U+00B7, '(+haru)' only when haru == true, multi-leg tokens ', '
///   joined) when voiceLegs.isNotEmpty.
/// * Roster line: the C1 'type: ...' line gains a `voice: vc_nicodemus·local`
///   segment; voice-less rows render NO mic badge and NO 'voice:' text.
///
/// Symbols `VoiceLeg` / `Agent.voiceLegs` do not exist yet: this file is
/// expected to fail RED (compile error) until leaf 03-gui lands.

/// Companion-shaped roster row WITH voice_legs (live wire shape, C1).
Map<String, dynamic> _voiceEmployeeRow() => <String, dynamic>{
  'id': 'companion',
  'name': 'Companion',
  'type': 'employee',
  'status': 'running',
  'enabled': true,
  'voice_legs': <Map<String, dynamic>>[
    <String, dynamic>{
      'leg': 'local',
      'tts_voice': 'vc_nicodemus',
      'haru': true,
    },
  ],
};

/// Plain agent row WITHOUT the key (R5 baseline row).
Map<String, dynamic> _plainRow() => <String, dynamic>{
  'id': 'agent-1',
  'name': 'Coder',
  'type': 'agent',
  'status': 'running',
  'enabled': true,
};

/// The frozen C3 tooltip string for the fixture row (middle dot U+00B7).
const _kVoiceTooltip = 'voice: vc_nicodemus\u00B7local (+haru)';

/// Fake SdkApiClient (the supervisor_mount_test shape) serving RAW roster
/// rows from the roster path so the production Agent.fromJson decode runs.
class _FakeSdkClient implements SdkApiClient {
  final List<Map<String, dynamic>> rosterRows;
  _FakeSdkClient({this.rosterRows = const []});

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => rosterRows;

  @override
  Future<List<Map<String, dynamic>>> listEmployeeGoals(String employeeId) =>
      Future.value(const []);

  @override
  Future<Map<String, dynamic>> getAgentsRoster() async => <String, dynamic>{
    'agents': rosterRows,
  };

  @override
  dynamic noSuchMethod(Invocation invocation) => super.noSuchMethod(invocation);
}

Future<void> _pumpAgentsTab(
  WidgetTester tester,
  List<Map<String, dynamic>> rosterRows,
) async {
  final agents = rosterRows.map(Agent.fromJson).toList(growable: false);
  await tester.pumpWidget(
    ProviderScope(
      overrides: [
        agentProvider.overrideWith(
          (ref) =>
              AgentNotifier(sdkClient: _FakeSdkClient(rosterRows: rosterRows))
                ..state = AgentState(agents: agents),
        ),
      ],
      child: const MaterialApp(home: Scaffold(body: AgentsTab())),
    ),
  );
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 100));
  if (agents.isNotEmpty) {
    await tester.tap(find.byKey(ValueKey('agent-tile-${agents.first.id}')));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 100));
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('T1: voice_legs JSON decode (C1 wire keys, C3 model)', () {
    test('companion-shaped raw map decodes voiceLegs exactly', () {
      final agent = Agent.fromJson(_voiceEmployeeRow());

      expect(agent.voiceLegs, hasLength(1));
      final leg = agent.voiceLegs.single;
      expect(leg, isA<VoiceLeg>());
      expect(leg.leg, 'local');
      expect(leg.ttsVoice, 'vc_nicodemus');
      expect(leg.haru, true);
    });

    test('R5: absent voice_legs key -> empty list, all fields unchanged', () {
      final agent = Agent.fromJson(_plainRow());

      // The additive contract: absent key never throws, decodes empty.
      expect(agent.voiceLegs, isEmpty);
      expect(agent.voiceLegs, const <VoiceLeg>[]);
      // Pre-existing fields still decode exactly (byte-identity rule).
      expect(agent.id, 'agent-1');
      expect(agent.name, 'Coder');
      expect(agent.type, 'agent');
      expect(agent.status, 'running');
      expect(agent.enabled, true);
    });

    test('haru absent -> null, not coerced false (tri-state)', () {
      final row = <String, dynamic>{
        'id': 'companion',
        'name': 'Companion',
        'type': 'employee',
        'voice_legs': <Map<String, dynamic>>[
          <String, dynamic>{'leg': 'phone', 'tts_voice': 'vc_secretary'},
        ],
      };
      final leg = Agent.fromJson(row).voiceLegs.single;

      expect(leg.haru, isNull);
      expect(leg.haru, isNot(false));
    });

    test('multiple legs decode in order', () {
      final row = <String, dynamic>{
        'id': 'companion',
        'name': 'Companion',
        'type': 'employee',
        'voice_legs': <Map<String, dynamic>>[
          <String, dynamic>{
            'leg': 'local',
            'tts_voice': 'vc_nicodemus',
            'haru': true,
          },
          <String, dynamic>{'leg': 'phone', 'tts_voice': 'vc_secretary'},
        ],
      };
      final legs = Agent.fromJson(row).voiceLegs;

      expect(legs, hasLength(2));
      expect(legs[0].leg, 'local');
      expect(legs[1].leg, 'phone');
      expect(legs[1].ttsVoice, 'vc_secretary');
      expect(legs[1].haru, isNull);
    });

    test('VoiceLeg freezed defaults: leg \'\' / ttsVoice \'\' / haru null', () {
      const leg = VoiceLeg();
      expect(leg.leg, '');
      expect(leg.ttsVoice, '');
      expect(leg.haru, isNull);
    });
  });

  group('T2: mic badge on the agent card (C3)', () {
    testWidgets(
      'voice employee row shows one Icons.mic with the exact tooltip',
      (tester) async {
        await _pumpAgentsTab(tester, [_voiceEmployeeRow(), _plainRow()]);

        // Exactly one badge: the voice row only, never the plain row.
        expect(find.byIcon(Icons.mic), findsOneWidget);
        // Tooltip message byte-matches the frozen C2/C3 token format.
        expect(find.byTooltip(_kVoiceTooltip), findsOneWidget);
      },
    );

    testWidgets('R5: voice-less roster renders no badge and no voice text', (
      tester,
    ) async {
      await _pumpAgentsTab(tester, [_plainRow()]);

      expect(find.byIcon(Icons.mic), findsNothing);
      expect(find.textContaining('voice:'), findsNothing);
    });
  });

  group('T3: roster line voice segment (C1 line, C3)', () {
    testWidgets('voice row card line contains the voice segment', (
      tester,
    ) async {
      await _pumpAgentsTab(tester, [_voiceEmployeeRow(), _plainRow()]);

      // Substring on the 'type: employee · active: ...' roster line
      // (agents_tab.dart _buildAgentCard, key agent-roster-<id>).
      expect(
        find.textContaining('voice: vc_nicodemus\u00B7local'),
        findsWidgets,
      );
    });
  });
}
