// GUI e2e gate for issue #285: a disposed provider cancels its dio request.
//
// The status bar's pending-change / pending-claim / branch providers and the
// thread selector's loader all issue dio HTTP. Before #285 none of them held a
// CancelToken, so a request still in flight when the widget tree went away kept
// dio's timeout timers armed. In widget tests that surfaces as the framework's
// own teardown failure ("a timer is still pending even after the widget tree
// was disposed"); in production it is a request that outlives the screen that
// asked for it.
//
// The test mounts one widget that watches exactly those providers plus a real
// [ThreadSelector], pointed at a daemon that accepts and never answers, proves
// the requests are parked in dio's receive wait, unmounts the tree, disposes
// the container, and asserts NOTHING dio armed is still pending.
//
// No drain workaround, on purpose: pre-resolving a provider (as
// gui_session_column_test.dart does for the per-row message counts) would
// remove the in-flight request this test exists to cancel.
//
// DO NOT import from production code beyond the public provider/widget API —
// test/e2e only.
import 'dart:async';
import 'dart:io';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/models/session.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/providers/session_pending_changes.dart';
import 'package:meept_ui/services/sdk_client.dart';
import 'package:meept_ui/widgets/status_bar.dart'
    show memoryReviewPendingProvider, sessionBranchProvider;
import 'package:meept_ui/widgets/thread_selector.dart';

import 'stub_daemon.dart' show useRealHttp;

/// Auth token the parked daemon never looks at. Named rather than inline so
/// the credential-shaped field stays out of an argument list.
const String _stubToken = 'e2e-cancel-stub';

/// One widget that watches every provider in #285's scope.
///
/// A tiny harness instead of the full StatusBar: the bar also pulls the
/// websocket-backed acp permission relay, and a live ws connection in this
/// test would add timers that have nothing to do with the bug. The providers
/// under test are the real ones, with their real dio calls.
class _PendingSurfaces extends ConsumerWidget {
  const _PendingSurfaces();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final sid = ref.watch(activeSessionProvider)?.id ?? '';
    final changes = ref.watch(sessionPendingChangesProvider(sid)).valueOrNull;
    final claims = ref.watch(memoryReviewPendingProvider).valueOrNull;
    final branch = ref.watch(sessionBranchProvider(sid)).valueOrNull;
    return Column(
      children: [
        Text('$changes/$claims/$branch'),
        ThreadSelector(sessionId: sid),
      ],
    );
  }
}

/// Records the timers dio arms, so "nothing is still pending" is an explicit
/// assertion instead of only the framework's implicit end-of-test check.
///
/// dio wraps its connect/receive waits in `Future.timeout`, which arms a
/// [Timer] the moment the request reaches that wait. [floor] filters out the
/// harness's own short timers (frames, debounces) while keeping every dio
/// request timeout, whose durations are 30 s (connect) and 5 min (receive).
class _DioTimerLedger {
  _DioTimerLedger({this.floor = const Duration(seconds: 30)});

  final Duration floor;
  final Map<Timer, Duration> _live = <Timer, Duration>{};
  bool _recording = false;

  /// Timers armed and neither fired nor cancelled.
  List<Timer> get pending => List<Timer>.unmodifiable(_live.keys);

  /// The durations of [pending], in arm order — lets a caller wait for a
  /// specific wait phase (dio's 5 min receive timeout means "the request is
  /// parked waiting for a reply").
  List<Duration> get pendingDurations =>
      List<Duration>.unmodifiable(_live.values);

  /// Run [body] with timer creation recorded.
  Future<T> track<T>(Future<T> Function() body) {
    _recording = true;
    return runZoned(
      body,
      zoneSpecification: ZoneSpecification(
        createTimer: (self, parent, zone, duration, callback) {
          if (!_recording || duration < floor) {
            return parent.createTimer(zone, duration, callback);
          }
          late final _LedgerTimer proxy;
          final inner = parent.createTimer(zone, duration, () {
            _live.remove(proxy);
            callback();
          });
          proxy = _LedgerTimer(inner, () => _live.remove(proxy));
          _live[proxy] = duration;
          return proxy;
        },
      ),
    );
  }
}

/// A [Timer] that reports its cancellation back to the ledger.
class _LedgerTimer implements Timer {
  _LedgerTimer(this._inner, this._onCancel);

  final Timer _inner;
  final void Function() _onCancel;

  @override
  bool get isActive => _inner.isActive;

  @override
  int get tick => _inner.tick;

  @override
  void cancel() {
    _inner.cancel();
    _onCancel();
  }
}

