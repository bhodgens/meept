// Native-only platform helpers.
//
// This file is ONLY imported by platform_service.dart and only
// executed on native platforms (not web). It contains dart:io
// imports that would crash on web if imported directly.
//
// The web build compiler should exclude this file entirely since it
// checks kIsWeb before calling these functions.
//
// IMPORTANT: If you see Platform.* errors on web, it means this file
// is being imported despite the kIsWeb guard. The fix is to use
// conditional imports (export_web.dart / export_native.dart).
library platform_native_helpers;

import 'dart:io' show Platform, File, Directory, FileSystemException;
import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter/painting.dart' show FileImage, ImageProvider;

/// Detect if running on macOS.
bool nativeIsMacOS() {
  try {
    return Platform.isMacOS;
  } catch (_) {
    return false;
  }
}

/// Detect if running on Linux.
bool nativeIsLinux() {
  try {
    return Platform.isLinux;
  } catch (_) {
    return false;
  }
}

/// Detect if running on Windows.
bool nativeIsWindows() {
  try {
    return Platform.isWindows;
  } catch (_) {
    return false;
  }
}

/// Get the home directory path on native platforms.
Future<String?> getHomeDirectoryNative() async {
  try {
    return Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'];
  } catch (_) {
    return null;
  }
}

const List<String> _kBackgroundExtensions = <String>[
  'png',
  'jpg',
  'jpeg',
  'webp',
];

String _meeptBackgroundsDirPath(String dirName) {
  final home =
      Platform.environment['HOME'] ?? Platform.environment['USERPROFILE'];
  if (home == null || home.isEmpty) {
    throw const FileSystemException('home directory is not set');
  }
  return '$home/.meept/$dirName';
}

bool _isSupportedBackgroundPath(String path) {
  final dot = path.lastIndexOf('.');
  if (dot <= 0 || dot == path.length - 1) return false;
  final ext = path.substring(dot + 1).toLowerCase();
  return _kBackgroundExtensions.contains(ext);
}

/// Builds a safe stored file name from a user supplied path: keeps only
/// letters, digits, dots, dashes and underscores, and keeps the supported
/// image extension. Returns null when the path is not a supported image.
String? _safeBackgroundNameFromPath(String path) {
  if (!_isSupportedBackgroundPath(path)) return null;
  final normalized = path.replaceAll('\\', '/');
  final base = normalized.substring(normalized.lastIndexOf('/') + 1);
  final dot = base.lastIndexOf('.');
  if (dot <= 0) return null;
  final stem = base
      .substring(0, dot)
      .replaceAll(RegExp(r'[^A-Za-z0-9_-]'), '_');
  final ext = base.substring(dot + 1).toLowerCase();
  if (stem.isEmpty) return null;
  return '$stem.$ext';
}

/// Returns a file image provider for `~/.meept/<dirName>/<fileName>` when the
/// file exists, else null so callers fall back to the bundled asset.
ImageProvider? backgroundFileImageProviderNative(
  String fileName,
  String dirName,
) {
  try {
    if (fileName.isEmpty ||
        fileName.contains('/') ||
        fileName.contains('\\') ||
        fileName.contains('..') ||
        !_isSupportedBackgroundPath(fileName)) {
      return null;
    }
    final file = File('${_meeptBackgroundsDirPath(dirName)}/$fileName');
    if (!file.existsSync()) return null;
    return FileImage(file);
  } catch (e) {
    debugPrint('[background] native image provider failed: $e');
    return null;
  }
}

/// Copies [sourcePath] into `~/.meept/<dirName>/<safe-name>.<ext>` and
/// returns the stored file name. Returns null when the path is missing or not
/// a png/jpg/webp picture.
Future<String?> copyBackgroundFileNative(
  String sourcePath,
  String dirName,
) async {
  try {
    final safeName = _safeBackgroundNameFromPath(sourcePath);
    if (safeName == null) return null;
    final source = File(sourcePath);
    if (!await source.exists()) return null;
    final dir = Directory(_meeptBackgroundsDirPath(dirName));
    await dir.create(recursive: true);
    final target = File('${dir.path}/$safeName');
    if (source.absolute.path != target.absolute.path) {
      await source.copy(target.path);
    }
    return safeName;
  } on FileSystemException catch (e) {
    debugPrint('[background] copy failed for $sourcePath: $e');
    return null;
  } catch (e) {
    debugPrint('[background] copy failed for $sourcePath: $e');
    return null;
  }
}

/// Read a file's contents on native platforms.
Future<String?> readFileNative(String path) async {
  try {
    final file = File(path);
    if (await file.exists()) {
      return await file.readAsString();
    }
    return null;
  } on FileSystemException catch (e) {
    debugPrint('[PlatformService] FileSystemException reading $path: $e');
    return null;
  } catch (e) {
    debugPrint('[PlatformService] readFileNative failed for $path: $e');
    return null;
  }
}
