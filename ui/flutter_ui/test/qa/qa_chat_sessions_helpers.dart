// QA/UAT fixtures for the chat transcript + session column.
//
// Loads the reusable mock dataset used by tool/mock_daemon and expands its
// generated sessions exactly like server.mjs does, so widget/unit tests can
// exercise realistic long/short/empty/archived transcripts without touching
// the live mock daemon or the dev web server.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:dio/dio.dart' show CancelToken;
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/models/api_models.dart';
import 'package:meept_ui/core/client_config_parse.dart' show parseClientConfig;
import 'package:meept_ui/providers/providers.dart'
    show sdkClientProvider, websocketProvider, ttsProvider;
import 'package:meept_ui/providers/tts_provider.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/services/websocket_service.dart';
import '../support/hermetic_sdk_client.dart';

/// Decoded + expanded mock dataset.
class QaMockDataset {
  QaMockDataset(this.raw);

  final Map<String, dynamic> raw;

  static QaMockDataset load() {
    final candidates = <File>[
      File('tool/mock_daemon/mock_dataset.json'),
      File('../tool/mock_daemon/mock_dataset.json'),
      File('ui/flutter_ui/tool/mock_daemon/mock_dataset.json'),
    ];
    for (final file in candidates) {
      if (file.existsSync()) {
        final decoded = jsonDecode(file.readAsStringSync());
        return QaMockDataset(Map<String, dynamic>.from(decoded as Map));
      }
    }
    throw StateError(
      'mock_dataset.json not found from ${Directory.current.path}',
    );
  }

  List<Map<String, dynamic>> get projects => (raw['projects'] as List)
      .whereType<Map>()
      .map((e) => Map<String, dynamic>.from(e))
      .toList(growable: false);

  List<Map<String, dynamic>> get rawSessions => (raw['sessions'] as List)
      .whereType<Map>()
      .map((e) => Map<String, dynamic>.from(e))
      .toList(growable: false);

  List<Map<String, dynamic>> get messageTemplates =>
      (raw['message_templates'] as List? ?? const [])
          .whereType<Map>()
          .map((e) => Map<String, dynamic>.from(e))
          .toList(growable: false);

  Map<String, dynamic>? rawSession(String id) {
    for (final s in rawSessions) {
      if (s['id'] == id) return Map<String, dynamic>.from(s);
    }
    return null;
  }

  Session session(String id) => Session.fromJson(rawSession(id)!);

  List<Session> get sessions =>
      rawSessions.map(Session.fromJson).toList(growable: false);

  /// Expanded messages for [sessionId], mirroring tool/mock_daemon/server.mjs:
  /// explicit `messages` arrays are copied; `generate_messages` sessions are
  /// synthesised from the rotating message_templates with timestamps one
  /// minute apart from created_at.
  List<Map<String, dynamic>> messagesFor(String sessionId) {
    final s = rawSession(sessionId);
    if (s == null) return const [];
    final explicit = s['messages'];
    if (explicit is List) {
      return explicit
          .whereType<Map>()
          .map((m) => Map<String, dynamic>.from(m))
          .toList();
    }
    final generate = s['generate_messages'];
    if (generate is num && generate > 0) {
      final total = generate.toInt();
      final templates = messageTemplates;
      final base = DateTime.parse(
        s['created_at'] as String? ?? '2026-12-01T09:00:00Z',
      ).toUtc();
      final list = <Map<String, dynamic>>[];
      for (var i = 0; i < total; i++) {
        final tpl = templates.isNotEmpty
            ? templates[i % templates.length]
            : {
                'role': i.isOdd ? 'assistant' : 'user',
                'content': 'message ${i + 1}',
              };
        list.add({
          'id': i + 1,
          'session_id': sessionId,
          'role': tpl['role'],
          'content':
              '${tpl['content']}\n\n(fixture message ${i + 1} of $total)',
          'timestamp': base.add(Duration(minutes: i)).toIso8601String(),
        });
      }
      return list;
    }
    return const [];
  }

  List<Map<String, dynamic>> pendingChangesFor(String sessionId) {
    final map = raw['pending_changes'];
    if (map is! Map) return const [];
    final rows = map[sessionId];
    if (rows is! List) return const [];
    return rows
        .whereType<Map>()
        .map((e) => Map<String, dynamic>.from(e))
        .toList(growable: false);
  }
}

