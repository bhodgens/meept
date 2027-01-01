// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'prompt_dirs.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PromptDirs extends PromptDirs {
  @override
  final String? project;
  @override
  final String? user;
  @override
  final String? system;
  @override
  final String? bundled;

  factory _$PromptDirs([void Function(PromptDirsBuilder)? updates]) =>
      (PromptDirsBuilder()..update(updates))._build();

  _$PromptDirs._({this.project, this.user, this.system, this.bundled})
      : super._();
  @override
  PromptDirs rebuild(void Function(PromptDirsBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PromptDirsBuilder toBuilder() => PromptDirsBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PromptDirs &&
        project == other.project &&
        user == other.user &&
        system == other.system &&
        bundled == other.bundled;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, project.hashCode);
    _$hash = $jc(_$hash, user.hashCode);
    _$hash = $jc(_$hash, system.hashCode);
    _$hash = $jc(_$hash, bundled.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PromptDirs')
          ..add('project', project)
          ..add('user', user)
          ..add('system', system)
          ..add('bundled', bundled))
        .toString();
  }
}

class PromptDirsBuilder implements Builder<PromptDirs, PromptDirsBuilder> {
  _$PromptDirs? _$v;

  String? _project;
  String? get project => _$this._project;
  set project(String? project) => _$this._project = project;

  String? _user;
  String? get user => _$this._user;
  set user(String? user) => _$this._user = user;

  String? _system;
  String? get system => _$this._system;
  set system(String? system) => _$this._system = system;

  String? _bundled;
  String? get bundled => _$this._bundled;
  set bundled(String? bundled) => _$this._bundled = bundled;

  PromptDirsBuilder() {
    PromptDirs._defaults(this);
  }

  PromptDirsBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _project = $v.project;
      _user = $v.user;
      _system = $v.system;
      _bundled = $v.bundled;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PromptDirs other) {
    _$v = other as _$PromptDirs;
  }

  @override
  void update(void Function(PromptDirsBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PromptDirs build() => _build();

  _$PromptDirs _build() {
    final _$result = _$v ??
        _$PromptDirs._(
          project: project,
          user: user,
          system: system,
          bundled: bundled,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
