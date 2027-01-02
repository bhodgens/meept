import 'package:flutter/foundation.dart' show debugPrint, kIsWeb;
import 'package:shared_preferences/shared_preferences.dart';
import 'package:flutter_secure_storage/flutter_secure_storage.dart';

import '../core/constants.dart';
import '../core/platform/platform_service.dart'
    show platformService, initPlatformService;
import '../core/platform/platform_target.dart' show isIosPlatform;

/// Centralized persistent storage backed by [SharedPreferences] and
/// macOS Keychain (via [FlutterSecureStorage]) for sensitive data.
///
/// The service is a singleton that must be initialized via [init] in
/// [main] before any synchronous reads are performed. Once [init] has
/// completed, all subsequent getter calls are synchronous.
class StorageService {
  static final StorageService _instance = StorageService._();

  StorageService._();

  /// Global singleton accessor. Call [init] once at app startup.
  static StorageService get instance => _instance;

  SharedPreferences? _prefs;
  FlutterSecureStorage? _secureStorage;
  String? _cachedApiKey;

  /// Revision bumped whenever the active credential changes (set/clear).
  ///
  /// Identity-scoped local state (per-session input history, scroll offsets)
  /// is cleared on every bump; in-memory caches (SessionHistoryStore) and
  /// provider-held clients compare this counter to know they are stale
  /// (SEC-3).
  int _identityRevision = 0;

  /// Monotonic credential revision; see [_identityRevision].
  int get identityRevision => _identityRevision;

  final List<void Function()> _identityListeners = [];

  /// Register a callback fired after the credential revision bumps.
  void addIdentityListener(void Function() listener) {
    _identityListeners.add(listener);
  }

  /// Unregister a callback added with [addIdentityListener].
  void removeIdentityListener(void Function() listener) {
    _identityListeners.remove(listener);
  }

  void _notifyIdentityChanged() {
    _identityRevision++;
    for (final listener in List<void Function()>.of(_identityListeners)) {
      try {
        listener();
      } catch (e) {
        debugPrint('[warn] identity listener failed: $e');
      }
    }
  }

  /// Drop every per-session piece of local state (typed input history and
  /// remembered scroll offsets) so a new identity on the same install cannot
  /// recall the previous identity's prompts (SEC-3).
  Future<void> _clearIdentityScopedState() async {
    final prefs = _prefs;
    if (prefs != null) {
      final doomed = prefs
          .getKeys()
          .where(
            (k) =>
                k.startsWith(_inputHistoryPrefix) ||
                k.startsWith(_chatScrollPrefPrefix),
          )
          .toList();
      for (final key in doomed) {
        await prefs.remove(key);
      }
    }
    _notifyIdentityChanged();
  }

  /// Whether [init] has been called and [_prefs] is populated.
  bool get isInitialized => _prefs != null;

  /// Initialize the underlying storage instances.
  /// Must be called (awaits) before any synchronous reads.
  ///
  /// Resilient to storage plugin failures: if SharedPreferences or
  /// FlutterSecureStorage fail to initialize, the app continues with
  /// null storage (all getters return null). This prevents crashes
  /// on misconfigured platforms while allowing the UI to render.
  Future<void> init() async {
    // Ensure platform service is initialized first
    await initPlatformService();

    try {
      _prefs ??= await SharedPreferences.getInstance();
    } catch (e) {
      debugPrint('[warn] SharedPreferences init failed: $e');
      // Continue with null _prefs - getters will return null
    }

    try {
      // Configure for macOS keychain
      _secureStorage ??= const FlutterSecureStorage(
        aOptions: AndroidOptions(encryptedSharedPreferences: true),
        iOptions: IOSOptions(
          accessibility: KeychainAccessibility.first_unlock_this_device,
        ),
        mOptions: MacOsOptions(
          accessibility: KeychainAccessibility.first_unlock_this_device,
        ),
      );

      // Cache API key from keychain so synchronous reads use secure storage
      _cachedApiKey = await _secureStorage?.read(key: AppConstants.apiKeyPref);
    } catch (e) {
      debugPrint('[warn] FlutterSecureStorage init failed: $e');
      // Continue with null _secureStorage - falls back to SharedPreferences
    }

    // If no key was found in keychain/prefs, try reading the daemon's
    // per-installation dev key from ~/.meept/dev_key. The platform service
    // gracefully returns null on web, and on native platforms returns the
    // correct home directory.
    if (_cachedApiKey == null || _cachedApiKey!.isEmpty) {
      _cachedApiKey = await _tryReadDevKeyFile();
    }

    // Load GUI layout from client.json5 file for file-based config support
    await loadGuiLayoutFromFile();
  }

