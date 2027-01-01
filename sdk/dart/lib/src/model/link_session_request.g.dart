// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'link_session_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$LinkSessionRequest extends LinkSessionRequest {
  @override
  final String taskId;
  @override
  final String sessionId;

  factory _$LinkSessionRequest(
          [void Function(LinkSessionRequestBuilder)? updates]) =>
      (LinkSessionRequestBuilder()..update(updates))._build();

  _$LinkSessionRequest._({required this.taskId, required this.sessionId})
      : super._();
  @override
  LinkSessionRequest rebuild(
          void Function(LinkSessionRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  LinkSessionRequestBuilder toBuilder() =>
      LinkSessionRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is LinkSessionRequest &&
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
    return (newBuiltValueToStringHelper(r'LinkSessionRequest')
          ..add('taskId', taskId)
          ..add('sessionId', sessionId))
        .toString();
  }
}

class LinkSessionRequestBuilder
    implements Builder<LinkSessionRequest, LinkSessionRequestBuilder> {
  _$LinkSessionRequest? _$v;

  String? _taskId;
  String? get taskId => _$this._taskId;
  set taskId(String? taskId) => _$this._taskId = taskId;

  String? _sessionId;
  String? get sessionId => _$this._sessionId;
  set sessionId(String? sessionId) => _$this._sessionId = sessionId;

  LinkSessionRequestBuilder() {
    LinkSessionRequest._defaults(this);
  }

  LinkSessionRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _taskId = $v.taskId;
      _sessionId = $v.sessionId;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(LinkSessionRequest other) {
    _$v = other as _$LinkSessionRequest;
  }

  @override
  void update(void Function(LinkSessionRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  LinkSessionRequest build() => _build();

  _$LinkSessionRequest _build() {
    final _$result = _$v ??
        _$LinkSessionRequest._(
          taskId: BuiltValueNullFieldError.checkNotNull(
              taskId, r'LinkSessionRequest', 'taskId'),
          sessionId: BuiltValueNullFieldError.checkNotNull(
              sessionId, r'LinkSessionRequest', 'sessionId'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
