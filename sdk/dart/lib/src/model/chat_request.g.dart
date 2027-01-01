// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'chat_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ChatRequest extends ChatRequest {
  @override
  final String message;
  @override
  final BuiltList<String>? parts;
  @override
  final String conversationId;
  @override
  final String? agentId;
  @override
  final String? model;

  factory _$ChatRequest([void Function(ChatRequestBuilder)? updates]) =>
      (ChatRequestBuilder()..update(updates))._build();

  _$ChatRequest._(
      {required this.message,
      this.parts,
      required this.conversationId,
      this.agentId,
      this.model})
      : super._();
  @override
  ChatRequest rebuild(void Function(ChatRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ChatRequestBuilder toBuilder() => ChatRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ChatRequest &&
        message == other.message &&
        parts == other.parts &&
        conversationId == other.conversationId &&
        agentId == other.agentId &&
        model == other.model;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, message.hashCode);
    _$hash = $jc(_$hash, parts.hashCode);
    _$hash = $jc(_$hash, conversationId.hashCode);
    _$hash = $jc(_$hash, agentId.hashCode);
    _$hash = $jc(_$hash, model.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ChatRequest')
          ..add('message', message)
          ..add('parts', parts)
          ..add('conversationId', conversationId)
          ..add('agentId', agentId)
          ..add('model', model))
        .toString();
  }
}

class ChatRequestBuilder implements Builder<ChatRequest, ChatRequestBuilder> {
  _$ChatRequest? _$v;

  String? _message;
  String? get message => _$this._message;
  set message(String? message) => _$this._message = message;

  ListBuilder<String>? _parts;
  ListBuilder<String> get parts => _$this._parts ??= ListBuilder<String>();
  set parts(ListBuilder<String>? parts) => _$this._parts = parts;

  String? _conversationId;
  String? get conversationId => _$this._conversationId;
  set conversationId(String? conversationId) =>
      _$this._conversationId = conversationId;

  String? _agentId;
  String? get agentId => _$this._agentId;
  set agentId(String? agentId) => _$this._agentId = agentId;

  String? _model;
  String? get model => _$this._model;
  set model(String? model) => _$this._model = model;

  ChatRequestBuilder() {
    ChatRequest._defaults(this);
  }

  ChatRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _message = $v.message;
      _parts = $v.parts?.toBuilder();
      _conversationId = $v.conversationId;
      _agentId = $v.agentId;
      _model = $v.model;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ChatRequest other) {
    _$v = other as _$ChatRequest;
  }

  @override
  void update(void Function(ChatRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ChatRequest build() => _build();

  _$ChatRequest _build() {
    _$ChatRequest _$result;
    try {
      _$result = _$v ??
          _$ChatRequest._(
            message: BuiltValueNullFieldError.checkNotNull(
                message, r'ChatRequest', 'message'),
            parts: _parts?.build(),
            conversationId: BuiltValueNullFieldError.checkNotNull(
                conversationId, r'ChatRequest', 'conversationId'),
            agentId: agentId,
            model: model,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'parts';
        _parts?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'ChatRequest', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
