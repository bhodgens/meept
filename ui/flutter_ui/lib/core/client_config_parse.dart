/// Tolerant JSON5-ish decoder for daemon config file bodies.
///
/// Shared by the client config loader, chat liveness fetch, and the settings
/// editors. The daemon stores JSON5 (comments, trailing commas, unquoted
/// keys, single-quoted strings); <see decodeJson5Object> normalises those
/// shapes before decoding. Leading junk before the first `{` is tolerated
/// for legacy configs. Throws [FormatException] when nothing parses, which
/// callers surface as an explicit config-load error.
library;

import 'json5_ish.dart';

Map<String, dynamic> parseClientConfig(String raw) {
  try {
    return decodeJson5Object(raw);
  } on FormatException {
    final brace = raw.indexOf('{');
    if (brace > 0) {
      return decodeJson5Object(raw.substring(brace));
    }
    rethrow;
  }
}
