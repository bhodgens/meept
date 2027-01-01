import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/platform/platform_helpers.dart';
import '../providers/background_prefs_provider.dart';
import '../theme/colors.dart';

/// Background image widget for the app theme.
///
/// Watches [backgroundPrefsProvider] (C6 + palette-scoped backgrounds): when
/// `show` is false only [child] is returned (no image, no matte). Otherwise
/// the picture is resolved for the active palette:
///   1. a custom file selected for this palette
///      (`~/.meept/backgrounds/<palette>/<file>`) when present;
///   2. else the palette's built-in asset — ONLY the house `meept` palette
///      ships `assets/images/gui-bg.png`, so `meept-clean` and every other
///      palette have none;
///   3. else [child] only (no image, no matte).
///
/// A theme-matched matte (a [ColoredBox] of the active palette's
/// `backgroundTint` at alpha 0x33) sits between the image and the content
/// layer so the background reads as part of the theme (C5).
class BackgroundImage extends StatefulWidget {
  final Widget child;
  final double opacity;

  const BackgroundImage({super.key, required this.child, this.opacity = 1.0});

  @override
  State<BackgroundImage> createState() => _BackgroundImageState();
}

class _BackgroundImageState extends State<BackgroundImage> {
  // ignore: prefer_const_constructors
  BackgroundPrefs _prefs = BackgroundPrefs();
  ProviderSubscription<BackgroundPrefs>? _subscription;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _subscription?.close();
    _subscription = null;
    try {
      final container = ProviderScope.containerOf(context, listen: false);
      _prefs = container.read(backgroundPrefsProvider);
      _subscription = container.listen<BackgroundPrefs>(
        backgroundPrefsProvider,
        (_, next) {
          if (mounted) setState(() => _prefs = next);
        },
      );
    } catch (_) {
      // No ProviderScope ancestor (for example a bare widget test): keep the
      // defaults (show, palette from CyberpunkColors.active).
      // ignore: prefer_const_constructors
      _prefs = BackgroundPrefs();
    }
  }

  @override
  void dispose() {
    _subscription?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_prefs.show) return widget.child;
    final imageProvider = _resolveBackgroundImage(_prefs);
    if (imageProvider == null) return widget.child;
    return Stack(
      fit: StackFit.expand,
      children: [
        // Background image
        Positioned.fill(
          child: _BackgroundImageLayer(
            provider: imageProvider,
            opacity: widget.opacity,
          ),
        ),
        // Theme matte (C5): backgroundTint at alpha 0x33 over the image.
        Positioned.fill(
          child: ColoredBox(
            color: CyberpunkColors.backgroundTint.withAlpha(0x33),
          ),
        ),
        // Content overlay
        widget.child,
      ],
    );
  }
}

/// Background image with optional color tint overlay.
///
/// Tint defaults to the active palette's `backgroundTint` (C5) so the
/// overlay always matches the current theme; pass an explicit [tintColor]
/// to override (legacy call-sites keep working). Honours
/// [backgroundPrefsProvider] the same way as [BackgroundImage].
class TintedBackgroundImage extends StatefulWidget {
  final Widget child;
  final double imageOpacity;
  final Color? tintColor;
  final double tintOpacity;

  const TintedBackgroundImage({
    super.key,
    required this.child,
    this.imageOpacity = 0.15,
    this.tintColor,
    this.tintOpacity = 0.1,
  });

  @override
  State<TintedBackgroundImage> createState() => _TintedBackgroundImageState();
}

class _TintedBackgroundImageState extends State<TintedBackgroundImage> {
  // ignore: prefer_const_constructors
  BackgroundPrefs _prefs = BackgroundPrefs();
  ProviderSubscription<BackgroundPrefs>? _subscription;

  @override
  void didChangeDependencies() {
    super.didChangeDependencies();
    _subscription?.close();
    _subscription = null;
    try {
      final container = ProviderScope.containerOf(context, listen: false);
      _prefs = container.read(backgroundPrefsProvider);
      _subscription = container.listen<BackgroundPrefs>(
        backgroundPrefsProvider,
        (_, next) {
          if (mounted) setState(() => _prefs = next);
        },
      );
    } catch (_) {
      // ignore: prefer_const_constructors
      _prefs = BackgroundPrefs();
    }
  }

  @override
  void dispose() {
    _subscription?.close();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    if (!_prefs.show) return widget.child;
    final imageProvider = _resolveBackgroundImage(_prefs);
    if (imageProvider == null) return widget.child;
    final effectiveTint = widget.tintColor ?? CyberpunkColors.backgroundTint;
    return Stack(
      fit: StackFit.expand,
      children: [
        // Background image
        Positioned.fill(
          child: _BackgroundImageLayer(
            provider: imageProvider,
            opacity: widget.imageOpacity,
          ),
        ),
        // Tint overlay (C5 default: palette backgroundTint)
        Positioned.fill(
          child: Container(
            color: effectiveTint.withValues(alpha: widget.tintOpacity),
          ),
        ),
        // Content overlay
        widget.child,
      ],
    );
  }
}

/// Palette name the prefs were resolved against; the bare construction
/// default (empty palette) falls back to the static active palette.
String _effectivePaletteName(BackgroundPrefs prefs) =>
    prefs.palette.isNotEmpty ? prefs.palette : CyberpunkColors.active.name;

/// Resolves the image provider painted for [prefs]'s palette: the palette's
/// selected user file when present, else its built-in asset, else null.
ImageProvider? _resolveBackgroundImage(BackgroundPrefs prefs) {
  final paletteName = _effectivePaletteName(prefs);
  if (prefs.file.isNotEmpty) {
    final fileProvider = backgroundFileImageProviderNative(
      prefs.file,
      kBackgroundsDirName,
      palette: paletteName,
    );
    if (fileProvider != null) return fileProvider;
  }
  final assetPath = builtInBackgroundAssetForPalette(paletteName);
  if (assetPath != null) return AssetImage(assetPath);
  return null;
}

/// The image layer shared by [BackgroundImage] and [TintedBackgroundImage].
class _BackgroundImageLayer extends StatelessWidget {
  const _BackgroundImageLayer({required this.provider, required this.opacity});

  final ImageProvider provider;
  final double opacity;

  @override
  Widget build(BuildContext context) {
    return Image(
      image: provider,
      fit: BoxFit.cover,
      opacity: AlwaysStoppedAnimation(opacity),
    );
  }
}

/// Semi-transparent container for chat bubbles with background image.
///
/// Wraps chat content with a 60% opacity background to blend with
/// the main GUI background image.
class ChatBubbleContainer extends StatelessWidget {
  final Widget child;
  final bool isUser;

  const ChatBubbleContainer({
    super.key,
    required this.child,
    required this.isUser,
  });

  @override
  Widget build(BuildContext context) {
    return Container(
      decoration: BoxDecoration(
        color:
            (isUser ? CyberpunkColors.orangePrimary : CyberpunkColors.midGray)
                .withValues(alpha: 0.6),
        border: Border.all(
          color: isUser
              ? CyberpunkColors.orangePrimary
              : CyberpunkColors.lightGray,
          width: 1,
        ),
        borderRadius: BorderRadius.circular(8),
      ),
      child: child,
    );
  }
}
