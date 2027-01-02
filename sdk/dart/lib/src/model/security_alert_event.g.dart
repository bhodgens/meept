// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'security_alert_event.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SecurityAlertEvent extends SecurityAlertEvent {
  @override
  final String message;
  @override
  final String source_;

  factory _$SecurityAlertEvent(
          [void Function(SecurityAlertEventBuilder)? updates]) =>
      (SecurityAlertEventBuilder()..update(updates))._build();

  _$SecurityAlertEvent._({required this.message, required this.source_})
      : super._();
  @override
  SecurityAlertEvent rebuild(
          void Function(SecurityAlertEventBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SecurityAlertEventBuilder toBuilder() =>
      SecurityAlertEventBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SecurityAlertEvent &&
        message == other.message &&
        source_ == other.source_;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, message.hashCode);
    _$hash = $jc(_$hash, source_.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SecurityAlertEvent')
          ..add('message', message)
          ..add('source_', source_))
        .toString();
  }
}

class SecurityAlertEventBuilder
    implements Builder<SecurityAlertEvent, SecurityAlertEventBuilder> {
  _$SecurityAlertEvent? _$v;

  String? _message;
  String? get message => _$this._message;
  set message(String? message) => _$this._message = message;

  String? _source_;
  String? get source_ => _$this._source_;
  set source_(String? source_) => _$this._source_ = source_;

  SecurityAlertEventBuilder() {
    SecurityAlertEvent._defaults(this);
  }

  SecurityAlertEventBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _message = $v.message;
      _source_ = $v.source_;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SecurityAlertEvent other) {
    _$v = other as _$SecurityAlertEvent;
  }

  @override
  void update(void Function(SecurityAlertEventBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SecurityAlertEvent build() => _build();

  _$SecurityAlertEvent _build() {
    final _$result = _$v ??
        _$SecurityAlertEvent._(
          message: BuiltValueNullFieldError.checkNotNull(
              message, r'SecurityAlertEvent', 'message'),
          source_: BuiltValueNullFieldError.checkNotNull(
              source_, r'SecurityAlertEvent', 'source_'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
