// Regression pin: the desktop dev-key reader must trim whitespace.
//
// ~/.meept/dev_key ends with a newline. Passing that raw string into the
// `Authorization: Bearer <key>` header produces "Invalid HTTP header field
// value" in dio and the native app sits on `connecting` forever (web builds
// were unaffected because their key came from a dart-define). The trim lives
// in PlatformService.readDevKeyFile.
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/core/platform/platform_service.dart';

void main() {
  test(
    'readDevKeyFile trims a trailing newline and rejects blank files',
    () async {
      final service = await initPlatformService();
      final dir = await Directory.systemTemp.createTemp('meept_devkey_test');
      addTearDown(() => dir.delete(recursive: true));

      final keyFile = File('${dir.path}/dev_key')
        ..writeAsStringSync('abc123\n');
      expect(await service.readDevKeyFile(keyFile.path), 'abc123');

      final padded = File('${dir.path}/padded')
        ..writeAsStringSync('  abc123  \r\n');
      expect(await service.readDevKeyFile(padded.path), 'abc123');

      final blank = File('${dir.path}/blank')..writeAsStringSync('\n');
      expect(await service.readDevKeyFile(blank.path), isNull);
    },
  );
}
