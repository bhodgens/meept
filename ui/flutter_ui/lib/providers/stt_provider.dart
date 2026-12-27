// Riverpod provider for STT recording state management.
// Manages recording lifecycle and exposes state to the UI.

import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../services/stt_service.dart';
import 'client_config_provider.dart';

/// Speech-to-text preferences parsed from the client config `stt.*` block.
///
/// Defaults: enabled false, engine 'whisper', language 'en', auto_send false.
class SttPrefs {
  const SttPrefs({
    this.enabled = false,
    this.engine = 'whisper',
    this.language = 'en',
    this.autoSend = false,
  });

  final bool enabled;
  final String engine;
  final String language;
  final bool autoSend;
}

/// Parses [SttPrefs] from a parsed client config map without mutating it.
///
/// Reads `stt.enabled`, `stt.engine`, `stt.language`, `stt.auto_send`; missing
/// or mistyped values fall back to the defaults.
SttPrefs sttPrefsFrom(Map<String, dynamic> clientConfig) {
  final raw = clientConfig['stt'];
  final stt = raw is Map ? raw : const <String, dynamic>{};
  final enabled = stt['enabled'];
  final engine = stt['engine'];
  final language = stt['language'];
  final autoSend = stt['auto_send'];
  return SttPrefs(
    enabled: enabled is bool ? enabled : false,
    engine: engine is String && engine.isNotEmpty ? engine : 'whisper',
    language: language is String && language.isNotEmpty ? language : 'en',
    autoSend: autoSend is bool ? autoSend : false,
  );
}

/// Live STT prefs derived from the shared client config store (C2/C5).
final sttPrefsProvider = Provider<SttPrefs>((ref) {
  return sttPrefsFrom(ref.watch(clientConfigProvider).config);
});

/// Recording lifecycle states exposed to the UI.
enum SttState {
  /// Not recording; ready to accept a new recording request.
  idle,

  /// Actively capturing and transcribing speech.
  recording,

  /// Recording has stopped; waiting for the final transcription result.
  transcribing,
}

/// StateNotifier that manages the speech-to-text recording lifecycle.
///
/// Wraps [SttService] and exposes a declarative [SttState] for the UI
/// to react to (send button icon changes, recording overlays, etc.).
class SttNotifier extends StateNotifier<SttState> {
  final SttService _service;
  final SttPrefs _prefs;

  SttNotifier(this._service, {SttPrefs prefs = const SttPrefs()})
    : _prefs = prefs,
      super(SttState.idle);

  /// Whether the underlying speech recognizer is available on this device.
  bool get isAvailable => _service.isAvailable;

  /// The current recording state.
  SttState get currentState => state;

  /// The preferences this notifier was constructed with.
  SttPrefs get prefs => _prefs;

  /// Start recording speech input.
  ///
  /// Lazily initializes the speech recognizer on first use.
  /// [language] defaults to the configured `stt.language` pref.
  /// [onResult] is called with streaming transcription results.
  /// [onError] is called when recognition errors occur.
  Future<void> startRecording({
    String? language,
    required Function(String) onResult,
    Function(String)? onError,
  }) async {
    if (!_service.isAvailable) {
      await _service.initialize();
    }
    if (!_service.isAvailable) return;

    _service.startRecording(
      language: language ?? _prefs.language,
      onResult: onResult,
      onError: onError,
    );

    // Set recording state only after confirming availability and starting.
    state = SttState.recording;
  }

  /// Stop recording and return the final transcription.
  ///
  /// Transitions through [SttState.transcribing] while waiting for the
  /// result, then back to [SttState.idle].
  Future<String> stopRecording() async {
    state = SttState.transcribing;
    final text = await _service.stopRecording();
    state = SttState.idle;
    return text;
  }

  /// Cancel recording and discard captured audio.
  ///
  /// Immediately returns to [SttState.idle] without waiting for a
  /// transcription result.
  void cancelRecording() {
    _service.cancelRecording();
    state = SttState.idle;
  }

  @override
  void dispose() {
    _service.dispose();
    super.dispose();
  }
}

/// Global Riverpod provider for STT recording state.
///
/// Creates a fresh [SttService] and [SttNotifier] on first access, seeded
/// with the `stt.*` prefs from the shared client config store (C2/C5).
final sttProvider = StateNotifierProvider<SttNotifier, SttState>((ref) {
  final prefs = sttPrefsFrom(ref.read(clientConfigProvider).config);
  return SttNotifier(SttService(), prefs: prefs);
});