/// In-memory daemon client backed by [QaMockDataset].
///
/// Covers every endpoint the chat pane, session column, new-session modal and
/// detail dialogs touch, and applies the same in-memory mutations a real
/// daemon would (rename/archive/delete/create, submit/steer).
class QaSdkClient extends HermeticSdkClient {
  QaSdkClient(this.dataset) : super(host: 'localhost', port: 8081) {
    sessionRows = dataset.rawSessions
        .map((s) => Map<String, dynamic>.from(s))
        .toList();
  }

  final QaMockDataset dataset;
  late List<Map<String, dynamic>> sessionRows;

  final List<String> submitted = [];
  final List<String> steers = [];
  final List<String> followUps = [];
  final List<String> renamed = [];
  final List<String> archiveCalls = [];
  final List<String> deleted = [];
  final List<Map<String, dynamic>> created = [];
  final List<String> originCalls = [];
  final List<Map<String, dynamic>> clientConfigWrites = [];

  /// Patches applied through setClientConfig, overlaid on the dataset config
  /// so a write -> re-read round-trip behaves like the real daemon (the
  /// client-config store re-reads after every PATCH).
  final Map<String, dynamic> _configOverlay = {};

  bool failMessages = false;
  Completer<void>? messagesGate;
  int createCounter = 0;

  @override
  Future<List<Map<String, dynamic>>> listSessions({
    int? limit,
    List<String>? origin,
  }) async {
    originCalls.add(origin?.join(',') ?? '');
    // Mirror the daemon: an explicit origin allow-list narrows the list
    // server-side (the GUI's default 'all' view fetches everything; explicit
    // modes like 'human' rely on this narrowing).
    final rows = origin == null || origin.isEmpty
        ? sessionRows
        : sessionRows
              .where((s) => origin.contains(s['origin'] as String? ?? ''))
              .toList();
    return rows
        .map((s) => Map<String, dynamic>.from(s))
        .toList(growable: false);
  }

  @override
  Future<Map<String, dynamic>> getSession(String id) async {
    final row = sessionRows.firstWhere(
      (s) => s['id'] == id,
      orElse: () => dataset.rawSession(id) ?? <String, dynamic>{'id': id},
    );
    return Map<String, dynamic>.from(row);
  }

  @override
  Future<List<Map<String, dynamic>>> listProjects() async =>
      dataset.projects.map((p) => Map<String, dynamic>.from(p)).toList();

  @override
  Future<String> getClientConfig() async {
    final config = dataset.raw['config'];
    final base = (config is Map && config['client_json5'] is String)
        ? parseClientConfig(config['client_json5'] as String)
        : <String, dynamic>{};
    _mergeOverlay(base, _configOverlay);
    return jsonEncode(base);
  }

  static void _mergeOverlay(
    Map<String, dynamic> target,
    Map<dynamic, dynamic> patch,
  ) {
    patch.forEach((key, value) {
      final k = key.toString();
      final existing = target[k];
      if (value is Map && existing is Map) {
        _mergeOverlay(existing.cast<String, dynamic>(), value);
      } else {
        target[k] = value;
      }
    });
  }

  @override
  Future<Map<String, dynamic>> setClientConfig(
    Map<String, dynamic> patch,
  ) async {
    clientConfigWrites.add(Map<String, dynamic>.from(patch));
    _mergeOverlay(_configOverlay, Map<String, dynamic>.from(patch));
    return <String, dynamic>{'status': 'ok'};
  }

  @override
  Future<List<Map<String, dynamic>>> listCustomCommands() async => const [];

  @override
  Future<List<Map<String, dynamic>>> getSkillsRaw({String? category}) async =>
      const [];

  @override
  Future<List<Map<String, dynamic>>> listAgents() async => const [];

  @override
  Future<Map<String, dynamic>> readdirProject({String? prefix}) async => {
    'recents': const ['/Volumes/tmp/qa-project-2'],
    'matches': const [],
    'git_roots': const [],
  };

