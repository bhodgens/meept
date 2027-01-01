// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'update_description_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$UpdateDescriptionRequest extends UpdateDescriptionRequest {
  @override
  final String id;
  @override
  final String description;

  factory _$UpdateDescriptionRequest(
          [void Function(UpdateDescriptionRequestBuilder)? updates]) =>
      (UpdateDescriptionRequestBuilder()..update(updates))._build();

  _$UpdateDescriptionRequest._({required this.id, required this.description})
      : super._();
  @override
  UpdateDescriptionRequest rebuild(
          void Function(UpdateDescriptionRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  UpdateDescriptionRequestBuilder toBuilder() =>
      UpdateDescriptionRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is UpdateDescriptionRequest &&
        id == other.id &&
        description == other.description;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, description.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'UpdateDescriptionRequest')
          ..add('id', id)
          ..add('description', description))
        .toString();
  }
}

class UpdateDescriptionRequestBuilder
    implements
        Builder<UpdateDescriptionRequest, UpdateDescriptionRequestBuilder> {
  _$UpdateDescriptionRequest? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _description;
  String? get description => _$this._description;
  set description(String? description) => _$this._description = description;

  UpdateDescriptionRequestBuilder() {
    UpdateDescriptionRequest._defaults(this);
  }

  UpdateDescriptionRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _description = $v.description;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(UpdateDescriptionRequest other) {
    _$v = other as _$UpdateDescriptionRequest;
  }

  @override
  void update(void Function(UpdateDescriptionRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  UpdateDescriptionRequest build() => _build();

  _$UpdateDescriptionRequest _build() {
    final _$result = _$v ??
        _$UpdateDescriptionRequest._(
          id: BuiltValueNullFieldError.checkNotNull(
              id, r'UpdateDescriptionRequest', 'id'),
          description: BuiltValueNullFieldError.checkNotNull(
              description, r'UpdateDescriptionRequest', 'description'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
