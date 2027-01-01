// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'effects_bus_counter.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$EffectsBusCounter extends EffectsBusCounter {
  @override
  final JsonObject? mu;
  @override
  final String? count;

  factory _$EffectsBusCounter(
          [void Function(EffectsBusCounterBuilder)? updates]) =>
      (EffectsBusCounterBuilder()..update(updates))._build();

  _$EffectsBusCounter._({this.mu, this.count}) : super._();
  @override
  EffectsBusCounter rebuild(void Function(EffectsBusCounterBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  EffectsBusCounterBuilder toBuilder() =>
      EffectsBusCounterBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is EffectsBusCounter && mu == other.mu && count == other.count;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, count.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'EffectsBusCounter')
          ..add('mu', mu)
          ..add('count', count))
        .toString();
  }
}

class EffectsBusCounterBuilder
    implements Builder<EffectsBusCounter, EffectsBusCounterBuilder> {
  _$EffectsBusCounter? _$v;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  String? _count;
  String? get count => _$this._count;
  set count(String? count) => _$this._count = count;

  EffectsBusCounterBuilder() {
    EffectsBusCounter._defaults(this);
  }

  EffectsBusCounterBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _mu = $v.mu;
      _count = $v.count;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(EffectsBusCounter other) {
    _$v = other as _$EffectsBusCounter;
  }

  @override
  void update(void Function(EffectsBusCounterBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  EffectsBusCounter build() => _build();

  _$EffectsBusCounter _build() {
    final _$result = _$v ??
        _$EffectsBusCounter._(
          mu: mu,
          count: count,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
