// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'employee_explain.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$EmployeeExplain extends EmployeeExplain {
  @override
  final String? ID;
  @override
  final bool? constitutionPresent;
  @override
  final String? toolsAllowed;
  @override
  final String? toolsForbidden;

  factory _$EmployeeExplain([void Function(EmployeeExplainBuilder)? updates]) =>
      (EmployeeExplainBuilder()..update(updates))._build();

  _$EmployeeExplain._(
      {this.ID,
      this.constitutionPresent,
      this.toolsAllowed,
      this.toolsForbidden})
      : super._();
  @override
  EmployeeExplain rebuild(void Function(EmployeeExplainBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  EmployeeExplainBuilder toBuilder() => EmployeeExplainBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is EmployeeExplain &&
        ID == other.ID &&
        constitutionPresent == other.constitutionPresent &&
        toolsAllowed == other.toolsAllowed &&
        toolsForbidden == other.toolsForbidden;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, ID.hashCode);
    _$hash = $jc(_$hash, constitutionPresent.hashCode);
    _$hash = $jc(_$hash, toolsAllowed.hashCode);
    _$hash = $jc(_$hash, toolsForbidden.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'EmployeeExplain')
          ..add('ID', ID)
          ..add('constitutionPresent', constitutionPresent)
          ..add('toolsAllowed', toolsAllowed)
          ..add('toolsForbidden', toolsForbidden))
        .toString();
  }
}

class EmployeeExplainBuilder
    implements Builder<EmployeeExplain, EmployeeExplainBuilder> {
  _$EmployeeExplain? _$v;

  String? _ID;
  String? get ID => _$this._ID;
  set ID(String? ID) => _$this._ID = ID;

  bool? _constitutionPresent;
  bool? get constitutionPresent => _$this._constitutionPresent;
  set constitutionPresent(bool? constitutionPresent) =>
      _$this._constitutionPresent = constitutionPresent;

  String? _toolsAllowed;
  String? get toolsAllowed => _$this._toolsAllowed;
  set toolsAllowed(String? toolsAllowed) => _$this._toolsAllowed = toolsAllowed;

  String? _toolsForbidden;
  String? get toolsForbidden => _$this._toolsForbidden;
  set toolsForbidden(String? toolsForbidden) =>
      _$this._toolsForbidden = toolsForbidden;

  EmployeeExplainBuilder() {
    EmployeeExplain._defaults(this);
  }

  EmployeeExplainBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _ID = $v.ID;
      _constitutionPresent = $v.constitutionPresent;
      _toolsAllowed = $v.toolsAllowed;
      _toolsForbidden = $v.toolsForbidden;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(EmployeeExplain other) {
    _$v = other as _$EmployeeExplain;
  }

  @override
  void update(void Function(EmployeeExplainBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  EmployeeExplain build() => _build();

  _$EmployeeExplain _build() {
    final _$result = _$v ??
        _$EmployeeExplain._(
          ID: ID,
          constitutionPresent: constitutionPresent,
          toolsAllowed: toolsAllowed,
          toolsForbidden: toolsForbidden,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
