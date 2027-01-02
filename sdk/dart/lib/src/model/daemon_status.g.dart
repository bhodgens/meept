// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'daemon_status.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$DaemonStatus extends DaemonStatus {
  @override
  final String status;
  @override
  final int? pid;
  @override
  final num? uptimeSeconds;
  @override
  final String? model;
  @override
  final int tokensUsed;
  @override
  final int tokensRemaining;
  @override
  final int hourlyTokenLimit;
  @override
  final int dailyTokenLimit;
  @override
  final num budgetUsed;
  @override
  final num budgetRemaining;
  @override
  final int registeredMethods;
  @override
  final int busSubscribers;
  @override
  final String? runtimes;

  factory _$DaemonStatus([void Function(DaemonStatusBuilder)? updates]) =>
      (DaemonStatusBuilder()..update(updates))._build();

  _$DaemonStatus._(
      {required this.status,
      this.pid,
      this.uptimeSeconds,
      this.model,
      required this.tokensUsed,
      required this.tokensRemaining,
      required this.hourlyTokenLimit,
      required this.dailyTokenLimit,
      required this.budgetUsed,
      required this.budgetRemaining,
      required this.registeredMethods,
      required this.busSubscribers,
      this.runtimes})
      : super._();
  @override
  DaemonStatus rebuild(void Function(DaemonStatusBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  DaemonStatusBuilder toBuilder() => DaemonStatusBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is DaemonStatus &&
        status == other.status &&
        pid == other.pid &&
        uptimeSeconds == other.uptimeSeconds &&
        model == other.model &&
        tokensUsed == other.tokensUsed &&
        tokensRemaining == other.tokensRemaining &&
        hourlyTokenLimit == other.hourlyTokenLimit &&
        dailyTokenLimit == other.dailyTokenLimit &&
        budgetUsed == other.budgetUsed &&
        budgetRemaining == other.budgetRemaining &&
        registeredMethods == other.registeredMethods &&
        busSubscribers == other.busSubscribers &&
        runtimes == other.runtimes;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, status.hashCode);
    _$hash = $jc(_$hash, pid.hashCode);
    _$hash = $jc(_$hash, uptimeSeconds.hashCode);
    _$hash = $jc(_$hash, model.hashCode);
    _$hash = $jc(_$hash, tokensUsed.hashCode);
    _$hash = $jc(_$hash, tokensRemaining.hashCode);
    _$hash = $jc(_$hash, hourlyTokenLimit.hashCode);
    _$hash = $jc(_$hash, dailyTokenLimit.hashCode);
    _$hash = $jc(_$hash, budgetUsed.hashCode);
    _$hash = $jc(_$hash, budgetRemaining.hashCode);
    _$hash = $jc(_$hash, registeredMethods.hashCode);
    _$hash = $jc(_$hash, busSubscribers.hashCode);
    _$hash = $jc(_$hash, runtimes.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'DaemonStatus')
          ..add('status', status)
          ..add('pid', pid)
          ..add('uptimeSeconds', uptimeSeconds)
          ..add('model', model)
          ..add('tokensUsed', tokensUsed)
          ..add('tokensRemaining', tokensRemaining)
          ..add('hourlyTokenLimit', hourlyTokenLimit)
          ..add('dailyTokenLimit', dailyTokenLimit)
          ..add('budgetUsed', budgetUsed)
          ..add('budgetRemaining', budgetRemaining)
          ..add('registeredMethods', registeredMethods)
          ..add('busSubscribers', busSubscribers)
          ..add('runtimes', runtimes))
        .toString();
  }
}

