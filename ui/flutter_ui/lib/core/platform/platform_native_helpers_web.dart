// Web stub for platform_native_helpers
// All methods return null/false since web has no filesystem or OS access.
import 'package:flutter/painting.dart' show ImageProvider;

bool nativeIsMacOS() => false;
bool nativeIsLinux() => false;
bool nativeIsWindows() => false;
Future<String?> getHomeDirectoryNative() async => null;
Future<String?> readFileNative(String path) async => null;

/// Web has no local filesystem, so custom backgrounds are native only.
ImageProvider? backgroundFileImageProviderNative(
  String fileName,
  String dirName,
) => null;

/// Web has no local filesystem, so the copy helper always fails.
Future<String?> copyBackgroundFileNative(
  String sourcePath,
  String dirName,
) async => null;
