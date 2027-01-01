//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'bot_context_impl.g.dart';

/// BotContextImpl
///
/// Properties:
/// * [pushService] 
/// * [logger] 
@BuiltValue()
abstract class BotContextImpl implements Built<BotContextImpl, BotContextImplBuilder> {
  @BuiltValueField(wireName: r'pushService')
  JsonObject? get pushService;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  BotContextImpl._();

  factory BotContextImpl([void updates(BotContextImplBuilder b)]) = _$BotContextImpl;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(BotContextImplBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<BotContextImpl> get serializer => _$BotContextImplSerializer();
}

class _$BotContextImplSerializer implements PrimitiveSerializer<BotContextImpl> {
  @override
  final Iterable<Type> types = const [BotContextImpl, _$BotContextImpl];

  @override
  final String wireName = r'BotContextImpl';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    BotContextImpl object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.pushService != null) {
      yield r'pushService';
      yield serializers.serialize(
        object.pushService,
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
  }

  @override
  Object serialize(
    Serializers serializers,
    BotContextImpl object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required BotContextImplBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'pushService':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.pushService = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  BotContextImpl deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = BotContextImplBuilder();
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

