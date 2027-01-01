// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'stampable_queue.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$StampableQueue extends StampableQueue {
  @override
  final BuiltList<String>? jobs;

  factory _$StampableQueue([void Function(StampableQueueBuilder)? updates]) =>
      (StampableQueueBuilder()..update(updates))._build();

  _$StampableQueue._({this.jobs}) : super._();
  @override
  StampableQueue rebuild(void Function(StampableQueueBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  StampableQueueBuilder toBuilder() => StampableQueueBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is StampableQueue && jobs == other.jobs;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, jobs.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'StampableQueue')..add('jobs', jobs))
        .toString();
  }
}

class StampableQueueBuilder
    implements Builder<StampableQueue, StampableQueueBuilder> {
  _$StampableQueue? _$v;

  ListBuilder<String>? _jobs;
  ListBuilder<String> get jobs => _$this._jobs ??= ListBuilder<String>();
  set jobs(ListBuilder<String>? jobs) => _$this._jobs = jobs;

  StampableQueueBuilder() {
    StampableQueue._defaults(this);
  }

  StampableQueueBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _jobs = $v.jobs?.toBuilder();
      _$v = null;
    }
    return this;
  }

  @override
  void replace(StampableQueue other) {
    _$v = other as _$StampableQueue;
  }

  @override
  void update(void Function(StampableQueueBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  StampableQueue build() => _build();

  _$StampableQueue _build() {
    _$StampableQueue _$result;
    try {
      _$result = _$v ??
          _$StampableQueue._(
            jobs: _jobs?.build(),
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'jobs';
        _jobs?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'StampableQueue', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