  @override
  Future<({List<Map<String, dynamic>> messages, int total})> getMessagesPage(
    String id, {
    int offset = 0,
    int limit = 200,
    bool includeToolCalls = false,
  }) async {
    final gate = messagesGate;
    if (gate != null && !gate.isCompleted) {
      await gate.future;
    }
    if (failMessages) {
      throw Exception('qa: history endpoint unavailable');
    }
    final all = dataset.messagesFor(id);
    final start = offset.clamp(0, all.length);
    final end = (start + limit).clamp(start, all.length);
    return (
      messages: all
          .sublist(start, end)
          .map((m) => Map<String, dynamic>.from(m))
          .toList(growable: false),
      total: all.length,
    );
  }

  @override
  Future<ChatSubmitAck> submitTurn({
    required String message,
    String? conversationId,
    String? agentId,
    List<Map<String, dynamic>>? parts,
  }) async {
    submitted.add(message);
    return ChatSubmitAck(
      turnId: 'qa-turn-${submitted.length}',
      conversationId: conversationId ?? '',
      sessionId: conversationId ?? '',
      accepted: true,
      note: 'accepted; result arrives via turn.terminal',
    );
  }

  @override
  Future<Map<String, dynamic>> sendSteerMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    steers.add(message);
    return <String, dynamic>{'status': 'accepted'};
  }

  @override
  Future<Map<String, dynamic>> sendFollowUpMessage({
    required String message,
    required String conversationId,
    String? source,
  }) async {
    followUps.add(message);
    return <String, dynamic>{'status': 'accepted'};
  }

  @override
  Future<Map<String, dynamic>> createSession({
    required String title,
    String? agentId,
    String? cwd,
    String? projectId,
  }) async {
    createCounter++;
    final id = 'qa-created-$createCounter';
    String? path;
    if (projectId != null) {
      for (final p in dataset.projects) {
        if (p['id'] == projectId) {
          path = p['local_path'] as String?;
          break;
        }
      }
    }
    final now = DateTime.now().toUtc().toIso8601String();
    final row = <String, dynamic>{
      'id': id,
      'name': title,
      'description': '',
      'conversation_id': 'conv-$id',
      'created_at': now,
      'last_activity': now,
      'archived': false,
      'origin': 'gui',
      'agents': const <String>[],
      'leaf_message_id': null,
      'message_count': 0,
      if (projectId != null) 'project_id': projectId,
      if (path != null) 'project_path': path,
      if (cwd != null) 'project_path': cwd,
    };
    created.add(Map<String, dynamic>.from(row));
    sessionRows.insert(0, row);
    return Map<String, dynamic>.from(row);
  }

  @override
  Future<void> deleteSession(String id) async {
    deleted.add(id);
    sessionRows.removeWhere((s) => s['id'] == id);
  }

  @override
  Future<void> archiveSession(
    String sessionId, {
    required bool archived,
  }) async {
    archiveCalls.add('$sessionId:$archived');
    for (final row in sessionRows) {
      if (row['id'] == sessionId) {
        row['archived'] = archived;
      }
    }
  }

  @override
  Future<Map<String, dynamic>> updateSessionDescription(
    String sessionId,
    String description,
  ) async {
    renamed.add('$sessionId:$description');
    for (final row in sessionRows) {
      if (row['id'] == sessionId) {
        row['description'] = description;
      }
    }
    return <String, dynamic>{'id': sessionId, 'description': description};
  }

  @override
  Future<Map<String, dynamic>> getDispatchTrace(String sessionId) async => {
    'entries': const [],
    'count': 0,
  };

  @override
  Future<List<Map<String, dynamic>>> listPendingChanges(
    String sessionId, {
    CancelToken? cancelToken,
  }) async => dataset.pendingChangesFor(sessionId);

  @override
  Future<List<Map<String, dynamic>>> listTasks({
    String? sessionId,
    bool includeLineage = false,
  }) async => const [];

  @override
  Future<Map<String, dynamic>> getDefaultModel() async => {
    'model': 'qa-model-1',
    'provider': 'openai-compatible',
  };

  @override
  Future<Map<String, dynamic>> browseDirectories({String? path}) async => {
    'path': path ?? '/Volumes/tmp',
    'parent': '/Volumes',
    'entries': const [
      {'name': 'qa-project-1', 'path': '/Volumes/tmp/qa-project-1'},
      {'name': 'qa-project-2', 'path': '/Volumes/tmp/qa-project-2'},
    ],
  };
}