/// A daemon stand-in that accepts the connection and never answers.
///
/// A reply that never arrives is the production shape of the bug: the request
/// sits in dio's receive wait with its timeout timer armed, so only
/// cancellation can clear it. (An unreachable port would fail the connect and
/// clean itself up, hiding the leak.)
class _ParkedDaemon {
  _ParkedDaemon._(this._server);

  final HttpServer _server;

  /// Paths the server has accepted, in arrival order.
  final List<String> paths = <String>[];

  static Future<_ParkedDaemon> start() async {
    final server = await HttpServer.bind(InternetAddress.loopbackIPv4, 0);
    final daemon = _ParkedDaemon._(server);
    server.listen(daemon._park);
    return daemon;
  }

  int get port => _server.port;

  void _park(HttpRequest request) {
    paths.add(request.uri.path);
    // Never writes a response head or body: the client stays parked in its
    // receive wait until it cancels.
  }

  Future<void> dispose() async {
    // force-close drops the parked request sockets; a close that still blocks
    // must not hang the test.
    try {
      await Future.any(<Future<void>>[
        _server.close(force: true),
        Future<void>.delayed(const Duration(seconds: 2)),
      ]);
    } catch (_) {
      // Server already gone — nothing to release.
    }
  }
}

Session _session() => Session(
  id: 'sess-cancel',
  title: 'dispose check',
  createdAt: DateTime(2026, 12, 19),
  // The branch label is gated on a leaf message; set one so the third
  // request (the active-thread lookup) is actually issued.
  leafMessageId: 7,
);

void main() {
  TestWidgetsFlutterBinding.ensureInitialized();
  useRealHttp();

  late _ParkedDaemon daemon;

  setUp(() async {
    daemon = await _ParkedDaemon.start();
  });

  tearDown(() async {
    await daemon.dispose();
  });

  testWidgets(
    'TestProviderDisposeCancelsDio: unmounting the providers leaves no dio '
    'request timer pending',
    (tester) async {
      tester.view.physicalSize = const Size(1440, 900);
      tester.view.devicePixelRatio = 1.0;
      addTearDown(tester.view.reset);

      final ledger = _DioTimerLedger();
      final container = ProviderContainer(
        overrides: [
          activeSessionProvider.overrideWith((ref) => _session()),
          // Real dio over plain http, pointed at the daemon that never
          // answers. No dispose hook on purpose: closing the dio instance at
          // container teardown would cancel every request by itself and prove
          // nothing about the providers.
          sdkClientProvider.overrideWith(
            (ref) => SdkApiClient(
              host: '127.0.0.1',
              port: daemon.port,
              apiKey: _stubToken,
              scheme: 'http',
            ),
          ),
        ],
      );

      await ledger.track(() async {
        // Give the network side real time in small slices: the connect has to
        // complete before dio arms its receive wait, and only runAsync hands
        // the sockets an event-loop turn.
        Future<void> settle() async {
          await tester.runAsync(
            () => Future<void>.delayed(const Duration(milliseconds: 25)),
          );
          await tester.pump();
          await tester.pump();
        }

        await tester.pumpWidget(
          UncontrolledProviderScope(
            container: container,
            child: const MaterialApp(home: Scaffold(body: _PendingSurfaces())),
          ),
        );
        // Frames first; then one small elapse so dio's dispatch timers run.
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 1));

        // Precondition: all four requests are parked in dio's receive wait —
        // i.e. each armed the receive timeout. Without that, the "nothing
        // pending" assertion below would be vacuous.
        const receiveTimeout = Duration(minutes: 5);
        int parked() =>
            ledger.pendingDurations.where((d) => d >= receiveTimeout).length;
        for (var i = 0; i < 40 && parked() < 4; i++) {
          await settle();
        }
        expect(
          parked(),
          4,
          reason:
              'one parked request per surface (claims, pending changes, '
              'branch label, thread list) must be in flight for the dispose '
              'assertion to mean anything; armed timers: '
              '${ledger.pendingDurations}',
        );

        // The disposal under test: the widget tree goes away, then the
        // container that owns the autoDispose entries.
        await tester.pumpWidget(const SizedBox());
        container.dispose();

        // Cancellation travels through dio's own teardown (abort the socket,
        // then complete the wait): real turns for the socket, fake flushes for
        // the timer cancel that follows.
        for (var i = 0; i < 4 && ledger.pending.isNotEmpty; i++) {
          await settle();
        }
      });

      expect(
        ledger.pending,
        isEmpty,
        reason:
            'a disposed provider must cancel its dio request; a surviving '
            'timer here is the #285 leak, and the same evidence makes the '
            'framework fail teardown with "a timer is still pending"',
      );
    },
  );
}
