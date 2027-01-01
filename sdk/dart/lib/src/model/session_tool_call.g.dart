// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'session_tool_call.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SessionToolCall extends SessionToolCall {
  @override
  final String? toolName;
  @override
  final String? arguments;
  @override
  final String? timestamp;

  factory _$SessionToolCall([void Function(SessionToolCallBuilder)? updates]) =>
      (SessionToolCallBuilder()..update(updates))._build();

  _$SessionToolCall._({this.toolName, this.arguments, this.timestamp})
      : super._();
  @override
  SessionToolCall rebuild(void Function(SessionToolCallBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SessionToolCallBuilder toBuilder() => SessionToolCallBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SessionToolCall &&
        toolName == other.toolName &&
        arguments == other.arguments &&
        timestamp == other.timestamp;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, toolName.hashCode);
    _$hash = $jc(_$hash, arguments.hashCode);
    _$hash = $jc(_$hash, timestamp.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SessionToolCall')
          ..add('toolName', toolName)
          ..add('arguments', arguments)
          ..add('timestamp', timestamp))
        .toString();
  }
}

class SessionToolCallBuilder
    implements Builder<SessionToolCall, SessionToolCallBuilder> {
  _$SessionToolCall? _$v;

  String? _toolName;
  String? get toolName => _$this._toolName;
  set toolName(String? toolName) => _$this._toolName = toolName;

  String? _arguments;
  String? get arguments => _$this._arguments;
  set arguments(String? arguments) => _$this._arguments = arguments;

  String? _timestamp;
  String? get timestamp => _$this._timestamp;
  set timestamp(String? timestamp) => _$this._timestamp = timestamp;

  SessionToolCallBuilder() {
    SessionToolCall._defaults(this);
  }

  SessionToolCallBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _toolName = $v.toolName;
      _arguments = $v.arguments;
      _timestamp = $v.timestamp;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SessionToolCall other) {
    _$v = other as _$SessionToolCall;
  }

  @override
  void update(void Function(SessionToolCallBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SessionToolCall build() => _build();

  _$SessionToolCall _build() {
    final _$result = _$v ??
        _$SessionToolCall._(
          toolName: toolName,
          arguments: arguments,
          timestamp: timestamp,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
