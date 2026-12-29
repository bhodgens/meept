// Interface-conformance tests for TtsNotifier and the shared FakeTtsNotifier
// (#532 / TH-4).
//
// The provider tests used to carry 16 private no-op TtsNotifier fakes, three
// of which still declared `@override double get volume` long after the real
// TtsNotifier dropped that getter (it exposes write-only setVolume). Those
// stale members compiled silently because the fakes use `implements`. A single
// shared fake plus these conformance tests keep the fake aligned with the
// current TtsNotifier surface: every public member is exercised through the
// TtsNotifier type, and the dead `volume` getter is pinned absent.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/providers/tts_provider.dart';

import '../mocks/fake_tts_notifier.dart';

/// Compile-time proof the fake satisfies the real TtsNotifier interface.
void _acceptsTtsNotifier(TtsNotifier notifier) {
  expect(notifier, isNotNull);
}

void main() {
  group('FakeTtsNotifier conforms to TtsNotifier', () {
    test('defaults mirror a disabled, unavailable provider', () {
      final fake = FakeTtsNotifier();
      _acceptsTtsNotifier(fake);
      expect(fake.enabled, isFalse);
      expect(fake.isAvailable, isFalse);
      expect(fake.isSpeaking, isFalse);
      expect(fake.state, TtsState.idle);
    });

    test('constructor flags surface through enabled/isAvailable', () {
      final fake = FakeTtsNotifier(enabled: true, available: true);
      expect(fake.enabled, isTrue);
      expect(fake.isAvailable, isTrue);
      // isSpeaking stays false: the no-op fake never speaks.
      expect(fake.isSpeaking, isFalse);
    });

    test('every TtsNotifier member is callable and inert', () async {
      final fake = FakeTtsNotifier(enabled: true, available: true);
      _acceptsTtsNotifier(fake);

      expect(await fake.initialize(), isTrue);
      await fake.speak('hello');
      expect(fake.state, TtsState.idle, reason: 'no-op fake never speaks');
      expect(fake.isSpeaking, isFalse);
      await fake.stop();
      expect(await fake.getVoices(), isEmpty);
      await fake.setVoice('en-US');
      await fake.setBehaviorSettings(interrupt: true, queue: false);
      await fake.setBehaviorSettings(
        interrupt: false,
        queue: true,
        maxQueueSize: 3,
      );
      await fake.setSpeed(1.25);
      await fake.setPitch(1.1);
      await fake.setVolume(0.5);
      await fake.setEnabled(false);
      expect(fake.enabled, isFalse);
      await fake.setEnabled(true);
      expect(fake.enabled, isTrue);
      await fake.toggleTts();
    });

    test('stale volume getter is gone from the fake (setVolume only)', () {
      final fake = FakeTtsNotifier();
      // The real TtsNotifier has no `volume` getter; a fake that grew one back
      // would diverge silently under `implements TtsNotifier`.
      expect(
        () => (fake as dynamic).volume,
        throwsNoSuchMethodError,
        reason: 'TtsNotifier dropped `volume`; volume is write-only setVolume',
      );
      expect(
        () => (fake as dynamic).setVolume(1.0),
        returnsNormally,
        reason: 'setVolume is still part of the TtsNotifier surface',
      );
    });
  });
}
