// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'push_history.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$PushHistory extends PushHistory {
  @override
  final BuiltList<String>? entries;
  @override
  final JsonObject? mu;
  @override
  final int? maxSize;

  factory _$PushHistory([void Function(PushHistoryBuilder)? updates]) =>
      (PushHistoryBuilder()..update(updates))._build();

  _$PushHistory._({this.entries, this.mu, this.maxSize}) : super._();
  @override
  PushHistory rebuild(void Function(PushHistoryBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  PushHistoryBuilder toBuilder() => PushHistoryBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is PushHistory &&
        entries == other.entries &&
        mu == other.mu &&
        maxSize == other.maxSize;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, entries.hashCode);
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, maxSize.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'PushHistory')
          ..add('entries', entries)
          ..add('mu', mu)
          ..add('maxSize', maxSize))
        .toString();
  }
}

class PushHistoryBuilder implements Builder<PushHistory, PushHistoryBuilder> {
  _$PushHistory? _$v;

  ListBuilder<String>? _entries;
  ListBuilder<String> get entries => _$this._entries ??= ListBuilder<String>();
  set entries(ListBuilder<String>? entries) => _$this._entries = entries;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  int? _maxSize;
  int? get maxSize => _$this._maxSize;
  set maxSize(int? maxSize) => _$this._maxSize = maxSize;

  PushHistoryBuilder() {
    PushHistory._defaults(this);
  }

  PushHistoryBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _entries = $v.entries?.toBuilder();
      _mu = $v.mu;
      _maxSize = $v.maxSize;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(PushHistory other) {
    _$v = other as _$PushHistory;
  }

  @override
  void update(void Function(PushHistoryBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  PushHistory build() => _build();

  _$PushHistory _build() {
    _$PushHistory _$result;
    try {
      _$result = _$v ??
          _$PushHistory._(
            entries: _entries?.build(),
            mu: mu,
            maxSize: maxSize,
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'entries';
        _entries?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'PushHistory', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
