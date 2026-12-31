// The endpoint-failure state machine for the tools availability controller
// (lib/features/tools/tools_availability.dart).
//
// Three behaviours are load-bearing, and each is a bug that shipped:
//
//   * endpoint ABSENT (404/405) — an older daemon — falls back to the local
//     probes (legacy path, unchanged).
//   * endpoint FAILED (5xx / transport) keeps the LAST KNOWN states and records
//     why. It used to reset every row to `ready` with no reason.
//   * endpoint failed on the FIRST load — nothing was ever known — shows
//     `unknown` with the reason. It used to show `ready`, which is a guess.
//
// RED-proof: turn any `_endpointFailed` branch back into the old
// `state = const ToolsAvailabilityState()` and the matching test fails by name.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart' show kToolEntries;
import 'package:meept_ui/features/tools/tools_availability.dart';
import 'package:meept_ui/providers/providers.dart' show sdkClientProvider;
import 'package:meept_ui/services/sdk_client.dart'
    show MainConfigFile, SdkApiException, ToolCapability;

import '../../support/hermetic_sdk_client.dart' show HermeticSdkClient;

/// A scripted SDK client: the capabilities call answers whatever the current
/// script says, and the local-probe calls answer fixed values.
class _ScriptedSdk extends HermeticSdkClient {
  // Every other SDK method is the shared hermetic default, so no fake here can
  // silently fall through to the network (see
  // test/services/sdk_fake_surface_test.dart for the drift guard).
  _ScriptedSdk();

  List<ToolCapability>? capabilities;
  Object? capabilitiesError;
  String configContent = '{}';
  int capabilitiesCalls = 0;

  @override
  Future<List<ToolCapability>> getCapabilities() async {
    capabilitiesCalls++;
    final err = capabilitiesError;
    if (err != null) throw err;
    return capabilities ?? const <ToolCapability>[];
  }

  @override
  Future<MainConfigFile> getMainConfig() async => MainConfigFile(
    path: '/tmp/meept.json5',
    content: configContent,
    writable: true,
  );

  Object? calendarError;

  @override
  Future<Map<String, dynamic>> getCalendarTodayRaw() async {
    final err = calendarError;
    if (err != null) throw err;
    return <String, dynamic>{'events': <dynamic>[]};
  }
}

ToolCapability _row(String id, String state, {String reason = ''}) =>
    ToolCapability(id: id, state: state, reason: reason);

Future<ToolsAvailabilityController> _controller(
  ProviderContainer container,
) async {
  return container.read(toolsAvailabilityProvider.notifier);
}

