// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'upload.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$Upload extends Upload {
  @override
  final String id;
  @override
  final String path;
  @override
  final String mimeType;
  @override
  final int sizeBytes;
  @override
  final int? width;
  @override
  final int? height;
  @override
  final String createdAt;
  @override
  final int refCount;

  factory _$Upload([void Function(UploadBuilder)? updates]) =>
      (UploadBuilder()..update(updates))._build();

  _$Upload._(
      {required this.id,
      required this.path,
      required this.mimeType,
      required this.sizeBytes,
      this.width,
      this.height,
      required this.createdAt,
      required this.refCount})
      : super._();
  @override
  Upload rebuild(void Function(UploadBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  UploadBuilder toBuilder() => UploadBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is Upload &&
        id == other.id &&
        path == other.path &&
        mimeType == other.mimeType &&
        sizeBytes == other.sizeBytes &&
        width == other.width &&
        height == other.height &&
        createdAt == other.createdAt &&
        refCount == other.refCount;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, path.hashCode);
    _$hash = $jc(_$hash, mimeType.hashCode);
    _$hash = $jc(_$hash, sizeBytes.hashCode);
    _$hash = $jc(_$hash, width.hashCode);
    _$hash = $jc(_$hash, height.hashCode);
    _$hash = $jc(_$hash, createdAt.hashCode);
    _$hash = $jc(_$hash, refCount.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'Upload')
          ..add('id', id)
          ..add('path', path)
          ..add('mimeType', mimeType)
          ..add('sizeBytes', sizeBytes)
          ..add('width', width)
          ..add('height', height)
          ..add('createdAt', createdAt)
          ..add('refCount', refCount))
        .toString();
  }
}

class UploadBuilder implements Builder<Upload, UploadBuilder> {
  _$Upload? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _path;
  String? get path => _$this._path;
  set path(String? path) => _$this._path = path;

  String? _mimeType;
  String? get mimeType => _$this._mimeType;
  set mimeType(String? mimeType) => _$this._mimeType = mimeType;

  int? _sizeBytes;
  int? get sizeBytes => _$this._sizeBytes;
  set sizeBytes(int? sizeBytes) => _$this._sizeBytes = sizeBytes;

  int? _width;
  int? get width => _$this._width;
  set width(int? width) => _$this._width = width;

  int? _height;
  int? get height => _$this._height;
  set height(int? height) => _$this._height = height;

  String? _createdAt;
  String? get createdAt => _$this._createdAt;
  set createdAt(String? createdAt) => _$this._createdAt = createdAt;

  int? _refCount;
  int? get refCount => _$this._refCount;
  set refCount(int? refCount) => _$this._refCount = refCount;

  UploadBuilder() {
    Upload._defaults(this);
  }

  UploadBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _path = $v.path;
      _mimeType = $v.mimeType;
      _sizeBytes = $v.sizeBytes;
      _width = $v.width;
      _height = $v.height;
      _createdAt = $v.createdAt;
      _refCount = $v.refCount;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(Upload other) {
    _$v = other as _$Upload;
  }

  @override
  void update(void Function(UploadBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  Upload build() => _build();

  _$Upload _build() {
    final _$result = _$v ??
        _$Upload._(
          id: BuiltValueNullFieldError.checkNotNull(id, r'Upload', 'id'),
          path: BuiltValueNullFieldError.checkNotNull(path, r'Upload', 'path'),
          mimeType: BuiltValueNullFieldError.checkNotNull(
              mimeType, r'Upload', 'mimeType'),
          sizeBytes: BuiltValueNullFieldError.checkNotNull(
              sizeBytes, r'Upload', 'sizeBytes'),
          width: width,
          height: height,
          createdAt: BuiltValueNullFieldError.checkNotNull(
              createdAt, r'Upload', 'createdAt'),
          refCount: BuiltValueNullFieldError.checkNotNull(
              refCount, r'Upload', 'refCount'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
