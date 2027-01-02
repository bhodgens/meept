// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'quota_notification.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$QuotaNotification extends QuotaNotification {
  @override
  final String? agentID;
  @override
  final String? providerID;
  @override
  final String? modelID;
  @override
  final String? title;
  @override
  final String? message;
  @override
  final JsonObject? priority;
  @override
  final String? escalation;

  factory _$QuotaNotification(
          [void Function(QuotaNotificationBuilder)? updates]) =>
      (QuotaNotificationBuilder()..update(updates))._build();

  _$QuotaNotification._(
      {this.agentID,
      this.providerID,
      this.modelID,
      this.title,
      this.message,
      this.priority,
      this.escalation})
      : super._();
  @override
  QuotaNotification rebuild(void Function(QuotaNotificationBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  QuotaNotificationBuilder toBuilder() =>
      QuotaNotificationBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is QuotaNotification &&
        agentID == other.agentID &&
        providerID == other.providerID &&
        modelID == other.modelID &&
        title == other.title &&
        message == other.message &&
        priority == other.priority &&
        escalation == other.escalation;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, agentID.hashCode);
    _$hash = $jc(_$hash, providerID.hashCode);
    _$hash = $jc(_$hash, modelID.hashCode);
    _$hash = $jc(_$hash, title.hashCode);
    _$hash = $jc(_$hash, message.hashCode);
    _$hash = $jc(_$hash, priority.hashCode);
    _$hash = $jc(_$hash, escalation.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'QuotaNotification')
          ..add('agentID', agentID)
          ..add('providerID', providerID)
          ..add('modelID', modelID)
          ..add('title', title)
          ..add('message', message)
          ..add('priority', priority)
          ..add('escalation', escalation))
        .toString();
  }
}

class QuotaNotificationBuilder
    implements Builder<QuotaNotification, QuotaNotificationBuilder> {
  _$QuotaNotification? _$v;

  String? _agentID;
  String? get agentID => _$this._agentID;
  set agentID(String? agentID) => _$this._agentID = agentID;

  String? _providerID;
  String? get providerID => _$this._providerID;
  set providerID(String? providerID) => _$this._providerID = providerID;

  String? _modelID;
  String? get modelID => _$this._modelID;
  set modelID(String? modelID) => _$this._modelID = modelID;

  String? _title;
  String? get title => _$this._title;
  set title(String? title) => _$this._title = title;

  String? _message;
  String? get message => _$this._message;
  set message(String? message) => _$this._message = message;

  JsonObject? _priority;
  JsonObject? get priority => _$this._priority;
  set priority(JsonObject? priority) => _$this._priority = priority;

  String? _escalation;
  String? get escalation => _$this._escalation;
  set escalation(String? escalation) => _$this._escalation = escalation;

  QuotaNotificationBuilder() {
    QuotaNotification._defaults(this);
  }

  QuotaNotificationBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _agentID = $v.agentID;
      _providerID = $v.providerID;
      _modelID = $v.modelID;
      _title = $v.title;
      _message = $v.message;
      _priority = $v.priority;
      _escalation = $v.escalation;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(QuotaNotification other) {
    _$v = other as _$QuotaNotification;
  }

  @override
  void update(void Function(QuotaNotificationBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  QuotaNotification build() => _build();

  _$QuotaNotification _build() {
    final _$result = _$v ??
        _$QuotaNotification._(
          agentID: agentID,
          providerID: providerID,
          modelID: modelID,
          title: title,
          message: message,
          priority: priority,
          escalation: escalation,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
