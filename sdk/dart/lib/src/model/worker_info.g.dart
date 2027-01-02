// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'worker_info.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$WorkerInfo extends WorkerInfo {
  @override
  final String id;
  @override
  final String? capabilities;
  @override
  final String state;
  @override
  final int jobsComplete;
  @override
  final int jobsFailed;

  factory _$WorkerInfo([void Function(WorkerInfoBuilder)? updates]) =>
      (WorkerInfoBuilder()..update(updates))._build();

  _$WorkerInfo._(
      {required this.id,
      this.capabilities,
      required this.state,
      required this.jobsComplete,
      required this.jobsFailed})
      : super._();
  @override
  WorkerInfo rebuild(void Function(WorkerInfoBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  WorkerInfoBuilder toBuilder() => WorkerInfoBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is WorkerInfo &&
        id == other.id &&
        capabilities == other.capabilities &&
        state == other.state &&
        jobsComplete == other.jobsComplete &&
        jobsFailed == other.jobsFailed;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jc(_$hash, capabilities.hashCode);
    _$hash = $jc(_$hash, state.hashCode);
    _$hash = $jc(_$hash, jobsComplete.hashCode);
    _$hash = $jc(_$hash, jobsFailed.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'WorkerInfo')
          ..add('id', id)
          ..add('capabilities', capabilities)
          ..add('state', state)
          ..add('jobsComplete', jobsComplete)
          ..add('jobsFailed', jobsFailed))
        .toString();
  }
}

class WorkerInfoBuilder implements Builder<WorkerInfo, WorkerInfoBuilder> {
  _$WorkerInfo? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  String? _capabilities;
  String? get capabilities => _$this._capabilities;
  set capabilities(String? capabilities) => _$this._capabilities = capabilities;

  String? _state;
  String? get state => _$this._state;
  set state(String? state) => _$this._state = state;

  int? _jobsComplete;
  int? get jobsComplete => _$this._jobsComplete;
  set jobsComplete(int? jobsComplete) => _$this._jobsComplete = jobsComplete;

  int? _jobsFailed;
  int? get jobsFailed => _$this._jobsFailed;
  set jobsFailed(int? jobsFailed) => _$this._jobsFailed = jobsFailed;

  WorkerInfoBuilder() {
    WorkerInfo._defaults(this);
  }

  WorkerInfoBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _capabilities = $v.capabilities;
      _state = $v.state;
      _jobsComplete = $v.jobsComplete;
      _jobsFailed = $v.jobsFailed;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(WorkerInfo other) {
    _$v = other as _$WorkerInfo;
  }

  @override
  void update(void Function(WorkerInfoBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  WorkerInfo build() => _build();

  _$WorkerInfo _build() {
    final _$result = _$v ??
        _$WorkerInfo._(
          id: BuiltValueNullFieldError.checkNotNull(id, r'WorkerInfo', 'id'),
          capabilities: capabilities,
          state: BuiltValueNullFieldError.checkNotNull(
              state, r'WorkerInfo', 'state'),
          jobsComplete: BuiltValueNullFieldError.checkNotNull(
              jobsComplete, r'WorkerInfo', 'jobsComplete'),
          jobsFailed: BuiltValueNullFieldError.checkNotNull(
              jobsFailed, r'WorkerInfo', 'jobsFailed'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
