// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'steer_spy_chatter.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SteerSpyChatter extends SteerSpyChatter {
  @override
  final JsonObject? hook;

  factory _$SteerSpyChatter([void Function(SteerSpyChatterBuilder)? updates]) =>
      (SteerSpyChatterBuilder()..update(updates))._build();

  _$SteerSpyChatter._({this.hook}) : super._();
  @override
  SteerSpyChatter rebuild(void Function(SteerSpyChatterBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SteerSpyChatterBuilder toBuilder() => SteerSpyChatterBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SteerSpyChatter && hook == other.hook;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, hook.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SteerSpyChatter')..add('hook', hook))
        .toString();
  }
}

class SteerSpyChatterBuilder
    implements Builder<SteerSpyChatter, SteerSpyChatterBuilder> {
  _$SteerSpyChatter? _$v;

  JsonObject? _hook;
  JsonObject? get hook => _$this._hook;
  set hook(JsonObject? hook) => _$this._hook = hook;

  SteerSpyChatterBuilder() {
    SteerSpyChatter._defaults(this);
  }

  SteerSpyChatterBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _hook = $v.hook;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SteerSpyChatter other) {
    _$v = other as _$SteerSpyChatter;
  }

  @override
  void update(void Function(SteerSpyChatterBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SteerSpyChatter build() => _build();

  _$SteerSpyChatter _build() {
    final _$result = _$v ??
        _$SteerSpyChatter._(
          hook: hook,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
