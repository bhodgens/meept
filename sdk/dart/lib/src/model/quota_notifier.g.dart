// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'quota_notifier.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$QuotaNotifier extends QuotaNotifier {
  @override
  final JsonObject? mu;
  @override
  final JsonObject? bus;
  @override
  final JsonObject? pushSvc;
  @override
  final JsonObject? logger;
  @override
  final String? seen;
  @override
  final JsonObject? secMu;
  @override
  final String? securitySeen;
  @override
  final JsonObject? securitySub;
  @override
  final JsonObject? sub;
  @override
  final JsonObject? stopCh;
  @override
  final JsonObject? doneCh;

  factory _$QuotaNotifier([void Function(QuotaNotifierBuilder)? updates]) =>
      (QuotaNotifierBuilder()..update(updates))._build();

  _$QuotaNotifier._(
      {this.mu,
      this.bus,
      this.pushSvc,
      this.logger,
      this.seen,
      this.secMu,
      this.securitySeen,
      this.securitySub,
      this.sub,
      this.stopCh,
      this.doneCh})
      : super._();
  @override
  QuotaNotifier rebuild(void Function(QuotaNotifierBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  QuotaNotifierBuilder toBuilder() => QuotaNotifierBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is QuotaNotifier &&
        mu == other.mu &&
        bus == other.bus &&
        pushSvc == other.pushSvc &&
        logger == other.logger &&
        seen == other.seen &&
        secMu == other.secMu &&
        securitySeen == other.securitySeen &&
        securitySub == other.securitySub &&
        sub == other.sub &&
        stopCh == other.stopCh &&
        doneCh == other.doneCh;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, bus.hashCode);
    _$hash = $jc(_$hash, pushSvc.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jc(_$hash, seen.hashCode);
    _$hash = $jc(_$hash, secMu.hashCode);
    _$hash = $jc(_$hash, securitySeen.hashCode);
    _$hash = $jc(_$hash, securitySub.hashCode);
    _$hash = $jc(_$hash, sub.hashCode);
    _$hash = $jc(_$hash, stopCh.hashCode);
    _$hash = $jc(_$hash, doneCh.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'QuotaNotifier')
          ..add('mu', mu)
          ..add('bus', bus)
          ..add('pushSvc', pushSvc)
          ..add('logger', logger)
          ..add('seen', seen)
          ..add('secMu', secMu)
          ..add('securitySeen', securitySeen)
          ..add('securitySub', securitySub)
          ..add('sub', sub)
          ..add('stopCh', stopCh)
          ..add('doneCh', doneCh))
        .toString();
  }
}

class QuotaNotifierBuilder
    implements Builder<QuotaNotifier, QuotaNotifierBuilder> {
  _$QuotaNotifier? _$v;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  JsonObject? _bus;
  JsonObject? get bus => _$this._bus;
  set bus(JsonObject? bus) => _$this._bus = bus;

  JsonObject? _pushSvc;
  JsonObject? get pushSvc => _$this._pushSvc;
  set pushSvc(JsonObject? pushSvc) => _$this._pushSvc = pushSvc;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  String? _seen;
  String? get seen => _$this._seen;
  set seen(String? seen) => _$this._seen = seen;

  JsonObject? _secMu;
  JsonObject? get secMu => _$this._secMu;
  set secMu(JsonObject? secMu) => _$this._secMu = secMu;

  String? _securitySeen;
  String? get securitySeen => _$this._securitySeen;
  set securitySeen(String? securitySeen) => _$this._securitySeen = securitySeen;

  JsonObject? _securitySub;
  JsonObject? get securitySub => _$this._securitySub;
  set securitySub(JsonObject? securitySub) => _$this._securitySub = securitySub;

  JsonObject? _sub;
  JsonObject? get sub => _$this._sub;
  set sub(JsonObject? sub) => _$this._sub = sub;

  JsonObject? _stopCh;
  JsonObject? get stopCh => _$this._stopCh;
  set stopCh(JsonObject? stopCh) => _$this._stopCh = stopCh;

  JsonObject? _doneCh;
  JsonObject? get doneCh => _$this._doneCh;
  set doneCh(JsonObject? doneCh) => _$this._doneCh = doneCh;

  QuotaNotifierBuilder() {
    QuotaNotifier._defaults(this);
  }

  QuotaNotifierBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _mu = $v.mu;
      _bus = $v.bus;
      _pushSvc = $v.pushSvc;
      _logger = $v.logger;
      _seen = $v.seen;
      _secMu = $v.secMu;
      _securitySeen = $v.securitySeen;
      _securitySub = $v.securitySub;
      _sub = $v.sub;
      _stopCh = $v.stopCh;
      _doneCh = $v.doneCh;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(QuotaNotifier other) {
    _$v = other as _$QuotaNotifier;
  }

  @override
  void update(void Function(QuotaNotifierBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  QuotaNotifier build() => _build();

  _$QuotaNotifier _build() {
    final _$result = _$v ??
        _$QuotaNotifier._(
          mu: mu,
          bus: bus,
          pushSvc: pushSvc,
          logger: logger,
          seen: seen,
          secMu: secMu,
          securitySeen: securitySeen,
          securitySub: securitySub,
          sub: sub,
          stopCh: stopCh,
          doneCh: doneCh,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
