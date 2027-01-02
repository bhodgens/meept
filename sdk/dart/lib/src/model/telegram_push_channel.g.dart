// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'telegram_push_channel.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$TelegramPushChannel extends TelegramPushChannel {
  @override
  final JsonObject? bot;
  @override
  final String? sidToChat;
  @override
  final int? broadcastCh;
  @override
  final JsonObject? logger;

  factory _$TelegramPushChannel(
          [void Function(TelegramPushChannelBuilder)? updates]) =>
      (TelegramPushChannelBuilder()..update(updates))._build();

  _$TelegramPushChannel._(
      {this.bot, this.sidToChat, this.broadcastCh, this.logger})
      : super._();
  @override
  TelegramPushChannel rebuild(
          void Function(TelegramPushChannelBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  TelegramPushChannelBuilder toBuilder() =>
      TelegramPushChannelBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is TelegramPushChannel &&
        bot == other.bot &&
        sidToChat == other.sidToChat &&
        broadcastCh == other.broadcastCh &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, bot.hashCode);
    _$hash = $jc(_$hash, sidToChat.hashCode);
    _$hash = $jc(_$hash, broadcastCh.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'TelegramPushChannel')
          ..add('bot', bot)
          ..add('sidToChat', sidToChat)
          ..add('broadcastCh', broadcastCh)
          ..add('logger', logger))
        .toString();
  }
}

class TelegramPushChannelBuilder
    implements Builder<TelegramPushChannel, TelegramPushChannelBuilder> {
  _$TelegramPushChannel? _$v;

  JsonObject? _bot;
  JsonObject? get bot => _$this._bot;
  set bot(JsonObject? bot) => _$this._bot = bot;

  String? _sidToChat;
  String? get sidToChat => _$this._sidToChat;
  set sidToChat(String? sidToChat) => _$this._sidToChat = sidToChat;

  int? _broadcastCh;
  int? get broadcastCh => _$this._broadcastCh;
  set broadcastCh(int? broadcastCh) => _$this._broadcastCh = broadcastCh;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  TelegramPushChannelBuilder() {
    TelegramPushChannel._defaults(this);
  }

  TelegramPushChannelBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _bot = $v.bot;
      _sidToChat = $v.sidToChat;
      _broadcastCh = $v.broadcastCh;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(TelegramPushChannel other) {
    _$v = other as _$TelegramPushChannel;
  }

  @override
  void update(void Function(TelegramPushChannelBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  TelegramPushChannel build() => _build();

  _$TelegramPushChannel _build() {
    final _$result = _$v ??
        _$TelegramPushChannel._(
          bot: bot,
          sidToChat: sidToChat,
          broadcastCh: broadcastCh,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
