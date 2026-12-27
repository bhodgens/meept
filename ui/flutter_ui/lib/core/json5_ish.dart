/// Tolerant JSON5-ish object decoder for raw daemon config text.
///
/// `GET /api/v1/config/client` and `GET /api/v1/config/main` return verbatim
/// json5 files, which may use the JSON5 features meept configs actually
/// contain: line and block comments, trailing commas, unquoted object keys,
/// and single-quoted strings. A plain [jsonDecode] fails on those, so the
/// client config loader and the settings editors share this decoder.
///
/// Comment markers inside string values are preserved because the string is
/// consumed as a unit before the comment check runs. Returns the decoded
/// object or throws [FormatException] when the text is not a JSON5 object.
library;

import 'dart:convert';

Map<String, dynamic> decodeJson5Object(String raw) {
  for (final candidate in <String>[raw, _standardize(raw)]) {
    try {
      final value = jsonDecode(candidate);
      if (value is Map<String, dynamic>) return value;
      if (value is Map) {
        return value.map((key, val) => MapEntry('$key', val));
      }
      throw const FormatException('not a json5 object');
    } on FormatException {
      continue;
    }
  }
  throw const FormatException('not a json5 object');
}

/// Rewrites JSON5 syntax into strict JSON: strips comments, quotes unquoted
/// object keys, converts single-quoted strings to double-quoted ones, and
/// removes trailing commas.
String _standardize(String raw) {
  final out = StringBuffer();
  var i = 0;
  final length = raw.length;
  var pendingSpace = '';

  void flushSpace() {
    if (pendingSpace.isNotEmpty) {
      out.write(pendingSpace);
      pendingSpace = '';
    }
  }

  bool nextSignificantIsValueEnd(int from) {
    var j = from;
    while (j < length) {
      final c = raw[j];
      if (c == ' ' || c == '\t' || c == '\r' || c == '\n') {
        j++;
        continue;
      }
      if (c == '/' && j + 1 < length) {
        final next = raw[j + 1];
        if (next == '/') {
          j += 2;
          while (j < length && raw[j] != '\n') {
            j++;
          }
          continue;
        }
        if (next == '*') {
          j += 2;
          while (j + 1 < length && !(raw[j] == '*' && raw[j + 1] == '/')) {
            j++;
          }
          j = j + 1 < length ? j + 2 : length;
          continue;
        }
      }
      return c == '}' || c == ']';
    }
    return false;
  }

  while (i < length) {
    final ch = raw[i];
    if (ch == ' ' || ch == '\t' || ch == '\r' || ch == '\n') {
      pendingSpace += ch;
      i++;
      continue;
    }
    // Comments.
    if (ch == '/' && i + 1 < length) {
      final next = raw[i + 1];
      if (next == '/') {
        i += 2;
        while (i < length && raw[i] != '\n') {
          i++;
        }
        continue;
      }
      if (next == '*') {
        i += 2;
        while (i + 1 < length && !(raw[i] == '*' && raw[i + 1] == '/')) {
          i++;
        }
        i = i + 1 < length ? i + 2 : length;
        pendingSpace += ' ';
        continue;
      }
    }
    // String literal (single or double quoted) -> double-quoted JSON string.
    if (ch == '"' || ch == "'") {
      flushSpace();
      final quote = ch;
      out.write('"');
      i++;
      while (i < length) {
        final c = raw[i];
        if (c == '\\' && i + 1 < length) {
          final escaped = raw[i + 1];
          if (escaped == '\n') {
            i += 2;
            continue;
          }
          if (escaped == '\r' && i + 2 < length && raw[i + 2] == '\n') {
            i += 3;
            continue;
          }
          if (escaped == quote) {
            if (quote == '"') {
              out.write('\\"');
            } else {
              out.write("'");
            }
          } else if (escaped == '"') {
            out.write('\\"');
          } else if (escaped == "'") {
            out.write("'");
          } else {
            out.write('\\');
            out.write(escaped);
          }
          i += 2;
          continue;
        }
        if (c == quote) {
          out.write('"');
          i++;
          break;
        }
        if (c == '"') {
          out.write('\\"');
          i++;
          continue;
        }
        if (c == '\n' || c == '\r') {
          // A raw newline cannot live in a JSON string; keep it escaped so a
          // malformed file fails decode instead of silently truncating.
          out.write('\\n');
          i++;
          continue;
        }
        out.write(c);
        i++;
      }
      continue;
    }
    // Unquoted object key right after '{' or ','.
    if (_isIdentStart(ch)) {
      flushSpace();
      final previous = _lastSignificant(out.toString());
      if (previous == '{' || previous == ',') {
        var j = i + 1;
        while (j < length && _isIdentPart(raw[j])) {
          j++;
        }
        var k = j;
        while (k < length &&
            (raw[k] == ' ' ||
                raw[k] == '\t' ||
                raw[k] == '\r' ||
                raw[k] == '\n')) {
          k++;
        }
        if (k < length && raw[k] == ':') {
          out.write('"');
          out.write(raw.substring(i, j));
          out.write('"');
          i = j;
          continue;
        }
      }
      out.write(ch);
      i++;
      continue;
    }
    // Trailing comma before } or ].
    if (ch == ',' && nextSignificantIsValueEnd(i + 1)) {
      i++;
      continue;
    }
    flushSpace();
    out.write(ch);
    i++;
  }
  return out.toString();
}

bool _isIdentStart(String c) {
  final code = c.codeUnitAt(0);
  return (code >= 0x41 && code <= 0x5A) ||
      (code >= 0x61 && code <= 0x7A) ||
      c == '_' ||
      c == r'$';
}

bool _isIdentPart(String c) {
  final code = c.codeUnitAt(0);
  return _isIdentStart(c) || (code >= 0x30 && code <= 0x39);
}

String? _lastSignificant(String text) {
  for (var i = text.length - 1; i >= 0; i--) {
    final c = text[i];
    if (c != ' ' && c != '\t' && c != '\r' && c != '\n') return c;
  }
  return null;
}
