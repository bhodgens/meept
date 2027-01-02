// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'job_detail_response.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$JobDetailResponse extends JobDetailResponse {
  @override
  final JsonObject job;
  @override
  final JsonObject? config;

  factory _$JobDetailResponse(
          [void Function(JobDetailResponseBuilder)? updates]) =>
      (JobDetailResponseBuilder()..update(updates))._build();

  _$JobDetailResponse._({required this.job, this.config}) : super._();
  @override
  JobDetailResponse rebuild(void Function(JobDetailResponseBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  JobDetailResponseBuilder toBuilder() =>
      JobDetailResponseBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is JobDetailResponse &&
        job == other.job &&
        config == other.config;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, job.hashCode);
    _$hash = $jc(_$hash, config.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'JobDetailResponse')
          ..add('job', job)
          ..add('config', config))
        .toString();
  }
}

class JobDetailResponseBuilder
    implements Builder<JobDetailResponse, JobDetailResponseBuilder> {
  _$JobDetailResponse? _$v;

  JsonObject? _job;
  JsonObject? get job => _$this._job;
  set job(JsonObject? job) => _$this._job = job;

  JsonObject? _config;
  JsonObject? get config => _$this._config;
  set config(JsonObject? config) => _$this._config = config;

  JobDetailResponseBuilder() {
    JobDetailResponse._defaults(this);
  }

  JobDetailResponseBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _job = $v.job;
      _config = $v.config;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(JobDetailResponse other) {
    _$v = other as _$JobDetailResponse;
  }

  @override
  void update(void Function(JobDetailResponseBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  JobDetailResponse build() => _build();

  _$JobDetailResponse _build() {
    final _$result = _$v ??
        _$JobDetailResponse._(
          job: BuiltValueNullFieldError.checkNotNull(
              job, r'JobDetailResponse', 'job'),
          config: config,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
