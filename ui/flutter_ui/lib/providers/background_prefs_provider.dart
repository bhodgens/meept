import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'client_config_provider.dart';

/// Bundled background picture used when no custom file is selected.
const String kBackgroundAssetPath = 'assets/images/gui-bg.png';

/// File extensions accepted for a custom background picture.
const List<String> kBackgroundImageExtensions = <String>[
  'png',
  'jpg',
  'jpeg',
  'webp',
];

/// True when [name] is a bare file name (no path separators, no '..') with a
/// supported image extension. Custom backgrounds live directly inside
/// `~/.meept/backgrounds`, so any path component is rejected.
bool isSafeBackgroundFileName(String name) {
  if (name.isEmpty) return false;
  if (name.contains('/') || name.contains('\\') || name.contains('..')) {
    return false;
  }
  return isSupportedBackgroundFile(name);
}

/// True when [pathOrName] ends with a png, jpg, jpeg or webp extension.
bool isSupportedBackgroundFile(String pathOrName) {
  final dot = pathOrName.lastIndexOf('.');
  if (dot <= 0 || dot == pathOrName.length - 1) return false;
  final ext = pathOrName.substring(dot + 1).toLowerCase();
  return kBackgroundImageExtensions.contains(ext);
}

/// Background picture preferences (C6) derived from the shared client config
/// store: `rendering.background_image` (bool, default true) and
/// `rendering.background_image_file` (string, default '' = built-in
/// gui-bg.png, else a file name inside `~/.meept/backgrounds`).
class BackgroundPrefs {
  const BackgroundPrefs({this.show = true, this.file = ''});

  /// Whether the background picture is painted at all.
  final bool show;

  /// Stored file name inside `~/.meept/backgrounds`; '' means the bundled
  /// gui-bg.png asset.
  final String file;

  @override
  bool operator ==(Object other) =>
      other is BackgroundPrefs && other.show == show && other.file == file;

  @override
  int get hashCode => Object.hash(show, file);
}

/// Live background prefs mirroring the shared [clientConfigProvider]. Any
/// missing key falls back to the documented default; an invalid or unsafe
/// stored file name falls back to the built-in asset ('').
final backgroundPrefsProvider = Provider<BackgroundPrefs>((ref) {
  final config = ref.watch(clientConfigProvider);
  final showRaw = config.read('rendering.background_image');
  final show = showRaw is bool ? showRaw : true;
  final fileRaw = config.read('rendering.background_image_file');
  final rawFile = fileRaw is String ? fileRaw : '';
  final file = isSafeBackgroundFileName(rawFile) ? rawFile : '';
  return BackgroundPrefs(show: show, file: file);
});
