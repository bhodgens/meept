// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'groups_service.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$GroupsService extends GroupsService {
  @override
  final JsonObject? cfg;
  @override
  final String? bundledAgentsDir;
  @override
  final String? extraDiscoverDirs;
  @override
  final JsonObject? employeeExplain;
  @override
  final JsonObject? groupsSectionProvider;

  factory _$GroupsService([void Function(GroupsServiceBuilder)? updates]) =>
      (GroupsServiceBuilder()..update(updates))._build();

  _$GroupsService._(
      {this.cfg,
      this.bundledAgentsDir,
      this.extraDiscoverDirs,
      this.employeeExplain,
      this.groupsSectionProvider})
      : super._();
  @override
  GroupsService rebuild(void Function(GroupsServiceBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  GroupsServiceBuilder toBuilder() => GroupsServiceBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is GroupsService &&
        cfg == other.cfg &&
        bundledAgentsDir == other.bundledAgentsDir &&
        extraDiscoverDirs == other.extraDiscoverDirs &&
        employeeExplain == other.employeeExplain &&
        groupsSectionProvider == other.groupsSectionProvider;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, cfg.hashCode);
    _$hash = $jc(_$hash, bundledAgentsDir.hashCode);
    _$hash = $jc(_$hash, extraDiscoverDirs.hashCode);
    _$hash = $jc(_$hash, employeeExplain.hashCode);
    _$hash = $jc(_$hash, groupsSectionProvider.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'GroupsService')
          ..add('cfg', cfg)
          ..add('bundledAgentsDir', bundledAgentsDir)
          ..add('extraDiscoverDirs', extraDiscoverDirs)
          ..add('employeeExplain', employeeExplain)
          ..add('groupsSectionProvider', groupsSectionProvider))
        .toString();
  }
}

class GroupsServiceBuilder
    implements Builder<GroupsService, GroupsServiceBuilder> {
  _$GroupsService? _$v;

  JsonObject? _cfg;
  JsonObject? get cfg => _$this._cfg;
  set cfg(JsonObject? cfg) => _$this._cfg = cfg;

  String? _bundledAgentsDir;
  String? get bundledAgentsDir => _$this._bundledAgentsDir;
  set bundledAgentsDir(String? bundledAgentsDir) =>
      _$this._bundledAgentsDir = bundledAgentsDir;

  String? _extraDiscoverDirs;
  String? get extraDiscoverDirs => _$this._extraDiscoverDirs;
  set extraDiscoverDirs(String? extraDiscoverDirs) =>
      _$this._extraDiscoverDirs = extraDiscoverDirs;

  JsonObject? _employeeExplain;
  JsonObject? get employeeExplain => _$this._employeeExplain;
  set employeeExplain(JsonObject? employeeExplain) =>
      _$this._employeeExplain = employeeExplain;

  JsonObject? _groupsSectionProvider;
  JsonObject? get groupsSectionProvider => _$this._groupsSectionProvider;
  set groupsSectionProvider(JsonObject? groupsSectionProvider) =>
      _$this._groupsSectionProvider = groupsSectionProvider;

  GroupsServiceBuilder() {
    GroupsService._defaults(this);
  }

  GroupsServiceBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _cfg = $v.cfg;
      _bundledAgentsDir = $v.bundledAgentsDir;
      _extraDiscoverDirs = $v.extraDiscoverDirs;
      _employeeExplain = $v.employeeExplain;
      _groupsSectionProvider = $v.groupsSectionProvider;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(GroupsService other) {
    _$v = other as _$GroupsService;
  }

  @override
  void update(void Function(GroupsServiceBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  GroupsService build() => _build();

  _$GroupsService _build() {
    final _$result = _$v ??
        _$GroupsService._(
          cfg: cfg,
          bundledAgentsDir: bundledAgentsDir,
          extraDiscoverDirs: extraDiscoverDirs,
          employeeExplain: employeeExplain,
          groupsSectionProvider: groupsSectionProvider,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
