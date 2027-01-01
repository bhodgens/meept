// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'upload_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$UploadService extends UploadService {
  @override
  final JsonObject? mu;
  @override
  final String? dir;
  @override
  final int? maxSizeBytes;
  @override
  final String? allowedTypes;
  @override
  final String? dbPath;
  @override
  final JsonObject? logger;

  factory _$UploadService([void Function(UploadServiceBuilder)? updates]) =>
      (UploadServiceBuilder()..update(updates))._build();

  _$UploadService._(
      {this.mu,
      this.dir,
      this.maxSizeBytes,
      this.allowedTypes,
      this.dbPath,
      this.logger})
      : super._();
  @override
  UploadService rebuild(void Function(UploadServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  UploadServiceBuilder toBuilder() => UploadServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is UploadService &&
        mu == other.mu &&
        dir == other.dir &&
        maxSizeBytes == other.maxSizeBytes &&
        allowedTypes == other.allowedTypes &&
        dbPath == other.dbPath &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, dir.hashCode);
    _$hash = $jc(_$hash, maxSizeBytes.hashCode);
    _$hash = $jc(_$hash, allowedTypes.hashCode);
    _$hash = $jc(_$hash, dbPath.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'UploadService')
          ..add('mu', mu)
          ..add('dir', dir)
          ..add('maxSizeBytes', maxSizeBytes)
          ..add('allowedTypes', allowedTypes)
          ..add('dbPath', dbPath)
          ..add('logger', logger))
        .toString();
  }
}

class UploadServiceBuilder
    implements Builder<UploadService, UploadServiceBuilder> {
  _$UploadService? _$v;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  String? _dir;
  String? get dir => _$this._dir;
  set dir(String? dir) => _$this._dir = dir;

  int? _maxSizeBytes;
  int? get maxSizeBytes => _$this._maxSizeBytes;
  set maxSizeBytes(int? maxSizeBytes) => _$this._maxSizeBytes = maxSizeBytes;

  String? _allowedTypes;
  String? get allowedTypes => _$this._allowedTypes;
  set allowedTypes(String? allowedTypes) => _$this._allowedTypes = allowedTypes;

  String? _dbPath;
  String? get dbPath => _$this._dbPath;
  set dbPath(String? dbPath) => _$this._dbPath = dbPath;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  UploadServiceBuilder() {
    UploadService._defaults(this);
  }

  UploadServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _mu = $v.mu;
      _dir = $v.dir;
      _maxSizeBytes = $v.maxSizeBytes;
      _allowedTypes = $v.allowedTypes;
      _dbPath = $v.dbPath;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(UploadService other) {
    _$v = other as _$UploadService;
  }

  @override
  void update(void Function(UploadServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  UploadService build() => _build();

  _$UploadService _build() {
    final _$result = _$v ??
        _$UploadService._(
          mu: mu,
          dir: dir,
          maxSizeBytes: maxSizeBytes,
          allowedTypes: allowedTypes,
          dbPath: dbPath,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
