// Scenario daemon for the settings/voice/metrics/calendar/pairing e2e tier.
//
// The shared StubDaemon (test/e2e/stub_daemon.dart) serves happy-path wire
// shapes only. The surfaces covered by surface_settings_misc_e2e_test.dart
// need the OTHER half of the contract: daemon failures with specific bodies
// (a switched-off calendar service, a broken reviews store, a refused config
// write) plus request counters, so a test can prove a request was attempted
// exactly once and never retried. Those knobs cannot be expressed through the
// shared stub, so this file is a second, deliberately small stub — it serves
// ONLY the routes the surfaces below touch.
//
// Wire shapes copied read-only from the real handlers:
//   GET   /api/v1/config/client  -> {"content": <json5 text>}
//        (handleGetClientConfig; the client raises a shape error unless
//         content is a String)
//   PATCH /api/v1/config/client  -> RFC 7396 merge patch; {"ok": true}
//        (handlePatchClientConfig). Scripted failure answers 500 with a
//        specific {"error": ...} so the settings row error is assertable.
//   GET   /api/v1/metrics/live   -> the snapshot keys MetricsSnapshot parses
//        (timestamp, active_agents, requests_per_sec, queue_depth,
//         total_jobs, running_jobs, pending_jobs)
//   GET   /api/v1/metrics/reviews -> {"window","group_by","rows",
//        "workflow_excluded","breakdown"} (reviews_endpoint.go, contract C5);
//        scripted failure answers 500 {"error": ...}
//   GET   /api/v1/calendar/today -> {"events": [...]} (handleCalendarToday);
//        the switched-off service answers 503
//        {"error": "calendar service not available"} — the exact body
//        internal/comm/http emits when the daemon booted with
//        calendar.enabled = false
//   GET   /ws -> WebSocket upgrade with the hub's welcome frame
//   GET   /api/v1/status -> {"status": "ok"}
//
// Test-only: lives under test/, never imported by lib/.
import 'dart:async';
import 'dart:convert';
import 'dart:io';

/// How GET /api/v1/calendar/today answers.
enum CalendarScenario {
  /// 200 with one all-day and one timed event.
  events,

  /// 503 {"error": "calendar service not available"} — the daemon booted
  /// with calendar.enabled = false (permanent, not a transient busy).
  notConfigured,

  /// 500 {"error": ...} — a real backend failure that must keep the error
  /// banner (as opposed to the not-configured state).
  broken,
}

class ScenarioDaemon {
  HttpServer? _server;
  bool _disposed = false;

  /// Scripted calendar answer.
  CalendarScenario calendar = CalendarScenario.events;

  /// When true, /api/v1/metrics/reviews answers 500 for the two grade
  /// groupings (model, judge) while the model_category breakdown keeps
  /// answering 200 — the isolation the E-8 fix promises.
  bool failGrades = false;

  /// When true, PATCH /api/v1/config/client answers 500.
  bool failClientPatch = false;

  /// The client config document served by GET /api/v1/config/client and
  /// mutated by a successful PATCH (so a re-read proves the write persisted).
  Map<String, dynamic> clientConfig = <String, dynamic>{
    'rendering': <String, dynamic>{
      'markdown': true,
      'word_wrap': true,
      'ui_theme': 'meept',
    },
    'chat': <String, dynamic>{'verbosity': 'normal'},
  };

  /// PATCH bodies received on /api/v1/config/client, in call order.
  final List<Map<String, dynamic>> clientPatches = <Map<String, dynamic>>[];

  /// GET/PATCH /api/v1/config/client requests served.
  int clientConfigRequests = 0;

  /// GET /api/v1/calendar/today requests served. A test asserts this stays
  /// at ONE for the switched-off service: the 503 must not be retried.
  int calendarRequests = 0;

  /// GET /api/v1/metrics/reviews requests served.
  int gradesRequests = 0;

  final Set<WebSocket> _sockets = <WebSocket>{};

  ScenarioDaemon._();

  static Future<ScenarioDaemon> start() async {
    final daemon = ScenarioDaemon._();
    daemon._server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    unawaited(daemon._serve());
    return daemon;
  }

  /// http://127.0.0.1:<ephemeral>
  String get baseUrl {
    final server = _server;
    if (server == null) throw StateError('ScenarioDaemon.start() never called');
    return 'http://${server.address.host}:${server.port}';
  }

  int get port => _server?.port ?? 0;

  Future<void> dispose() async {
    if (_disposed) return;
    _disposed = true;
    for (final socket in List.of(_sockets)) {
      try {
        await socket.close();
      } catch (_) {}
    }
    _sockets.clear();
    await _server?.close(force: true);
    _server = null;
  }

  Future<void> _serve() async {
    final server = _server;
    if (server == null) return;
    try {
      await for (final req in server) {
        if (_disposed) break;
        unawaited(_route(req));
      }
    } catch (_) {
      // Server force-closed during dispose — expected.
    }
  }

