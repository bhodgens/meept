// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'channel_registry.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ChannelRegistry extends ChannelRegistry {
  @override
  final JsonObject? mu;
  @override
  final BuiltList<String>? channels;
  @override
  final JsonObject? logger;

  factory _$ChannelRegistry([void Function(ChannelRegistryBuilder)? updates]) =>
      (ChannelRegistryBuilder()..update(updates))._build();

  _$ChannelRegistry._({this.mu, this.channels, this.logger}) : super._();
  @override
  ChannelRegistry rebuild(void Function(ChannelRegistryBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ChannelRegistryBuilder toBuilder() => ChannelRegistryBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ChannelRegistry &&
        mu == other.mu &&
        channels == other.channels &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, channels.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ChannelRegistry')
          ..add('mu', mu)
          ..add('channels', channels)
          ..add('logger', logger))
        .toString();
  }
}

class ChannelRegistryBuilder
    implements Builder<ChannelRegistry, ChannelRegistryBuilder> {
  _$ChannelRegistry? _$v;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  ListBuilder<String>? _channels;
  ListBuilder<String> get channels =>
      _$this._channels ??= ListBuilder<String>();
  set channels(ListBuilder<String>? channels) => _$this._channels = channels;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  ChannelRegistryBuilder() {
    ChannelRegistry._defaults(this);
  }

  ChannelRegistryBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _mu = $v.mu;
      _channels = $v.channels?.toBuilder();
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ChannelRegistry other) {
    _$v = other as _$ChannelRegistry;
  }

  @override
  void update(void Function(ChannelRegistryBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ChannelRegistry build() => _build();

  _$ChannelRegistry _build() {
    _$ChannelRegistry _$result;
    try {
      _$result = _$v ??
          _$ChannelRegistry._(
            mu: mu,
            channels: _channels?.build(),
            logger: logger,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'channels';
        _channels?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'ChannelRegistry', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
