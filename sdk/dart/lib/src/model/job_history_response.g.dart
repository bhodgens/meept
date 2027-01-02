// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'job_history_response.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$JobHistoryResponse extends JobHistoryResponse {
  @override
  final String jobId;
  @override
  final BuiltList<String>? deliveries;
  @override
  final String nextBefore;
  @override
  final bool earlierRecordsUnavailable;

  factory _$JobHistoryResponse(
          [void Function(JobHistoryResponseBuilder)? updates]) =>
      (JobHistoryResponseBuilder()..update(updates))._build();

  _$JobHistoryResponse._(
      {required this.jobId,
      this.deliveries,
      required this.nextBefore,
      required this.earlierRecordsUnavailable})
      : super._();
  @override
  JobHistoryResponse rebuild(
          void Function(JobHistoryResponseBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  JobHistoryResponseBuilder toBuilder() =>
      JobHistoryResponseBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is JobHistoryResponse &&
        jobId == other.jobId &&
        deliveries == other.deliveries &&
        nextBefore == other.nextBefore &&
        earlierRecordsUnavailable == other.earlierRecordsUnavailable;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, jobId.hashCode);
    _$hash = $jc(_$hash, deliveries.hashCode);
    _$hash = $jc(_$hash, nextBefore.hashCode);
    _$hash = $jc(_$hash, earlierRecordsUnavailable.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'JobHistoryResponse')
          ..add('jobId', jobId)
          ..add('deliveries', deliveries)
          ..add('nextBefore', nextBefore)
          ..add('earlierRecordsUnavailable', earlierRecordsUnavailable))
        .toString();
  }
}

class JobHistoryResponseBuilder
    implements Builder<JobHistoryResponse, JobHistoryResponseBuilder> {
  _$JobHistoryResponse? _$v;

  String? _jobId;
  String? get jobId => _$this._jobId;
  set jobId(String? jobId) => _$this._jobId = jobId;

  ListBuilder<String>? _deliveries;
  ListBuilder<String> get deliveries =>
      _$this._deliveries ??= ListBuilder<String>();
  set deliveries(ListBuilder<String>? deliveries) =>
      _$this._deliveries = deliveries;

  String? _nextBefore;
  String? get nextBefore => _$this._nextBefore;
  set nextBefore(String? nextBefore) => _$this._nextBefore = nextBefore;

  bool? _earlierRecordsUnavailable;
  bool? get earlierRecordsUnavailable => _$this._earlierRecordsUnavailable;
  set earlierRecordsUnavailable(bool? earlierRecordsUnavailable) =>
      _$this._earlierRecordsUnavailable = earlierRecordsUnavailable;

  JobHistoryResponseBuilder() {
    JobHistoryResponse._defaults(this);
  }

  JobHistoryResponseBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _jobId = $v.jobId;
      _deliveries = $v.deliveries?.toBuilder();
      _nextBefore = $v.nextBefore;
      _earlierRecordsUnavailable = $v.earlierRecordsUnavailable;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(JobHistoryResponse other) {
    _$v = other as _$JobHistoryResponse;
  }

  @override
  void update(void Function(JobHistoryResponseBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  JobHistoryResponse build() => _build();

  _$JobHistoryResponse _build() {
    _$JobHistoryResponse _$result;
    try {
      _$result = _$v ??
          _$JobHistoryResponse._(
            jobId: BuiltValueNullFieldError.checkNotNull(
                jobId, r'JobHistoryResponse', 'jobId'),
            deliveries: _deliveries?.build(),
            nextBefore: BuiltValueNullFieldError.checkNotNull(
                nextBefore, r'JobHistoryResponse', 'nextBefore'),
            earlierRecordsUnavailable: BuiltValueNullFieldError.checkNotNull(
                earlierRecordsUnavailable,
                r'JobHistoryResponse',
                'earlierRecordsUnavailable'),
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'deliveries';
        _deliveries?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'JobHistoryResponse', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
