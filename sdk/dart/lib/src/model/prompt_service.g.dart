// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'prompt_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PromptService extends PromptService {
  @override
  final BuiltList<String>? fixed;
  @override
  final JsonObject? mu;
  @override
  final String? projectDir;

  factory _$PromptService([void Function(PromptServiceBuilder)? updates]) =>
      (PromptServiceBuilder()..update(updates))._build();

  _$PromptService._({this.fixed, this.mu, this.projectDir}) : super._();
  @override
  PromptService rebuild(void Function(PromptServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PromptServiceBuilder toBuilder() => PromptServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PromptService &&
        fixed == other.fixed &&
        mu == other.mu &&
        projectDir == other.projectDir;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, fixed.hashCode);
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, projectDir.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PromptService')
          ..add('fixed', fixed)
          ..add('mu', mu)
          ..add('projectDir', projectDir))
        .toString();
  }
}

class PromptServiceBuilder
    implements Builder<PromptService, PromptServiceBuilder> {
  _$PromptService? _$v;

  ListBuilder<String>? _fixed;
  ListBuilder<String> get fixed => _$this._fixed ??= ListBuilder<String>();
  set fixed(ListBuilder<String>? fixed) => _$this._fixed = fixed;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  String? _projectDir;
  String? get projectDir => _$this._projectDir;
  set projectDir(String? projectDir) => _$this._projectDir = projectDir;

  PromptServiceBuilder() {
    PromptService._defaults(this);
  }

  PromptServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _fixed = $v.fixed?.toBuilder();
      _mu = $v.mu;
      _projectDir = $v.projectDir;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PromptService other) {
    _$v = other as _$PromptService;
  }

  @override
  void update(void Function(PromptServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PromptService build() => _build();

  _$PromptService _build() {
    _$PromptService _$result;
    try {
      _$result = _$v ??
          _$PromptService._(
            fixed: _fixed?.build(),
            mu: mu,
            projectDir: projectDir,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'fixed';
        _fixed?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'PromptService', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
