// Shared in-memory TtsNotifier fake for tests (#532 / TH-4).
//
// One fake for every test that needs a TtsNotifier without the platform TTS
// service, instead of a private copy per test file. It mirrors the CURRENT
// TtsNotifier surface exactly: TtsNotifier has no `volume` getter (volume is
// write-only through setVolume), so a stale `volume` override cannot hide
// here — see the interface-conformance tests in
// test/providers/tts_provider_test.dart.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:meept_ui/providers/tts_provider.dart';

/// No-op [TtsNotifier] for tests.
///
/// Defaults match the previous per-file fakes: disabled, unavailable, idle,
/// `initialize()` answers true, every setter/speaker is a no-op. Callers that
/// need to assert a call use their own recording fake.
class FakeTtsNotifier extends StateNotifier<TtsState> implements TtsNotifier {
  FakeTtsNotifier({bool enabled = false, bool available = false})
    : _enabled = enabled,
      _available = available,
      super(TtsState.idle);

  bool _enabled;
  final bool _available;

  @override
  bool get enabled => _enabled;

  @override
  bool get isAvailable => _available;

  @override
  bool get isSpeaking => false;

  @override
  Future<bool> initialize() async => true;

  @override
  Future<void> toggleTts() async {}

  @override
  Future<void> setEnabled(bool value) async {
    _enabled = value;
  }

  @override
  Future<void> speak(String text) async {}

  @override
  Future<void> stop() async {}

  @override
  Future<List<Map<String, dynamic>>> getVoices() async => const [];

  @override
  Future<void> setVoice(String voiceName) async {}

  @override
  Future<void> setBehaviorSettings({
    required bool interrupt,
    required bool queue,
    int? maxQueueSize,
  }) async {}

  @override
  Future<void> setSpeed(double speed) async {}

  @override
  Future<void> setPitch(double pitch) async {}

  @override
  Future<void> setVolume(double volume) async {}
}
