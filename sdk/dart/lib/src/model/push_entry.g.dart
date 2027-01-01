// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_entry.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushEntry extends PushEntry {
  @override
  final String id;
  @override
  final String sessionId;
  @override
  final String source_;
  @override
  final JsonObject type;
  @override
  final String content;
  @override
  final JsonObject priority;
  @override
  final String timestamp;
  @override
  final bool delivered;

  factory _$PushEntry([void Function(PushEntryBuilder)? updates]) =>
      (PushEntryBuilder()..update(updates))._build();

  _$PushEntry._(
      {required this.id,
      required this.sessionId,
      required this.source_,
      required this.type,
      required this.content,
      required this.priority,
      required this.timestamp,
      required this.delivered})
      : super._();
  @override
  PushEntry rebuild(void Function(PushEntryBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushEntryBuilder toBuilder() => PushEntryBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushEntry &&
        id == other.id &&
        sessionId == other.sessionId &&
        source_ == other.source_ &&
        type == other.type &&
        content == other.content &&
        priority == other.priority &&
        timestamp == other.timestamp &&
        delivered == other.delivered;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, sessionId.hashCode);
    _$hash = $jc(_$hash, source_.hashCode);
    _$hash = $jc(_$hash, type.hashCode);
    _$hash = $jc(_$hash, content.hashCode);
    _$hash = $jc(_$hash, priority.hashCode);
    _$hash = $jc(_$hash, timestamp.hashCode);
    _$hash = $jc(_$hash, delivered.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushEntry')
          ..add('id', id)
          ..add('sessionId', sessionId)
          ..add('source_', source_)
          ..add('type', type)
          ..add('content', content)
          ..add('priority', priority)
          ..add('timestamp', timestamp)
          ..add('delivered', delivered))
        .toString();
  }
}

class PushEntryBuilder implements Builder<PushEntry, PushEntryBuilder> {
  _$PushEntry? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _sessionId;
  String? get sessionId => _$this._sessionId;
  set sessionId(String? sessionId) => _$this._sessionId = sessionId;

  String? _source_;
  String? get source_ => _$this._source_;
  set source_(String? source_) => _$this._source_ = source_;

  JsonObject? _type;
  JsonObject? get type => _$this._type;
  set type(JsonObject? type) => _$this._type = type;

  String? _content;
  String? get content => _$this._content;
  set content(String? content) => _$this._content = content;

  JsonObject? _priority;
  JsonObject? get priority => _$this._priority;
  set priority(JsonObject? priority) => _$this._priority = priority;

  String? _timestamp;
  String? get timestamp => _$this._timestamp;
  set timestamp(String? timestamp) => _$this._timestamp = timestamp;

  bool? _delivered;
  bool? get delivered => _$this._delivered;
  set delivered(bool? delivered) => _$this._delivered = delivered;

  PushEntryBuilder() {
    PushEntry._defaults(this);
  }

  PushEntryBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _sessionId = $v.sessionId;
      _source_ = $v.source_;
      _type = $v.type;
      _content = $v.content;
      _priority = $v.priority;
      _timestamp = $v.timestamp;
      _delivered = $v.delivered;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushEntry other) {
    _$v = other as _$PushEntry;
  }

  @override
  void update(void Function(PushEntryBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushEntry build() => _build();

  _$PushEntry _build() {
    final _$result = _$v ??
        _$PushEntry._(
          id: BuiltValueNullFieldError.checkNotNull(id, r'PushEntry', 'id'),
          sessionId: BuiltValueNullFieldError.checkNotNull(
              sessionId, r'PushEntry', 'sessionId'),
          source_: BuiltValueNullFieldError.checkNotNull(
              source_, r'PushEntry', 'source_'),
          type:
              BuiltValueNullFieldError.checkNotNull(type, r'PushEntry', 'type'),
          content: BuiltValueNullFieldError.checkNotNull(
              content, r'PushEntry', 'content'),
          priority: BuiltValueNullFieldError.checkNotNull(
              priority, r'PushEntry', 'priority'),
          timestamp: BuiltValueNullFieldError.checkNotNull(
              timestamp, r'PushEntry', 'timestamp'),
          delivered: BuiltValueNullFieldError.checkNotNull(
              delivered, r'PushEntry', 'delivered'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
