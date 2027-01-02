// Contract C1: platform predicates for iOS/desktop gating.
//
// Web-safe: no dart:io import. Both predicates read kIsWeb (compile-time)
// and defaultTargetPlatform, so web builds always report false and tests
// can drive the values with debugDefaultTargetPlatformOverride.
import 'package:flutter/foundation.dart'
    show TargetPlatform, defaultTargetPlatform, kIsWeb;

/// True when running on iOS (native iOS app, never web).
bool get isIosPlatform =>
    !kIsWeb && defaultTargetPlatform == TargetPlatform.iOS;

/// True when running on a desktop platform (macOS, Windows, Linux; never web).
bool get isDesktopPlatform =>
    !kIsWeb &&
    (defaultTargetPlatform == TargetPlatform.macOS ||
        defaultTargetPlatform == TargetPlatform.windows ||
        defaultTargetPlatform == TargetPlatform.linux);
