// Regressions for chat transcript loading/scroll consistency across session
// switches, refreshes and pagination:
//  - a history refresh is non-destructive (never blanks the transcript)
//  - messages that arrive while the fetch is in flight survive the snapshot
//  - a superseded load's failure cannot clobber the newer state
//  - paged history is never trimmed by a message cap
//  - a reload/clear during an older-page fetch cannot resurrect history
//  - a reconnect refreshes the transcript (first connect does not)
//  - switching to a previously-scrolled session mounts at the remembered
//    offset on the FIRST frame (no opacity-hidden/blank frame)
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/chat/chat_message_list.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/models/ws_events.dart';
import 'package:meept_ui/providers/chat_provider.dart';
import 'package:meept_ui/providers/tts_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../mocks/mock_websocket_service.dart';

/// Gate on a single page request; complete with true to throw.
class _Gate {
  final completer = Completer<bool>();
}

/// One server transcript row for the scripted client.
Map<String, dynamic> _scriptedMessage(
  int i, {
  String? role,
  String? content,
  String? id,
}) => {
  'id': id ?? '$i',
  'role': role ?? (i.isEven ? 'user' : 'assistant'),
  'content': content ?? 'msg $i',
  'timestamp': DateTime.utc(
    2024,
    1,
    1,
  ).add(Duration(minutes: i)).toIso8601String(),
};

/// SDK stub serving `total` generated messages in pages, with optional
/// per-request gates. The page snapshot is taken BEFORE the gate awaits so a
/// test can simulate frames racing the snapshot. When [serverMessages] is
/// set it is served verbatim instead of the generated transcript.
class _ScriptedSdkClient extends SdkApiClient {
  _ScriptedSdkClient() : super(host: 'localhost', port: 8081);

  int total = 0;
  final List<_Gate> gates = [];
  int pageRequests = 0;

  /// Explicit server transcript (ids/roles/contents under test control).
  List<Map<String, dynamic>>? serverMessages;

  int _submitCounter = 0;

