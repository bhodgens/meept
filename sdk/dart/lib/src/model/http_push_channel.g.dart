// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'http_push_channel.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$HTTPPushChannel extends HTTPPushChannel {
  @override
  final JsonObject? notifier;
  @override
  final JsonObject? logger;

  factory _$HTTPPushChannel([void Function(HTTPPushChannelBuilder)? updates]) =>
      (HTTPPushChannelBuilder()..update(updates))._build();

  _$HTTPPushChannel._({this.notifier, this.logger}) : super._();
  @override
  HTTPPushChannel rebuild(void Function(HTTPPushChannelBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  HTTPPushChannelBuilder toBuilder() => HTTPPushChannelBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is HTTPPushChannel &&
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
    return (newBuiltValueToStringHelper(r'HTTPPushChannel')
          ..add('notifier', notifier)
          ..add('logger', logger))
        .toString();
  }
}

class HTTPPushChannelBuilder
    implements Builder<HTTPPushChannel, HTTPPushChannelBuilder> {
  _$HTTPPushChannel? _$v;

  JsonObject? _notifier;
  JsonObject? get notifier => _$this._notifier;
  set notifier(JsonObject? notifier) => _$this._notifier = notifier;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  HTTPPushChannelBuilder() {
    HTTPPushChannel._defaults(this);
  }

  HTTPPushChannelBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _notifier = $v.notifier;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(HTTPPushChannel other) {
    _$v = other as _$HTTPPushChannel;
  }

  @override
  void update(void Function(HTTPPushChannelBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  HTTPPushChannel build() => _build();

  _$HTTPPushChannel _build() {
    final _$result = _$v ??
        _$HTTPPushChannel._(
          notifier: notifier,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
