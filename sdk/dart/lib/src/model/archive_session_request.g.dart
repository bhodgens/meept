// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'archive_session_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ArchiveSessionRequest extends ArchiveSessionRequest {
  @override
  final String id;
  @override
  final bool archived;

  factory _$ArchiveSessionRequest(
          [void Function(ArchiveSessionRequestBuilder)? updates]) =>
      (ArchiveSessionRequestBuilder()..update(updates))._build();

  _$ArchiveSessionRequest._({required this.id, required this.archived})
      : super._();
  @override
  ArchiveSessionRequest rebuild(
          void Function(ArchiveSessionRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ArchiveSessionRequestBuilder toBuilder() =>
      ArchiveSessionRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ArchiveSessionRequest &&
        id == other.id &&
        archived == other.archived;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, archived.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ArchiveSessionRequest')
          ..add('id', id)
          ..add('archived', archived))
        .toString();
  }
}

class ArchiveSessionRequestBuilder
    implements Builder<ArchiveSessionRequest, ArchiveSessionRequestBuilder> {
  _$ArchiveSessionRequest? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  bool? _archived;
  bool? get archived => _$this._archived;
  set archived(bool? archived) => _$this._archived = archived;

  ArchiveSessionRequestBuilder() {
    ArchiveSessionRequest._defaults(this);
  }

  ArchiveSessionRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _archived = $v.archived;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ArchiveSessionRequest other) {
    _$v = other as _$ArchiveSessionRequest;
  }

  @override
  void update(void Function(ArchiveSessionRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ArchiveSessionRequest build() => _build();

  _$ArchiveSessionRequest _build() {
    final _$result = _$v ??
        _$ArchiveSessionRequest._(
          id: BuiltValueNullFieldError.checkNotNull(
              id, r'ArchiveSessionRequest', 'id'),
          archived: BuiltValueNullFieldError.checkNotNull(
              archived, r'ArchiveSessionRequest', 'archived'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
