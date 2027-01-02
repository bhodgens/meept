// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'notification_rate_limiter.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$NotificationRateLimiter extends NotificationRateLimiter {
  @override
  final String? window;
  @override
  final int? limit;

  factory _$NotificationRateLimiter(
          [void Function(NotificationRateLimiterBuilder)? updates]) =>
      (NotificationRateLimiterBuilder()..update(updates))._build();

  _$NotificationRateLimiter._({this.window, this.limit}) : super._();
  @override
  NotificationRateLimiter rebuild(
          void Function(NotificationRateLimiterBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  NotificationRateLimiterBuilder toBuilder() =>
      NotificationRateLimiterBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is NotificationRateLimiter &&
        window == other.window &&
        limit == other.limit;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, window.hashCode);
    _$hash = $jc(_$hash, limit.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'NotificationRateLimiter')
          ..add('window', window)
          ..add('limit', limit))
        .toString();
  }
}

class NotificationRateLimiterBuilder
    implements
        Builder<NotificationRateLimiter, NotificationRateLimiterBuilder> {
  _$NotificationRateLimiter? _$v;

  String? _window;
  String? get window => _$this._window;
  set window(String? window) => _$this._window = window;

  int? _limit;
  int? get limit => _$this._limit;
  set limit(int? limit) => _$this._limit = limit;

  NotificationRateLimiterBuilder() {
    NotificationRateLimiter._defaults(this);
  }

  NotificationRateLimiterBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _window = $v.window;
      _limit = $v.limit;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(NotificationRateLimiter other) {
    _$v = other as _$NotificationRateLimiter;
  }

  @override
  void update(void Function(NotificationRateLimiterBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  NotificationRateLimiter build() => _build();

  _$NotificationRateLimiter _build() {
    final _$result = _$v ??
        _$NotificationRateLimiter._(
          window: window,
          limit: limit,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
