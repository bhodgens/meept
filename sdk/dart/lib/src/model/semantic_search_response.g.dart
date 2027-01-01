// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'semantic_search_response.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SemanticSearchResponse extends SemanticSearchResponse {
  @override
  final BuiltList<String>? results;
  @override
  final String mode;
  @override
  final String? err;

  factory _$SemanticSearchResponse(
          [void Function(SemanticSearchResponseBuilder)? updates]) =>
      (SemanticSearchResponseBuilder()..update(updates))._build();

  _$SemanticSearchResponse._({this.results, required this.mode, this.err})
      : super._();
  @override
  SemanticSearchResponse rebuild(
          void Function(SemanticSearchResponseBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SemanticSearchResponseBuilder toBuilder() =>
      SemanticSearchResponseBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SemanticSearchResponse &&
        results == other.results &&
        mode == other.mode &&
        err == other.err;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, results.hashCode);
    _$hash = $jc(_$hash, mode.hashCode);
    _$hash = $jc(_$hash, err.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SemanticSearchResponse')
          ..add('results', results)
          ..add('mode', mode)
          ..add('err', err))
        .toString();
  }
}

class SemanticSearchResponseBuilder
    implements Builder<SemanticSearchResponse, SemanticSearchResponseBuilder> {
  _$SemanticSearchResponse? _$v;

  ListBuilder<String>? _results;
  ListBuilder<String> get results => _$this._results ??= ListBuilder<String>();
  set results(ListBuilder<String>? results) => _$this._results = results;

  String? _mode;
  String? get mode => _$this._mode;
  set mode(String? mode) => _$this._mode = mode;

  String? _err;
  String? get err => _$this._err;
  set err(String? err) => _$this._err = err;

  SemanticSearchResponseBuilder() {
    SemanticSearchResponse._defaults(this);
  }

  SemanticSearchResponseBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _results = $v.results?.toBuilder();
      _mode = $v.mode;
      _err = $v.err;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SemanticSearchResponse other) {
    _$v = other as _$SemanticSearchResponse;
  }

  @override
  void update(void Function(SemanticSearchResponseBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SemanticSearchResponse build() => _build();

  _$SemanticSearchResponse _build() {
    _$SemanticSearchResponse _$result;
    try {
      _$result = _$v ??
          _$SemanticSearchResponse._(
            results: _results?.build(),
            mode: BuiltValueNullFieldError.checkNotNull(
                mode, r'SemanticSearchResponse', 'mode'),
            err: err,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'results';
        _results?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'SemanticSearchResponse', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
