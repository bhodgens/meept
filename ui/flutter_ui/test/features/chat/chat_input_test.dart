import 'dart:async';
import 'dart:convert';
import 'dart:io';
import 'dart:ui' show SemanticsAction;

import 'package:material_ui/material_ui.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:meept_ui/features/chat/chat_input.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/features/chat/slash_autocomplete.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/core/slash_commands.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/status_message_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/stt_service.dart';
import 'package:meept_ui/services/websocket_service.dart';

import '../../mocks/fake_tts_notifier.dart';
import '../../support/hermetic_sdk_client.dart';

// ===== Mock / Stub Classes =====

/// Stub [SdkApiClient] for tests that need the migrated providers.
/// Returns an empty agents list so [AgentNotifier.loadAgents] succeeds
/// without hitting the network.
class _StubSdkClient extends HermeticSdkClient {
  _StubSdkClient() : super(host: 'localhost', port: 8081);

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => [];
}

/// D-01 (bughunt 2026-12-27, scope D): [SdkApiClient.uploadFile] throws on a
/// daemon-side rejection. The composer must catch it, drop the pending chip
/// and name the cause — the old null return hit a bare `return` above that
/// branch, so the message went out image-less with no signal to the user.
class _FailingUploadSdkClient extends _StubSdkClient {
  @override
  Future<Map<String, dynamic>> uploadFile(
    Uint8List bytes,
    String filename,
    String mimeType,
  ) async {
    throw SdkApiException(message: 'image too large', statusCode: 413);
  }
}

/// UX-11 (#524): upload stub that accepts the image so the composer renders a
/// real attachment chip, which is the affordance whose remove control is
/// under test (semantics + keyboard + tap).
class _SucceedingUploadSdkClient extends _StubSdkClient {
  @override
  Future<Map<String, dynamic>> uploadFile(
    Uint8List bytes,
    String filename,
    String mimeType,
  ) async {
    return <String, dynamic>{
      'uploads': [
        {'id': 'upload-1', 'mime_type': mimeType, 'size_bytes': bytes.length},
      ],
    };
  }
}

/// D-08 (bughunt 2026-12-27, scope D): the skill index fails once at mount and
/// recovers later. The old flag latched for the composer's whole life, so the
/// popup kept saying "skills unavailable" with no retry.
class _RecoveringSkillsSdkClient extends _StubSdkClient {
  bool failSkills = true;
  int skillCalls = 0;

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async {
    skillCalls++;
    if (failSkills) {
      throw SdkApiException(message: 'skills index offline', statusCode: 503);
    }
    return <Map<String, dynamic>>[
      {
        'name': 'alpha-skill',
        'description': 'first',
        'tags': [],
        'requires': [],
      },
    ];
  }
}

/// Stub that records the /dnd and /implement-improvements RPC surface so
/// the dispatch test can assert the command hit the daemon client instead
/// of falling through to the LLM as literal chat text.
class _RecordingSdkClient extends _StubSdkClient {
  final List<String> calls = [];
  List<Map<String, dynamic>> proposals = [];
  bool dndEnabled = false;

  @override
  Future<Map<String, dynamic>> getDndState() async {
    calls.add('getDndState');
    return {'enabled': dndEnabled};
  }

  @override
  Future<Map<String, dynamic>> setDnd({required bool enabled}) async {
    calls.add('setDnd:$enabled');
    dndEnabled = enabled;
    return {'enabled': enabled};
  }

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async {
    calls.add('proposals');
    return proposals;
  }

  @override
  Future<Map<String, dynamic>> applyReflectionProposal(String id) async {
    calls.add('apply:$id');
    return {'status': 'applied', 'id': id};
  }

  @override
  Future<Map<String, dynamic>> skipReflectionProposal(String id) async {
    calls.add('skip:$id');
    return {'status': 'skipped', 'id': id};
  }
}

/// Client-config-aware stub for the /tts slash test: [_StubSdkClient]'s
/// inherited `getClientConfig()` returns '' which is not valid JSON5, so
/// ClientConfigNotifier.setValue's re-read fails and rolls the write back.
/// This one keeps a tiny in-memory client.json5 so the re-read returns what
/// the PATCH wrote, and records every PATCH for assertions.
class _ClientConfigSdkClient extends _RecordingSdkClient {
  final List<Map<String, dynamic>> patches = [];
  final Map<String, dynamic> config = {};

  @override
  Future<String> getClientConfig() async => jsonEncode(config);

  @override
  Future<void> setClientConfig(Map<String, dynamic> patch) async {
    patches.add(patch);
    // Merge one level deep like the daemon's nested merge patch, so the
    // follow-up re-read sees the value that was just written.
    patch.forEach((key, value) {
      final existing = config[key];
      if (value is Map<String, dynamic> && existing is Map<String, dynamic>) {
        config[key] = {...existing, ...value};
      } else {
        config[key] = value;
      }
    });
  }
}

/// A [ChatNotifier] that records sendMessage calls — the dispatch test
/// asserts locally-handled slash commands never reach it.
class _RecordingChatNotifier extends _TestChatNotifier {
  _RecordingChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  final List<String> sent = [];

  @override
  Future<void> sendMessage({
    required String sessionId,
    required String text,
    String? agentId,
  }) async {
    sent.add(text);
  }
}

/// SDK stub for the esc-stop tests (issue #282): records every steer payload
/// the stop path delivers, so "the stop path ran exactly once" is an
/// observable fact rather than a status string. Every init-path fetch is
/// answered locally so no test future waits on the network.
class _StopRecordingSdkClient extends _StubSdkClient {
  final List<String> steers = <String>[];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<List<Map<String, dynamic>>> listCustomCommands() async => [];

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      [];

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => [];

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (messages: <Map<String, dynamic>>[], total: 0);

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    steers.add(message);
    return <String, dynamic>{'status': 'accepted'};
  }
}

/// A [ChatNotifier] whose [loadMessages] is a no-op so tests can set
/// state directly without triggering a real HTTP fetch.
class _TestChatNotifier extends ChatNotifier {
  _TestChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {}
}

class _StubWebSocket extends WebSocketService {
  _StubWebSocket() : super(host: 'localhost', port: 8081);

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {}

  @override
  void send(Map<String, dynamic> message) {}
}

class _FakeSttNotifier extends SttNotifier {
  _FakeSttNotifier()
    : super(SttService(), prefs: const SttPrefs(enabled: true));

  @override
  Future<void> startRecording({
    String? language,
    required Function(String) onResult,
    Function(String)? onError,
  }) async {
    state = SttState.recording;
  }

  @override
  Future<String> stopRecording() async {
    state = SttState.idle;
    return '';
  }
}

