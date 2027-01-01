// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'unlink_session_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$UnlinkSessionRequest extends UnlinkSessionRequest {
  @override
  final String taskId;
  @override
  final String sessionId;

  factory _$UnlinkSessionRequest(
          [void Function(UnlinkSessionRequestBuilder)? updates]) =>
      (UnlinkSessionRequestBuilder()..update(updates))._build();

  _$UnlinkSessionRequest._({required this.taskId, required this.sessionId})
      : super._();
  @override
  UnlinkSessionRequest rebuild(
          void Function(UnlinkSessionRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  UnlinkSessionRequestBuilder toBuilder() =>
      UnlinkSessionRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is UnlinkSessionRequest &&
        taskId == other.taskId &&
        sessionId == other.sessionId;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, taskId.hashCode);
    _$hash = $jc(_$hash, sessionId.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'UnlinkSessionRequest')
          ..add('taskId', taskId)
          ..add('sessionId', sessionId))
        .toString();
  }
}

class UnlinkSessionRequestBuilder
    implements Builder<UnlinkSessionRequest, UnlinkSessionRequestBuilder> {
  _$UnlinkSessionRequest? _$v;

  String? _taskId;
  String? get taskId => _$this._taskId;
  set taskId(String? taskId) => _$this._taskId = taskId;

  String? _sessionId;
  String? get sessionId => _$this._sessionId;
  set sessionId(String? sessionId) => _$this._sessionId = sessionId;

  UnlinkSessionRequestBuilder() {
    UnlinkSessionRequest._defaults(this);
  }

  UnlinkSessionRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _taskId = $v.taskId;
      _sessionId = $v.sessionId;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(UnlinkSessionRequest other) {
    _$v = other as _$UnlinkSessionRequest;
  }

  @override
  void update(void Function(UnlinkSessionRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  UnlinkSessionRequest build() => _build();

  _$UnlinkSessionRequest _build() {
    final _$result = _$v ??
        _$UnlinkSessionRequest._(
          taskId: BuiltValueNullFieldError.checkNotNull(
              taskId, r'UnlinkSessionRequest', 'taskId'),
          sessionId: BuiltValueNullFieldError.checkNotNull(
              sessionId, r'UnlinkSessionRequest', 'sessionId'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
