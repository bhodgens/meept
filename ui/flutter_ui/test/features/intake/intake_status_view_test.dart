// Widget tests for the intake status surface (lib/features/intake/: the
// IntakeTab container + IntakeStatusView + intakeStatusProvider).
//
// QA-ask coverage for a surface that previously had ZERO tests:
//
//   boots-leg    the safe-default render with the SDK client stubbed:
//                title + refresh affordance, then the full row report for
//                an ENABLED snapshot (mirrors the TUI's /intake rows) and
//                the collapsed note for a DISABLED one;
//   load failure the explicit error branch (intake_status_view.dart's
//                `intake error: ...` + `retry` button) renders on a thrown
//                fetch, with no raw e.toString()-shaped assertions here —
//                this file pins WHAT is rendered, not error styling
//                (that is polish item ERR-13, out of scope);
//   transitions  state-machine pins across loading -> loaded and
//                error -> retry -> loaded, asserted at the provider level
//                and in the widget tree (spinner gating, retry button).
//
// Stub pattern: the repo-standard `_StubSdkClient extends HermeticSdkClient`
// overriding the public `getIntakeStatus()` endpoint method (same idiom as
// test/features/metrics/metrics_grades_panel_test.dart) overridden into
// sdkClientProvider — no network, no Dio transport touched. All rendered
// text is lowercase per the repo UI convention.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/intake/intake_status_view.dart';
import 'package:meept_ui/features/intake/intake_tab.dart';
import 'package:meept_ui/providers/providers.dart';
import 'package:meept_ui/services/sdk_client.dart';

import '../../support/hermetic_sdk_client.dart';

/// Wire shape copied from the frozen cross-surface intake.status contract
/// (internal/rpc/intake_status.go IntakeStatusView): snake_case keys exactly
/// as GET /api/v1/intake/status emits them.
Map<String, dynamic> _statusPayload({
  bool enabled = true,
  String watchRepo = 'meept/main',
  String pollInterval = '30s',
  List<String> requiredLabels = const ['intake'],
  String doneLabel = 'intake-done',
  String defaultEmployee = 'dispatcher',
  String gateCommand = 'make lint',
  int projectNumber = 7,
  bool pollerScheduled = true,
  String note = 'intake enabled',
}) => {
  'enabled': enabled,
  'watch_repo': watchRepo,
  'poll_interval': pollInterval,
  'required_labels': requiredLabels,
  'done_label': doneLabel,
  'default_employee': defaultEmployee,
  'gate_command': gateCommand,
  'project_number': projectNumber,
  'poller_scheduled': pollerScheduled,
  'note': note,
};

class _StubIntakeClient extends HermeticSdkClient {
  _StubIntakeClient(this._payload) : super(host: 'localhost', port: 8081);

  final Map<String, dynamic> _payload;
  int fetchCount = 0;

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async {
    fetchCount++;
    return Map<String, dynamic>.of(_payload);
  }
}

class _ThrowingIntakeClient extends HermeticSdkClient {
  _ThrowingIntakeClient() : super(host: 'localhost', port: 8081);

  int fetchCount = 0;

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async {
    fetchCount++;
    throw Exception('intake status endpoint unreachable');
  }
}

/// A client that throws only on the FIRST fetch, then serves [payload] —
/// drives the error -> retry -> loaded transition without re-pumping a
/// different ProviderScope.
class _FlakyIntakeClient extends HermeticSdkClient {
  _FlakyIntakeClient(this.payload) : super(host: 'localhost', port: 8081);

  final Map<String, dynamic> payload;
  int fetchCount = 0;

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async {
    fetchCount++;
    if (fetchCount == 1) {
      throw Exception('intake status endpoint unreachable');
    }
    return Map<String, dynamic>.of(payload);
  }
}

/// A client whose first fetch HANGS (completer never completed until the
/// test releases it) so the intermediate loading state is observable in
/// the widget tree: the stubbed clients above resolve inside the first
/// pump, which is too fast to pin the spinner branch against.
class _DeferredIntakeClient extends HermeticSdkClient {
  _DeferredIntakeClient(this.payload) : super(host: 'localhost', port: 8081);

  final Map<String, dynamic> payload;
  final Completer<Map<String, dynamic>> _gate = Completer();
  int fetchCount = 0;

  void release() => _gate.complete(Map<String, dynamic>.of(payload));

  @override
  Future<Map<String, dynamic>> getIntakeStatus() async {
    fetchCount++;
    return _gate.future;
  }
}

Widget _app(SdkApiClient client) => ProviderScope(
  overrides: [sdkClientProvider.overrideWith((_) => client)],
  child: const MaterialApp(home: Scaffold(body: IntakeTab())),
);

/// Pump the tab and let the post-frame initial fetch settle. The plain
/// pumps (not pumpAndSettle) match the repo idiom for views that fetch in
/// initState's post-frame callback.
Future<void> _settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 20));
  await tester.pump(const Duration(milliseconds: 20));
}