/// Sets up a full ProviderScope with mocked providers so ChatInput can
/// be tested in isolation without hitting the real daemon.
Widget _buildTestApp({
  required Widget child,
  List<Agent>? agents,
  bool agentsLoading = false,
  String? agentsError,
  Agent? activeAgent,
  SdkApiClient? sdkClient,
  List<Override> overrides = const [],
}) {
  return ProviderScope(
    overrides: [
      chatProvider('test-session').overrideWith(
        (ref) => ChatNotifier(
          sdkClient: _StubSdkClient(),
          websocket: _StubWebSocket(),
          ttsNotifier: FakeTtsNotifier(),
          sessionId: 'test-session',
        ),
      ),
      agentProvider.overrideWith(
        (ref) => AgentNotifier(sdkClient: _StubSdkClient())
          ..state = AgentState(
            agents: agents ?? const [],
            isLoading: agentsLoading,
            error: agentsError,
          ),
      ),
      activeAgentProvider.overrideWith((_) => activeAgent),
      sdkClientProvider.overrideWith((_) => sdkClient ?? _StubSdkClient()),
      ...overrides,
    ],
    child: MaterialApp(
      theme: ThemeData.dark(),
      home: Scaffold(body: child),
    ),
  );
}

/// Pump only a bounded number of frames instead of pumpAndSettle.
/// ChatInput uses an infinite blink animation (AnimationController.repeat)
/// which causes pumpAndSettle to time out.
Future<void> pumpBounded(WidgetTester tester, {int frames = 5}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 100));
  }
}

// ===== L16 rename-race pins (bughunt 2026-11-19 wave 2) =====

/// SDK stub for the auto-naming race tests: the generate call parks on a
/// completer so the test can land a user rename WHILE generation is in
/// flight, then release the result.
class _RaceSdkClient extends _StubSdkClient {
  final generateGate = Completer<void>();
  final generateCalls = <String>[];
  final renamedTitles = <String>[];
  Map<String, dynamic> generateResult = {
    'name': 'weather',
    'description': 'research: weather question',
  };

  // Hermetic stubs: every init/send-path HTTP call is answered locally so
  // no test future ever waits on the network (a live listener on the stub
  // port would otherwise stall the test to the 5-minute receive timeout).
  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async => (messages: <Map<String, dynamic>>[], total: 0);

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      [];

  @override
  Future<List<Map<String, dynamic>>> listCustomCommands() async => [];

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async => [];

  @override
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async {
    renamedTitles.add(description);
    return {'id': sessionId, 'description': description};
  }

  @override
  Future<List<Map<String, dynamic>>> listProjects() async => [];

  @override
  Future<ChatSubmitAck> submitTurn({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async => ChatSubmitAck(
    turnId: 'turn-1',
    conversationId: conversationId ?? '',
    sessionId: conversationId ?? '',
    accepted: true,
  );

  @override
  Future<Map<String, dynamic>> generateSessionDescription({
    required String sessionId,
    required String firstMessage,
    String projectName = '',
  }) async {
    generateCalls.add(sessionId);
    await generateGate.future;
    return generateResult;
  }
}

/// WebSocket stub that reports connected so the send path proceeds.
class _ConnectedRaceWebSocket extends _StubWebSocket {
  @override
  bool get isConnected => true;

  @override
  Stream<Map<String, dynamic>> subscribeToChat(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToTurnTerminal(String sessionId) =>
      const Stream.empty();

  @override
  Stream<Map<String, dynamic>> subscribeToSessionTitles() =>
      const Stream.empty();
}

/// ChatNotifier whose send is a no-op: the L16 race under test lives in
/// ChatInput's auto-name flow, not the turn machinery. Skipping the real
/// _doSend keeps liveness/fallback timers out of the fake-async zone.
class _NoSendChatNotifier extends ChatNotifier {
  _NoSendChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {}

  @override
  Future<void> sendMessage({
    required String sessionId,
    required String text,
    String? agentId,
  }) async {}
}

void main() {
  const testAgents = [
    Agent(
      id: 'coder',
      name: 'coder',
      description: '',
      prompt: '',
      enabled: true,
    ),
    Agent(
      id: 'debugger',
      name: 'debugger',
      description: '',
      prompt: '',
      enabled: true,
    ),
    Agent(
      id: 'planner',
      name: 'planner',
      description: '',
      prompt: '',
      enabled: true,
    ),
  ];

  group('ChatInput - text field', () {
    testWidgets('renders a TextField with terminal-style green text', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      final textField = tester.widget<TextField>(find.byType(TextField));
      // C2 (2026-12-29): default auto-expand band is 3..16; only expand mode
      // lifts the cap.
      expect(textField.minLines, 3);
      expect(textField.maxLines, 16);
      // Cursor is transparent (custom terminal cursor used instead)
      expect(textField.cursorColor, Colors.transparent);
      expect(textField.cursorWidth, 0);
    });

    testWidgets('accepts typed text', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), 'hello world');
      await pumpBounded(tester);

      final textField = tester.widget<TextField>(find.byType(TextField));
      expect(textField.controller!.text, 'hello world');
    });

    testWidgets('shift+enter inserts a newline', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), 'hello');
      await pumpBounded(tester);