  @override
  Future<ChatSubmitAck> submitTurn({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async {
    _submitCounter++;
    return ChatSubmitAck(
      turnId: 'turn-$_submitCounter',
      conversationId: conversationId ?? 's1',
      sessionId: conversationId ?? 's1',
      accepted: true,
    );
  }

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => <String, dynamic>{'ok': true};

  @override
  Future<Map<String, dynamic>> sendFollowUpMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async => <String, dynamic>{'ok': true};

  List<Map<String, dynamic>> _page(int offset, int limit) {
    final explicit = serverMessages;
    if (explicit != null) {
      if (offset >= explicit.length) return const [];
      final end = offset + limit > explicit.length
          ? explicit.length
          : offset + limit;
      return explicit.sublist(offset, end);
    }
    return [
      for (var i = offset; i < offset + limit && i < total; i++)
        _scriptedMessage(i),
    ];
  }

  @override
  Future<List<Map<String, dynamic>>> getMessages(
    String id, {
    int offset = 0,
    int limit = 1000,
  }) async => _page(offset, limit);

  @override
  Future<String> getClientConfig() async => '';

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async {
    pageRequests++;
    final snapshotTotal = serverMessages?.length ?? total;
    final snapshotPage = _page(offset, limit);
    final gate = gates.isEmpty ? null : gates.removeAt(0);
    if (gate != null) {
      final fail = await gate.completer.future;
      if (fail) throw Exception('boom');
    }
    return (messages: snapshotPage, total: snapshotTotal);
  }
}

/// WebSocket stub whose connection stream the test drives.
class _ScriptedWebSocket extends MockWebSocketService {
  final _connection = StreamController<bool>.broadcast();
  final _plans = StreamController<Map<String, dynamic>>.broadcast();

  @override
  Stream<bool> get connectionStream => _connection.stream;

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
  Stream<Map<String, dynamic>> subscribeToPlans() => _plans.stream;

  void emitConnection(bool connected) => _connection.add(connected);

  void emitPlan(Map<String, dynamic> frame) => _plans.add(frame);

  Future<void> close() async {
    await _connection.close();
    await _plans.close();
  }
}

class _NoopTts extends StateNotifier<TtsState> implements TtsNotifier {
  _NoopTts() : super(TtsState.idle);
  @override
  Future<bool> initialize() async => true;
  @override
  Future<void> speak(String text) async {}
  @override
  Future<void> stop() async {}
  @override
  Future<void> setVolume(double volume) async {}
  @override
  Future<void> setSpeed(double speed) async {}
  @override
  Future<void> setPitch(double pitch) async {}
  @override
  Future<void> setVoice(String voiceName) async {}
  @override
  Future<List<Map<String, dynamic>>> getVoices() async => [];
  @override
  Future<void> setEnabled(bool value) async {}
  @override
  Future<void> setBehaviorSettings({
    required bool interrupt,
    required bool queue,
    int? maxQueueSize,
  }) async {}
  @override
  Future<void> toggleTts() async {}
  @override
  bool get enabled => false;
  @override
  bool get isAvailable => false;
  @override
  bool get isSpeaking => false;
  double get volume => 1.0;
}

/// ChatNotifier with a no-op loadMessages so widget tests drive state.
class _StaticChatNotifier extends ChatNotifier {
  _StaticChatNotifier({
    required super.sdkClient,
    required super.websocket,
    required super.ttsNotifier,
    required super.sessionId,
  });

  @override
  Future<void> loadMessages() async {}
}

Future<void> _settle() => Future<void>.delayed(Duration.zero);

/// Let several chained async steps (requests, gates, stream listeners) run.
Future<void> _flush() async {
  for (var i = 0; i < 6; i++) {
    await Future<void>.delayed(Duration.zero);
  }
}

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();

  group('chat history load consistency', () {
    test(
      'refresh keeps the rendered transcript visible while loading',
      () async {
        final client = _ScriptedSdkClient()..total = 5;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _settle();
        expect(notifier.state.messages, hasLength(5));

        final gate = _Gate();
        client.gates.add(gate);
        final refresh = notifier.loadMessages();
        expect(notifier.state.isLoading, isTrue);
        expect(
          notifier.state.messages,
          hasLength(5),
          reason: 'a refresh must not blank the transcript already on screen',
        );
        gate.completer.complete(false);
        await refresh;
        expect(notifier.state.isLoading, isFalse);
        expect(notifier.state.messages, hasLength(5));
      },
    );

    test('messages arriving while the history fetch is in flight are carried '
        'onto the fetched snapshot', () async {
      final client = _ScriptedSdkClient()..total = 3;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _settle();
      expect(notifier.state.messages, hasLength(3));

      final gate = _Gate();
      client.gates.add(gate);
      final refresh = notifier.loadMessages();
      // A WS frame lands after the page snapshot was taken.
      notifier.addStreamMessage({
        'id': '100',
        'role': 'assistant',
        'content': 'late reply',
        'session_id': 's1',
        'timestamp': DateTime.utc(2024, 1, 2).toIso8601String(),
      });
      expect(notifier.state.messages, hasLength(4));

      gate.completer.complete(false);
      await refresh;
      final ids = notifier.state.messages.map((m) => m.id).toList();
      expect(
        ids,
        containsAll(<String>['0', '1', '2', '100']),
        reason:
            'the snapshot replace must not drop a message that arrived '
            'while the fetch was in flight',
      );
      expect(ids.last, '100');
      expect(ids, hasLength(4));
    });

    test('a superseded load failure cannot clobber the newer state', () async {
      final client = _ScriptedSdkClient()..total = 3;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _settle();
      expect(notifier.state.messages, hasLength(3));

      final gateA = _Gate();
      final gateB = _Gate();
      client.gates.addAll([gateA, gateB]);
      final loadA = notifier.loadMessages();
      final loadB = notifier.loadMessages();

      gateB.completer.complete(false);
      await loadB;
      expect(notifier.state.error, isNull);
      expect(notifier.state.messages, hasLength(3));

      gateA.completer.complete(true);
      await loadA;
      expect(
        notifier.state.error,
        isNull,
        reason: 'the stale failure must not surface as an error',
      );
      expect(notifier.state.messages, hasLength(3));
      expect(notifier.state.isLoading, isFalse);
    });

    test(
      'pagination past the old 500-message cap keeps every loaded page',
      () async {
        final client = _ScriptedSdkClient()..total = 650;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _settle();
        expect(notifier.state.messages, hasLength(200));
        expect(notifier.state.messages.first.id, '450');

        expect(await notifier.loadOlderMessages(), isTrue);
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(650));
        expect(notifier.state.messages.first.id, '0');
        expect(notifier.hasMoreHistory, isFalse);
      },
    );

    test('clear during an in-flight older-page fetch drops the page', () async {
      final client = _ScriptedSdkClient()..total = 450;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _settle();
      expect(notifier.state.messages, hasLength(200));

      final gate = _Gate();
      client.gates.add(gate);
      final older = notifier.loadOlderMessages();
      notifier.clearMessages();
      expect(notifier.state.messages, isEmpty);

      gate.completer.complete(false);
      expect(await older, isFalse);
      expect(
        notifier.state.messages,
        isEmpty,
        reason: 'the wiped transcript must not be resurrected by a stale page',
      );
    });

    test(
      'reconnect refreshes the transcript; the first connect does not',
      () async {
        final client = _ScriptedSdkClient()..total = 3;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _settle();
        expect(notifier.state.messages, hasLength(3));
        final requestsAfterStartup = client.pageRequests;

        // First connect: startup load already owns the history.
        ws.emitConnection(false);
        await _settle();
        ws.emitConnection(true);
        await _settle();
        expect(client.pageRequests, requestsAfterStartup);

        // Disconnect, a message persists server-side, reconnect → refresh.
        ws.emitConnection(false);
        await _settle();
        client.total = 4;
        ws.emitConnection(true);
        await _settle();
        await _settle();
        expect(client.pageRequests, greaterThan(requestsAfterStartup));
        expect(notifier.state.messages, hasLength(4));
      },
    );

    test('refresh preserves older paged history and keeps the pagination '
        'offset anchored at the paged boundary', () async {
      final client = _ScriptedSdkClient()..total = 650;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _flush();
      expect(notifier.state.messages, hasLength(200));
      expect(notifier.state.messages.first.id, '450');

      expect(await notifier.loadOlderMessages(), isTrue);
      expect(notifier.state.messages, hasLength(400));
      expect(notifier.state.messages.first.id, '250');

      await notifier.loadMessages();
      expect(
        notifier.state.messages,
        hasLength(400),
        reason:
            'refresh must keep the older page (ids 250..449) that the '
            'newest-200 snapshot does not carry',
      );
      expect(notifier.state.messages.first.id, '250');
      expect(notifier.state.messages.last.id, '649');
      expect(notifier.hasMoreHistory, isTrue);

      // The offset is still anchored at 250: the next older page is 50..249.
      expect(await notifier.loadOlderMessages(), isTrue);
      expect(notifier.state.messages, hasLength(600));
      expect(notifier.state.messages.first.id, '50');
    });

    test(
      'refresh preserves the whole transcript after paginating to the start',
      () async {
        final client = _ScriptedSdkClient()..total = 650;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(650));
        expect(notifier.state.messages.first.id, '0');
        expect(notifier.hasMoreHistory, isFalse);

        await notifier.loadMessages();
        expect(
          notifier.state.messages,
          hasLength(650),
          reason:
              'reaching offset 0 must not turn the refresh into a newest-200 '
              'window replace that drops the paged history',
        );
        expect(notifier.state.messages.first.id, '0');
        expect(notifier.state.messages.last.id, '649');
        expect(notifier.hasMoreHistory, isFalse);
        expect(await notifier.loadOlderMessages(), isFalse);
      },
    );

    test(
      'refresh preserves paged history when the server transcript grew',
      () async {
        final client = _ScriptedSdkClient()..total = 650;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(400));
        expect(notifier.state.messages.first.id, '250');

        // 10 new messages persisted server-side; the newest window shifts up.
        client.total = 660;
        await notifier.loadMessages();
        expect(notifier.state.messages, hasLength(410));
        expect(notifier.state.messages.first.id, '250');
        expect(notifier.state.messages.last.id, '659');
        expect(notifier.hasMoreHistory, isTrue);

        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(610));
        expect(notifier.state.messages.first.id, '50');
      },
    );

    test('client-only transcript entries survive a refresh', () async {
      final client = _ScriptedSdkClient()..total = 3;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _flush();
      expect(notifier.state.messages, hasLength(3));

      // Optimistic local user bubble + turn-terminal reply.
      await notifier.submitTurn(sessionId: 's1', text: 'optimistic local');
      notifier.debugHandleTurnTerminal(
        const TurnTerminalEvent(
          turnId: 'turn-1',
          conversationId: 's1',
          sessionId: 's1',
          status: TurnTerminalEvent.statusCompleted,
          reply: 'terminal reply',
          durationMs: 5,
        ),
      );
      // Notice (stopTurn) — stop steer itself adds no user bubble.
      expect(await notifier.stopTurn(notice: 'turn cancelled'), isTrue);
      // Client system frame.
      notifier.addStreamMessage({
        'type': 'system',
        'content': 'system note',
        'session_id': 's1',
      });
      // Error bubble from a task.error progress frame.
      notifier.debugHandleProgressFrame({
        'source_topic': 'task.error',
        'step_id': 'st1',
        'error': 'boom',
        'session_id': 's1',
      });
      // Plan notification bubble via the plan subscription.
      ws.emitPlan({
        'source_topic': 'plan.submitting',
        'plan_id': 'p1',
        'session_id': 's1',
        'title': 'the plan',
      });
      await _settle();

      List<String> idsWithPrefix(String prefix) => notifier.state.messages
          .map((m) => m.id)
          .where((id) => id.startsWith(prefix))
          .toList();
      expect(idsWithPrefix('notice_'), hasLength(1));
      expect(idsWithPrefix('system_'), hasLength(1));
      expect(idsWithPrefix('error_'), hasLength(1));
      expect(idsWithPrefix('plan_'), hasLength(1));
      expect(idsWithPrefix('turn_'), hasLength(1));
      expect(
        notifier.state.messages.where(
          (m) => m.role == 'user' && m.content == 'optimistic local',
        ),
        hasLength(1),
      );

      await notifier.loadMessages();
      final ids = notifier.state.messages.map((m) => m.id).toList();
      expect(ids, containsAll(<String>['0', '1', '2']));
      expect(idsWithPrefix('notice_'), hasLength(1));
      expect(idsWithPrefix('system_'), hasLength(1));
      expect(idsWithPrefix('error_'), hasLength(1));
      expect(idsWithPrefix('plan_'), hasLength(1));
      expect(idsWithPrefix('turn_'), hasLength(1));
      expect(
        notifier.state.messages.where(
          (m) => m.role == 'user' && m.content == 'optimistic local',
        ),
        hasLength(1),
        reason: 'the optimistic user bubble must survive the snapshot replace',
      );
      expect(
        notifier.state.messages.where((m) => m.content == 'terminal reply'),
        hasLength(1),
      );
      expect(
        notifier.state.messages,
        hasLength(9),
        reason: '3 server rows + 6 client-only entries',
      );
    });

    test(
      'a failed initial history load is retried when the connection comes up',
      () async {
        final client = _ScriptedSdkClient()..total = 3;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final gate = _Gate();
        client.gates.add(gate);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        gate.completer.complete(true);
        await _flush();
        expect(notifier.state.messages, isEmpty);
        expect(notifier.state.error, isNotNull);
        expect(client.pageRequests, 1);

        // First connect after the failed startup retries the load.
        ws.emitConnection(false);
        await _settle();
        ws.emitConnection(true);
        await _flush();
        expect(client.pageRequests, greaterThan(1));
        expect(notifier.state.messages, hasLength(3));
        expect(notifier.state.error, isNull);
      },
    );

    test('a reconnect does not undo a local /clear; an explicit load restores '
        'refresh', () async {
      final client = _ScriptedSdkClient()..total = 3;
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _flush();
      expect(notifier.state.messages, hasLength(3));

      // Consume the first connect for a healthy startup.
      ws.emitConnection(false);
      await _settle();
      ws.emitConnection(true);
      await _settle();
      final requestsBeforeClear = client.pageRequests;

      notifier.clearMessages();
      expect(notifier.state.messages, isEmpty);

      // Reconnect after /clear must not re-fetch the transcript.
      ws.emitConnection(false);
      await _settle();
      ws.emitConnection(true);
      await _flush();
      expect(client.pageRequests, requestsBeforeClear);
      expect(
        notifier.state.messages,
        isEmpty,
        reason: 'a reconnect refresh must not resurrect a cleared transcript',
      );

      // An explicit load lifts the suppression and reloads.
      await notifier.loadMessages();
      expect(notifier.state.messages, hasLength(3));
      final requestsAfterExplicit = client.pageRequests;

      // Reconnect refreshes work again after the explicit load.
      ws.emitConnection(false);
      await _settle();
      client.total = 4;
      ws.emitConnection(true);
      await _flush();
      expect(client.pageRequests, greaterThan(requestsAfterExplicit));
      expect(notifier.state.messages, hasLength(4));
    });

    test(
      'clear during an in-flight history load resets the load gate and drops '
      'the stale result',
      () async {
        final client = _ScriptedSdkClient()..total = 450;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(notifier.state.messages, hasLength(200));
        expect(notifier.hasMoreHistory, isTrue);

        final gate = _Gate();
        client.gates.add(gate);
        final refresh = notifier.loadMessages();
        expect(notifier.debugHistoryLoadInFlight, isTrue);
        notifier.clearMessages();
        expect(notifier.state.messages, isEmpty);
        expect(
          notifier.debugHistoryLoadInFlight,
          isFalse,
          reason:
              'clear must release the in-flight load gate when it bumps the '
              'generation (the superseded load finally skips clearing it)',
        );

        gate.completer.complete(false);
        await refresh;
        await _flush();
        expect(
          notifier.state.messages,
          isEmpty,
          reason: 'the superseded load must not resurrect the wiped transcript',
        );
        expect(notifier.debugHistoryLoadInFlight, isFalse);

        // The notifier is not locked out: an explicit load and pagination work.
        await notifier.loadMessages();
        expect(notifier.state.messages, hasLength(200));
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(400));
      },
    );

    test(
      'a user bubble sent during a refresh is not duplicated when the snapshot '
      'already has the server-persisted copy',
      () async {
        final client = _ScriptedSdkClient()
          ..serverMessages = [_scriptedMessage(0), _scriptedMessage(1)];
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(notifier.state.messages, hasLength(2));

        // The snapshot the refresh will return already carries the persisted
        // copy of the user message (server row id 9, not a local id).
        client.serverMessages = [
          _scriptedMessage(0),
          _scriptedMessage(1),
          {
            'id': '9',
            'role': 'user',
            'content': 'fresh question',
            'timestamp': DateTime.utc(2026, 1, 1).toIso8601String(),
          },
        ];

        final gate = _Gate();
        client.gates.add(gate);
        final refresh = notifier.loadMessages();
        // The user sends while the snapshot fetch is in flight.
        await notifier.submitTurn(sessionId: 's1', text: 'fresh question');
        expect(
          notifier.state.messages.where((m) => m.content == 'fresh question'),
          hasLength(1),
        );

        gate.completer.complete(false);
        await refresh;
        final copies = notifier.state.messages
            .where((m) => m.content == 'fresh question')
            .toList();
        expect(
          copies,
          hasLength(1),
          reason:
              'the optimistic bubble and the persisted snapshot copy are the '
              'same message and must render once',
        );
        expect(copies.single.id, '9');
        expect(notifier.state.messages, hasLength(3));
      },
    );

    test(
      'an in-place update to a pre-existing message during a refresh is kept '
      'rather than skipped by beforeIds',
      () async {
        final client = _ScriptedSdkClient()
          ..serverMessages = [
            _scriptedMessage(0),
            _scriptedMessage(1),
            _scriptedMessage(2),
          ];
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(notifier.state.messages[1].content, 'msg 1');

        final gate = _Gate();
        client.gates.add(gate);
        final refresh = notifier.loadMessages();
        // A stream frame updates message id '1' in place while the snapshot
        // (still carrying the old content) is in flight.
        notifier.addStreamMessage({
          'id': '1',
          'role': 'assistant',
          'content': 'updated 1',
          'session_id': 's1',
          'timestamp': DateTime.utc(2026, 1, 2).toIso8601String(),
        });
        expect(notifier.state.messages[1].content, 'updated 1');

        gate.completer.complete(false);
        await refresh;
        final updated = notifier.state.messages
            .where((m) => m.id == '1')
            .toList();
        expect(updated, hasLength(1));
        expect(
          updated.single.content,
          'updated 1',
          reason:
              'the fresher in-flight update must win over the stale snapshot '
              'copy',
        );
        expect(notifier.state.messages, hasLength(3));
      },
    );

    test(
      'refresh keeps paged history and an in-place update to an older message',
      () async {
        final client = _ScriptedSdkClient()..total = 450;
        final ws = _ScriptedWebSocket();
        addTearDown(ws.close);
        final notifier = ChatNotifier(
          sdkClient: client,
          websocket: ws,
          ttsNotifier: _NoopTts(),
          sessionId: 's1',
        );
        await _flush();
        expect(notifier.state.messages, hasLength(200));
        expect(await notifier.loadOlderMessages(), isTrue);
        expect(notifier.state.messages, hasLength(400));
        expect(notifier.state.messages.first.id, '50');

        final gate = _Gate();
        client.gates.add(gate);
        final refresh = notifier.loadMessages();
        notifier.addStreamMessage({
          'id': '60',
          'role': 'assistant',
          'content': 'updated 60',
          'session_id': 's1',
          'timestamp': DateTime.utc(2026, 1, 2).toIso8601String(),
        });

        gate.completer.complete(false);
        await refresh;
        expect(notifier.state.messages, hasLength(400));
        expect(notifier.state.messages.first.id, '50');
        final updated = notifier.state.messages
            .where((m) => m.id == '60')
            .toList();
        expect(updated, hasLength(1));
        expect(updated.single.content, 'updated 60');
        expect(notifier.hasMoreHistory, isTrue);
      },
    );
  });

  group('session switch scroll restoration', () {
    testWidgets(
      'switching to a previously-scrolled session mounts at the remembered '
      'offset on the first frame with no hidden/blank frame',
      (tester) async {
        List<ChatMessage> many(String prefix, int count) => List.generate(
          count,
          (i) => ChatMessage(
            id: '$prefix$i',
            role: i.isEven ? 'user' : 'assistant',
            content: '$prefix message line $i\n' * 6,
            timestamp: DateTime.utc(2024, 1, 1).add(Duration(minutes: i)),
          ),
        );

        final container = ProviderContainer(
          overrides: [
            chatProvider('session-a').overrideWith(
              (ref) => _StaticChatNotifier(
                sdkClient: _ScriptedSdkClient(),
                websocket: _ScriptedWebSocket(),
                ttsNotifier: _NoopTts(),
                sessionId: 'session-a',
              ),
            ),
            chatProvider('session-b').overrideWith(
              (ref) => _StaticChatNotifier(
                sdkClient: _ScriptedSdkClient(),
                websocket: _ScriptedWebSocket(),
                ttsNotifier: _NoopTts(),
                sessionId: 'session-b',
              ),
            ),
          ],
        );
        addTearDown(container.dispose);
        container.read(chatProvider('session-a').notifier).state = ChatState(
          messages: many('a', 40),
        );
        container.read(chatProvider('session-b').notifier).state = ChatState(
          messages: many('b', 8),
        );

        Widget tree(String sessionId) => UncontrolledProviderScope(
          container: container,
          child: MaterialApp(
            theme: ThemeData.dark(),
            home: Scaffold(
              body: SizedBox(
                width: 600,
                height: 500,
                child: ChatMessageList(sessionId: sessionId),
              ),
            ),
          ),
        );

        await tester.pumpWidget(tree('session-a'));
        await tester.pump();
        final listA = tester.widget<ListView>(find.byType(ListView));
        listA.controller!.jumpTo(600);
        await tester.pump();

        await tester.pumpWidget(tree('session-b'));
        await tester.pump();
        final listB = tester.widget<ListView>(find.byType(ListView));
        expect(listB.key, const ValueKey('chat-list-session-b'));
        expect(listB.controller!.offset, 0.0);

        // ONE frame after switching back: the transcript is already visible
        // and already at the remembered offset (no Opacity hide, no post-frame
        // jump).
        await tester.pumpWidget(tree('session-a'));
        expect(find.byType(ListView), findsOneWidget);
        expect(
          find.ancestor(
            of: find.byType(ListView),
            matching: find.byType(Opacity),
          ),
          findsNothing,
        );
        final listAgain = tester.widget<ListView>(find.byType(ListView));
        expect(listAgain.key, const ValueKey('chat-list-session-a'));
        expect(listAgain.controller!.offset, closeTo(600, 2));
      },
    );
  });

  group('chat display filter (tool iterations)', () {
    test('tool_iteration rows are hidden from chat bubbles; user + final '
        'assistant message rows render in order', () async {
      final client = _ScriptedSdkClient()
        ..serverMessages = [
          _scriptedMessage(1, role: 'user', content: 'clean the tmp dir')
            ..['entry_type'] = 'message',
          _scriptedMessage(2, role: 'assistant', content: 'first check')
            ..['entry_type'] = 'tool_iteration',
          _scriptedMessage(3, role: 'assistant', content: 'second check')
            ..['entry_type'] = 'tool_iteration',
          _scriptedMessage(
            4,
            role: 'assistant',
            content: 'done, cleaned /tmp/x',
          )..['entry_type'] = 'message',
          _scriptedMessage(5, role: 'system', content: 'system notice')
            ..['entry_type'] = 'message',
          _scriptedMessage(6, role: 'assistant', content: '{"summary":"s"}')
            ..['entry_type'] = 'compaction',
        ];
      final ws = _ScriptedWebSocket();
      addTearDown(ws.close);
      final notifier = ChatNotifier(
        sdkClient: client,
        websocket: ws,
        ttsNotifier: _NoopTts(),
        sessionId: 's1',
      );
      await _flush();

      expect(
        notifier.state.messages,
        hasLength(2),
        reason: 'chat bubbles show only user + final assistant message rows',
      );
      expect(notifier.state.messages[0].role, 'user');
      expect(notifier.state.messages[0].content, 'clean the tmp dir');
      expect(notifier.state.messages[1].role, 'assistant');
      expect(notifier.state.messages[1].content, 'done, cleaned /tmp/x');
    });
  });
}