  /// Attempt to read the daemon's per-installation dev key from
  /// `~/.meept/dev_key`. Returns null if the file doesn't exist or
  /// can't be read.
  ///
  /// On web, [platformService] returns null for the home directory,
  /// so this method returns null immediately without filesystem access.
  /// On iOS the read is skipped up front (no desktop `~/.meept` exists).
  ///
  /// Public entry point for the first-run pairing flow's desktop
  /// auto-pairing (issue #59); [_tryReadDevKeyFile] stays the init-time
  /// consumer.
  Future<String?> tryReadDevKeyFile() => _tryReadDevKeyFile();

  Future<String?> _tryReadDevKeyFile() async {
    // iOS has no ~/.meept: the daemon runs on the desktop, never on the
    // phone, and the app sandbox has no useful HOME. Skip the filesystem
    // read explicitly.
    if (isIosPlatform) return null;
    final home = await platformService?.getHomeDirectory();
    if (home == null) return null;

    final path = '$home/.meept/dev_key';
    final key = await platformService?.readDevKeyFile(path);
    if (key != null && key.isNotEmpty) {
      debugPrint('[storage] Loaded dev key from $path');
      return key;
    }
    return null;
  }

  // ------ API Key (secure storage) ------

  /// Read API key synchronously.
  String? getApiKey() {
    if (_cachedApiKey != null && _cachedApiKey!.isNotEmpty) {
      return _cachedApiKey;
    }
    final prefsKey = _prefs?.getString(AppConstants.apiKeyPref);
    if (prefsKey != null && prefsKey.isNotEmpty) {
      return prefsKey;
    }
    if (AppConstants.defaultApiKey.isNotEmpty) {
      return AppConstants.defaultApiKey;
    }
    return null;
  }

  /// Read API key from keychain (async) for full security. Throws when the
  /// secure store is unavailable; callers fall back to [getApiKey] (the local
  /// prefs copy) and surface that degraded read.
  Future<String?> getApiKeyAsync() async {
    final keychainKey = await _secureStorage?.read(
      key: AppConstants.apiKeyPref,
    );
    if (keychainKey != null && keychainKey.isNotEmpty) {
      return keychainKey;
    }
    final prefsKey = _prefs?.getString(AppConstants.apiKeyPref);
    if (prefsKey != null && prefsKey.isNotEmpty) {
      return prefsKey;
    }
    if (AppConstants.defaultApiKey.isNotEmpty) {
      return AppConstants.defaultApiKey;
    }
    return null;
  }

  /// Write API key to both keychain and SharedPreferences. A secure-storage
  /// failure still persists the prefs fallback before the error is rethrown,
  /// so platforms/browsers without a keychain keep the token and the caller
  /// still reports the degraded write.
  Future<void> setApiKey(String key) async {
    final previous =
        _prefs?.getString(AppConstants.apiKeyPref) ?? _cachedApiKey;
    _cachedApiKey = key;
    Object? secureError;
    try {
      await _secureStorage?.write(key: AppConstants.apiKeyPref, value: key);
    } catch (e) {
      debugPrint('[warn] secure storage write failed: $e');
      secureError = e;
    }
    await _prefs?.setString(AppConstants.apiKeyPref, key);
    if (previous != key) {
      await _clearIdentityScopedState();
    }
    if (secureError != null) throw secureError;
  }

  /// Remove API key from both storage backends and clear per-session local
  /// state tied to the previous identity (SEC-3).
  Future<void> clearApiKey() async {
    _cachedApiKey = null;
    try {
      await _secureStorage?.delete(key: AppConstants.apiKeyPref);
    } catch (e) {
      debugPrint('[warn] secure storage delete failed: $e');
    }
    await _prefs?.remove(AppConstants.apiKeyPref);
    await _clearIdentityScopedState();
  }

