// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'employee_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$EmployeeService extends EmployeeService {
  @override
  final JsonObject? manager;
  @override
  final JsonObject? logger;

  factory _$EmployeeService([void Function(EmployeeServiceBuilder)? updates]) =>
      (EmployeeServiceBuilder()..update(updates))._build();

  _$EmployeeService._({this.manager, this.logger}) : super._();
  @override
  EmployeeService rebuild(void Function(EmployeeServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  EmployeeServiceBuilder toBuilder() => EmployeeServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is EmployeeService &&
        manager == other.manager &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, manager.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'EmployeeService')
          ..add('manager', manager)
          ..add('logger', logger))
        .toString();
  }
}

class EmployeeServiceBuilder
    implements Builder<EmployeeService, EmployeeServiceBuilder> {
  _$EmployeeService? _$v;

  JsonObject? _manager;
  JsonObject? get manager => _$this._manager;
  set manager(JsonObject? manager) => _$this._manager = manager;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  EmployeeServiceBuilder() {
    EmployeeService._defaults(this);
  }

  EmployeeServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _manager = $v.manager;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(EmployeeService other) {
    _$v = other as _$EmployeeService;
  }

  @override
  void update(void Function(EmployeeServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  EmployeeService build() => _build();

  _$EmployeeService _build() {
    final _$result = _$v ??
        _$EmployeeService._(
          manager: manager,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
