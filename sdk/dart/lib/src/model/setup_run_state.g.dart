// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'setup_run_state.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SetupRunState extends SetupRunState {
  @override
  final String? planID;
  @override
  final bool? done;
  @override
  final JsonObject? result;
  @override
  final JsonObject? err;

  factory _$SetupRunState([void Function(SetupRunStateBuilder)? updates]) =>
      (SetupRunStateBuilder()..update(updates))._build();

  _$SetupRunState._({this.planID, this.done, this.result, this.err})
      : super._();
  @override
  SetupRunState rebuild(void Function(SetupRunStateBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SetupRunStateBuilder toBuilder() => SetupRunStateBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SetupRunState &&
        planID == other.planID &&
        done == other.done &&
        result == other.result &&
        err == other.err;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, planID.hashCode);
    _$hash = $jc(_$hash, done.hashCode);
    _$hash = $jc(_$hash, result.hashCode);
    _$hash = $jc(_$hash, err.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SetupRunState')
          ..add('planID', planID)
          ..add('done', done)
          ..add('result', result)
          ..add('err', err))
        .toString();
  }
}

class SetupRunStateBuilder
    implements Builder<SetupRunState, SetupRunStateBuilder> {
  _$SetupRunState? _$v;

  String? _planID;
  String? get planID => _$this._planID;
  set planID(String? planID) => _$this._planID = planID;

  bool? _done;
  bool? get done => _$this._done;
  set done(bool? done) => _$this._done = done;

  JsonObject? _result;
  JsonObject? get result => _$this._result;
  set result(JsonObject? result) => _$this._result = result;

  JsonObject? _err;
  JsonObject? get err => _$this._err;
  set err(JsonObject? err) => _$this._err = err;

  SetupRunStateBuilder() {
    SetupRunState._defaults(this);
  }

  SetupRunStateBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _planID = $v.planID;
      _done = $v.done;
      _result = $v.result;
      _err = $v.err;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SetupRunState other) {
    _$v = other as _$SetupRunState;
  }

  @override
  void update(void Function(SetupRunStateBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SetupRunState build() => _build();

  _$SetupRunState _build() {
    final _$result = _$v ??
        _$SetupRunState._(
          planID: planID,
          done: done,
          result: result,
          err: err,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
