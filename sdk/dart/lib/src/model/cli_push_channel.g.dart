// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'cli_push_channel.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$CLIPushChannel extends CLIPushChannel {
  @override
  final JsonObject? logger;

  factory _$CLIPushChannel([void Function(CLIPushChannelBuilder)? updates]) =>
      (CLIPushChannelBuilder()..update(updates))._build();

  _$CLIPushChannel._({this.logger}) : super._();
  @override
  CLIPushChannel rebuild(void Function(CLIPushChannelBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  CLIPushChannelBuilder toBuilder() => CLIPushChannelBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is CLIPushChannel && logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'CLIPushChannel')
          ..add('logger', logger))
        .toString();
  }
}

class CLIPushChannelBuilder
    implements Builder<CLIPushChannel, CLIPushChannelBuilder> {
  _$CLIPushChannel? _$v;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  CLIPushChannelBuilder() {
    CLIPushChannel._defaults(this);
  }

  CLIPushChannelBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(CLIPushChannel other) {
    _$v = other as _$CLIPushChannel;
  }

  @override
  void update(void Function(CLIPushChannelBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  CLIPushChannel build() => _build();

  _$CLIPushChannel _build() {
    final _$result = _$v ??
        _$CLIPushChannel._(
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
