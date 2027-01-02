// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'notification_preferences.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$NotificationPreferences extends NotificationPreferences {
  @override
  final String? perType;
  @override
  final String? perChannel;
  @override
  final JsonObject doNotDisturb;
  @override
  final int rateLimit;

  factory _$NotificationPreferences(
          [void Function(NotificationPreferencesBuilder)? updates]) =>
      (NotificationPreferencesBuilder()..update(updates))._build();

  _$NotificationPreferences._(
      {this.perType,
      this.perChannel,
      required this.doNotDisturb,
      required this.rateLimit})
      : super._();
  @override
  NotificationPreferences rebuild(
          void Function(NotificationPreferencesBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  NotificationPreferencesBuilder toBuilder() =>
      NotificationPreferencesBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is NotificationPreferences &&
        perType == other.perType &&
        perChannel == other.perChannel &&
        doNotDisturb == other.doNotDisturb &&
        rateLimit == other.rateLimit;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, perType.hashCode);
    _$hash = $jc(_$hash, perChannel.hashCode);
    _$hash = $jc(_$hash, doNotDisturb.hashCode);
    _$hash = $jc(_$hash, rateLimit.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'NotificationPreferences')
          ..add('perType', perType)
          ..add('perChannel', perChannel)
          ..add('doNotDisturb', doNotDisturb)
          ..add('rateLimit', rateLimit))
        .toString();
  }
}

class NotificationPreferencesBuilder
    implements
        Builder<NotificationPreferences, NotificationPreferencesBuilder> {
  _$NotificationPreferences? _$v;

  String? _perType;
  String? get perType => _$this._perType;
  set perType(String? perType) => _$this._perType = perType;

  String? _perChannel;
  String? get perChannel => _$this._perChannel;
  set perChannel(String? perChannel) => _$this._perChannel = perChannel;

  JsonObject? _doNotDisturb;
  JsonObject? get doNotDisturb => _$this._doNotDisturb;
  set doNotDisturb(JsonObject? doNotDisturb) =>
      _$this._doNotDisturb = doNotDisturb;

  int? _rateLimit;
  int? get rateLimit => _$this._rateLimit;
  set rateLimit(int? rateLimit) => _$this._rateLimit = rateLimit;

  NotificationPreferencesBuilder() {
    NotificationPreferences._defaults(this);
  }

  NotificationPreferencesBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _perType = $v.perType;
      _perChannel = $v.perChannel;
      _doNotDisturb = $v.doNotDisturb;
      _rateLimit = $v.rateLimit;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(NotificationPreferences other) {
    _$v = other as _$NotificationPreferences;
  }

  @override
  void update(void Function(NotificationPreferencesBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  NotificationPreferences build() => _build();

  _$NotificationPreferences _build() {
    final _$result = _$v ??
        _$NotificationPreferences._(
          perType: perType,
          perChannel: perChannel,
          doNotDisturb: BuiltValueNullFieldError.checkNotNull(
              doNotDisturb, r'NotificationPreferences', 'doNotDisturb'),
          rateLimit: BuiltValueNullFieldError.checkNotNull(
              rateLimit, r'NotificationPreferences', 'rateLimit'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