  // ------ Theme ------

  String? getTheme() => _prefs?.getString(AppConstants.themePref);

  Future<void> setTheme(String theme) async {
    await _prefs?.setString(AppConstants.themePref, theme);
  }

  /// UI color variant: any name in the palette registry (paletteVariantNames)
  /// — built-ins plus user-file variants. Separate
  /// from the legacy [getTheme] key, which stores a chroma syntax theme.
  String? getUiTheme() => _prefs?.getString(AppConstants.uiThemePref);

  Future<void> setUiTheme(String theme) async {
    await _prefs?.setString(AppConstants.uiThemePref, theme);
  }

  // ------ TTS Settings ------

  bool getTtsEnabled() => _prefs?.getBool(AppConstants.ttsEnabledPref) ?? false;

  Future<void> setTtsEnabled(bool enabled) async {
    await _prefs?.setBool(AppConstants.ttsEnabledPref, enabled);
  }

  String? getTtsVoice() => _prefs?.getString(AppConstants.ttsVoicePref);

  Future<void> setTtsVoice(String voice) async {
    await _prefs?.setString(AppConstants.ttsVoicePref, voice);
  }

  double getTtsVolume() => _prefs?.getDouble(AppConstants.ttsVolumePref) ?? 1.0;

  Future<void> setTtsVolume(double volume) async {
    await _prefs?.setDouble(AppConstants.ttsVolumePref, volume);
  }

  double getTtsRate() => _prefs?.getDouble(AppConstants.ttsRatePref) ?? 0.5;

  Future<void> setTtsRate(double rate) async {
    await _prefs?.setDouble(AppConstants.ttsRatePref, rate);
  }

  bool getTtsInterrupt() =>
      _prefs?.getBool(AppConstants.ttsInterruptPref) ?? true;

  Future<void> setTtsInterrupt(bool interrupt) async {
    await _prefs?.setBool(AppConstants.ttsInterruptPref, interrupt);
  }

  bool getTtsQueue() => _prefs?.getBool(AppConstants.ttsQueuePref) ?? false;

  Future<void> setTtsQueue(bool queue) async {
    await _prefs?.setBool(AppConstants.ttsQueuePref, queue);
  }

  int getTtsMaxQueueSize() =>
      _prefs?.getInt(AppConstants.ttsMaxQueueSizePref) ?? 5;

  Future<void> setTtsMaxQueueSize(int size) async {
    await _prefs?.setInt(AppConstants.ttsMaxQueueSizePref, size);
  }

  // ------ Connection / Host ------

  String? getApiHost() => _prefs?.getString(_hostPref);

  Future<void> setApiHost(String host) async {
    await _prefs?.setString(_hostPref, host);
  }

  int? getApiPort() => _prefs?.getInt(_portPref);

  Future<void> setApiPort(int port) async {
    await _prefs?.setInt(_portPref, port);
  }

  // ------ Chat scroll position ------

  static const String _chatScrollPrefPrefix = 'chat_scroll_offset_';

  /// Remembered distance-from-bottom scroll offset for [sessionId] (0 means
  /// the transcript was left pinned to the newest message).
  double? getChatScrollOffset(String sessionId) =>
      _prefs?.getDouble('$_chatScrollPrefPrefix$sessionId');

  Future<void> setChatScrollOffset(String sessionId, double offset) async {
    await _prefs?.setDouble('$_chatScrollPrefPrefix$sessionId', offset);
  }

  // ------ Keybindings ------

  /// Leader key preference: "cmd+x" (macOS) or "ctrl+x" (linux/win).
  String getLeaderKey() {
    final stored = _prefs?.getString(_leaderKeyPref);
    if (stored != null) return stored;
    return platformService?.defaultLeaderKey ?? 'ctrl+x';
  }

  Future<void> setLeaderKey(String value) async {
    await _prefs?.setString(_leaderKeyPref, value);
  }

  /// Modifier key preference: "ctrl" or "cmd".
  String getModifierKey() {
    return _prefs?.getString(_modifierKeyPref) ?? 'ctrl';
  }

  Future<void> setModifierKey(String value) async {
    await _prefs?.setString(_modifierKeyPref, value);
  }

