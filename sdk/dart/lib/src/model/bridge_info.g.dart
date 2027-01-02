// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'bridge_info.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$BridgeInfo extends BridgeInfo {
  @override
  final String id;
  @override
  final String content;
  @override
  final bool verified;
  @override
  final String? evidenceIds;
  @override
  final int evidenceCount;
  @override
  final String? createdAt;
  @override
  final String? entity;
  @override
  final String? metadata;

  factory _$BridgeInfo([void Function(BridgeInfoBuilder)? updates]) =>
      (BridgeInfoBuilder()..update(updates))._build();

  _$BridgeInfo._(
      {required this.id,
      required this.content,
      required this.verified,
      this.evidenceIds,
      required this.evidenceCount,
      this.createdAt,
      this.entity,
      this.metadata})
      : super._();
  @override
  BridgeInfo rebuild(void Function(BridgeInfoBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  BridgeInfoBuilder toBuilder() => BridgeInfoBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is BridgeInfo &&
        id == other.id &&
        content == other.content &&
        verified == other.verified &&
        evidenceIds == other.evidenceIds &&
        evidenceCount == other.evidenceCount &&
        createdAt == other.createdAt &&
        entity == other.entity &&
        metadata == other.metadata;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, content.hashCode);
    _$hash = $jc(_$hash, verified.hashCode);
    _$hash = $jc(_$hash, evidenceIds.hashCode);
    _$hash = $jc(_$hash, evidenceCount.hashCode);
    _$hash = $jc(_$hash, createdAt.hashCode);
    _$hash = $jc(_$hash, entity.hashCode);
    _$hash = $jc(_$hash, metadata.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'BridgeInfo')
          ..add('id', id)
          ..add('content', content)
          ..add('verified', verified)
          ..add('evidenceIds', evidenceIds)
          ..add('evidenceCount', evidenceCount)
          ..add('createdAt', createdAt)
          ..add('entity', entity)
          ..add('metadata', metadata))
        .toString();
  }
}

class BridgeInfoBuilder implements Builder<BridgeInfo, BridgeInfoBuilder> {
  _$BridgeInfo? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _content;
  String? get content => _$this._content;
  set content(String? content) => _$this._content = content;

  bool? _verified;
  bool? get verified => _$this._verified;
  set verified(bool? verified) => _$this._verified = verified;

  String? _evidenceIds;
  String? get evidenceIds => _$this._evidenceIds;
  set evidenceIds(String? evidenceIds) => _$this._evidenceIds = evidenceIds;

  int? _evidenceCount;
  int? get evidenceCount => _$this._evidenceCount;
  set evidenceCount(int? evidenceCount) =>
      _$this._evidenceCount = evidenceCount;

  String? _createdAt;
  String? get createdAt => _$this._createdAt;
  set createdAt(String? createdAt) => _$this._createdAt = createdAt;

  String? _entity;
  String? get entity => _$this._entity;
  set entity(String? entity) => _$this._entity = entity;

  String? _metadata;
  String? get metadata => _$this._metadata;
  set metadata(String? metadata) => _$this._metadata = metadata;

  BridgeInfoBuilder() {
    BridgeInfo._defaults(this);
  }

  BridgeInfoBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _content = $v.content;
      _verified = $v.verified;
      _evidenceIds = $v.evidenceIds;
      _evidenceCount = $v.evidenceCount;
      _createdAt = $v.createdAt;
      _entity = $v.entity;
      _metadata = $v.metadata;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(BridgeInfo other) {
    _$v = other as _$BridgeInfo;
  }

  @override
  void update(void Function(BridgeInfoBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  BridgeInfo build() => _build();

  _$BridgeInfo _build() {
    final _$result = _$v ??
        _$BridgeInfo._(
          id: BuiltValueNullFieldError.checkNotNull(id, r'BridgeInfo', 'id'),
          content: BuiltValueNullFieldError.checkNotNull(
              content, r'BridgeInfo', 'content'),
          verified: BuiltValueNullFieldError.checkNotNull(
              verified, r'BridgeInfo', 'verified'),
          evidenceIds: evidenceIds,
          evidenceCount: BuiltValueNullFieldError.checkNotNull(
              evidenceCount, r'BridgeInfo', 'evidenceCount'),
          createdAt: createdAt,
          entity: entity,
          metadata: metadata,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
