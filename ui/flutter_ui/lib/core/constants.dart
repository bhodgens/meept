import 'package:material_ui/material_ui.dart';

/// Application-wide constants
abstract class AppConstants {
  // Version (keep in sync with pubspec.yaml)
  static const String appVersion = '1.0.0';

  // API Configuration.
  //
  // The daemon endpoint is compiled in at build time: `make build-gui` passes
  // MEEPT_API_HOST / MEEPT_API_PORT / MEEPT_WS_PATH, derived from the installed
  // $MEEPT_HOME/meept.json5 transport.http settings (scripts/gui-daemon-connect.py).
  // The client cannot discover the daemon's bind address at runtime, so these
  // defaults only apply to a from-source `flutter run` — the shipped app
  // carries the installed endpoint. Defaults match the shipped config template.
  static const String defaultApiHost = String.fromEnvironment(
    'MEEPT_API_HOST',
    defaultValue: 'localhost',
  );
  static const int defaultApiPort = int.fromEnvironment(
    'MEEPT_API_PORT',
    defaultValue: 8081,
  );
  static const String defaultWsPath = String.fromEnvironment(
    'MEEPT_WS_PATH',
    defaultValue: '/ws',
  );
  static const String apiVersion = 'v1';

  // Connection
  static const Duration connectionTimeout = Duration(seconds: 30);
  static const Duration receiveTimeout = Duration(minutes: 5);
  static const Duration pingInterval = Duration(seconds: 30);
  static const int maxRetries = 3;

  // UI
  static const double defaultFontSize = 14.0;
  static const double sidebarWidth = 280.0;
  static const double metricsPanelHeight = 150.0;
  static const Duration animationDuration = Duration(milliseconds: 300);

  // Storage keys (SharedPreferences)
  static const String apiKeyPref = 'api_key';
  static const String themePref = 'theme';

  /// UI color-variant preference: any name in the palette registry
  /// (paletteVariantNames in lib/theme/app_palette.dart — built-ins plus
  /// user-file variants).
  static const String uiThemePref = 'ui_theme';
  // TTS preferences
  static const String ttsEnabledPref = 'tts_enabled';
  static const String ttsVoicePref = 'tts_voice';
  static const String ttsVolumePref = 'tts_volume';
  static const String ttsRatePref = 'tts_rate';
  static const String ttsInterruptPref = 'tts_interrupt';
  static const String ttsQueuePref = 'tts_queue';
  static const String ttsMaxQueueSizePref = 'tts_max_queue_size';
  // NOTE: use_tls was removed — HTTPS is mandatory and not configurable

  // Window geometry (desktop only)
  static const String windowWidthPref = 'window_width';
  static const String windowHeightPref = 'window_height';
  static const String windowXPref = 'window_x';
  static const String windowYPref = 'window_y';
  static const String windowMaximizedPref = 'window_maximized';

  /// Development API key (injected at build time via --dart-define).
  /// In debug builds: pass `--dart-define=MEEPT_DEV_API_KEY=<generated-key>`
  /// (generate with `meept token generate`). NEVER hardcode a public default
  /// here — the daemon rejects known-public legacy keys at startup.
  /// In release builds: empty string — no fallback prevents silent auth with
  /// known keys.
  static const String defaultApiKey = String.fromEnvironment(
    'MEEPT_DEV_API_KEY',
    defaultValue: '',
  );

  // Agent IDs (must match backend)
  static const String agentDispatcher = 'dispatcher';
  static const String agentChat = 'chat';
  static const String agentCoder = 'coder';
  static const String agentDebugger = 'debugger';
  static const String agentPlanner = 'planner';
  static const String agentAnalyst = 'analyst';
  static const String agentCommitter = 'committer';
  static const String agentScheduler = 'scheduler';

  /// Shared multi-user management guidance (client-tooling leaf). The daemon
  /// exposes no client-callable user-management path, so both awareness
  /// surfaces point at the same CLI tree as their single capability source.
  /// Keep byte-identical with the TUI users-modal hints (leaf 05 parity).
  static const String defaultCliGuidance =
      'meept users add <name> · '
      'meept users keys add <user-id> · meept users keys revoke <key-id>';

  /// Whether [host] names the local loopback interface (the only host the
  /// daemon transport and the kanban sidecar bridge will ever talk to).
  ///
  /// Accepts `localhost`, `127.0.0.1` and `::1` (with optional `[` `]`
  /// brackets, case-insensitive). Everything else - LAN IPs, hostnames,
  /// `0.0.0.0`, the empty string - is NOT loopback and must be refused
  /// before a credential is attached to a request.
  static bool isLoopbackHost(String host) {
    var h = host.trim().toLowerCase();
    if (h.startsWith('[') && h.endsWith(']')) {
      h = h.substring(1, h.length - 1);
    }
    return h == 'localhost' || h == '127.0.0.1' || h == '::1';
  }
}

/// Returns the appropriate Material icon for a given agent ID.
IconData getAgentIcon(String agentId) {
  switch (agentId.toLowerCase()) {
    case 'coder':
      return Icons.code;
    case 'debugger':
      return Icons.bug_report;
    case 'planner':
      return Icons.account_tree;
    case 'analyst':
      return Icons.analytics;
    case 'chat':
      return Icons.chat;
    case 'committer':
      return Icons.source;
    case 'scheduler':
      return Icons.schedule;
    case 'dispatcher':
      return Icons.route;
    default:
      return Icons.smart_toy;
  }
}
