// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_result.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushResult extends PushResult {
  @override
  final int delivered;
  @override
  final int skipped;

  factory _$PushResult([void Function(PushResultBuilder)? updates]) =>
      (PushResultBuilder()..update(updates))._build();

  _$PushResult._({required this.delivered, required this.skipped}) : super._();
  @override
  PushResult rebuild(void Function(PushResultBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushResultBuilder toBuilder() => PushResultBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushResult &&
        delivered == other.delivered &&
        skipped == other.skipped;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, delivered.hashCode);
    _$hash = $jc(_$hash, skipped.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushResult')
          ..add('delivered', delivered)
          ..add('skipped', skipped))
        .toString();
  }
}

class PushResultBuilder implements Builder<PushResult, PushResultBuilder> {
  _$PushResult? _$v;

  int? _delivered;
  int? get delivered => _$this._delivered;
  set delivered(int? delivered) => _$this._delivered = delivered;

  int? _skipped;
  int? get skipped => _$this._skipped;
  set skipped(int? skipped) => _$this._skipped = skipped;

  PushResultBuilder() {
    PushResult._defaults(this);
  }

  PushResultBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _delivered = $v.delivered;
      _skipped = $v.skipped;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushResult other) {
    _$v = other as _$PushResult;
  }

  @override
  void update(void Function(PushResultBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushResult build() => _build();

  _$PushResult _build() {
    final _$result = _$v ??
        _$PushResult._(
          delivered: BuiltValueNullFieldError.checkNotNull(
              delivered, r'PushResult', 'delivered'),
          skipped: BuiltValueNullFieldError.checkNotNull(
              skipped, r'PushResult', 'skipped'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
