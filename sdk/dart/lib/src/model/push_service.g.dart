// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushService extends PushService {
  @override
  final JsonObject? bus;
  @override
  final JsonObject? channels;
  @override
  final JsonObject? logger;
  @override
  final JsonObject? effects;
  @override
  final JsonObject? mu;
  @override
  final JsonObject? prefs;
  @override
  final JsonObject? history;

  factory _$PushService([void Function(PushServiceBuilder)? updates]) =>
      (PushServiceBuilder()..update(updates))._build();

  _$PushService._(
      {this.bus,
      this.channels,
      this.logger,
      this.effects,
      this.mu,
      this.prefs,
      this.history})
      : super._();
  @override
  PushService rebuild(void Function(PushServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushServiceBuilder toBuilder() => PushServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushService &&
        bus == other.bus &&
        channels == other.channels &&
        logger == other.logger &&
        effects == other.effects &&
        mu == other.mu &&
        prefs == other.prefs &&
        history == other.history;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, bus.hashCode);
    _$hash = $jc(_$hash, channels.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jc(_$hash, effects.hashCode);
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, prefs.hashCode);
    _$hash = $jc(_$hash, history.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushService')
          ..add('bus', bus)
          ..add('channels', channels)
          ..add('logger', logger)
          ..add('effects', effects)
          ..add('mu', mu)
          ..add('prefs', prefs)
          ..add('history', history))
        .toString();
  }
}

class PushServiceBuilder implements Builder<PushService, PushServiceBuilder> {
  _$PushService? _$v;

  JsonObject? _bus;
  JsonObject? get bus => _$this._bus;
  set bus(JsonObject? bus) => _$this._bus = bus;

  JsonObject? _channels;
  JsonObject? get channels => _$this._channels;
  set channels(JsonObject? channels) => _$this._channels = channels;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  JsonObject? _effects;
  JsonObject? get effects => _$this._effects;
  set effects(JsonObject? effects) => _$this._effects = effects;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  JsonObject? _prefs;
  JsonObject? get prefs => _$this._prefs;
  set prefs(JsonObject? prefs) => _$this._prefs = prefs;

  JsonObject? _history;
  JsonObject? get history => _$this._history;
  set history(JsonObject? history) => _$this._history = history;

  PushServiceBuilder() {
    PushService._defaults(this);
  }

  PushServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _bus = $v.bus;
      _channels = $v.channels;
      _logger = $v.logger;
      _effects = $v.effects;
      _mu = $v.mu;
      _prefs = $v.prefs;
      _history = $v.history;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushService other) {
    _$v = other as _$PushService;
  }

  @override
  void update(void Function(PushServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushService build() => _build();

  _$PushService _build() {
    final _$result = _$v ??
        _$PushService._(
          bus: bus,
          channels: channels,
          logger: logger,
          effects: effects,
          mu: mu,
          prefs: prefs,
          history: history,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