      // Simulate Shift+Enter
      await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyDownEvent(LogicalKeyboardKey.enter);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.enter);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
      await pumpBounded(tester);

      final textField = tester.widget<TextField>(find.byType(TextField));
      expect(textField.controller!.text, 'hello\n');
    });

    testWidgets(
      'owner ruling 2026-12-25: enter-send hint is ghost text in the box',
      (tester) async {
        await tester.pumpWidget(
          _buildTestApp(
            child: const ChatInput(sessionId: 'test-session'),
            agents: testAgents,
          ),
        );
        await pumpBounded(tester);

        final decoration = tester
            .widget<TextField>(find.byType(TextField))
            .decoration!;
        expect(decoration.hintText, 'enter send...');

        // Typing clears the hint (TextField behaviour) and the old keybind
        // hint LINE under the chat is gone entirely.
        expect(find.textContaining('shift+enter newline'), findsNothing);
        expect(find.textContaining('esc stop turn'), findsNothing);
      },
    );

    testWidgets('owner ruling 2026-12-25: composer auto-expands as you type', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      double fieldHeight() => tester.getSize(find.byType(TextField)).height;

      await tester.enterText(find.byType(TextField), 'line one');
      await pumpBounded(tester);
      final atRest = fieldHeight();

      // Grow line by line (the way typing/shift+enter does — a single
      // >2-line replacement is the paste path, which deliberately stores a
      // `{paste:N}` chip instead). Six short lines: past the 3-line
      // minimum, within the 16-line cap.
      var text = 'line one';
      for (var i = 2; i <= 6; i++) {
        text = '$text\nline $i';
        await tester.enterText(find.byType(TextField), text);
        await pumpBounded(tester);
      }

      expect(
        tester
            .widget<TextField>(find.byType(TextField))
            .controller!
            .text
            .split('\n')
            .length,
        6,
      );
      expect(
        fieldHeight(),
        greaterThan(atRest),
        reason:
            'the entry box must grow past its 3-line minimum '
            'as multiline text is typed (pre-remake behaviour)',
      );
    });

    testWidgets(
      // C2 (2026-12-29): the mode controls are a vertical icon rail LEFT of
      // the entry box. Each keyed control's render box is its 30x30 hit box,
      // the three share one x column whose top sits within 1px of the entry
      // box's top, and each is wrapped in a Tooltip with a non-empty message.
      'composer icon rail: keys, 30x30 boxes, top-aligned column, tooltips',
      (tester) async {
        await tester.pumpWidget(
          _buildTestApp(
            child: const ChatInput(sessionId: 'test-session'),
            agents: testAgents,
          ),
        );
        await pumpBounded(tester);

        const names = <String>[
          'composer-steer',
          'composer-verbose',
          'composer-tts',
        ];
        final fieldRect = tester.getRect(find.byType(TextField));
        final rects = <String, Rect>{};

        for (final name in names) {
          final finder = find.byKey(ValueKey(name));
          expect(finder, findsOneWidget, reason: 'C2: $name key must exist');
          expect(
            tester.getSize(finder),
            const Size(30, 30),
            reason: 'C2: $name hit box is 30x30',
          );
          rects[name] = tester.getRect(finder);

          final tooltips = <Tooltip>[
            ...tester.widgetList<Tooltip>(
              find.ancestor(of: finder, matching: find.byType(Tooltip)),
            ),
            ...tester.widgetList<Tooltip>(
              find.descendant(of: finder, matching: find.byType(Tooltip)),
            ),
          ];
          expect(
            tooltips.any((t) => (t.message ?? '').trim().isNotEmpty),
            isTrue,
            reason:
                'C2: $name must be wrapped in a Tooltip with a non-empty '
                'message',
          );
        }

        final steer = rects['composer-steer']!;
        final verbose = rects['composer-verbose']!;
        final tts = rects['composer-tts']!;

        // One vertical column: x agrees, tops descend, and the rail top is
        // within 1px of the entry box's top.
        expect(steer.left, closeTo(verbose.left, 1.0));
        expect(verbose.left, closeTo(tts.left, 1.0));
        expect(
          steer.top,
          closeTo(fieldRect.top, 1.0),
          reason:
              'C2: icon rail top must align with the entry top '
              '(rail ${steer.top}, entry ${fieldRect.top})',
        );
        expect(steer.top, lessThan(verbose.top));
        expect(verbose.top, lessThan(tts.top));
        expect(
          tts.right,
          lessThanOrEqualTo(fieldRect.left),
          reason: 'C2: the icon rail sits left of the entry box',
        );
      },
    );

    testWidgets('entry box takes the full remaining composer width', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      final fieldRight = tester.getTopRight(find.byType(TextField)).dx;
      // The send button is the 44x44 'composer-send' box; its arrow icon is
      // centred inside it, so the BOX edge is the composer boundary.
      final sendBoxLeft = tester
          .getTopLeft(find.byKey(const ValueKey('composer-send')))
          .dx;

      // The entry spans everything between the icon rail and the send
      // button: the only non-entry space is the 8px gutter before send.
      expect(sendBoxLeft - fieldRight, closeTo(8, 2.0));
    });

    testWidgets(
      // C2 (2026-12-29): the expand caret appears ONLY when the text exceeds
      // the visible area (beyond the 16-line maxLines cap) — a 2-line draft
      // is inside the cap and shows none.
      'expand caret appears only when the content overflows',
      (tester) async {
        await tester.pumpWidget(
          _buildTestApp(
            child: const ChatInput(sessionId: 'test-session'),
            agents: testAgents,
          ),
        );
        await pumpBounded(tester);

        // Within the cap: caret hidden.
        await tester.enterText(find.byType(TextField), 'line1\nline2');
        await pumpBounded(tester, frames: 8);
        expect(
          find.byKey(const ValueKey('composer-expand-caret')),
          findsNothing,
          reason: 'short drafts must not show the caret',
        );

        // Beyond the 16-line cap: caret appears.
        final long = List.generate(24, (i) => 'line $i').join('\n');
        await tester.enterText(find.byType(TextField), long);
        await pumpBounded(tester, frames: 8);
        expect(
          find.byKey(const ValueKey('composer-expand-caret')),
          findsOneWidget,
          reason: 'overflowing drafts must show the caret',
        );
      },
    );

    testWidgets(
      // Owner ruling 2026-12-25 (second ruling): clicking the caret expands
      // the entry to the whole prompt (maxLines cap lifted), the caret flips
      // to point down, and clicking again restores the normal cap.
      //
      // Text grows LINE BY LINE (the way typing does) because a single
      // >=3-line replacement is the {paste:N} chip path, which deliberately
      // collapses the content into a one-line chip.
      'expand shows all lines; collapse restores the maxLines cap',
      (tester) async {
        await tester.pumpWidget(
          _buildTestApp(
            child: const ChatInput(sessionId: 'test-session'),
            agents: testAgents,
          ),
        );
        await pumpBounded(tester);

        tester.view.physicalSize = const Size(900, 900);
        tester.view.devicePixelRatio = 1.0;
        addTearDown(tester.view.reset);

        // Grow past the 16-line cap one newline at a time (addedLines == 2
        // per step stays below the paste threshold).
        var text = 'line 0';
        await tester.enterText(find.byType(TextField), text);
        await pumpBounded(tester);
        for (var i = 1; i <= 17; i++) {
          text = '$text\nline $i';
          await tester.enterText(find.byType(TextField), text);
          await pumpBounded(tester, frames: 2);
        }
        await pumpBounded(tester, frames: 8);

        final caret = find.byKey(const ValueKey('composer-expand-caret'));
        expect(caret, findsOneWidget);
        final collapsedHeight = tester.getSize(find.byType(TextField)).height;

        // Expand: cap lifted, the box grows to fit the whole prompt.
        await tester.tap(caret);
        await pumpBounded(tester, frames: 8);
        expect(
          tester.widget<TextField>(find.byType(TextField)).maxLines,
          greaterThan(16),
          reason: 'expand mode must lift the 16-line cap',
        );
        expect(
          tester.getSize(find.byType(TextField)).height,
          greaterThan(collapsedHeight),
          reason: 'expanded entry must be taller than the capped one',
        );

        // Collapse: normal cap restored, box returns to its capped height.
        await tester.tap(caret);
        await pumpBounded(tester, frames: 8);
        expect(
          tester.widget<TextField>(find.byType(TextField)).maxLines,
          16,
          reason: 'collapse must restore the 16-line cap',
        );
        expect(
          tester.getSize(find.byType(TextField)).height,
          closeTo(collapsedHeight, 1.0),
          reason: 'collapse must restore the capped height',
        );
      },
    );

    testWidgets(
      // Owner ruling 2026-12-25 (second ruling): a scrollbar shows on the
      // RIGHT side of the entry box only while the content is scrollable.
      'scrollbar present when scrollable, absent when not',
      (tester) async {
        await tester.pumpWidget(
          _buildTestApp(
            child: const ChatInput(sessionId: 'test-session'),
            agents: testAgents,
          ),
        );
        await pumpBounded(tester);

        // Short draft: no Scrollbar at all.
        await tester.enterText(find.byType(TextField), 'hello');
        await pumpBounded(tester, frames: 8);
        expect(find.byType(Scrollbar), findsNothing);

        // Overflowing draft (20 lines > 16-line cap): a Scrollbar wraps the
        // entry field.
        final long = List.generate(20, (i) => 'line $i').join('\n');
        await tester.enterText(find.byType(TextField), long);
        await pumpBounded(tester, frames: 8);
        expect(find.byType(Scrollbar), findsOneWidget);

        // And it sits on the RIGHT edge of the entry field: the caret/
        // scrollbar band ends where the field's right edge does.
        final field = tester.getRect(find.byType(TextField));
        final scrollbar = tester.getRect(find.byType(Scrollbar));
        expect(
          (scrollbar.right - field.right).abs(),
          lessThan(2.0),
          reason: 'the scrollbar hugs the entry box right edge',
        );
      },
    );
  });

  group('ChatInput - send button', () {
    testWidgets('send button is present and shows send icon when idle', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          activeAgent: testAgents[0],
        ),
      );
      await pumpBounded(tester);

      expect(find.byIcon(Icons.arrow_upward), findsOneWidget);
    });

    testWidgets('tapping send clears the input field', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          activeAgent: testAgents[0],
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), 'test message');
      await pumpBounded(tester);

      // Tap send button
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester);

      final textField = tester.widget<TextField>(find.byType(TextField));
      expect(textField.controller!.text, '');
    });

    testWidgets('send button shows spinner when chat is loading', (
      tester,
    ) async {
      // Override chatProvider to start in loading state
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith(
              // No-load notifier: the real one auto-fetches messages on
              // construction, clobbering the seeded loading state.
              (ref) => _TestChatNotifier(
                sdkClient: _StubSdkClient(),
                websocket: _StubWebSocket(),
                ttsNotifier: FakeTtsNotifier(),
                sessionId: 'test-session',
              )..state = const ChatState(isLoading: true),
            ),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: _StubSdkClient())
                    ..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => testAgents[0]),
            sdkClientProvider.overrideWith((_) => _StubSdkClient()),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);

      // When loading, no send icon; a CircularProgressIndicator appears instead
      expect(find.byIcon(Icons.arrow_upward), findsNothing);
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
    });
  });

  group('ChatInput - slash commands', () {
    testWidgets('typing slash shows autocomplete popup', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), '/');
      await pumpBounded(tester, frames: 10);

      // SlashAutocomplete should be visible
      expect(find.byType(SlashAutocomplete), findsOneWidget);
    });

    testWidgets('typing /h filters to commands starting with /h', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), '/h');
      await pumpBounded(tester, frames: 10);

      expect(find.byType(SlashAutocomplete), findsOneWidget);
      // /help should be visible
      expect(find.text('/help'), findsWidgets);
    });

    testWidgets('typing non-slash text does not show autocomplete', (
      tester,
    ) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), 'hello');
      await pumpBounded(tester);

      expect(find.byType(SlashAutocomplete), findsNothing);
    });

    testWidgets('clearing text hides autocomplete', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      // Show autocomplete
      await tester.enterText(find.byType(TextField), '/');
      await pumpBounded(tester, frames: 10);
      expect(find.byType(SlashAutocomplete), findsOneWidget);

      // Clear text — autocomplete should disappear
      await tester.enterText(find.byType(TextField), '');
      await pumpBounded(tester, frames: 10);
      expect(find.byType(SlashAutocomplete), findsNothing);
    });

    // Dead-end slash command pins (99c366aa regression): /dnd and
    // /implement-improvements must be handled LOCALLY through the daemon
    // client, never sent to the LLM as literal chat text.
    testWidgets('/dnd toggles daemon DND instead of sending chat text', (
      tester,
    ) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), '/dnd on');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);

      expect(sdk.calls, contains('setDnd:true'));
      expect(chat.sent, isEmpty, reason: '/dnd must not reach the LLM');
      expect(
        tester.widget<TextField>(find.byType(TextField)).controller!.text,
        '',
        reason: 'input must be cleared after local handling',
      );
      // Drain showStatusMessage's 2.5s auto-clear timer so the test does
      // not end with a pending Timer.
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('/implement-improvements apply calls the reflection endpoint', (
      tester,
    ) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(
        find.byType(TextField),
        '/implement-improvements apply ab12cd3',
      );
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);

      expect(sdk.calls, contains('apply:ab12cd3'));
      expect(
        chat.sent,
        isEmpty,
        reason: '/implement-improvements must not reach the LLM',
      );
      // Drain showStatusMessage's 2.5s auto-clear timer.
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('/implement-improvements list shows the proposals dialog', (
      tester,
    ) async {
      final sdk = _RecordingSdkClient()
        ..proposals = [
          {
            'id': 'ab12cd3',
            'type': 'skill',
            'target': 'SKILL.md',
            'confidence': 0.9,
            'source': 'test',
            'justification': 'do the thing',
          },
        ];
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), '/implement-improvements');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);

      expect(sdk.calls, contains('proposals'));
      expect(chat.sent, isEmpty);
      // The shared command-output dialog surfaces the proposal id.
      expect(find.text('improvements'), findsOneWidget);
      expect(find.textContaining('ab12cd3'), findsWidgets);
    });

    // Audit finding B-04 (2026-12-31): the TUI built-in set gained /steer,
    // /verbose and /tts (internal/sharedclient/slash.go builtinCommands;
    // handlers executeSteer/executeVerbose/executeTTS). The GUI must list
    // them in the registry and dispatch them LOCALLY to the same
    // steer/verbosity/tts state the composer rail chips drive — never as
    // literal chat text to the agent.
    test('registry lists /steer, /verbose and /tts with TUI usages', () {
      final registry = SlashCommandRegistry();
      expect(registry.get('/steer')?.usage, '/steer [on|off]');
      expect(
        registry.get('/verbose')?.usage,
        '/verbose [quiet|normal|verbose|0|1|2]',
      );
      expect(registry.get('/tts')?.usage, '/tts [on|off]');
      // Prefix autocomplete finds them too.
      expect(registry.match('/st').map((c) => c.name), contains('/steer'));
      expect(registry.match('/ve').map((c) => c.name), contains('/verbose'));
      expect(registry.match('/tt').map((c) => c.name), contains('/tts'));
    });

    testWidgets('/steer on arms steer mode locally without sending chat text', (
      tester,
    ) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);
      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatInput)),
      );

      await tester.enterText(find.byType(TextField), '/steer on');
      await pumpBounded(tester);
      // Steer requires an active turn, and while a turn is active the send
      // slot paints as a stop affordance instead of the send arrow. Arm the
      // active state without pumping a rebuild so the already-painted send
      // slot's tap still routes through _sendNormal; the handler reads the
      // active state at dispatch time.
      chat.state = const ChatState(isAgentProcessing: true);
      await tester.tap(find.byKey(const ValueKey('composer-send')));
      await pumpBounded(tester, frames: 10);

      expect(chat.steerModeArmed, isTrue);
      expect(chat.sent, isEmpty, reason: '/steer must not reach the LLM');
      expect(container.read(statusMessageProvider), 'steer mode: on');
      expect(
        tester.widget<TextField>(find.byType(TextField)).controller!.text,
        '',
      );
      // Drain showStatusMessage's 2.5s auto-clear timer.
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('/steer refuses when no agent is active', (tester) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);

      await tester.enterText(find.byType(TextField), '/steer on');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);

      expect(find.text('steer mode requires an active agent'), findsOneWidget);
      expect(chat.steerModeArmed, isFalse);
      expect(chat.sent, isEmpty, reason: '/steer must not reach the LLM');
      // Drain the SnackBar's auto-dismiss timer.
      await tester.pump(const Duration(seconds: 5));
    });

    testWidgets('/verbose <level> sets and bare /verbose cycles verbosity', (
      tester,
    ) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);
      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatInput)),
      );

      await tester.enterText(find.byType(TextField), '/verbose 2');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);
      expect(container.read(verbosityProvider), VerbosityLevel.verbose);
      expect(container.read(statusMessageProvider), 'verbosity: verbose');
      expect(chat.sent, isEmpty, reason: '/verbose must not reach the LLM');

      // Bare form cycles 2 -> 0 (quiet), the same cycle the rail chip and
      // ctrl+v drive.
      await tester.enterText(find.byType(TextField), '/verbose');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);
      expect(container.read(verbosityProvider), VerbosityLevel.quiet);
      expect(container.read(statusMessageProvider), 'verbosity: quiet');
      expect(chat.sent, isEmpty);

      // Invalid level is rejected locally with the TUI's message shape.
      await tester.enterText(find.byType(TextField), '/verbose loud');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);
      expect(
        find.text(
          'invalid verbosity: loud (expected quiet|normal|verbose|0|1|2)',
        ),
        findsOneWidget,
      );
      expect(container.read(verbosityProvider), VerbosityLevel.quiet);
      expect(chat.sent, isEmpty);
      await tester.pump(const Duration(seconds: 5));
    });

    testWidgets('/tts on/off toggles tts through the rail store', (
      tester,
    ) async {
      final sdk = _ClientConfigSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      final tts = FakeTtsNotifier(available: true);
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
            ttsProvider.overrideWith((ref) => tts),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);
      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatInput)),
      );

      await tester.enterText(find.byType(TextField), '/tts on');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);
      expect(tts.enabled, isTrue);
      expect(sdk.patches, [
        {
          'tts': {'enabled': true},
        },
      ]);
      expect(container.read(statusMessageProvider), 'tts: on');
      expect(chat.sent, isEmpty, reason: '/tts must not reach the LLM');

      await tester.enterText(find.byType(TextField), '/tts off');
      await pumpBounded(tester);
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester, frames: 10);
      expect(tts.enabled, isFalse);
      expect(sdk.patches.last, {
        'tts': {'enabled': false},
      });
      expect(container.read(statusMessageProvider), 'tts: off');
      expect(chat.sent, isEmpty);
      await tester.pump(const Duration(seconds: 3));
    });
  });

  // Audit 2026-12-31 (chat-input autocomplete): Enter while the `/` popup is
  // open on a slash line that ALREADY has arguments typed (e.g. '/steer on',
  // '/verbose 2') must submit the typed line — TUI parity — instead of
  // accepting the highlighted command and dropping the arguments. A bare
  // prefix ('/st', no args) keeps the accept-highlighted-item behavior.
  group('ChatInput - slash autocomplete Enter with typed args', () {
    Future<
      ({
        _RecordingSdkClient sdk,
        _RecordingChatNotifier chat,
        ProviderContainer container,
      })
    >
    pumpComposer(WidgetTester tester) async {
      final sdk = _RecordingSdkClient();
      final chat = _RecordingChatNotifier(
        sdkClient: sdk,
        websocket: _StubWebSocket(),
        ttsNotifier: FakeTtsNotifier(),
        sessionId: 'test-session',
      );
      await tester.pumpWidget(
        ProviderScope(
          overrides: [
            chatProvider('test-session').overrideWith((ref) => chat),
            agentProvider.overrideWith(
              (ref) =>
                  AgentNotifier(sdkClient: sdk)..state = const AgentState(),
            ),
            activeAgentProvider.overrideWith((_) => null),
            sdkClientProvider.overrideWith((_) => sdk),
          ],
          child: const MaterialApp(
            home: Scaffold(body: ChatInput(sessionId: 'test-session')),
          ),
        ),
      );
      await pumpBounded(tester);
      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatInput)),
      );
      return (sdk: sdk, chat: chat, container: container);
    }

    Future<void> pressEnter(WidgetTester tester) async {
      await tester.sendKeyDownEvent(LogicalKeyboardKey.enter);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.enter);
      await pumpBounded(tester, frames: 10);
    }

    testWidgets(
      '/steer on + Enter arms steer mode locally, not the highlight',
      (tester) async {
        final h = await pumpComposer(tester);

        await tester.enterText(find.byType(TextField), '/steer on');
        await pumpBounded(tester);
        expect(
          find.byType(SlashAutocomplete),
          findsOneWidget,
          reason: 'popup is open while arguments are already typed',
        );

        // Steer requires an active turn; arm it without pumping a rebuild so
        // the handler reads the active state at dispatch time.
        h.chat.state = const ChatState(isAgentProcessing: true);
        await pressEnter(tester);

        expect(h.chat.steerModeArmed, isTrue);
        expect(h.chat.sent, isEmpty, reason: '/steer must not reach the LLM');
        expect(h.container.read(statusMessageProvider), 'steer mode: on');
        expect(
          tester.widget<TextField>(find.byType(TextField)).controller!.text,
          '',
          reason:
              'Enter submits the typed line instead of the highlighted item',
        );
        // Drain showStatusMessage's 2.5s auto-clear timer.
        await tester.pump(const Duration(seconds: 3));
      },
    );

    testWidgets('/verbose 2 + Enter sets verbosity locally', (tester) async {
      final h = await pumpComposer(tester);

      await tester.enterText(find.byType(TextField), '/verbose 2');
      await pumpBounded(tester);
      expect(find.byType(SlashAutocomplete), findsOneWidget);

      await pressEnter(tester);

      expect(h.container.read(verbosityProvider), VerbosityLevel.verbose);
      expect(h.container.read(statusMessageProvider), 'verbosity: verbose');
      expect(h.chat.sent, isEmpty, reason: '/verbose must not reach the LLM');
      expect(
        tester.widget<TextField>(find.byType(TextField)).controller!.text,
        '',
      );
      // Drain showStatusMessage's 2.5s auto-clear timer.
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('bare /st + Enter still accepts the highlighted command', (
      tester,
    ) async {
      final h = await pumpComposer(tester);

      await tester.enterText(find.byType(TextField), '/st');
      await pumpBounded(tester);
      expect(find.byType(SlashAutocomplete), findsOneWidget);

      await pressEnter(tester);

      // The highlighted first match is '/stop', which runs locally: nothing
      // is sent as chat text and the popup closes.
      expect(h.chat.sent, isEmpty, reason: '/st itself must not be sent');
      expect(
        find.byType(SlashAutocomplete),
        findsNothing,
        reason: 'accepting the highlight dismisses the popup',
      );
      expect(
        tester.widget<TextField>(find.byType(TextField)).controller!.text,
        '',
      );
      expect(h.container.read(statusMessageProvider), contains('stopped'));
      // Drain any status message / snackbar auto-dismiss timers.
      await tester.pump(const Duration(seconds: 5));
    });
  });

  group('ChatInput - focus', () {
    testWidgets('auto-focuses on first build', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      final textField = tester.widget<TextField>(find.byType(TextField));
      expect(textField.focusNode!.hasFocus, isTrue);
    });

    testWidgets('border color changes with focus state', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);

      // The top border should be present (focused or unfocused)
      final container = tester.widget<Container>(find.byType(Container).at(0));
      final decoration = container.decoration as BoxDecoration;
      expect(decoration.border?.top.width, 1);
    });
  });

  group('ChatInput - auto-name rename race (L16)', () {
    /// Pumps ChatInput with a real SessionNotifier seeded with one session
    /// and a gated generate call. Returns the container + sdk for asserts.
    Future<(ProviderContainer, _RaceSdkClient)> pumpRace(
      WidgetTester tester, {
      String? initialDescription,
    }) async {
      final sdk = _RaceSdkClient();
      final ws = _ConnectedRaceWebSocket();
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(sdk),
          websocketProvider.overrideWithValue(ws),
          chatProvider('race-session').overrideWith(
            (ref) => _NoSendChatNotifier(
              sdkClient: sdk,
              websocket: ws,
              ttsNotifier: FakeTtsNotifier(),
              sessionId: 'race-session',
            ),
          ),
        ],
      );
      addTearDown(container.dispose);

      // Seed the session list so the baseline description is readable.
      container.read(sessionProvider.notifier).updateSessions([
        Session(
          id: 'race-session',
          title: 'new session',
          description: initialDescription,
          createdAt: DateTime(2026, 1, 1),
        ),
      ]);

      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: ThemeData.dark(),
            home: const Scaffold(body: ChatInput(sessionId: 'race-session')),
          ),
        ),
      );
      await pumpBounded(tester);
      return (container, sdk);
    }

    testWidgets('rename during generation is not reverted by the result', (
      tester,
    ) async {
      final (container, sdk) = await pumpRace(tester);

      await tester.enterText(find.byType(TextField), 'what is the weather');
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester);
      expect(sdk.generateCalls, ['race-session']);

      // User renames while the summarizer is still in flight.
      await container
          .read(sessionProvider.notifier)
          .renameSession('race-session', 'my renamed session');
      await pumpBounded(tester);

      // Release the auto-name result: it must NOT paint over the rename.
      sdk.generateGate.complete();
      await pumpBounded(tester, frames: 10);

      final sessions = container.read(sessionProvider).sessions;
      final row = sessions.firstWhere((s) => s.id == 'race-session');
      expect(row.description, 'my renamed session');
      expect(row.title, 'my renamed session');
    });

    testWidgets('auto-name still lands when no rename intervened', (
      tester,
    ) async {
      final (container, sdk) = await pumpRace(tester);

      await tester.enterText(find.byType(TextField), 'what is the weather');
      await tester.tap(find.byIcon(Icons.arrow_upward));
      await pumpBounded(tester);
      expect(sdk.generateCalls, ['race-session']);

      sdk.generateGate.complete();
      await pumpBounded(tester, frames: 10);

      final sessions = container.read(sessionProvider).sessions;
      final row = sessions.firstWhere((s) => s.id == 'race-session');
      expect(row.description, 'research: weather question');
      expect(row.title, 'research: weather question');
    });
  });

  // ===== esc stop turn (issue #282) =====
  //
  // Owner ruling 2026-12-25 retired the keybind hint LINE (the 'enter send'
  // ghost text moved INSIDE the entry box), so nothing in the composer
  // advertises the esc binding as text anymore. These tests still pin that
  // the binding actually stops through the SHARED stop path, that the cancel
  // lands in the transcript as a persistent notice, and that Escape keeps its
  // dismiss/blur meaning whenever the composer does not own the press.
  group('ChatInput - esc stop turn (#282)', () {
    const sessionId = 'esc-session';

    ChatMessage seed(String content) => ChatMessage(
      id: 'seed-$content',
      role: 'user',
      content: content,
      timestamp: DateTime(2026, 1, 1),
    );

    /// Pumps the composer AND the transcript in one tree so a single test can
    /// assert the stop call and the notice row. The notifier is REAL (its
    /// stopTurn -> sendSteer path is what is under test); only the SDK and the
    /// socket are stubs.
    Future<
      (ProviderContainer, _StopRecordingSdkClient, GlobalKey<NavigatorState>)
    >
    pumpComposer(WidgetTester tester, {required ChatState state}) async {
      final sdk = _StopRecordingSdkClient();
      final ws = _ConnectedRaceWebSocket();
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWithValue(sdk),
          websocketProvider.overrideWithValue(ws),
          chatProvider(sessionId).overrideWith(
            (ref) => _TestChatNotifier(
              sdkClient: sdk,
              websocket: ws,
              ttsNotifier: FakeTtsNotifier(),
              sessionId: sessionId,
            ),
          ),
        ],
      );
      addTearDown(container.dispose);
      container.read(chatProvider(sessionId).notifier).state = state;

      // Wide surface: the hint line drops its trailing hints when the pane is
      // narrow, and the esc hint is the last one — the width assertion would
      // otherwise test the drop rule instead of the binding.
      tester.view.physicalSize = const Size(1400, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final navKey = GlobalKey<NavigatorState>();
      await tester.pumpWidget(
        UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: ThemeData.dark(),
            navigatorKey: navKey,
            home: const Scaffold(
              body: Column(
                children: [
                  Expanded(child: ChatMessageList(sessionId: sessionId)),
                  ChatInput(sessionId: sessionId),
                ],
              ),
            ),
          ),
        ),
      );
      await pumpBounded(tester);
      return (container, sdk, navKey);
    }

    /// The composer's own focus node (the TextField's).
    FocusNode composerFocus(WidgetTester tester) => tester
        .widget<TextField>(find.byType(TextField, skipOffstage: false))
        .focusNode!;

    List<ChatMessage> noticesIn(ProviderContainer container) => container
        .read(chatProvider(sessionId))
        .messages
        .where((m) => m.role == ChatMessage.noticeRole)
        .toList();

    testWidgets(
      'escape stops the turn through the shared stop path and leaves a '
      'persistent cancel notice',
      (tester) async {
        final (container, sdk, _) = await pumpComposer(
          tester,
          state: ChatState(
            messages: [seed('do the thing')],
            isAgentProcessing: true,
          ),
        );

        // Owner ruling 2026-12-25: the keybind hint LINE is gone ('enter
        // send...' is ghost text inside the entry box now), so nothing
        // advertises the esc binding — the assertion that mattered is the
        // stop path below.
        expect(find.textContaining('esc stop turn'), findsNothing);
        expect(composerFocus(tester).hasFocus, isTrue);

        await tester.sendKeyEvent(LogicalKeyboardKey.escape);
        await pumpBounded(tester);

        // (a) the stop path ran exactly once, with the '/stop' steer payload
        // (the same one the explicit stop delivers).
        expect(sdk.steers, ['/stop']);

        // (b) the cancel is a transcript entry, not a transient status line.
        expect(noticesIn(container).map((m) => m.content), ['turn cancelled']);
        expect(find.text('turn cancelled'), findsOneWidget);
        expect(find.text('stop requested'), findsNothing);
        // The raw protocol string never becomes a user bubble.
        expect(find.text('/stop'), findsNothing);

        // It is chat state, so a rebuild keeps rendering it.
        await tester.pump(const Duration(milliseconds: 200));
        expect(find.text('turn cancelled'), findsOneWidget);
      },
    );

    testWidgets('with a dialog open escape does not stop the turn', (
      tester,
    ) async {
      final (container, sdk, navKey) = await pumpComposer(
        tester,
        state: ChatState(
          messages: [seed('do the thing')],
          isAgentProcessing: true,
        ),
      );

      // The palette and every dialog are modal ROUTES over the chat route.
      unawaited(
        navKey.currentState!.push(
          MaterialPageRoute<void>(
            builder: (_) => const AlertDialog(title: Text('stop work')),
          ),
        ),
      );
      await pumpBounded(tester);

      // Hand focus back to the composer so the press really reaches its key
      // handler: the ROUTE guard is what has to refuse the stop, not the
      // dialog merely owning focus.
      composerFocus(tester).requestFocus();
      await tester.pump();

      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await pumpBounded(tester);

      expect(sdk.steers, isEmpty);
      expect(noticesIn(container), isEmpty);
      expect(find.text('turn cancelled'), findsNothing);
      // The press DID reach the composer's handler (it blurred the composer,
      // Escape's ordinary meaning), so the refusal is the route guard rather
      // than a key that never arrived.
      expect(composerFocus(tester).hasFocus, isFalse);
    });

    testWidgets('idle composer: escape blurs (hint line retired)', (
      tester,
    ) async {
      final (container, sdk, _) = await pumpComposer(
        tester,
        state: ChatState(messages: [seed('do the thing')]),
      );

      // Owner ruling 2026-12-25: the hint line under the chat is gone, so
      // neither esc binding is advertised as text anywhere.
      expect(find.textContaining('esc stop turn'), findsNothing);
      expect(find.textContaining('esc dismiss'), findsNothing);

      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await pumpBounded(tester);

      expect(sdk.steers, isEmpty);
      expect(noticesIn(container), isEmpty);
      // Escape kept its old meaning: the composer is no longer focused.
      expect(composerFocus(tester).hasFocus, isFalse);
    });

    testWidgets('escape closes the find bar instead of stopping the turn', (
      tester,
    ) async {
      final (container, sdk, _) = await pumpComposer(
        tester,
        state: ChatState(
          messages: [seed('do the thing')],
          isAgentProcessing: true,
        ),
      );

      container.read(findBarVisibleProvider(sessionId).notifier).state = true;
      await pumpBounded(tester);

      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await pumpBounded(tester);

      expect(sdk.steers, isEmpty, reason: 'find owns escape while it is open');
      expect(noticesIn(container), isEmpty);
      expect(container.read(findBarVisibleProvider(sessionId)), isFalse);
    });

    test('escapeStopsTurn needs focus, a current route and a live turn', () {
      expect(
        escapeStopsTurn(
          composerFocused: true,
          routeIsCurrent: true,
          turnActive: true,
        ),
        isTrue,
      );
      expect(
        escapeStopsTurn(
          composerFocused: false,
          routeIsCurrent: true,
          turnActive: true,
        ),
        isFalse,
      );
      expect(
        escapeStopsTurn(
          composerFocused: true,
          routeIsCurrent: false,
          turnActive: true,
        ),
        isFalse,
      );
      expect(
        escapeStopsTurn(
          composerFocused: true,
          routeIsCurrent: true,
          turnActive: false,
        ),
        isFalse,
      );
    });
  });

  // D-01 (bughunt 2026-12-27, scope D): an image upload the daemon rejects
  // must say so and drop the pending chip. The upload is fire-and-forget, so
  // the test gives the file IO a real event loop (runAsync) before asserting
  // on the composer state.
  group('ChatInput - failed image upload', () {
    testWidgets('names the cause and drops the pending chip', (tester) async {
      final dir = Directory.systemTemp.createTempSync('meept-upload-');
      addTearDown(() => dir.deleteSync(recursive: true));
      final image = File('${dir.path}/huge.png')
        ..writeAsBytesSync(<int>[137, 80, 78, 71, 13, 10, 26, 10]);

      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          sdkClient: _FailingUploadSdkClient(),
        ),
      );
      await pumpBounded(tester);

      // The detector only reacts to a multi-line paste (3+ lines).
      await tester.enterText(
        find.byType(TextField),
        'look at this\n\n\n${image.path}\n',
      );
      // Let the fire-and-forget upload walk its real file IO: each
      // runAsync window advances the real event loop, and the following
      // pump drains the fake zone's microtasks so the chain takes its next
      // step (exists -> readAsBytes -> upload throws -> catch).
      for (var i = 0; i < 6; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
        await pumpBounded(tester, frames: 2);
      }

      // The failure is said out loud, with the daemon's reason...
      expect(
        find.text('upload of huge.png failed: image too large'),
        findsOneWidget,
      );
      // ...the failed chip stays visible (ERR-05)...
      expect(find.text('[huge.png upload failed]'), findsOneWidget);
      // ...and the pending chip is gone, so nothing looks like it will attach.
      expect(find.text('[huge.png...]'), findsNothing);
    });
  });

  group('ChatInput - UX-4 / UX-11 composer affordances', () {
    testWidgets('icon rail controls are 30px hit targets and keyboard '
        'activatable', (tester) async {
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
        ),
      );
      await pumpBounded(tester);
      final container = ProviderScope.containerOf(
        tester.element(find.byType(ChatInput)),
      );
      final notifier = container.read(chatProvider('test-session').notifier);

      for (final name in [
        'composer-steer',
        'composer-verbose',
        'composer-tts',
      ]) {
        final control = find.byKey(ValueKey(name));
        expect(control, findsOneWidget, reason: 'C2: $name key must exist');
        expect(
          tester.getSize(control),
          const Size(30, 30),
          reason: 'C2: $name hit box is 30x30',
        );
      }

      Focus.of(tester.element(find.byKey(const ValueKey('composer-steer'))))
          .requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await pumpBounded(tester);
      expect(notifier.steerModeArmed, isTrue);
      // Let the 2.5s status-message auto-clear timer expire inside the test.
      await tester.pump(const Duration(seconds: 3));
    });

    testWidgets('mic button is 44px, has button semantics and activates with '
        'Enter', (tester) async {
      final handle = tester.ensureSemantics();
      final fakeStt = _FakeSttNotifier();
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          overrides: [
            sttPrefsProvider.overrideWithValue(const SttPrefs(enabled: true)),
            sttProvider.overrideWith((ref) => fakeStt),
          ],
        ),
      );
      await pumpBounded(tester);

      final mic = find.byKey(const ValueKey('composer-mic'));
      expect(mic, findsOneWidget);
      final size = tester.getSize(mic);
      expect(size.width, greaterThanOrEqualTo(44));
      expect(size.height, greaterThanOrEqualTo(44));
      final micNode = tester.getSemantics(mic);
      expect(micNode.label, contains('start dictation'));
      expect(micNode.flagsCollection.isButton, isTrue);
      expect(micNode.getSemanticsData().hasAction(SemanticsAction.tap), isTrue);
      handle.dispose();

      Focus.of(tester.element(find.byIcon(Icons.mic_none))).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await pumpBounded(tester);
      expect(fakeStt.state, SttState.recording);
      expect(find.byIcon(Icons.mic), findsOneWidget);
    });
  });

  // UX-11 (#524): the attachment-remove affordance has Semantics + keyboard
  // source wiring but no widget test. These pin the real chip after a real
  // upload: button semantics with a remove label, keyboard focus + Enter/Space
  // removal, and pointer-tap removal.
  group('ChatInput - UX-11 attachment remove affordance (#524)', () {
    /// Pumps ChatInput with a succeeding upload stub, pastes a real temp PNG
    /// path so the composer uploads it and renders `[tiny.png]`.
    Future<void> pumpWithAttachment(WidgetTester tester) async {
      final dir = Directory.systemTemp.createTempSync('meept-attach-');
      addTearDown(() => dir.deleteSync(recursive: true));
      final image = File('${dir.path}/tiny.png')
        ..writeAsBytesSync(<int>[137, 80, 78, 71, 13, 10, 26, 10]);

      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          sdkClient: _SucceedingUploadSdkClient(),
        ),
      );
      await pumpBounded(tester);

      // The detector only reacts to a multi-line paste (3+ lines).
      await tester.enterText(
        find.byType(TextField),
        'look at this\n\n\n${image.path}\n',
      );
      // Let the fire-and-forget upload walk its real file IO
      // (exists -> readAsBytes -> upload -> setState).
      for (var i = 0; i < 6; i++) {
        await tester.runAsync(
          () => Future<void>.delayed(const Duration(milliseconds: 20)),
        );
        await pumpBounded(tester, frames: 2);
      }
      expect(find.text('[tiny.png]'), findsOneWidget);
    }

    Finder chipFinder() =>
        find.byKey(const ValueKey('composer-attachment-tiny.png'));

    testWidgets('remove control has button semantics with a remove label', (
      tester,
    ) async {
      final handle = tester.ensureSemantics();
      await pumpWithAttachment(tester);

      final chip = chipFinder();
      expect(chip, findsOneWidget);
      final node = tester.getSemantics(chip);
      expect(node.label, contains('remove tiny.png'));
      expect(node.flagsCollection.isButton, isTrue);
      expect(node.getSemanticsData().hasAction(SemanticsAction.tap), isTrue);
      handle.dispose();
    });

    testWidgets('tapping the attachment chip removes it', (tester) async {
      await pumpWithAttachment(tester);

      await tester.tap(chipFinder());
      await pumpBounded(tester);

      expect(find.text('[tiny.png]'), findsNothing);
      expect(chipFinder(), findsNothing);
    });

    testWidgets('remove control is keyboard-focusable and Enter removes it', (
      tester,
    ) async {
      await pumpWithAttachment(tester);

      // The InkWell's focus node is the nearest Focus ancestor of its label.
      Focus.of(tester.element(find.text('[tiny.png]'))).requestFocus();
      await tester.pump();
      expect(
        Focus.of(tester.element(find.text('[tiny.png]'))).hasFocus,
        isTrue,
        reason: 'the attachment remove control must be keyboard-focusable',
      );

      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await pumpBounded(tester);

      expect(find.text('[tiny.png]'), findsNothing);
      expect(chipFinder(), findsNothing);
    });

    testWidgets('Space on the focused remove control removes the attachment', (
      tester,
    ) async {
      await pumpWithAttachment(tester);

      Focus.of(tester.element(find.text('[tiny.png]'))).requestFocus();
      await tester.pump();

      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await pumpBounded(tester);

      expect(find.text('[tiny.png]'), findsNothing);
      expect(chipFinder(), findsNothing);
    });
  });

  // D-08 (bughunt 2026-12-27, scope D): a failed skill-index load at mount
  // used to latch. A fresh popup open must re-arm it, so a daemon that was
  // briefly down heals on the next slash.
  group('ChatInput - autocomplete index recovery', () {
    testWidgets('a failed skill load re-arms on the next popup open', (
      tester,
    ) async {
      final sdk = _RecoveringSkillsSdkClient();
      await tester.pumpWidget(
        _buildTestApp(
          child: const ChatInput(sessionId: 'test-session'),
          agents: testAgents,
          sdkClient: sdk,
        ),
      );
      await pumpBounded(tester);
      expect(sdk.skillCalls, 1, reason: 'mount attempts the skill index');

      await tester.enterText(find.byType(TextField), '/skill ');
      await pumpBounded(tester);
      expect(
        find.text('skills unavailable'),
        findsOneWidget,
        reason: 'a failed index says so instead of looking empty',
      );

      // Close the popup, let the daemon recover, open it again.
      await tester.enterText(find.byType(TextField), '');
      await pumpBounded(tester);
      sdk.failSkills = false;
      await tester.enterText(find.byType(TextField), '/skill ');
      await pumpBounded(tester);

      expect(sdk.skillCalls, greaterThan(1), reason: 'popup open re-arms');
      expect(find.text('skills unavailable'), findsNothing);
      expect(find.text('alpha-skill'), findsOneWidget);
    });
  });
}
