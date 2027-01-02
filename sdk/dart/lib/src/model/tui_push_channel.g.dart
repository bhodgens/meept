// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'tui_push_channel.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$TUIPushChannel extends TUIPushChannel {
  @override
  final JsonObject? notifier;
  @override
  final JsonObject? logger;

  factory _$TUIPushChannel([void Function(TUIPushChannelBuilder)? updates]) =>
      (TUIPushChannelBuilder()..update(updates))._build();

  _$TUIPushChannel._({this.notifier, this.logger}) : super._();
  @override
  TUIPushChannel rebuild(void Function(TUIPushChannelBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  TUIPushChannelBuilder toBuilder() => TUIPushChannelBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is TUIPushChannel &&
        notifier == other.notifier &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, notifier.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'TUIPushChannel')
          ..add('notifier', notifier)
          ..add('logger', logger))
        .toString();
  }
}

class TUIPushChannelBuilder
    implements Builder<TUIPushChannel, TUIPushChannelBuilder> {
  _$TUIPushChannel? _$v;

  JsonObject? _notifier;
  JsonObject? get notifier => _$this._notifier;
  set notifier(JsonObject? notifier) => _$this._notifier = notifier;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  TUIPushChannelBuilder() {
    TUIPushChannel._defaults(this);
  }

  TUIPushChannelBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _notifier = $v.notifier;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(TUIPushChannel other) {
    _$v = other as _$TUIPushChannel;
  }

  @override
  void update(void Function(TUIPushChannelBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  TUIPushChannel build() => _build();

  _$TUIPushChannel _build() {
    final _$result = _$v ??
        _$TUIPushChannel._(
          notifier: notifier,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
