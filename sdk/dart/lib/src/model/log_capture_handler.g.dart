// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'log_capture_handler.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$LogCaptureHandler extends LogCaptureHandler {
  @override
  final JsonObject? mu;
  @override
  final BuiltList<String>? records;

  factory _$LogCaptureHandler(
          [void Function(LogCaptureHandlerBuilder)? updates]) =>
      (LogCaptureHandlerBuilder()..update(updates))._build();

  _$LogCaptureHandler._({this.mu, this.records}) : super._();
  @override
  LogCaptureHandler rebuild(void Function(LogCaptureHandlerBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  LogCaptureHandlerBuilder toBuilder() =>
      LogCaptureHandlerBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is LogCaptureHandler &&
        mu == other.mu &&
        records == other.records;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, mu.hashCode);
    _$hash = $jc(_$hash, records.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'LogCaptureHandler')
          ..add('mu', mu)
          ..add('records', records))
        .toString();
  }
}

class LogCaptureHandlerBuilder
    implements Builder<LogCaptureHandler, LogCaptureHandlerBuilder> {
  _$LogCaptureHandler? _$v;

  JsonObject? _mu;
  JsonObject? get mu => _$this._mu;
  set mu(JsonObject? mu) => _$this._mu = mu;

  ListBuilder<String>? _records;
  ListBuilder<String> get records => _$this._records ??= ListBuilder<String>();
  set records(ListBuilder<String>? records) => _$this._records = records;

  LogCaptureHandlerBuilder() {
    LogCaptureHandler._defaults(this);
  }

  LogCaptureHandlerBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _mu = $v.mu;
      _records = $v.records?.toBuilder();
      _$v = null;
    }
    return this;
  }

  @override
  void replace(LogCaptureHandler other) {
    _$v = other as _$LogCaptureHandler;
  }

  @override
  void update(void Function(LogCaptureHandlerBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  LogCaptureHandler build() => _build();

  _$LogCaptureHandler _build() {
    _$LogCaptureHandler _$result;
    try {
      _$result = _$v ??
          _$LogCaptureHandler._(
            mu: mu,
            records: _records?.build(),
          );
    } catch (_) {
      late String _$failedField;
      try {
        _$failedField = 'records';
        _records?.build();
      } catch (e) {
        throw BuiltValueNestedFieldError(
            r'LogCaptureHandler', _$failedField, e.toString());
      }
      rethrow;
    }
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
