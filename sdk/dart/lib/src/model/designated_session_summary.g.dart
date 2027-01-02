// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'designated_session_summary.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$DesignatedSessionSummary extends DesignatedSessionSummary {
  @override
  final String id;
  @override
  final String name;
  @override
  final String lastActivity;
  @override
  final JsonObject? designation;

  factory _$DesignatedSessionSummary(
          [void Function(DesignatedSessionSummaryBuilder)? updates]) =>
      (DesignatedSessionSummaryBuilder()..update(updates))._build();

  _$DesignatedSessionSummary._(
      {required this.id,
      required this.name,
      required this.lastActivity,
      this.designation})
      : super._();
  @override
  DesignatedSessionSummary rebuild(
          void Function(DesignatedSessionSummaryBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  DesignatedSessionSummaryBuilder toBuilder() =>
      DesignatedSessionSummaryBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is DesignatedSessionSummary &&
        id == other.id &&
        name == other.name &&
        lastActivity == other.lastActivity &&
        designation == other.designation;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, name.hashCode);
    _$hash = $jc(_$hash, lastActivity.hashCode);
    _$hash = $jc(_$hash, designation.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'DesignatedSessionSummary')
          ..add('id', id)
          ..add('name', name)
          ..add('lastActivity', lastActivity)
          ..add('designation', designation))
        .toString();
  }
}

class DesignatedSessionSummaryBuilder
    implements
        Builder<DesignatedSessionSummary, DesignatedSessionSummaryBuilder> {
  _$DesignatedSessionSummary? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _name;
  String? get name => _$this._name;
  set name(String? name) => _$this._name = name;

  String? _lastActivity;
  String? get lastActivity => _$this._lastActivity;
  set lastActivity(String? lastActivity) => _$this._lastActivity = lastActivity;

  JsonObject? _designation;
  JsonObject? get designation => _$this._designation;
  set designation(JsonObject? designation) => _$this._designation = designation;

  DesignatedSessionSummaryBuilder() {
    DesignatedSessionSummary._defaults(this);
  }

  DesignatedSessionSummaryBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _name = $v.name;
      _lastActivity = $v.lastActivity;
      _designation = $v.designation;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(DesignatedSessionSummary other) {
    _$v = other as _$DesignatedSessionSummary;
  }

  @override
  void update(void Function(DesignatedSessionSummaryBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  DesignatedSessionSummary build() => _build();

  _$DesignatedSessionSummary _build() {
    final _$result = _$v ??
        _$DesignatedSessionSummary._(
          id: BuiltValueNullFieldError.checkNotNull(
              id, r'DesignatedSessionSummary', 'id'),
          name: BuiltValueNullFieldError.checkNotNull(
              name, r'DesignatedSessionSummary', 'name'),
          lastActivity: BuiltValueNullFieldError.checkNotNull(
              lastActivity, r'DesignatedSessionSummary', 'lastActivity'),
          designation: designation,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
