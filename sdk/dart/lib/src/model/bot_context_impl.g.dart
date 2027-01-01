// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'bot_context_impl.dart';

// **************************************************************************
// BuiltValueGenerator
// **************************************************************************

class _$BotContextImpl extends BotContextImpl {
  @override
  final JsonObject? pushService;
  @override
  final JsonObject? logger;

  factory _$BotContextImpl([void Function(BotContextImplBuilder)? updates]) =>
      (BotContextImplBuilder()..update(updates))._build();

  _$BotContextImpl._({this.pushService, this.logger}) : super._();
  @override
  BotContextImpl rebuild(void Function(BotContextImplBuilder) updates) =>
      (toBuilder()..update(updates)).build();

  @override
  BotContextImplBuilder toBuilder() => BotContextImplBuilder()..replace(this);

  @override
  bool operator ==(Object other) {
    if (identical(other, this)) return true;
    return other is BotContextImpl &&
        pushService == other.pushService &&
        logger == other.logger;
  }

  @override
  int get hashCode {
    var _$hash = 0;
    _$hash = $jc(_$hash, pushService.hashCode);
    _$hash = $jc(_$hash, logger.hashCode);
    _$hash = $jf(_$hash);
    return _$hash;
  }

  @override
  String toString() {
    return (newBuiltValueToStringHelper(r'BotContextImpl')
          ..add('pushService', pushService)
          ..add('logger', logger))
        .toString();
  }
}

class BotContextImplBuilder
    implements Builder<BotContextImpl, BotContextImplBuilder> {
  _$BotContextImpl? _$v;

  JsonObject? _pushService;
  JsonObject? get pushService => _$this._pushService;
  set pushService(JsonObject? pushService) => _$this._pushService = pushService;

  JsonObject? _logger;
  JsonObject? get logger => _$this._logger;
  set logger(JsonObject? logger) => _$this._logger = logger;

  BotContextImplBuilder() {
    BotContextImpl._defaults(this);
  }

  BotContextImplBuilder get _$this {
    final $v = _$v;
    if ($v != null) {
      _pushService = $v.pushService;
      _logger = $v.logger;
      _$v = null;
    }
    return this;
  }

  @override
  void replace(BotContextImpl other) {
    _$v = other as _$BotContextImpl;
  }

  @override
  void update(void Function(BotContextImplBuilder)? updates) {
    if (updates != null) updates(this);
  }

  @override
  BotContextImpl build() => _build();

  _$BotContextImpl _build() {
    final _$result = _$v ??
        _$BotContextImpl._(
          pushService: pushService,
          logger: logger,
        );
    replace(_$result);
    return _$result;
  }
}

// ignore_for_file: deprecated_member_use_from_same_package,type=lint
