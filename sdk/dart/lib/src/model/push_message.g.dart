// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_message.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushMessage extends PushMessage {
  @override
  final String sessionId;
  @override
  final String source_;
  @override
  final String? channelId;
  @override
  final JsonObject type;
  @override
  final JsonObject priority;
  @override
  final String content;
  @override
  final String timestamp;
  @override
  final String? metadata;

  factory _$PushMessage([void Function(PushMessageBuilder)? updates]) =>
      (PushMessageBuilder()..update(updates))._build();

  _$PushMessage._(
      {required this.sessionId,
      required this.source_,
      this.channelId,
      required this.type,
      required this.priority,
      required this.content,
      required this.timestamp,
      this.metadata})
      : super._();
  @override
  PushMessage rebuild(void Function(PushMessageBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushMessageBuilder toBuilder() => PushMessageBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushMessage &&
        sessionId == other.sessionId &&
        source_ == other.source_ &&
        channelId == other.channelId &&
        type == other.type &&
        priority == other.priority &&
        content == other.content &&
        timestamp == other.timestamp &&
        metadata == other.metadata;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, sessionId.hashCode);
    _$hash = $jc(_$hash, source_.hashCode);
    _$hash = $jc(_$hash, channelId.hashCode);
    _$hash = $jc(_$hash, type.hashCode);
    _$hash = $jc(_$hash, priority.hashCode);
    _$hash = $jc(_$hash, content.hashCode);
    _$hash = $jc(_$hash, timestamp.hashCode);
    _$hash = $jc(_$hash, metadata.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushMessage')
          ..add('sessionId', sessionId)
          ..add('source_', source_)
          ..add('channelId', channelId)
          ..add('type', type)
          ..add('priority', priority)
          ..add('content', content)
          ..add('timestamp', timestamp)
          ..add('metadata', metadata))
        .toString();
  }
}

class PushMessageBuilder implements Builder<PushMessage, PushMessageBuilder> {
  _$PushMessage? _$v;

  String? _sessionId;
  String? get sessionId => _$this._sessionId;
  set sessionId(String? sessionId) => _$this._sessionId = sessionId;

  String? _source_;
  String? get source_ => _$this._source_;
  set source_(String? source_) => _$this._source_ = source_;

  String? _channelId;
  String? get channelId => _$this._channelId;
  set channelId(String? channelId) => _$this._channelId = channelId;

  JsonObject? _type;
  JsonObject? get type => _$this._type;
  set type(JsonObject? type) => _$this._type = type;

  JsonObject? _priority;
  JsonObject? get priority => _$this._priority;
  set priority(JsonObject? priority) => _$this._priority = priority;

  String? _content;
  String? get content => _$this._content;
  set content(String? content) => _$this._content = content;

  String? _timestamp;
  String? get timestamp => _$this._timestamp;
  set timestamp(String? timestamp) => _$this._timestamp = timestamp;

  String? _metadata;
  String? get metadata => _$this._metadata;
  set metadata(String? metadata) => _$this._metadata = metadata;

  PushMessageBuilder() {
    PushMessage._defaults(this);
  }

  PushMessageBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _sessionId = $v.sessionId;
      _source_ = $v.source_;
      _channelId = $v.channelId;
      _type = $v.type;
      _priority = $v.priority;
      _content = $v.content;
      _timestamp = $v.timestamp;
      _metadata = $v.metadata;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushMessage other) {
    _$v = other as _$PushMessage;
  }

  @override
  void update(void Function(PushMessageBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushMessage build() => _build();

  _$PushMessage _build() {
    final _$result = _$v ??
        _$PushMessage._(
          sessionId: BuiltValueNullFieldError.checkNotNull(
              sessionId, r'PushMessage', 'sessionId'),
          source_: BuiltValueNullFieldError.checkNotNull(
              source_, r'PushMessage', 'source_'),
          channelId: channelId,
          type: BuiltValueNullFieldError.checkNotNull(
              type, r'PushMessage', 'type'),
          priority: BuiltValueNullFieldError.checkNotNull(
              priority, r'PushMessage', 'priority'),
          content: BuiltValueNullFieldError.checkNotNull(
              content, r'PushMessage', 'content'),
          timestamp: BuiltValueNullFieldError.checkNotNull(
              timestamp, r'PushMessage', 'timestamp'),
          metadata: metadata,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