void main() {
  late ProviderContainer container;
  late _ScriptedSdk sdk;

  setUp(() {
    sdk = _ScriptedSdk();
    container = ProviderContainer(
      overrides: [sdkClientProvider.overrideWith((_) => sdk)],
    );
  });

  tearDown(() => container.dispose());

  test('a 500 keeps the last known states and records the failure', () async {
    sdk.capabilities = <ToolCapability>[
      _row('memory', 'ready', reason: 'memory service available'),
      _row('users', 'off', reason: 'multiuser.enabled = false'),
      _row('voice', 'unknown', reason: 'unknown: no capability probe'),
    ];
    final controller = await _controller(container);
    await controller.probe();
    expect(controller.state.forTool('memory'), ToolAvailability.ready);
    expect(controller.state.forTool('users'), ToolAvailability.off);
    expect(controller.state.forTool('voice'), ToolAvailability.unknown);

    // The endpoint starts failing.
    sdk.capabilitiesError = SdkApiException(
      message: 'internal server error',
      statusCode: 500,
    );
    await controller.probe();

    final state = controller.state;
    expect(
      state.forTool('memory'),
      ToolAvailability.ready,
      reason: 'last known states survive an endpoint failure',
    );
    expect(state.forTool('users'), ToolAvailability.off);
    expect(state.forTool('voice'), ToolAvailability.unknown);
    expect(
      state.forTool('calendar'),
      ToolAvailability.unknown,
      reason:
          'a tool the last good snapshot never mentioned is unknown, not ready',
    );
    expect(state.source, AvailabilitySource.endpointFailed);
    expect(state.failure, isNotNull);
    expect(state.failure, contains('HTTP 500'));
    expect(state.probing, isFalse);
    expect(
      state.count(ToolAvailability.ready),
      1,
      reason:
          'exactly the row that was ready stays ready; nothing else is conjured',
    );
  });

  test(
    'a local-probe failure note is bounded, never raw exception text (C-18)',
    () async {
      sdk.configContent = '{"kanban":{"enabled":false}}';
      sdk.capabilitiesError = SdkApiException(
        message: 'not found',
        statusCode: 404,
      );
      sdk.calendarError = StateError(
        'calendar transport broke ${'x' * 200}\n'
        'second line that must not leak',
      );
      final controller = await _controller(container);
      await controller.probe();

      final note = controller.state.noteFor('calendar')!;
      expect(note, contains('unknown: calendar probe failed ('));
      expect(note, contains('Bad state: calendar transport broke'));
      expect(note.contains('\n'), isFalse);
      expect(note.contains('second line'), isFalse);
      // R2-04: the WHOLE composed line (prefix included) is bounded.
      expect(note.length, lessThanOrEqualTo(140));
    },
  );

  test(
    'a transport failure on the first load shows unknown, never ready',
    () async {
      sdk.capabilitiesError = SdkApiException(
        message: 'connection refused',
        statusCode: 0,
      );
      final controller = await _controller(container);
      await controller.probe();

      final state = controller.state;
      for (final entry in state.observed.entries) {
        expect(
          entry.value,
          ToolAvailability.unknown,
          reason: 'nothing was ever known, so ${entry.key} must be unknown',
        );
      }
      expect(state.observed, hasLength(kToolEntries.length));
      expect(state.count(ToolAvailability.ready), 0);
      expect(state.count(ToolAvailability.unknown), kToolEntries.length);
      expect(state.source, AvailabilitySource.endpointFailed);
      expect(state.failure, contains('capabilities endpoint failed'));
      expect(
        state.noteFor('memory'),
        contains('capabilities endpoint failed'),
        reason: 'the row carries the reason, so the surface renders it',
      );
    },
  );

  test('a non-api exception is a failure too, not an old daemon', () async {
    sdk.capabilitiesError = StateError('malformed body');
    final controller = await _controller(container);
    await controller.probe();

    expect(controller.state.source, AvailabilitySource.endpointFailed);
    expect(controller.state.count(ToolAvailability.ready), 0);
    expect(
      controller.state.count(ToolAvailability.unknown),
      kToolEntries.length,
    );
    expect(controller.state.failure, contains('unreachable'));
  });

  test('a 404 still falls back to the local probes', () async {
    sdk.capabilitiesError = SdkApiException(
      message: 'not found',
      statusCode: 404,
    );
    sdk.configContent = '{multiuser:{enabled:true},kanban:{enabled:false}}';
    final controller = await _controller(container);
    await controller.probe();

    final state = controller.state;
    expect(state.source, AvailabilitySource.localFallback);
    expect(state.forTool('users'), ToolAvailability.ready);
    expect(
      state.forTool('kanban'),
      ToolAvailability.needsConfig,
      reason: 'kanban.enabled = false is a real local signal',
    );
    expect(
      state.forTool('calendar'),
      ToolAvailability.ready,
      reason: 'the calendar probe answered, so the row is a real ready',
    );
    expect(
      state.forTool('memory'),
      ToolAvailability.unknown,
      reason: 'no local signal for memory: unknown, not ready by construction',
    );
    expect(state.failure, isNull);
  });

  test('a recovered endpoint clears the stale marker', () async {
    sdk.capabilitiesError = SdkApiException(
      message: 'bad gateway',
      statusCode: 502,
    );
    final controller = await _controller(container);
    await controller.probe();
    expect(controller.state.failure, isNotNull);

    sdk
      ..capabilitiesError = null
      ..capabilities = <ToolCapability>[
        _row('memory', 'ready', reason: 'memory service available'),
      ];
    await controller.probe();

    expect(controller.state.source, AvailabilitySource.daemonCapabilities);
    expect(controller.state.failure, isNull);
    expect(controller.state.forTool('memory'), ToolAvailability.ready);
    expect(sdk.capabilitiesCalls, 2);
  });
}
