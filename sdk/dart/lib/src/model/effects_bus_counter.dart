//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'effects_bus_counter.g.dart';

/// EffectsBusCounter
///
/// Properties:
/// * [mu] 
/// * [count] 
@BuiltValue()
abstract class EffectsBusCounter implements Built<EffectsBusCounter, EffectsBusCounterBuilder> {
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'count')
  String? get count;

  EffectsBusCounter._();

  factory EffectsBusCounter([void updates(EffectsBusCounterBuilder b)]) = _$EffectsBusCounter;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(EffectsBusCounterBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<EffectsBusCounter> get serializer => _$EffectsBusCounterSerializer();
}

class _$EffectsBusCounterSerializer implements PrimitiveSerializer<EffectsBusCounter> {
  @override
  final Iterable<Type> types = const [EffectsBusCounter, _$EffectsBusCounter];

  @override
  final String wireName = r'EffectsBusCounter';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    EffectsBusCounter object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.count != null) {
      yield r'count';
      yield serializers.serialize(
        object.count,
        specifiedType: const FullType.nullable(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    EffectsBusCounter object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required EffectsBusCounterBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'count':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.count = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  EffectsBusCounter deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = EffectsBusCounterBuilder();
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