  Future<void> _route(HttpRequest req) async {
    final path = req.uri.path;
    try {
      if (path == '/ws' && req.method == 'GET') {
        return await _handleWs(req);
      }
      if (path == '/api/v1/config/client') {
        clientConfigRequests++;
        if (req.method == 'GET') {
          return _writeJson(req, 200, {'content': jsonEncode(clientConfig)});
        }
        if (req.method == 'PATCH') {
          final body = await _readJson(req);
          clientPatches.add(body);
          if (failClientPatch) {
            return _writeJson(req, 500, {
              'error': 'config file is read-only (no write permission)',
            });
          }
          _mergePatch(clientConfig, body);
          return _writeJson(req, 200, {'ok': true});
        }
      }
      if (path == '/api/v1/calendar/today' && req.method == 'GET') {
        calendarRequests++;
        switch (calendar) {
          case CalendarScenario.events:
            return _writeJson(req, 200, {
              'events': [
                {
                  'id': 'evt-1',
                  'summary': 'standup',
                  'start': {'dateTime': '2026-12-29T09:30:00Z'},
                  'end': {'dateTime': '2026-12-29T09:45:00Z'},
                  'location': 'huddle room',
                },
                {
                  'id': 'evt-2',
                  'summary': 'release freeze',
                  'start': {'date': '2026-12-29'},
                  'end': {'date': '2026-12-30'},
                  'description': 'no merges to main',
                },
              ],
            });
          case CalendarScenario.notConfigured:
            // The daemon's own wording for a feature service that was never
            // initialised (calendar.enabled = false).
            return _writeJson(req, 503, {
              'error': 'calendar service not available',
            });
          case CalendarScenario.broken:
            return _writeJson(req, 500, {
              'error': 'calendar backend crashed: ical feed unreadable',
            });
        }
      }
      if (path == '/api/v1/metrics/live' && req.method == 'GET') {
        return _writeJson(req, 200, {
          'timestamp': '2026-12-29T10:00:00Z',
          'active_agents': 2,
          'requests_per_sec': 3.5,
          'queue_depth': 1,
          'total_jobs': 7,
          'running_jobs': 2,
          'pending_jobs': 3,
        });
      }
      if (path == '/api/v1/metrics/reviews' && req.method == 'GET') {
        gradesRequests++;
        final query = req.uri.queryParameters;
        final groupBy = query['group_by'] ?? 'model';
        final window = query['window'] ?? '30d';
        if (groupBy != 'model_category' && failGrades) {
          return _writeJson(req, 500, {
            'error': 'reviews store offline: index missing',
          });
        }
        return _writeJson(req, 200, {
          'window': window,
          'group_by': groupBy,
          'rows': switch (groupBy) {
            'judge' => [
              {
                'group': 'code-reviewer',
                'verdicts': 5,
                'defects': 2,
                'pass_rate': 0.6,
                'label': 'code reviewer',
              },
            ],
            'model_category' => const <Map<String, dynamic>>[],
            _ => [
              {
                'group': 'provider/glm-x',
                'verdicts': 4,
                'defects': 2,
                'pass_rate': 0.5,
                'label': 'GLM X',
              },
              {
                'group': 'local/llama',
                'verdicts': 1,
                'defects': 0,
                'pass_rate': 1.0,
                'label': '',
              },
            ],
          },
          'workflow_excluded': 2,
          'breakdown': groupBy == 'model_category'
              ? [
                  {'model': 'glm-x', 'category': 'correctness', 'count': 3},
                  {'model': 'llama', 'category': 'style', 'count': 1},
                ]
              : const <Map<String, dynamic>>[],
        });
      }
      if (path == '/api/v1/status' && req.method == 'GET') {
        return _writeJson(req, 200, {'status': 'ok'});
      }
      _writeJson(req, 404, {
        'error': 'scenario daemon: unhandled ${req.method} $path',
      });
    } catch (e) {
      try {
        _writeJson(req, 500, {'error': '$e'});
      } catch (_) {}
    }
  }

  /// RFC 7396 merge: maps recurse, null deletes, everything else replaces.
  void _mergePatch(Map<String, dynamic> target, Map<String, dynamic> patch) {
    for (final entry in patch.entries) {
      final value = entry.value;
      if (value == null) {
        target.remove(entry.key);
      } else if (value is Map) {
        final child = target[entry.key];
        final map = child is Map<String, dynamic> ? child : <String, dynamic>{};
        target[entry.key] = map;
        _mergePatch(map, value.map((k, v) => MapEntry('$k', v)));
      } else {
        target[entry.key] = value;
      }
    }
  }

  Future<void> _handleWs(HttpRequest req) async {
    final socket = await WebSocketTransformer.upgrade(req);
    _sockets.add(socket);
    socket.add(
      jsonEncode({
        'type': 'status',
        'data': {'connected': true},
      }),
    );
    socket.listen(
      (data) {
        if (data is! String) return;
        try {
          final decoded = jsonDecode(data);
          if (decoded is Map && decoded['type'] == 'ping') {
            socket.add(jsonEncode({'type': 'pong'}));
          }
        } catch (_) {
          // Non-JSON frame: the hub ignores it too.
        }
      },
      onDone: () => _sockets.remove(socket),
      onError: (_) => _sockets.remove(socket),
      cancelOnError: true,
    );
  }

  void _writeJson(HttpRequest req, int status, Object body) {
    req.response.statusCode = status;
    req.response.headers.contentType = ContentType.json;
    req.response.write(jsonEncode(body));
    req.response.close();
  }

  Future<Map<String, dynamic>> _readJson(HttpRequest req) async {
    final raw = await utf8.decoder.bind(req).join();
    if (raw.isEmpty) return <String, dynamic>{};
    final decoded = jsonDecode(raw);
    if (decoded is Map) return decoded.map((k, v) => MapEntry('$k', v));
    return <String, dynamic>{};
  }
}
