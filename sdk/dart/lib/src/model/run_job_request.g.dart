// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'run_job_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$RunJobRequest extends RunJobRequest {
  @override
  final String id;

  factory _$RunJobRequest([void Function(RunJobRequestBuilder)? updates]) =>
      (RunJobRequestBuilder()..update(updates))._build();

  _$RunJobRequest._({required this.id}) : super._();
  @override
  RunJobRequest rebuild(void Function(RunJobRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  RunJobRequestBuilder toBuilder() => RunJobRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is RunJobRequest && id == other.id;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, id.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'RunJobRequest')..add('id', id))
        .toString();
  }
}

class RunJobRequestBuilder
    implements Builder<RunJobRequest, RunJobRequestBuilder> {
  _$RunJobRequest? _$v;

  String? _id;
  String? get id => _$this._id;
  set id(String? id) => _$this._id = id;

  RunJobRequestBuilder() {
    RunJobRequest._defaults(this);
  }

  RunJobRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _id = $v.id;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(RunJobRequest other) {
    _$v = other as _$RunJobRequest;
  }

  @override
  void update(void Function(RunJobRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  RunJobRequest build() => _build();

  _$RunJobRequest _build() {
    final _$result = _$v ??
        _$RunJobRequest._(
          id: BuiltValueNullFieldError.checkNotNull(id, r'RunJobRequest', 'id'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