  /// Retired GUI layout preference (`gui.layout`: `toptabs` / `sidebar`).
  ///
  /// Read-only for one release: the one-shell world (GUI-C1, leaf 01-04 of the
  /// 20261219-gui-rail-shell tree) has no second shell, so nothing consumes the
  /// value any more. The Go side still writes the field; the client reads and
  /// ignores it so an existing client.json5 never fails to load. Delete this
  /// method with the config field, one release after the shell ships.
  String? getGuiLayout() {
    // SharedPreferences takes priority (set via UI)
    final prefsValue = _prefs?.getString(_guiLayoutPref);
    if (prefsValue != null) return prefsValue;

    // Fall back to cached client.json5 value
    if (_cachedClientGuiLayout != null) return _cachedClientGuiLayout;

    // Fall back to build-time dart-define (web can't read files)
    const defineValue = String.fromEnvironment('MEEPT_GUI_LAYOUT');
    if (defineValue.isNotEmpty) return defineValue;

    return null;
  }

  Future<void> setGuiLayout(String value) async {
    await _prefs?.setString(_guiLayoutPref, value);
  }

  /// Cache for GUI layout from client.json5 file
  String? _cachedClientGuiLayout;

  /// Load GUI layout from client.json5 file (~/.meept/client.json5).
  /// Call this at app startup before getGuiLayout() is used.
  Future<void> loadGuiLayoutFromFile() async {
    if (kIsWeb) return; // Web can't read files

    final home = await platformService?.getHomeDirectory();
    if (home == null) return;

    final path = '$home/.meept/client.json5';
    final content = await platformService?.readFile(path);
    if (content == null || content.isEmpty) return;

    // Simple JSON5 parsing for gui.layout field
    // Look for "gui": { ..."layout": "value" } pattern
    final layoutRegex = RegExp(r'"gui"\s*:\s*\{[^}]*"layout"\s*:\s*"([^"]+)"');
    final match = layoutRegex.firstMatch(content);
    if (match != null && match.groupCount >= 1) {
      _cachedClientGuiLayout = match.group(1);
      debugPrint(
        '[storage] Loaded gui.layout from $path: $_cachedClientGuiLayout',
      );
    }
  }

  /// Double-enter behavior: "steer", "interrupt", or "preempt".
  String getDoubleEnter() {
    return _prefs?.getString(_doubleEnterPref) ?? 'steer';
  }

  Future<void> setDoubleEnter(String value) async {
    await _prefs?.setString(_doubleEnterPref, value);
  }

  // ------ Input history (per-session chat input recall) ------

  /// Read the persisted input history for a session (oldest → newest).
  /// Returns an empty list when nothing is stored.
  List<String> getInputHistory(String sessionId) {
    return _prefs?.getStringList('$_inputHistoryPrefix$sessionId') ?? const [];
  }

  /// Persist the input history for a session (oldest → newest).
  Future<void> setInputHistory(String sessionId, List<String> entries) async {
    await _prefs?.setStringList('$_inputHistoryPrefix$sessionId', entries);
  }

  // ------ General helpers ------

  String? getString(String key) => _prefs?.getString(key);

  Future<void> setString(String key, String value) async {
    await _prefs?.setString(key, value);
  }

  bool? getBool(String key) => _prefs?.getBool(key);

  Future<void> setBool(String key, bool value) async {
    await _prefs?.setBool(key, value);
  }

  double? getDouble(String key) => _prefs?.getDouble(key);

  Future<void> setDouble(String key, double value) async {
    await _prefs?.setDouble(key, value);
  }

  Future<bool> clearAll() async {
    _cachedApiKey = null;
    await _secureStorage?.deleteAll();
    final cleared = await _prefs?.clear() ?? false;
    _notifyIdentityChanged();
    return cleared;
  }

  bool containsKey(String key) => _prefs?.containsKey(key) ?? false;

  // ------ Internal keys ------

  static const String _hostPref = 'api_host';
  static const String _portPref = 'api_port';
  static const String _leaderKeyPref = 'leader_key';
  static const String _modifierKeyPref = 'modifier_key';
  static const String _guiLayoutPref = 'gui_layout';
  static const String _doubleEnterPref = 'double_enter';
  static const String _inputHistoryPrefix = 'input_history_';
}
