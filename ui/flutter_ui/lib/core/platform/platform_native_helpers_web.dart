// Web stub for platform_native_helpers
// All methods return null/false since web has no filesystem or OS access.
import 'package:flutter/painting.dart' show ImageProvider;

bool nativeIsMacOS() => false;
bool nativeIsLinux() => false;
bool nativeIsWindows() => false;
Future<String?> getHomeDirectoryNative() async => null;
Future<String?> readFileNative(String path) async => null;

/// Test seam mirrored from the native helper; web never reads the filesystem.
String? debugBackgroundsHomeOverride;

bool isSafeBackgroundPaletteName(String palette) => false;

/// Web has no local filesystem, so custom backgrounds are native only.
ImageProvider? backgroundFileImageProviderNative(
  String fileName,
  String dirName, {
  required String palette,
}) => null;

/// Web has no local filesystem, so no stored background file exists.
bool backgroundFileExistsNative(
  String fileName,
  String dirName, {
  required String palette,
}) => false;

/// Web has no local filesystem, so there are no user background files.
List<String> listBackgroundFilesNative(
  String dirName, {
  required String palette,
}) => const <String>[];

/// Web has no local filesystem, so the copy helper always fails.
Future<String?> copyBackgroundFileNative(
  String sourcePath,
  String dirName, {
  required String palette,
}) async => null;
