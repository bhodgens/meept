// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'security_notification.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$SecurityNotification extends SecurityNotification {
  @override
  final String? ID;
  @override
  final String? timestamp;
  @override
  final String? type;
  @override
  final String? title;
  @override
  final String? message;
  @override
  final String? source_;

  factory _$SecurityNotification(
          [void Function(SecurityNotificationBuilder)? updates]) =>
      (SecurityNotificationBuilder()..update(updates))._build();

  _$SecurityNotification._(
      {this.ID,
      this.timestamp,
      this.type,
      this.title,
      this.message,
      this.source_})
      : super._();
  @override
  SecurityNotification rebuild(
          void Function(SecurityNotificationBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  SecurityNotificationBuilder toBuilder() =>
      SecurityNotificationBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is SecurityNotification &&
        ID == other.ID &&
        timestamp == other.timestamp &&
        type == other.type &&
        title == other.title &&
        message == other.message &&
        source_ == other.source_;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, ID.hashCode);
    _$hash = $jc(_$hash, timestamp.hashCode);
    _$hash = $jc(_$hash, type.hashCode);
    _$hash = $jc(_$hash, title.hashCode);
    _$hash = $jc(_$hash, message.hashCode);
    _$hash = $jc(_$hash, source_.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'SecurityNotification')
          ..add('ID', ID)
          ..add('timestamp', timestamp)
          ..add('type', type)
          ..add('title', title)
          ..add('message', message)
          ..add('source_', source_))
        .toString();
  }
}

class SecurityNotificationBuilder
    implements Builder<SecurityNotification, SecurityNotificationBuilder> {
  _$SecurityNotification? _$v;

  String? _ID;
  String? get ID => _$this._ID;
  set ID(String? ID) => _$this._ID = ID;

  String? _timestamp;
  String? get timestamp => _$this._timestamp;
  set timestamp(String? timestamp) => _$this._timestamp = timestamp;

  String? _type;
  String? get type => _$this._type;
  set type(String? type) => _$this._type = type;

  String? _title;
  String? get title => _$this._title;
  set title(String? title) => _$this._title = title;

  String? _message;
  String? get message => _$this._message;
  set message(String? message) => _$this._message = message;

  String? _source_;
  String? get source_ => _$this._source_;
  set source_(String? source_) => _$this._source_ = source_;

  SecurityNotificationBuilder() {
    SecurityNotification._defaults(this);
  }

  SecurityNotificationBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _ID = $v.ID;
      _timestamp = $v.timestamp;
      _type = $v.type;
      _title = $v.title;
      _message = $v.message;
      _source_ = $v.source_;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(SecurityNotification other) {
    _$v = other as _$SecurityNotification;
  }

  @override
  void update(void Function(SecurityNotificationBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  SecurityNotification build() => _build();

  _$SecurityNotification _build() {
    final _$result = _$v ??
        _$SecurityNotification._(
          ID: ID,
          timestamp: timestamp,
          type: type,
          title: title,
          message: message,
          source_: source_,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
