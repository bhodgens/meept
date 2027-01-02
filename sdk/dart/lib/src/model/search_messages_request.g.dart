// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'search_messages_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SearchMessagesRequest extends SearchMessagesRequest {
  @override
  final String query;
  @override
  final int? limit;

  factory _$SearchMessagesRequest(
          [void Function(SearchMessagesRequestBuilder)? updates]) =>
      (SearchMessagesRequestBuilder()..update(updates))._build();

  _$SearchMessagesRequest._({required this.query, this.limit}) : super._();
  @override
  SearchMessagesRequest rebuild(
          void Function(SearchMessagesRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SearchMessagesRequestBuilder toBuilder() =>
      SearchMessagesRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SearchMessagesRequest &&
        query == other.query &&
        limit == other.limit;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, query.hashCode);
    _$hash = $jc(_$hash, limit.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SearchMessagesRequest')
          ..add('query', query)
          ..add('limit', limit))
        .toString();
  }
}

class SearchMessagesRequestBuilder
    implements Builder<SearchMessagesRequest, SearchMessagesRequestBuilder> {
  _$SearchMessagesRequest? _$v;

  String? _query;
  String? get query => _$this._query;
  set query(String? query) => _$this._query = query;

  int? _limit;
  int? get limit => _$this._limit;
  set limit(int? limit) => _$this._limit = limit;

  SearchMessagesRequestBuilder() {
    SearchMessagesRequest._defaults(this);
  }

  SearchMessagesRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _query = $v.query;
      _limit = $v.limit;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SearchMessagesRequest other) {
    _$v = other as _$SearchMessagesRequest;
  }

  @override
  void update(void Function(SearchMessagesRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SearchMessagesRequest build() => _build();

  _$SearchMessagesRequest _build() {
    final _$result = _$v ??
        _$SearchMessagesRequest._(
          query: BuiltValueNullFieldError.checkNotNull(
              query, r'SearchMessagesRequest', 'query'),
          limit: limit,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
