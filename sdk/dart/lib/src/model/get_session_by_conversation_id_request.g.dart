// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'get_session_by_conversation_id_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$GetSessionByConversationIDRequest
    extends GetSessionByConversationIDRequest {
  @override
  final String conversationId;

  factory _$GetSessionByConversationIDRequest(
          [void Function(GetSessionByConversationIDRequestBuilder)? updates]) =>
      (GetSessionByConversationIDRequestBuilder()..update(updates))._build();

  _$GetSessionByConversationIDRequest._({required this.conversationId})
      : super._();
  @override
  GetSessionByConversationIDRequest rebuild(
          void Function(GetSessionByConversationIDRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  GetSessionByConversationIDRequestBuilder toBuilder() =>
      GetSessionByConversationIDRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is GetSessionByConversationIDRequest &&
        conversationId == other.conversationId;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, conversationId.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'GetSessionByConversationIDRequest')
          ..add('conversationId', conversationId))
        .toString();
  }
}

class GetSessionByConversationIDRequestBuilder
    implements
        Builder<GetSessionByConversationIDRequest,
            GetSessionByConversationIDRequestBuilder> {
  _$GetSessionByConversationIDRequest? _$v;

  String? _conversationId;
  String? get conversationId => _$this._conversationId;
  set conversationId(String? conversationId) =>
      _$this._conversationId = conversationId;

  GetSessionByConversationIDRequestBuilder() {
    GetSessionByConversationIDRequest._defaults(this);
  }

  GetSessionByConversationIDRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _conversationId = $v.conversationId;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(GetSessionByConversationIDRequest other) {
    _$v = other as _$GetSessionByConversationIDRequest;
  }

  @override
  void update(
      void Function(GetSessionByConversationIDRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  GetSessionByConversationIDRequest build() => _build();

  _$GetSessionByConversationIDRequest _build() {
    final _$result = _$v ??
        _$GetSessionByConversationIDRequest._(
          conversationId: BuiltValueNullFieldError.checkNotNull(conversationId,
              r'GetSessionByConversationIDRequest', 'conversationId'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
