import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../core/platform/platform_helpers.dart';
import '../features/settings/background_picker.dart';
import '../providers/background_prefs_provider.dart';
import '../theme/colors.dart';

/// Background image widget for the app theme.
///
/// Watches [backgroundPrefsProvider] (C6): when `show` is false only [child]
/// is returned (no image, no matte); when `file` is '' the bundled
/// `assets/images/gui-bg.png` asset is painted; when `file` names a stored
/// picture under `~/.meept/backgrounds` it is painted on native (web falls
/// back to the bundled asset). A theme-matched matte (a [ColoredBox] of the
/// active palette's `backgroundTint` at alpha 0x33) sits between the image
/// and the content layer so the background reads as part of the theme (C5).
class BackgroundImage extends StatefulWidget {
  final Widget child;
  final double opacity;

  const BackgroundImage({super.key, required this.child, this.opacity = 1.0});

  @override
  State<BackgroundImage> createState() => _BackgroundImageState();
}

class _BackgroundImageState extends State<BackgroundImage> {
  BackgroundPrefs _prefs = const BackgroundPrefs();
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
      // defaults (show, built-in asset).
      _prefs = const BackgroundPrefs();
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
    return Stack(
      fit: StackFit.expand,
      children: [
        // Background image
        Positioned.fill(
          child: _BackgroundImageLayer(prefs: _prefs, opacity: widget.opacity),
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
  BackgroundPrefs _prefs = const BackgroundPrefs();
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
      _prefs = const BackgroundPrefs();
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
    final effectiveTint = widget.tintColor ?? CyberpunkColors.backgroundTint;
    return Stack(
      fit: StackFit.expand,
      children: [
        // Background image
        Positioned.fill(
          child: _BackgroundImageLayer(
            prefs: _prefs,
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

/// The image layer shared by [BackgroundImage] and [TintedBackgroundImage].
/// Paints a stored custom picture on native when it exists, else the bundled
/// gui-bg.png asset.
class _BackgroundImageLayer extends StatelessWidget {
  const _BackgroundImageLayer({required this.prefs, required this.opacity});

  final BackgroundPrefs prefs;
  final double opacity;

  @override
  Widget build(BuildContext context) {
    final fileProvider = prefs.file.isEmpty
        ? null
        : backgroundFileImageProviderNative(prefs.file, kBackgroundsDirName);
    if (fileProvider != null) {
      return Image(
        image: fileProvider,
        fit: BoxFit.cover,
        opacity: AlwaysStoppedAnimation(opacity),
      );
    }
    return Image.asset(
      kBackgroundAssetPath,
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
