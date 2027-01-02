// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'list_sessions_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ListSessionsRequest extends ListSessionsRequest {
  @override
  final int? limit;
  @override
  final String? designation;
  @override
  final String? originAny;
  @override
  final String? endReason;
  @override
  final bool? includeArchives;

  factory _$ListSessionsRequest(
          [void Function(ListSessionsRequestBuilder)? updates]) =>
      (ListSessionsRequestBuilder()..update(updates))._build();

  _$ListSessionsRequest._(
      {this.limit,
      this.designation,
      this.originAny,
      this.endReason,
      this.includeArchives})
      : super._();
  @override
  ListSessionsRequest rebuild(
          void Function(ListSessionsRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ListSessionsRequestBuilder toBuilder() =>
      ListSessionsRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ListSessionsRequest &&
        limit == other.limit &&
        designation == other.designation &&
        originAny == other.originAny &&
        endReason == other.endReason &&
        includeArchives == other.includeArchives;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, limit.hashCode);
    _$hash = $jc(_$hash, designation.hashCode);
    _$hash = $jc(_$hash, originAny.hashCode);
    _$hash = $jc(_$hash, endReason.hashCode);
    _$hash = $jc(_$hash, includeArchives.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ListSessionsRequest')
          ..add('limit', limit)
          ..add('designation', designation)
          ..add('originAny', originAny)
          ..add('endReason', endReason)
          ..add('includeArchives', includeArchives))
        .toString();
  }
}

class ListSessionsRequestBuilder
    implements Builder<ListSessionsRequest, ListSessionsRequestBuilder> {
  _$ListSessionsRequest? _$v;

  int? _limit;
  int? get limit => _$this._limit;
  set limit(int? limit) => _$this._limit = limit;

  String? _designation;
  String? get designation => _$this._designation;
  set designation(String? designation) => _$this._designation = designation;

  String? _originAny;
  String? get originAny => _$this._originAny;
  set originAny(String? originAny) => _$this._originAny = originAny;

  String? _endReason;
  String? get endReason => _$this._endReason;
  set endReason(String? endReason) => _$this._endReason = endReason;

  bool? _includeArchives;
  bool? get includeArchives => _$this._includeArchives;
  set includeArchives(bool? includeArchives) =>
      _$this._includeArchives = includeArchives;

  ListSessionsRequestBuilder() {
    ListSessionsRequest._defaults(this);
  }

  ListSessionsRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _limit = $v.limit;
      _designation = $v.designation;
      _originAny = $v.originAny;
      _endReason = $v.endReason;
      _includeArchives = $v.includeArchives;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ListSessionsRequest other) {
    _$v = other as _$ListSessionsRequest;
  }

  @override
  void update(void Function(ListSessionsRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ListSessionsRequest build() => _build();

  _$ListSessionsRequest _build() {
    final _$result = _$v ??
        _$ListSessionsRequest._(
          limit: limit,
          designation: designation,
          originAny: originAny,
          endReason: endReason,
          includeArchives: includeArchives,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
