// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'setup_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SetupService extends SetupService {
  @override
  final JsonObject? env;
  @override
  final JsonObject? now;
  @override
  final JsonObject? mu;
  @override
  final String? plans;
  @override
  final String? planRuns;
  @override
  final String? runs;
  @override
  final JsonObject? baseCtx;
  @override
  final JsonObject? cancel;
  @override
  final JsonObject? wg;

  factory _$SetupService([void Function(SetupServiceBuilder)? updates]) =>
      (SetupServiceBuilder()..update(updates))._build();

  _$SetupService._(
      {this.env,
      this.now,
      this.mu,
      this.plans,
      this.planRuns,
      this.runs,
      this.baseCtx,
      this.cancel,
      this.wg})
      : super._();
  @override
  SetupService rebuild(void Function(SetupServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SetupServiceBuilder toBuilder() => SetupServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SetupService &&
        env == other.env &&
        now == other.now &&
        mu == other.mu &&
        plans == other.plans &&
        planRuns == other.planRuns &&
        runs == other.runs &&
        baseCtx == other.baseCtx &&
        cancel == other.cancel &&
        wg == other.wg;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, env.hashCode);
    _$hash = $jc(_$hash, now.hashCode);
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, plans.hashCode);
    _$hash = $jc(_$hash, planRuns.hashCode);
    _$hash = $jc(_$hash, runs.hashCode);
    _$hash = $jc(_$hash, baseCtx.hashCode);
    _$hash = $jc(_$hash, cancel.hashCode);
    _$hash = $jc(_$hash, wg.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SetupService')
          ..add('env', env)
          ..add('now', now)
          ..add('mu', mu)
          ..add('plans', plans)
          ..add('planRuns', planRuns)
          ..add('runs', runs)
          ..add('baseCtx', baseCtx)
          ..add('cancel', cancel)
          ..add('wg', wg))
        .toString();
  }
}

class SetupServiceBuilder
    implements Builder<SetupService, SetupServiceBuilder> {
  _$SetupService? _$v;

  JsonObject? _env;
  JsonObject? get env => _$this._env;
  set env(JsonObject? env) => _$this._env = env;

  JsonObject? _now;
  JsonObject? get now => _$this._now;
  set now(JsonObject? now) => _$this._now = now;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  String? _plans;
  String? get plans => _$this._plans;
  set plans(String? plans) => _$this._plans = plans;

  String? _planRuns;
  String? get planRuns => _$this._planRuns;
  set planRuns(String? planRuns) => _$this._planRuns = planRuns;

  String? _runs;
  String? get runs => _$this._runs;
  set runs(String? runs) => _$this._runs = runs;

  JsonObject? _baseCtx;
  JsonObject? get baseCtx => _$this._baseCtx;
  set baseCtx(JsonObject? baseCtx) => _$this._baseCtx = baseCtx;

  JsonObject? _cancel;
  JsonObject? get cancel => _$this._cancel;
  set cancel(JsonObject? cancel) => _$this._cancel = cancel;

  JsonObject? _wg;
  JsonObject? get wg => _$this._wg;
  set wg(JsonObject? wg) => _$this._wg = wg;

  SetupServiceBuilder() {
    SetupService._defaults(this);
  }

  SetupServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _env = $v.env;
      _now = $v.now;
      _mu = $v.mu;
      _plans = $v.plans;
      _planRuns = $v.planRuns;
      _runs = $v.runs;
      _baseCtx = $v.baseCtx;
      _cancel = $v.cancel;
      _wg = $v.wg;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SetupService other) {
    _$v = other as _$SetupService;
  }

  @override
  void update(void Function(SetupServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SetupService build() => _build();

  _$SetupService _build() {
    final _$result = _$v ??
        _$SetupService._(
          env: env,
          now: now,
          mu: mu,
          plans: plans,
          planRuns: planRuns,
          runs: runs,
          baseCtx: baseCtx,
          cancel: cancel,
          wg: wg,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
