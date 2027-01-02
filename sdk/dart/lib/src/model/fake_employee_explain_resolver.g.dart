// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'fake_employee_explain_resolver.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$FakeEmployeeExplainResolver extends FakeEmployeeExplainResolver {
  @override
  final JsonObject? view;

  factory _$FakeEmployeeExplainResolver(
          [void Function(FakeEmployeeExplainResolverBuilder)? updates]) =>
      (FakeEmployeeExplainResolverBuilder()..update(updates))._build();

  _$FakeEmployeeExplainResolver._({this.view}) : super._();
  @override
  FakeEmployeeExplainResolver rebuild(
          void Function(FakeEmployeeExplainResolverBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  FakeEmployeeExplainResolverBuilder toBuilder() =>
      FakeEmployeeExplainResolverBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is FakeEmployeeExplainResolver && view == other.view;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, view.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'FakeEmployeeExplainResolver')
          ..add('view', view))
        .toString();
  }
}

class FakeEmployeeExplainResolverBuilder
    implements
        Builder<FakeEmployeeExplainResolver,
            FakeEmployeeExplainResolverBuilder> {
  _$FakeEmployeeExplainResolver? _$v;

  JsonObject? _view;
  JsonObject? get view => _$this._view;
  set view(JsonObject? view) => _$this._view = view;

  FakeEmployeeExplainResolverBuilder() {
    FakeEmployeeExplainResolver._defaults(this);
  }

  FakeEmployeeExplainResolverBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _view = $v.view;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(FakeEmployeeExplainResolver other) {
    _$v = other as _$FakeEmployeeExplainResolver;
  }

  @override
  void update(void Function(FakeEmployeeExplainResolverBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  FakeEmployeeExplainResolver build() => _build();

  _$FakeEmployeeExplainResolver _build() {
    final _$result = _$v ??
        _$FakeEmployeeExplainResolver._(
          view: view,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
