import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/platform/platform_helpers.dart';
import '../theme/palette_provider.dart';
import 'client_config_provider.dart';

/// Bundled background picture owned by the built-in `meept` palette.
const String kBackgroundAssetPath = 'assets/images/gui-bg.png';

/// Folder under `~/.meept` that holds copied custom background pictures.
/// Each palette gets its own subfolder: `~/.meept/backgrounds/<palette>/`.
const String kBackgroundsDirName = 'backgrounds';

/// Built-in background assets by palette name. ONLY the house `meept` palette
/// ships the bundled gui-bg.png; `meept-clean`, every other built-in palette
/// and every user variant have no built-in background picture and start
/// blank unless the user adds one for that palette.
const Map<String, String> kBuiltInBackgroundAssets = <String, String>{
  'meept': kBackgroundAssetPath,
};

/// The built-in background asset for [palette], or null when the palette
/// ships none.
String? builtInBackgroundAssetForPalette(String palette) =>
    kBuiltInBackgroundAssets[palette];

/// True when [palette] ships a built-in background asset.
bool hasBuiltInBackground(String palette) =>
    builtInBackgroundAssetForPalette(palette) != null;

/// File extensions accepted for a custom background picture.
const List<String> kBackgroundImageExtensions = <String>[
  'png',
  'jpg',
  'jpeg',
  'webp',
];

/// True when [name] is a bare file name (no path separators, no '..') with a
/// supported image extension. Custom backgrounds live directly inside a
/// palette folder under `~/.meept/backgrounds/<palette>`, so any path
/// component is rejected.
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
/// `rendering.background_image_file` (string, default '' = no user file).
///
/// Custom files are palette-scoped: a stored file name resolves inside the
/// active palette's folder `~/.meept/backgrounds/<palette>/`. For the `meept`
/// palette a stored name that is missing from `backgrounds/meept/` falls back
/// to the legacy flat `~/.meept/backgrounds/<file>` (the pre-palette-scoping
/// layout); other palettes never read the flat folder. When the stored file
/// resolves nowhere the resolved [file] is '' and the palette's built-in asset
/// (only `meept` has one) or no picture applies.
class BackgroundPrefs {
  const BackgroundPrefs({this.show = true, this.file = '', this.palette = ''});

  /// Whether the background picture is painted at all.
  final bool show;

  /// Stored file name resolved inside the active palette folder; '' when no
  /// custom file is selected/present (falls back to built-in asset or none).
  final String file;

  /// Active palette name the [file] was resolved against. Empty only on the
  /// bare construction default (widgets then use CyberpunkColors.active).
  final String palette;

  @override
  bool operator ==(Object other) =>
      other is BackgroundPrefs &&
      other.show == show &&
      other.file == file &&
      other.palette == palette;

  @override
  int get hashCode => Object.hash(show, file, palette);
}

/// Live background prefs mirroring the shared [clientConfigProvider] and the
/// active palette. Any missing key falls back to the documented default; an
/// invalid or unsafe stored file name, or one that does not exist in the
/// active palette's folder, falls back to '' (built-in asset or no picture).
final backgroundPrefsProvider = Provider<BackgroundPrefs>((ref) {
  final config = ref.watch(clientConfigProvider);
  final paletteName = ref.watch(paletteProvider).name;
  final showRaw = config.read('rendering.background_image');
  final show = showRaw is bool ? showRaw : true;
  final fileRaw = config.read('rendering.background_image_file');
  final rawFile = fileRaw is String ? fileRaw : '';
  var file = isSafeBackgroundFileName(rawFile) ? rawFile : '';
  if (file.isNotEmpty &&
      !backgroundFileExistsNative(
        file,
        kBackgroundsDirName,
        palette: paletteName,
      )) {
    file = '';
  }
  return BackgroundPrefs(show: show, file: file, palette: paletteName);
});
