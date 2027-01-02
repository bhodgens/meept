// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'chat_submit_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ChatSubmitRequest extends ChatSubmitRequest {
  @override
  final String message;
  @override
  final String? sessionId;
  @override
  final String? conversationId;
  @override
  final String? agentId;
  @override
  final String? sourceClient;
  @override
  final BuiltList<String>? parts;
  @override
  final String? model;
  @override
  final String? turnId;

  factory _$ChatSubmitRequest(
          [void Function(ChatSubmitRequestBuilder)? updates]) =>
      (ChatSubmitRequestBuilder()..update(updates))._build();

  _$ChatSubmitRequest._(
      {required this.message,
      this.sessionId,
      this.conversationId,
      this.agentId,
      this.sourceClient,
      this.parts,
      this.model,
      this.turnId})
      : super._();
  @override
  ChatSubmitRequest rebuild(void Function(ChatSubmitRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ChatSubmitRequestBuilder toBuilder() =>
      ChatSubmitRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ChatSubmitRequest &&
        message == other.message &&
        sessionId == other.sessionId &&
        conversationId == other.conversationId &&
        agentId == other.agentId &&
        sourceClient == other.sourceClient &&
        parts == other.parts &&
        model == other.model &&
        turnId == other.turnId;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, message.hashCode);
    _$hash = $jc(_$hash, sessionId.hashCode);
    _$hash = $jc(_$hash, conversationId.hashCode);
    _$hash = $jc(_$hash, agentId.hashCode);
    _$hash = $jc(_$hash, sourceClient.hashCode);
    _$hash = $jc(_$hash, parts.hashCode);
    _$hash = $jc(_$hash, model.hashCode);
    _$hash = $jc(_$hash, turnId.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ChatSubmitRequest')
          ..add('message', message)
          ..add('sessionId', sessionId)
          ..add('conversationId', conversationId)
          ..add('agentId', agentId)
          ..add('sourceClient', sourceClient)
          ..add('parts', parts)
          ..add('model', model)
          ..add('turnId', turnId))
        .toString();
  }
}

class ChatSubmitRequestBuilder
    implements Builder<ChatSubmitRequest, ChatSubmitRequestBuilder> {
  _$ChatSubmitRequest? _$v;

  String? _message;
  String? get message => _$this._message;
  set message(String? message) => _$this._message = message;

  String? _sessionId;
  String? get sessionId => _$this._sessionId;
  set sessionId(String? sessionId) => _$this._sessionId = sessionId;

  String? _conversationId;
  String? get conversationId => _$this._conversationId;
  set conversationId(String? conversationId) =>
      _$this._conversationId = conversationId;

  String? _agentId;
  String? get agentId => _$this._agentId;
  set agentId(String? agentId) => _$this._agentId = agentId;

  String? _sourceClient;
  String? get sourceClient => _$this._sourceClient;
  set sourceClient(String? sourceClient) => _$this._sourceClient = sourceClient;

  ListBuilder<String>? _parts;
  ListBuilder<String> get parts => _$this._parts ??= ListBuilder<String>();
  set parts(ListBuilder<String>? parts) => _$this._parts = parts;

  String? _model;
  String? get model => _$this._model;
  set model(String? model) => _$this._model = model;

  String? _turnId;
  String? get turnId => _$this._turnId;
  set turnId(String? turnId) => _$this._turnId = turnId;

  ChatSubmitRequestBuilder() {
    ChatSubmitRequest._defaults(this);
  }

  ChatSubmitRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _message = $v.message;
      _sessionId = $v.sessionId;
      _conversationId = $v.conversationId;
      _agentId = $v.agentId;
      _sourceClient = $v.sourceClient;
      _parts = $v.parts?.toBuilder();
      _model = $v.model;
      _turnId = $v.turnId;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ChatSubmitRequest other) {
    _$v = other as _$ChatSubmitRequest;
  }

  @override
  void update(void Function(ChatSubmitRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ChatSubmitRequest build() => _build();

  _$ChatSubmitRequest _build() {
    _$ChatSubmitRequest _$result;
    try {
      _$result = _$v ??
          _$ChatSubmitRequest._(
            message: BuiltValueNullFieldError.checkNotNull(
                message, r'ChatSubmitRequest', 'message'),
            sessionId: sessionId,
            conversationId: conversationId,
            agentId: agentId,
            sourceClient: sourceClient,
            parts: _parts?.build(),
            model: model,
            turnId: turnId,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'parts';
        _parts?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'ChatSubmitRequest', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
