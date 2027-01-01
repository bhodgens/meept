// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'stub_fence_checker.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$StubFenceChecker extends StubFenceChecker {
  @override
  final String? rejectCmd;

  factory _$StubFenceChecker(
          [void Function(StubFenceCheckerBuilder)? updates]) =>
      (StubFenceCheckerBuilder()..update(updates))._build();

  _$StubFenceChecker._({this.rejectCmd}) : super._();
  @override
  StubFenceChecker rebuild(void Function(StubFenceCheckerBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  StubFenceCheckerBuilder toBuilder() =>
      StubFenceCheckerBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is StubFenceChecker && rejectCmd == other.rejectCmd;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, rejectCmd.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'StubFenceChecker')
          ..add('rejectCmd', rejectCmd))
        .toString();
  }
}

class StubFenceCheckerBuilder
    implements Builder<StubFenceChecker, StubFenceCheckerBuilder> {
  _$StubFenceChecker? _$v;

  String? _rejectCmd;
  String? get rejectCmd => _$this._rejectCmd;
  set rejectCmd(String? rejectCmd) => _$this._rejectCmd = rejectCmd;

  StubFenceCheckerBuilder() {
    StubFenceChecker._defaults(this);
  }

  StubFenceCheckerBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _rejectCmd = $v.rejectCmd;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(StubFenceChecker other) {
    _$v = other as _$StubFenceChecker;
  }

  @override
  void update(void Function(StubFenceCheckerBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  StubFenceChecker build() => _build();

  _$StubFenceChecker _build() {
    final _$result = _$v ??
        _$StubFenceChecker._(
          rejectCmd: rejectCmd,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
