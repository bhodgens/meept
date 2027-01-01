// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'semantic_search_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SemanticSearchRequest extends SemanticSearchRequest {
  @override
  final String query;
  @override
  final String? scope;
  @override
  final int? limit;
  @override
  final String? mode;
  @override
  final bool? includeArchives;

  factory _$SemanticSearchRequest(
          [void Function(SemanticSearchRequestBuilder)? updates]) =>
      (SemanticSearchRequestBuilder()..update(updates))._build();

  _$SemanticSearchRequest._(
      {required this.query,
      this.scope,
      this.limit,
      this.mode,
      this.includeArchives})
      : super._();
  @override
  SemanticSearchRequest rebuild(
          void Function(SemanticSearchRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SemanticSearchRequestBuilder toBuilder() =>
      SemanticSearchRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SemanticSearchRequest &&
        query == other.query &&
        scope == other.scope &&
        limit == other.limit &&
        mode == other.mode &&
        includeArchives == other.includeArchives;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, query.hashCode);
    _$hash = $jc(_$hash, scope.hashCode);
    _$hash = $jc(_$hash, limit.hashCode);
    _$hash = $jc(_$hash, mode.hashCode);
    _$hash = $jc(_$hash, includeArchives.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SemanticSearchRequest')
          ..add('query', query)
          ..add('scope', scope)
          ..add('limit', limit)
          ..add('mode', mode)
          ..add('includeArchives', includeArchives))
        .toString();
  }
}

class SemanticSearchRequestBuilder
    implements Builder<SemanticSearchRequest, SemanticSearchRequestBuilder> {
  _$SemanticSearchRequest? _$v;

  String? _query;
  String? get query => _$this._query;
  set query(String? query) => _$this._query = query;

  String? _scope;
  String? get scope => _$this._scope;
  set scope(String? scope) => _$this._scope = scope;

  int? _limit;
  int? get limit => _$this._limit;
  set limit(int? limit) => _$this._limit = limit;

  String? _mode;
  String? get mode => _$this._mode;
  set mode(String? mode) => _$this._mode = mode;

  bool? _includeArchives;
  bool? get includeArchives => _$this._includeArchives;
  set includeArchives(bool? includeArchives) =>
      _$this._includeArchives = includeArchives;

  SemanticSearchRequestBuilder() {
    SemanticSearchRequest._defaults(this);
  }

  SemanticSearchRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _query = $v.query;
      _scope = $v.scope;
      _limit = $v.limit;
      _mode = $v.mode;
      _includeArchives = $v.includeArchives;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SemanticSearchRequest other) {
    _$v = other as _$SemanticSearchRequest;
  }

  @override
  void update(void Function(SemanticSearchRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SemanticSearchRequest build() => _build();

  _$SemanticSearchRequest _build() {
    final _$result = _$v ??
        _$SemanticSearchRequest._(
          query: BuiltValueNullFieldError.checkNotNull(
              query, r'SemanticSearchRequest', 'query'),
          scope: scope,
          limit: limit,
          mode: mode,
          includeArchives: includeArchives,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
