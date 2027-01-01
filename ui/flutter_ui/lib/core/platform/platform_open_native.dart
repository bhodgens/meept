// Native half of the external-URL opener (deep links, leaf 03).
//
// dart:io lives ONLY here (never at a top level of shared code); the web
// build never imports this file (platform_open_helpers.dart condition).
//
// macOS opens via `open <url>`; Linux via `xdg-open <url>`. iOS has no
// Process/shell, so it hands the URL to the runner's native opener over
// the com.meept/platform_open method channel (AppDelegate.swift). Windows
// has no GUI build today; the call degrades to a lowercase log line.
import 'dart:io' show Platform, Process;

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter/services.dart' show MethodChannel;

import 'platform_target.dart' show isIosPlatform;

/// Channel implemented by the iOS runner (ios/Runner/AppDelegate.swift).
const MethodChannel _platformOpenChannel = MethodChannel(
  'com.meept/platform_open',
);

/// Open [url] with the platform's default handler. Returns true when a
/// launcher was spawned. Failures log lowercase and return false — the
/// deep-link path never throws on an unopenable URL.
Future<bool> openExternal(String url) async {
  // An empty path resolves to the process cwd on macOS (`open ''` opens
  // Finder on the working directory, e.g. ui/flutter_ui under flutter test).
  // Treat blank URLs as unopenable before spawning the OS opener.
  if (url.trim().isEmpty) {
    debugPrint('[deep-link] refusing to open empty url');
    return false;
  }
  try {
    if (isIosPlatform) {
      // iOS has no shell: hand the URL to the native opener via MethodChannel.
      return await _platformOpenChannel.invokeMethod<bool>(
            'openExternal',
            url,
          ) ??
          false;
    }
    if (Platform.isMacOS) {
      final result = await Process.run('open', <String>[url]);
      return result.exitCode == 0;
    }
    if (Platform.isLinux) {
      final result = await Process.run('xdg-open', <String>[url]);
      return result.exitCode == 0;
    }
    debugPrint('[deep-link] no external opener for this platform');
    return false;
  } catch (e) {
    debugPrint('[deep-link] open failed: $e');
    return false;
  }
}
