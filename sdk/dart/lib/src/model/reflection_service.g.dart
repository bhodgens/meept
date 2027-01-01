// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'reflection_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$ReflectionService extends ReflectionService {
  @override
  final JsonObject? queue;

  factory _$ReflectionService(
          [void Function(ReflectionServiceBuilder)? updates]) =>
      (ReflectionServiceBuilder()..update(updates))._build();

  _$ReflectionService._({this.queue}) : super._();
  @override
  ReflectionService rebuild(void Function(ReflectionServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  ReflectionServiceBuilder toBuilder() =>
      ReflectionServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is ReflectionService && queue == other.queue;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, queue.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'ReflectionService')
          ..add('queue', queue))
        .toString();
  }
}

class ReflectionServiceBuilder
    implements Builder<ReflectionService, ReflectionServiceBuilder> {
  _$ReflectionService? _$v;

  JsonObject? _queue;
  JsonObject? get queue => _$this._queue;
  set queue(JsonObject? queue) => _$this._queue = queue;

  ReflectionServiceBuilder() {
    ReflectionService._defaults(this);
  }

  ReflectionServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _queue = $v.queue;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(ReflectionService other) {
    _$v = other as _$ReflectionService;
  }

  @override
  void update(void Function(ReflectionServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  ReflectionService build() => _build();

  _$ReflectionService _build() {
    final _$result = _$v ??
        _$ReflectionService._(
          queue: queue,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
