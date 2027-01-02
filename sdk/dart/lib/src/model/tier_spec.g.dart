// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'tier_spec.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$TierSpec extends TierSpec {
  @override
  final JsonObject? label;
  @override
  final String? dir;

  factory _$TierSpec([void Function(TierSpecBuilder)? updates]) =>
      (TierSpecBuilder()..update(updates))._build();

  _$TierSpec._({this.label, this.dir}) : super._();
  @override
  TierSpec rebuild(void Function(TierSpecBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  TierSpecBuilder toBuilder() => TierSpecBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is TierSpec && label == other.label && dir == other.dir;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, label.hashCode);
    _$hash = $jc(_$hash, dir.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'TierSpec')
          ..add('label', label)
          ..add('dir', dir))
        .toString();
  }
}

class TierSpecBuilder implements Builder<TierSpec, TierSpecBuilder> {
  _$TierSpec? _$v;

  JsonObject? _label;
  JsonObject? get label => _$this._label;
  set label(JsonObject? label) => _$this._label = label;

  String? _dir;
  String? get dir => _$this._dir;
  set dir(String? dir) => _$this._dir = dir;

  TierSpecBuilder() {
    TierSpec._defaults(this);
  }

  TierSpecBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _label = $v.label;
      _dir = $v.dir;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(TierSpec other) {
    _$v = other as _$TierSpec;
  }

  @override
  void update(void Function(TierSpecBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  TierSpec build() => _build();

  _$TierSpec _build() {
    final _$result = _$v ??
        _$TierSpec._(
          label: label,
          dir: dir,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
