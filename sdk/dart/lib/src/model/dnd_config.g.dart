// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'dnd_config.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$DNDConfig extends DNDConfig {
  @override
  final bool enabled;
  @override
  final String startTime;
  @override
  final String endTime;

  factory _$DNDConfig([void Function(DNDConfigBuilder)? updates]) =>
      (DNDConfigBuilder()..update(updates))._build();

  _$DNDConfig._(
      {required this.enabled, required this.startTime, required this.endTime})
      : super._();
  @override
  DNDConfig rebuild(void Function(DNDConfigBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  DNDConfigBuilder toBuilder() => DNDConfigBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is DNDConfig &&
        enabled == other.enabled &&
        startTime == other.startTime &&
        endTime == other.endTime;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, enabled.hashCode);
    _$hash = $jc(_$hash, startTime.hashCode);
    _$hash = $jc(_$hash, endTime.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'DNDConfig')
          ..add('enabled', enabled)
          ..add('startTime', startTime)
          ..add('endTime', endTime))
        .toString();
  }
}

class DNDConfigBuilder implements Builder<DNDConfig, DNDConfigBuilder> {
  _$DNDConfig? _$v;

  bool? _enabled;
  bool? get enabled => _$this._enabled;
  set enabled(bool? enabled) => _$this._enabled = enabled;

  String? _startTime;
  String? get startTime => _$this._startTime;
  set startTime(String? startTime) => _$this._startTime = startTime;

  String? _endTime;
  String? get endTime => _$this._endTime;
  set endTime(String? endTime) => _$this._endTime = endTime;

  DNDConfigBuilder() {
    DNDConfig._defaults(this);
  }

  DNDConfigBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _enabled = $v.enabled;
      _startTime = $v.startTime;
      _endTime = $v.endTime;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(DNDConfig other) {
    _$v = other as _$DNDConfig;
  }

  @override
  void update(void Function(DNDConfigBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  DNDConfig build() => _build();

  _$DNDConfig _build() {
    final _$result = _$v ??
        _$DNDConfig._(
          enabled: BuiltValueNullFieldError.checkNotNull(
              enabled, r'DNDConfig', 'enabled'),
          startTime: BuiltValueNullFieldError.checkNotNull(
              startTime, r'DNDConfig', 'startTime'),
          endTime: BuiltValueNullFieldError.checkNotNull(
              endTime, r'DNDConfig', 'endTime'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
