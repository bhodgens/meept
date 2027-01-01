// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'prompt_entry.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PromptEntry extends PromptEntry {
  @override
  final String name;
  @override
  final JsonObject tier;
  @override
  final String sourcePath;
  @override
  final String modified;

  factory _$PromptEntry([void Function(PromptEntryBuilder)? updates]) =>
      (PromptEntryBuilder()..update(updates))._build();

  _$PromptEntry._(
      {required this.name,
      required this.tier,
      required this.sourcePath,
      required this.modified})
      : super._();
  @override
  PromptEntry rebuild(void Function(PromptEntryBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PromptEntryBuilder toBuilder() => PromptEntryBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PromptEntry &&
        name == other.name &&
        tier == other.tier &&
        sourcePath == other.sourcePath &&
        modified == other.modified;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, name.hashCode);
    _$hash = $jc(_$hash, tier.hashCode);
    _$hash = $jc(_$hash, sourcePath.hashCode);
    _$hash = $jc(_$hash, modified.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PromptEntry')
          ..add('name', name)
          ..add('tier', tier)
          ..add('sourcePath', sourcePath)
          ..add('modified', modified))
        .toString();
  }
}

class PromptEntryBuilder implements Builder<PromptEntry, PromptEntryBuilder> {
  _$PromptEntry? _$v;

  String? _name;
  String? get name => _$this._name;
  set name(String? name) => _$this._name = name;

  JsonObject? _tier;
  JsonObject? get tier => _$this._tier;
  set tier(JsonObject? tier) => _$this._tier = tier;

  String? _sourcePath;
  String? get sourcePath => _$this._sourcePath;
  set sourcePath(String? sourcePath) => _$this._sourcePath = sourcePath;

  String? _modified;
  String? get modified => _$this._modified;
  set modified(String? modified) => _$this._modified = modified;

  PromptEntryBuilder() {
    PromptEntry._defaults(this);
  }

  PromptEntryBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _name = $v.name;
      _tier = $v.tier;
      _sourcePath = $v.sourcePath;
      _modified = $v.modified;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PromptEntry other) {
    _$v = other as _$PromptEntry;
  }

  @override
  void update(void Function(PromptEntryBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PromptEntry build() => _build();

  _$PromptEntry _build() {
    final _$result = _$v ??
        _$PromptEntry._(
          name: BuiltValueNullFieldError.checkNotNull(
              name, r'PromptEntry', 'name'),
          tier: BuiltValueNullFieldError.checkNotNull(
              tier, r'PromptEntry', 'tier'),
          sourcePath: BuiltValueNullFieldError.checkNotNull(
              sourcePath, r'PromptEntry', 'sourcePath'),
          modified: BuiltValueNullFieldError.checkNotNull(
              modified, r'PromptEntry', 'modified'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
