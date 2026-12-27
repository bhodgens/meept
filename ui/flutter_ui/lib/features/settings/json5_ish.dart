/// Compatibility re-export: the shared JSON5-ish decoder lives in
/// `lib/core/json5_ish.dart` so settings editors and the client config
/// loader use the same parser.
library;

export '../../core/json5_ish.dart' show decodeJson5Object;
