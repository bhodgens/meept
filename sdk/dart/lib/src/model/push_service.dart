//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'push_service.g.dart';

/// PushService
///
/// Properties:
/// * [bus] 
/// * [channels] 
/// * [logger] 
/// * [effects] - effects is the external-effect idempotency ledger. Nil (tests,
/// * [mu] - prefs is the per-user notification gate (Plan 3 Phase 5). Nil
/// * [prefs] 
/// * [history] - history records delivered pushes (Plan 3 Phase 5). Nil (feature
@BuiltValue()
abstract class PushService implements Built<PushService, PushServiceBuilder> {
  @BuiltValueField(wireName: r'bus')
  JsonObject? get bus;

  @BuiltValueField(wireName: r'channels')
  JsonObject? get channels;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  /// effects is the external-effect idempotency ledger. Nil (tests,
  @BuiltValueField(wireName: r'effects')
  JsonObject? get effects;

  /// prefs is the per-user notification gate (Plan 3 Phase 5). Nil
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'prefs')
  JsonObject? get prefs;

  /// history records delivered pushes (Plan 3 Phase 5). Nil (feature
  @BuiltValueField(wireName: r'history')
  JsonObject? get history;

  PushService._();

  factory PushService([void updates(PushServiceBuilder b)]) = _$PushService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PushServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PushService> get serializer => _$PushServiceSerializer();
}

class _$PushServiceSerializer implements PrimitiveSerializer<PushService> {
  @override
  final Iterable<Type> types = const [PushService, _$PushService];

  @override
  final String wireName = r'PushService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PushService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.bus != null) {
      yield r'bus';
      yield serializers.serialize(
        object.bus,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.channels != null) {
      yield r'channels';
      yield serializers.serialize(
        object.channels,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.logger != null) {
      yield r'logger';
      yield serializers.serialize(
        object.logger,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.effects != null) {
      yield r'effects';
      yield serializers.serialize(
        object.effects,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.prefs != null) {
      yield r'prefs';
      yield serializers.serialize(
        object.prefs,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.history != null) {
      yield r'history';
      yield serializers.serialize(
        object.history,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    PushService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PushServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'bus':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.bus = valueDes;
          break;
        case r'channels':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.channels = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        case r'effects':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.effects = valueDes;
          break;
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'prefs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.prefs = valueDes;
          break;
        case r'history':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.history = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PushService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PushServiceBuilder();
    final serializedList = (serialized as Iterable<Object?>).toList();
    final unhandled = <Object?>[];
    _deserializeProperties(
      serializers,
      serialized,
      specifiedType: specifiedType,
      serializedList: serializedList,
      unhandled: unhandled,
      result: result,
    );
    return result.build();
  }
}

