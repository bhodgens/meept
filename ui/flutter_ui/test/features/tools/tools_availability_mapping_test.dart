// Unit pins for the daemon-capabilities → tool-row mapping
// (lib/features/tools/tools_availability.dart).
//
// The row UI must be TOTAL over the four wire states and must never guess: an
// unobserved wire state or an unknown id leaves the row `unknown` (the honest
// "nobody checked"), never `ready`. RED-proof: map the `off` case to `ready`
// (or drop a case) in toolAvailabilityForCapabilityState and these tests fail
// by name.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/tools_dropdown.dart' show kToolEntries;
import 'package:meept_ui/features/tools/tools_availability.dart';
import 'package:meept_ui/services/sdk_client.dart' show ToolCapability;

ToolCapability _row(String id, String state, {String reason = ''}) =>
    ToolCapability(id: id, state: state, reason: reason);

void main() {
  group('wire state → row state mapping', () {
    test('is total over the four served states', () {
      expect(
        toolAvailabilityForCapabilityState('ready'),
        ToolAvailability.ready,
      );
      expect(
        toolAvailabilityForCapabilityState('needs_config'),
        ToolAvailability.needsConfig,
      );
      expect(toolAvailabilityForCapabilityState('off'), ToolAvailability.off);
      expect(
        toolAvailabilityForCapabilityState('unknown'),
        ToolAvailability.unknown,
      );
    });

    test('maps every distinct state to a distinct row state', () {
      final mapped = <ToolAvailability?>{
        toolAvailabilityForCapabilityState('ready'),
        toolAvailabilityForCapabilityState('needs_config'),
        toolAvailabilityForCapabilityState('off'),
        toolAvailabilityForCapabilityState('unknown'),
      };
      expect(
        mapped,
        hasLength(4),
        reason:
            'the four wire states must stay distinguishable; a shared value '
            'means one state is rendered as another',
      );
    });

    test('an unknown state is never guessed', () {
      expect(toolAvailabilityForCapabilityState('degraded'), isNull);
      expect(toolAvailabilityForCapabilityState(''), isNull);
    });
  });

  group('capabilities → availability state', () {
    test('carries each served state onto its row, with the reason', () {
      final state = availabilityFromCapabilities(<ToolCapability>[
        _row(
          'calendar',
          'needs_config',
          reason: 'calendar service not available',
        ),
        _row('users', 'off', reason: 'multiuser.enabled = false'),
        _row('kanban', 'needs_config', reason: 'kanban sidecar not reachable'),
        _row('memory', 'ready', reason: 'memory service available'),
        _row('voice', 'unknown', reason: 'unknown: no capability probe'),
      ]);

      expect(state.forTool('calendar'), ToolAvailability.needsConfig);
      expect(state.forTool('users'), ToolAvailability.off);
      expect(state.forTool('kanban'), ToolAvailability.needsConfig);
      expect(state.forTool('memory'), ToolAvailability.ready);
      expect(state.forTool('voice'), ToolAvailability.unknown);
      expect(
        state.noteFor('users'),
        'multiuser.enabled = false',
        reason: 'the daemon reason is rendered verbatim',
      );
      expect(state.noteFor('voice'), 'unknown: no capability probe');
      expect(state.source, AvailabilitySource.daemonCapabilities);
    });

    test('a ready row with no reason produces no note', () {
      final state = availabilityFromCapabilities(<ToolCapability>[
        _row('memory', 'ready'),
      ]);
      expect(state.noteFor('memory'), isNull);
    });

    test('an unknown state or unknown id is ignored, never invented', () {
      final state = availabilityFromCapabilities(<ToolCapability>[
        _row('calendar', 'degraded', reason: 'from the future'),
        _row('not-a-tool', 'off', reason: 'not in the directory'),
      ]);
      expect(state.observed, isEmpty);
      // Nothing was observed, so the row cannot claim ready.
      expect(state.forTool('calendar'), ToolAvailability.unknown);
      expect(state.noteFor('calendar'), isNull);
    });

    test('every directory tool resolves to a row state (totality)', () {
      final state = availabilityFromCapabilities(<ToolCapability>[
        for (final entry in kToolEntries) _row(entry.id, 'ready'),
      ]);
      for (final entry in kToolEntries) {
        expect(state.forTool(entry.id), ToolAvailability.ready);
      }
      expect(state.count(ToolAvailability.ready), kToolEntries.length);
      expect(state.count(ToolAvailability.needsConfig), 0);
      expect(state.count(ToolAvailability.off), 0);
      expect(state.count(ToolAvailability.unknown), 0);
    });

    test('a tool with no served row is unknown, never ready', () {
      final state = availabilityFromCapabilities(<ToolCapability>[
        _row('memory', 'ready'),
      ]);
      for (final entry in kToolEntries.where((e) => e.id != 'memory')) {
        expect(entry.id.isEmpty, isFalse);
        expect(
          state.forTool(entry.id),
          ToolAvailability.unknown,
          reason: 'a row the daemon did not answer is nobody-checked',
        );
      }
    });

    test('the fallback source is preserved and distinguishable', () {
      const fallback = ToolsAvailabilityState(
        source: AvailabilitySource.localFallback,
      );
      expect(fallback.source, AvailabilitySource.localFallback);
      expect(
        fallback.copyWith(probing: false).source,
        AvailabilitySource.localFallback,
      );
      expect(
        const ToolsAvailabilityState().source,
        AvailabilitySource.daemonCapabilities,
        reason: 'default source is the daemon answer',
      );
    });
  });
}
