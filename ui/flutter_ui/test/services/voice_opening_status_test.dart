// Dart half of the opening-lane / inbound-hold status parity (plan
// docs/plans/20261130-voice-opening-prewarm, leaf 10). Pins the exact
// lines the TUI renders (internal/tui/voice_opening_status.go); the Go
// test TestVoiceOpeningStatusDartParitySource greps this file for the
// same literals - change both sides in the same commit.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/services/voice_service.dart';

void main() {
  group('voiceOpeningStatusLine', () {
    test('disabled or absent state renders off', () {
      expect(voiceOpeningStatusLine(enabled: false), 'opening: off');
      expect(
        voiceOpeningStatusLine(
          enabled: false,
          cached: 3,
          total: 3,
          holdMs: 350,
          cls: 'ephemeral',
        ),
        'opening: off',
      );
    });

    test('every class value renders the contract line', () {
      // hold 0 + persistent
      expect(
        voiceOpeningStatusLine(
          enabled: true,
          cached: 1,
          total: 1,
          holdMs: 0,
          cls: 'persistent',
        ),
        'opening: cached 1/1 · hold 0ms · class persistent',
      );
      // hold positive + keyed
      expect(
        voiceOpeningStatusLine(
          enabled: true,
          cached: 2,
          total: 3,
          holdMs: 350,
          cls: 'keyed',
        ),
        'opening: cached 2/3 · hold 350ms · class keyed',
      );
      // hold positive + ephemeral
      expect(
        voiceOpeningStatusLine(
          enabled: true,
          cached: 3,
          total: 3,
          holdMs: 1200,
          cls: 'ephemeral',
        ),
        'opening: cached 3/3 · hold 1200ms · class ephemeral',
      );
      // empty class resolves to keyed (clipstore EffectiveClass parity)
      expect(
        voiceOpeningStatusLine(enabled: true, cached: 0, total: 0, holdMs: 500),
        'opening: cached 0/0 · hold 500ms · class keyed',
      );
    });

    test('every rendered line is lowercase (repo UI rule)', () {
      for (final cls in const ['persistent', 'keyed', 'ephemeral', '']) {
        final line = voiceOpeningStatusLine(
          enabled: true,
          cached: 1,
          total: 1,
          holdMs: 120,
          cls: cls,
        );
        expect(line, line.toLowerCase(), reason: 'class $cls not lowercase');
        expect(
          line.contains('\u2014'),
          isFalse,
          reason: 'class $cls line contains an em-dash',
        );
      }
    });
  });
}
