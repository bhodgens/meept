// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'prompt_detail.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PromptDetail extends PromptDetail {
  @override
  final String content;

  factory _$PromptDetail([void Function(PromptDetailBuilder)? updates]) =>
      (PromptDetailBuilder()..update(updates))._build();

  _$PromptDetail._({required this.content}) : super._();
  @override
  PromptDetail rebuild(void Function(PromptDetailBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PromptDetailBuilder toBuilder() => PromptDetailBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PromptDetail && content == other.content;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, content.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PromptDetail')
          ..add('content', content))
        .toString();
  }
}

class PromptDetailBuilder
    implements Builder<PromptDetail, PromptDetailBuilder> {
  _$PromptDetail? _$v;

  String? _content;
  String? get content => _$this._content;
  set content(String? content) => _$this._content = content;

  PromptDetailBuilder() {
    PromptDetail._defaults(this);
  }

  PromptDetailBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _content = $v.content;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PromptDetail other) {
    _$v = other as _$PromptDetail;
  }

  @override
  void update(void Function(PromptDetailBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PromptDetail build() => _build();

  _$PromptDetail _build() {
    final _$result = _$v ??
        _$PromptDetail._(
          content: BuiltValueNullFieldError.checkNotNull(
              content, r'PromptDetail', 'content'),
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