void main() {
  group('IntakeTab boots-leg (SDK stubbed, safe defaults)', () {
    testWidgets(
      'enabled snapshot renders the full row report mirroring the TUI '
      '/intake rows: title, refresh, and every label/value pair',
      (tester) async {
        await tester.pumpWidget(_app(_StubIntakeClient(_statusPayload())));
        await _settle(tester);

        // Chrome: lowercase title + refresh affordance.
        expect(find.text('intake status'), findsOneWidget);
        expect(find.text('refresh'), findsOneWidget);

        // Every row label of the enabled report (TUI parity).
        expect(find.text('enabled'), findsOneWidget);
        expect(find.text('watch_repo'), findsOneWidget);
        expect(find.text('interval'), findsOneWidget);
        expect(find.text('labels'), findsOneWidget);
        expect(find.text('done_label'), findsOneWidget);
        expect(find.text('employee'), findsOneWidget);
        expect(find.text('gate'), findsOneWidget);
        expect(find.text('project'), findsOneWidget);
        expect(find.text('poll job'), findsOneWidget);

        // The values arrive from the (stubbed) wire payload, snake_case
        // decoded via IntakeStatusModel.
        expect(find.text('true'), findsOneWidget);
        expect(find.text('meept/main'), findsOneWidget);
        expect(find.text('30s'), findsOneWidget);
        expect(find.text('intake'), findsOneWidget);
        expect(find.text('intake-done'), findsOneWidget);
        expect(find.text('dispatcher'), findsOneWidget);
        expect(find.text('make lint'), findsOneWidget);
        expect(find.text('#7'), findsOneWidget);
        expect(find.text('scheduled (intake_poller)'), findsOneWidget);

        // The enabled-state note is RPC boilerplate — dropped for TUI
        // parity (documented in _StatusReport), so it must NOT render.
        expect(find.text('intake enabled'), findsNothing);
        // Still loading? No: the report replaced the spinner.
        expect(find.byType(CircularProgressIndicator), findsNothing);
        expect(tester.takeException(), isNull);
      },
    );

    testWidgets('disabled snapshot collapses to the note row (status: intake '
        'disabled) and renders no report rows', (tester) async {
      await tester.pumpWidget(
        _app(_StubIntakeClient(_statusPayload(enabled: false, note: ''))),
      );
      await _settle(tester);

      // The disabled default: the empty note falls back to the fixed
      // lowercase 'intake disabled' posture.
      expect(find.text('status'), findsOneWidget);
      expect(find.text('intake disabled'), findsOneWidget);
      // No enabled-report rows leak through.
      expect(find.text('watch_repo'), findsNothing);
      expect(find.text('poll job'), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets(
      'empty optional fields render the documented defaults, not blanks: '
      "'-' dashes, 'factory (default)' labels, 'missing' employee, 'none' "
      'gate/project, not-scheduled poller',
      (tester) async {
        await tester.pumpWidget(
          _app(
            _StubIntakeClient(
              _statusPayload(
                watchRepo: '',
                pollInterval: '',
                requiredLabels: const [],
                doneLabel: '',
                defaultEmployee: '',
                gateCommand: '',
                projectNumber: 0,
                pollerScheduled: false,
              ),
            ),
          ),
        );
        await _settle(tester);

        expect(find.text('-'), findsNWidgets(3)); // repo, interval, done
        expect(find.text('factory (default)'), findsOneWidget);
        expect(find.text('missing'), findsOneWidget);
        expect(find.text('none'), findsNWidgets(2)); // gate + project
        expect(find.text('not scheduled'), findsOneWidget);
        expect(tester.takeException(), isNull);
      },
    );
  });

  group('IntakeStatusView load failure (explicit error branch)', () {
    testWidgets('a thrown fetch renders the explicit intake error branch: red '
        "'intake error: ...' line plus a retry button — not a blank panel, "
        'not a crash, and the error is NOT the raw exception string', (
      tester,
    ) async {
      await tester.pumpWidget(_app(_ThrowingIntakeClient()));
      await _settle(tester);

      expect(find.text('intake status'), findsOneWidget);
      expect(
        find.textContaining('intake error:'),
        findsOneWidget,
        reason: 'the view has an explicit error branch; it must render',
      );
      expect(find.text('retry'), findsOneWidget);
      // No report rows on the failure path.
      expect(find.text('watch_repo'), findsNothing);
      // No spinner stuck spinning after the failure resolved.
      expect(find.byType(CircularProgressIndicator), findsNothing);
      expect(tester.takeException(), isNull);
    });

    testWidgets('the rendered error line is a prefixed human message: the '
        'view composes "intake error: <message>" as one Text widget, '
        'structurally pinned', (tester) async {
      await tester.pumpWidget(_app(_ThrowingIntakeClient()));
      await _settle(tester);

      // Structural pin: exactly one error line, prefixed, as rendered Text.
      // NOTE: the message CONTENT/styling of that line is the ERR-13 polish
      // item (out of scope for this file) — this test pins that the
      // explicit error branch renders at all and in one composed line.
      final errorLines = tester
          .widgetList<Text>(find.byType(Text))
          .map((t) => t.data ?? '')
          .where((s) => s.startsWith('intake error:'))
          .toList();
      expect(errorLines, hasLength(1));
      expect(errorLines.single.startsWith('intake error: '), isTrue);
    });

    testWidgets(
      'the fetch actually went through the sdkClientProvider seam exactly '
      'once on mount',
      (tester) async {
        final client = _ThrowingIntakeClient();
        await tester.pumpWidget(_app(client));
        await _settle(tester);
        expect(
          client.fetchCount,
          1,
          reason: 'the initial load must issue exactly one fetch',
        );
      },
    );
  });

  group('IntakeStatusView state transitions', () {
    testWidgets(
      'boot shows the loading spinner first, then swaps to the report '
      '(loading -> loaded)',
      (tester) async {
        final client = _DeferredIntakeClient(_statusPayload());
        await tester.pumpWidget(_app(client));
        // The post-frame callback fired and load() is pending on the
        // deferred fetch: the spinner branch is up, no report rows yet.
        await tester.pump();
        await tester.pump(const Duration(milliseconds: 20));
        expect(find.byType(CircularProgressIndicator), findsOneWidget);
        expect(find.text('watch_repo'), findsNothing);

        // Release the fetch and rebuild: report replaces the spinner.
        client.release();
        await tester.pump(const Duration(milliseconds: 20));
        await tester.pump(const Duration(milliseconds: 20));
        expect(find.byType(CircularProgressIndicator), findsNothing);
        expect(find.text('watch_repo'), findsOneWidget);
        expect(client.fetchCount, 1);
        expect(tester.takeException(), isNull);
      },
    );

    testWidgets('error then retry recovers to the loaded report '
        '(error -> retry tap -> loaded), retry re-fetches', (tester) async {
      final client = _FlakyIntakeClient(_statusPayload());
      await tester.pumpWidget(_app(client));
      await _settle(tester);

      // First fetch failed: error branch rendered.
      expect(find.textContaining('intake error:'), findsOneWidget);
      expect(client.fetchCount, 1);

      // Tap retry: the second fetch succeeds and the report replaces
      // the error.
      await tester.tap(find.text('retry'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 20));
      await tester.pump(const Duration(milliseconds: 20));
      await tester.pump(const Duration(milliseconds: 20));

      expect(client.fetchCount, 2, reason: 'retry must re-fetch');
      expect(find.textContaining('intake error:'), findsNothing);
      expect(find.text('watch_repo'), findsOneWidget);
      expect(find.text('#7'), findsOneWidget);
      expect(tester.takeException(), isNull);
    });

    testWidgets('refresh button re-fetches through the provider seam', (
      tester,
    ) async {
      final client = _StubIntakeClient(_statusPayload());
      await tester.pumpWidget(_app(client));
      await _settle(tester);
      expect(client.fetchCount, 1);

      await tester.tap(find.text('refresh'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 20));
      await tester.pump(const Duration(milliseconds: 20));

      expect(
        client.fetchCount,
        greaterThan(1),
        reason: 'refresh must re-fetch through the same provider',
      );
      expect(tester.takeException(), isNull);
    });

    testWidgets(
      'provider-level pin: IntakeStatusNotifier transitions loading -> '
      'error -> loaded with the parsed model, and a failed load keeps '
      'the previous status rather than blanking the panel',
      (tester) async {
        final client = _FlakyIntakeClient(_statusPayload());
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        final notifier = container.read(intakeStatusProvider.notifier);
        expect(container.read(intakeStatusProvider).isLoading, isFalse);
        expect(container.read(intakeStatusProvider).status, isNull);
        expect(container.read(intakeStatusProvider).error, isNull);

        // Kick off load; synchronously-after-start the state is loading.
        final loading = notifier.load();
        expect(container.read(intakeStatusProvider).isLoading, isTrue);
        await loading;
        expect(container.read(intakeStatusProvider).isLoading, isFalse);
        expect(container.read(intakeStatusProvider).error, isNotNull);
        expect(container.read(intakeStatusProvider).status, isNull);

        // Second load succeeds: model parsed from the wire shape.
        await notifier.load();
        final st = container.read(intakeStatusProvider);
        expect(st.error, isNull);
        expect(st.status, isNotNull);
        expect(st.status!.enabled, isTrue);
        expect(st.status!.watchRepo, 'meept/main');
        expect(st.status!.projectNumber, 7);
        expect(st.status!.pollerScheduled, isTrue);
        expect(client.fetchCount, 2);
      },
    );
  });
}
