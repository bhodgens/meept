// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'security_notifier.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SecurityNotifier extends SecurityNotifier {
  @override
  final String? channel;
  @override
  final JsonObject? b;
  @override
  final JsonObject? logger;
  @override
  final JsonObject? publisher;
  @override
  final JsonObject? seenMu;
  @override
  final String? seenPush;
  @override
  final JsonObject? seenOrder;

  factory _$SecurityNotifier(
          [void Function(SecurityNotifierBuilder)? updates]) =>
      (SecurityNotifierBuilder()..update(updates))._build();

  _$SecurityNotifier._(
      {this.channel,
      this.b,
      this.logger,
      this.publisher,
      this.seenMu,
      this.seenPush,
      this.seenOrder})
      : super._();
  @override
  SecurityNotifier rebuild(void Function(SecurityNotifierBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SecurityNotifierBuilder toBuilder() =>
      SecurityNotifierBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SecurityNotifier &&
        channel == other.channel &&
        b == other.b &&
        logger == other.logger &&
        publisher == other.publisher &&
        seenMu == other.seenMu &&
        seenPush == other.seenPush &&
        seenOrder == other.seenOrder;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, channel.hashCode);
    _$hash = $jc(_$hash, b.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jc(_$hash, publisher.hashCode);
    _$hash = $jc(_$hash, seenMu.hashCode);
    _$hash = $jc(_$hash, seenPush.hashCode);
    _$hash = $jc(_$hash, seenOrder.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SecurityNotifier')
          ..add('channel', channel)
          ..add('b', b)
          ..add('logger', logger)
          ..add('publisher', publisher)
          ..add('seenMu', seenMu)
          ..add('seenPush', seenPush)
          ..add('seenOrder', seenOrder))
        .toString();
  }
}

class SecurityNotifierBuilder
    implements Builder<SecurityNotifier, SecurityNotifierBuilder> {
  _$SecurityNotifier? _$v;

  String? _channel;
  String? get channel => _$this._channel;
  set channel(String? channel) => _$this._channel = channel;

  JsonObject? _b;
  JsonObject? get b => _$this._b;
  set b(JsonObject? b) => _$this._b = b;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  JsonObject? _publisher;
  JsonObject? get publisher => _$this._publisher;
  set publisher(JsonObject? publisher) => _$this._publisher = publisher;

  JsonObject? _seenMu;
  JsonObject? get seenMu => _$this._seenMu;
  set seenMu(JsonObject? seenMu) => _$this._seenMu = seenMu;

  String? _seenPush;
  String? get seenPush => _$this._seenPush;
  set seenPush(String? seenPush) => _$this._seenPush = seenPush;

  JsonObject? _seenOrder;
  JsonObject? get seenOrder => _$this._seenOrder;
  set seenOrder(JsonObject? seenOrder) => _$this._seenOrder = seenOrder;

  SecurityNotifierBuilder() {
    SecurityNotifier._defaults(this);
  }

  SecurityNotifierBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _channel = $v.channel;
      _b = $v.b;
      _logger = $v.logger;
      _publisher = $v.publisher;
      _seenMu = $v.seenMu;
      _seenPush = $v.seenPush;
      _seenOrder = $v.seenOrder;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SecurityNotifier other) {
    _$v = other as _$SecurityNotifier;
  }

  @override
  void update(void Function(SecurityNotifierBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SecurityNotifier build() => _build();

  _$SecurityNotifier _build() {
    final _$result = _$v ??
        _$SecurityNotifier._(
          channel: channel,
          b: b,
          logger: logger,
          publisher: publisher,
          seenMu: seenMu,
          seenPush: seenPush,
          seenOrder: seenOrder,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
