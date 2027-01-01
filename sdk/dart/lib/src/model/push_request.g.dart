// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushRequest extends PushRequest {
  @override
  final String? sessionIDs;
  @override
  final String? source_;
  @override
  final JsonObject? type;
  @override
  final String? content;
  @override
  final JsonObject? priority;

  factory _$PushRequest([void Function(PushRequestBuilder)? updates]) =>
      (PushRequestBuilder()..update(updates))._build();

  _$PushRequest._(
      {this.sessionIDs, this.source_, this.type, this.content, this.priority})
      : super._();
  @override
  PushRequest rebuild(void Function(PushRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushRequestBuilder toBuilder() => PushRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushRequest &&
        sessionIDs == other.sessionIDs &&
        source_ == other.source_ &&
        type == other.type &&
        content == other.content &&
        priority == other.priority;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, sessionIDs.hashCode);
    _$hash = $jc(_$hash, source_.hashCode);
    _$hash = $jc(_$hash, type.hashCode);
    _$hash = $jc(_$hash, content.hashCode);
    _$hash = $jc(_$hash, priority.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushRequest')
          ..add('sessionIDs', sessionIDs)
          ..add('source_', source_)
          ..add('type', type)
          ..add('content', content)
          ..add('priority', priority))
        .toString();
  }
}

class PushRequestBuilder implements Builder<PushRequest, PushRequestBuilder> {
  _$PushRequest? _$v;

  String? _sessionIDs;
  String? get sessionIDs => _$this._sessionIDs;
  set sessionIDs(String? sessionIDs) => _$this._sessionIDs = sessionIDs;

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

  PushRequestBuilder() {
    PushRequest._defaults(this);
  }

  PushRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _sessionIDs = $v.sessionIDs;
      _source_ = $v.source_;
      _type = $v.type;
      _content = $v.content;
      _priority = $v.priority;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushRequest other) {
    _$v = other as _$PushRequest;
  }

  @override
  void update(void Function(PushRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushRequest build() => _build();

  _$PushRequest _build() {
    final _$result = _$v ??
        _$PushRequest._(
          sessionIDs: sessionIDs,
          source_: source_,
          type: type,
          content: content,
          priority: priority,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
