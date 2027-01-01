// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'task_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$TaskService extends TaskService {
  @override
  final JsonObject? registry;
  @override
  final JsonObject? planLister;
  @override
  final JsonObject? sessionStore;
  @override
  final JsonObject? logger;

  factory _$TaskService([void Function(TaskServiceBuilder)? updates]) =>
      (TaskServiceBuilder()..update(updates))._build();

  _$TaskService._(
      {this.registry, this.planLister, this.sessionStore, this.logger})
      : super._();
  @override
  TaskService rebuild(void Function(TaskServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  TaskServiceBuilder toBuilder() => TaskServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is TaskService &&
        registry == other.registry &&
        planLister == other.planLister &&
        sessionStore == other.sessionStore &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, registry.hashCode);
    _$hash = $jc(_$hash, planLister.hashCode);
    _$hash = $jc(_$hash, sessionStore.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'TaskService')
          ..add('registry', registry)
          ..add('planLister', planLister)
          ..add('sessionStore', sessionStore)
          ..add('logger', logger))
        .toString();
  }
}

class TaskServiceBuilder implements Builder<TaskService, TaskServiceBuilder> {
  _$TaskService? _$v;

  JsonObject? _registry;
  JsonObject? get registry => _$this._registry;
  set registry(JsonObject? registry) => _$this._registry = registry;

  JsonObject? _planLister;
  JsonObject? get planLister => _$this._planLister;
  set planLister(JsonObject? planLister) => _$this._planLister = planLister;

  JsonObject? _sessionStore;
  JsonObject? get sessionStore => _$this._sessionStore;
  set sessionStore(JsonObject? sessionStore) =>
      _$this._sessionStore = sessionStore;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  TaskServiceBuilder() {
    TaskService._defaults(this);
  }

  TaskServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _registry = $v.registry;
      _planLister = $v.planLister;
      _sessionStore = $v.sessionStore;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(TaskService other) {
    _$v = other as _$TaskService;
  }

  @override
  void update(void Function(TaskServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  TaskService build() => _build();

  _$TaskService _build() {
    final _$result = _$v ??
        _$TaskService._(
          registry: registry,
          planLister: planLister,
          sessionStore: sessionStore,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
