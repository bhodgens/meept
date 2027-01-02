// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'create_session_request.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$CreateSessionRequest extends CreateSessionRequest {
  @override
  final String? name;
  @override
  final String? projectId;
  @override
  final JsonObject? detectionContext;
  @override
  final String? ownerId;
  @override
  final String? origin;

  factory _$CreateSessionRequest(
          [void Function(CreateSessionRequestBuilder)? updates]) =>
      (CreateSessionRequestBuilder()..update(updates))._build();

  _$CreateSessionRequest._(
      {this.name,
      this.projectId,
      this.detectionContext,
      this.ownerId,
      this.origin})
      : super._();
  @override
  CreateSessionRequest rebuild(
          void Function(CreateSessionRequestBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  CreateSessionRequestBuilder toBuilder() =>
      CreateSessionRequestBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is CreateSessionRequest &&
        name == other.name &&
        projectId == other.projectId &&
        detectionContext == other.detectionContext &&
        ownerId == other.ownerId &&
        origin == other.origin;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, name.hashCode);
    _$hash = $jc(_$hash, projectId.hashCode);
    _$hash = $jc(_$hash, detectionContext.hashCode);
    _$hash = $jc(_$hash, ownerId.hashCode);
    _$hash = $jc(_$hash, origin.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'CreateSessionRequest')
          ..add('name', name)
          ..add('projectId', projectId)
          ..add('detectionContext', detectionContext)
          ..add('ownerId', ownerId)
          ..add('origin', origin))
        .toString();
  }
}

class CreateSessionRequestBuilder
    implements Builder<CreateSessionRequest, CreateSessionRequestBuilder> {
  _$CreateSessionRequest? _$v;

  String? _name;
  String? get name => _$this._name;
  set name(String? name) => _$this._name = name;

  String? _projectId;
  String? get projectId => _$this._projectId;
  set projectId(String? projectId) => _$this._projectId = projectId;

  JsonObject? _detectionContext;
  JsonObject? get detectionContext => _$this._detectionContext;
  set detectionContext(JsonObject? detectionContext) =>
      _$this._detectionContext = detectionContext;

  String? _ownerId;
  String? get ownerId => _$this._ownerId;
  set ownerId(String? ownerId) => _$this._ownerId = ownerId;

  String? _origin;
  String? get origin => _$this._origin;
  set origin(String? origin) => _$this._origin = origin;

  CreateSessionRequestBuilder() {
    CreateSessionRequest._defaults(this);
  }

  CreateSessionRequestBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _name = $v.name;
      _projectId = $v.projectId;
      _detectionContext = $v.detectionContext;
      _ownerId = $v.ownerId;
      _origin = $v.origin;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(CreateSessionRequest other) {
    _$v = other as _$CreateSessionRequest;
  }

  @override
  void update(void Function(CreateSessionRequestBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  CreateSessionRequest build() => _build();

  _$CreateSessionRequest _build() {
    final _$result = _$v ??
        _$CreateSessionRequest._(
          name: name,
          projectId: projectId,
          detectionContext: detectionContext,
          ownerId: ownerId,
          origin: origin,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