/// Connected in-memory WebSocket service for QA tests. Keeps ChatNotifier
/// off the network while still letting it send submits/steers and letting
/// tests close the "connected" gate the way a real daemon would.
class QaWebSocketService extends WebSocketService {
  QaWebSocketService() : super(host: 'localhost', port: 8081);

  final _messageController = StreamController<Map<String, dynamic>>.broadcast();
  final Map<String, StreamController<Map<String, dynamic>>> _chat = {};
  final Map<String, StreamController<Map<String, dynamic>>> _progress = {};
  final Map<String, StreamController<Map<String, dynamic>>> _terminal = {};
  final _plans = StreamController<Map<String, dynamic>>.broadcast();

  bool connected = true;

  StreamController<Map<String, dynamic>> _controllerFor(
    Map<String, StreamController<Map<String, dynamic>>> map,
    String id,
  ) => map.putIfAbsent(
    id,
    () => StreamController<Map<String, dynamic>>.broadcast(),
  );

  void emitChat(String sessionId, Map<String, dynamic> frame) =>
      _controllerFor(_chat, sessionId).add(frame);

  void emitProgress(String sessionId, Map<String, dynamic> frame) =>
      _controllerFor(_progress, sessionId).add(frame);

  void emitTerminal(String sessionId, Map<String, dynamic> frame) =>
      _controllerFor(_terminal, sessionId).add(frame);

  @override
  Stream<Map<String, dynamic>> get messageStream => _messageController.stream;

  @override
  bool get isConnected => connected;

  @override
  Future<void> connect({String? path}) async {}

  @override
  void disconnect() {
    connected = false;
  }

  @override
  void send(Map<String, dynamic> message) {}

  @override
  Stream<Map<String, dynamic>> subscribeToChat(String sessionId) =>
      _controllerFor(_chat, sessionId).stream;

  @override
  Stream<Map<String, dynamic>> subscribeToAgentProgress(String sessionId) =>
      _controllerFor(_progress, sessionId).stream;

  @override
  Stream<Map<String, dynamic>> subscribeToTurnTerminal(String sessionId) =>
      _controllerFor(_terminal, sessionId).stream;

  @override
  Stream<Map<String, dynamic>> subscribeToPlans() => _plans.stream;

  @override
  void unsubscribeFromChat(String sessionId) {}

  @override
  void unsubscribeFromAgentProgress(String sessionId) {}

  @override
  void unsubscribeFromTurnTerminal(String sessionId) {}

  Future<void> close() async {
    for (final c in _chat.values) {
      await c.close();
    }
    for (final c in _progress.values) {
      await c.close();
    }
    for (final c in _terminal.values) {
      await c.close();
    }
    await _plans.close();
    await _messageController.close();
    super.dispose();
  }
}

/// TTS notifier with a controllable enabled flag (the real one needs a
/// platform channel). Used by the composer tts-chip UAT.
class QaTtsNotifier extends TtsNotifier {
  bool _enabled = false;

  @override
  bool get enabled => _enabled;

  @override
  bool get isAvailable => true;

  @override
  bool get isSpeaking => false;

  @override
  Future<void> toggleTts() async {
    _enabled = !_enabled;
  }

  @override
  Future<void> setEnabled(bool value) async {
    _enabled = value;
  }

  @override
  Future<void> speak(String text) async {}

  @override
  Future<void> stop() async {}
}

/// Pumps a handful of fake-clock frames (bounded, so indefinite spinners and
/// the composer's blink animation never hang pumpAndSettle).
Future<void> pumpQaFrames(WidgetTester tester, {int frames = 6}) async {
  for (var i = 0; i < frames; i++) {
    await tester.pump(const Duration(milliseconds: 50));
  }
}

/// Standard overrides wiring the mock dataset client + connected socket.
List<Override> qaOverrides({
  required QaSdkClient client,
  required QaWebSocketService websocket,
  QaTtsNotifier? tts,
}) => [
  sdkClientProvider.overrideWithValue(client),
  websocketProvider.overrideWithValue(websocket),
  if (tts != null) ttsProvider.overrideWith((ref) => tts),
];
