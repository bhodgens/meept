// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'captured_log_record.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$CapturedLogRecord extends CapturedLogRecord {
  @override
  final JsonObject? level;
  @override
  final String? msg;
  @override
  final String? attrs;

  factory _$CapturedLogRecord(
          [void Function(CapturedLogRecordBuilder)? updates]) =>
      (CapturedLogRecordBuilder()..update(updates))._build();

  _$CapturedLogRecord._({this.level, this.msg, this.attrs}) : super._();
  @override
  CapturedLogRecord rebuild(void Function(CapturedLogRecordBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  CapturedLogRecordBuilder toBuilder() =>
      CapturedLogRecordBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is CapturedLogRecord &&
        level == other.level &&
        msg == other.msg &&
        attrs == other.attrs;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, level.hashCode);
    _$hash = $jc(_$hash, msg.hashCode);
    _$hash = $jc(_$hash, attrs.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'CapturedLogRecord')
          ..add('level', level)
          ..add('msg', msg)
          ..add('attrs', attrs))
        .toString();
  }
}

class CapturedLogRecordBuilder
    implements Builder<CapturedLogRecord, CapturedLogRecordBuilder> {
  _$CapturedLogRecord? _$v;

  JsonObject? _level;
  JsonObject? get level => _$this._level;
  set level(JsonObject? level) => _$this._level = level;

  String? _msg;
  String? get msg => _$this._msg;
  set msg(String? msg) => _$this._msg = msg;

  String? _attrs;
  String? get attrs => _$this._attrs;
  set attrs(String? attrs) => _$this._attrs = attrs;

  CapturedLogRecordBuilder() {
    CapturedLogRecord._defaults(this);
  }

  CapturedLogRecordBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _level = $v.level;
      _msg = $v.msg;
      _attrs = $v.attrs;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(CapturedLogRecord other) {
    _$v = other as _$CapturedLogRecord;
  }

  @override
  void update(void Function(CapturedLogRecordBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  CapturedLogRecord build() => _build();

  _$CapturedLogRecord _build() {
    final _$result = _$v ??
        _$CapturedLogRecord._(
          level: level,
          msg: msg,
          attrs: attrs,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
