// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'get_step_by_id_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$GetStepByIDRequest extends GetStepByIDRequest {
  @override
  final String id;

  factory _$GetStepByIDRequest(
          [void Function(GetStepByIDRequestBuilder)? updates]) =>
      (GetStepByIDRequestBuilder()..update(updates))._build();

  _$GetStepByIDRequest._({required this.id}) : super._();
  @override
  GetStepByIDRequest rebuild(
          void Function(GetStepByIDRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  GetStepByIDRequestBuilder toBuilder() =>
      GetStepByIDRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is GetStepByIDRequest && id == other.id;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'GetStepByIDRequest')..add('id', id))
        .toString();
  }
}

class GetStepByIDRequestBuilder
    implements Builder<GetStepByIDRequest, GetStepByIDRequestBuilder> {
  _$GetStepByIDRequest? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  GetStepByIDRequestBuilder() {
    GetStepByIDRequest._defaults(this);
  }

  GetStepByIDRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(GetStepByIDRequest other) {
    _$v = other as _$GetStepByIDRequest;
  }

  @override
  void update(void Function(GetStepByIDRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  GetStepByIDRequest build() => _build();

  _$GetStepByIDRequest _build() {
    final _$result = _$v ??
        _$GetStepByIDRequest._(
          id: BuiltValueNullFieldError.checkNotNull(
              id, r'GetStepByIDRequest', 'id'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