class DaemonStatusBuilder
    implements Builder<DaemonStatus, DaemonStatusBuilder> {
  _$DaemonStatus? _$v;

  String? _status;
  String? get status => _$this._status;
  set status(String? status) => _$this._status = status;

  int? _pid;
  int? get pid => _$this._pid;
  set pid(int? pid) => _$this._pid = pid;

  num? _uptimeSeconds;
  num? get uptimeSeconds => _$this._uptimeSeconds;
  set uptimeSeconds(num? uptimeSeconds) =>
      _$this._uptimeSeconds = uptimeSeconds;

  String? _model;
  String? get model => _$this._model;
  set model(String? model) => _$this._model = model;

  int? _tokensUsed;
  int? get tokensUsed => _$this._tokensUsed;
  set tokensUsed(int? tokensUsed) => _$this._tokensUsed = tokensUsed;

  int? _tokensRemaining;
  int? get tokensRemaining => _$this._tokensRemaining;
  set tokensRemaining(int? tokensRemaining) =>
      _$this._tokensRemaining = tokensRemaining;

  int? _hourlyTokenLimit;
  int? get hourlyTokenLimit => _$this._hourlyTokenLimit;
  set hourlyTokenLimit(int? hourlyTokenLimit) =>
      _$this._hourlyTokenLimit = hourlyTokenLimit;

  int? _dailyTokenLimit;
  int? get dailyTokenLimit => _$this._dailyTokenLimit;
  set dailyTokenLimit(int? dailyTokenLimit) =>
      _$this._dailyTokenLimit = dailyTokenLimit;

  num? _budgetUsed;
  num? get budgetUsed => _$this._budgetUsed;
  set budgetUsed(num? budgetUsed) => _$this._budgetUsed = budgetUsed;

  num? _budgetRemaining;
  num? get budgetRemaining => _$this._budgetRemaining;
  set budgetRemaining(num? budgetRemaining) =>
      _$this._budgetRemaining = budgetRemaining;

  int? _registeredMethods;
  int? get registeredMethods => _$this._registeredMethods;
  set registeredMethods(int? registeredMethods) =>
      _$this._registeredMethods = registeredMethods;

  int? _busSubscribers;
  int? get busSubscribers => _$this._busSubscribers;
  set busSubscribers(int? busSubscribers) =>
      _$this._busSubscribers = busSubscribers;

  String? _runtimes;
  String? get runtimes => _$this._runtimes;
  set runtimes(String? runtimes) => _$this._runtimes = runtimes;

  DaemonStatusBuilder() {
    DaemonStatus._defaults(this);
  }

  DaemonStatusBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _status = $v.status;
      _pid = $v.pid;
      _uptimeSeconds = $v.uptimeSeconds;
      _model = $v.model;
      _tokensUsed = $v.tokensUsed;
      _tokensRemaining = $v.tokensRemaining;
      _hourlyTokenLimit = $v.hourlyTokenLimit;
      _dailyTokenLimit = $v.dailyTokenLimit;
      _budgetUsed = $v.budgetUsed;
      _budgetRemaining = $v.budgetRemaining;
      _registeredMethods = $v.registeredMethods;
      _busSubscribers = $v.busSubscribers;
      _runtimes = $v.runtimes;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(DaemonStatus other) {
    _$v = other as _$DaemonStatus;
  }

  @override
  void update(void Function(DaemonStatusBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  DaemonStatus build() => _build();

  _$DaemonStatus _build() {
    final _$result = _$v ??
        _$DaemonStatus._(
          status: BuiltValueNullFieldError.checkNotNull(
              status, r'DaemonStatus', 'status'),
          pid: pid,
          uptimeSeconds: uptimeSeconds,
          model: model,
          tokensUsed: BuiltValueNullFieldError.checkNotNull(
              tokensUsed, r'DaemonStatus', 'tokensUsed'),
          tokensRemaining: BuiltValueNullFieldError.checkNotNull(
              tokensRemaining, r'DaemonStatus', 'tokensRemaining'),
          hourlyTokenLimit: BuiltValueNullFieldError.checkNotNull(
              hourlyTokenLimit, r'DaemonStatus', 'hourlyTokenLimit'),
          dailyTokenLimit: BuiltValueNullFieldError.checkNotNull(
              dailyTokenLimit, r'DaemonStatus', 'dailyTokenLimit'),
          budgetUsed: BuiltValueNullFieldError.checkNotNull(
              budgetUsed, r'DaemonStatus', 'budgetUsed'),
          budgetRemaining: BuiltValueNullFieldError.checkNotNull(
              budgetRemaining, r'DaemonStatus', 'budgetRemaining'),
          registeredMethods: BuiltValueNullFieldError.checkNotNull(
              registeredMethods, r'DaemonStatus', 'registeredMethods'),
          busSubscribers: BuiltValueNullFieldError.checkNotNull(
              busSubscribers, r'DaemonStatus', 'busSubscribers'),
          runtimes: runtimes,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
