//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'reflection_service.g.dart';

/// ReflectionService
///
/// Properties:
/// * [queue] 
@BuiltValue()
abstract class ReflectionService implements Built<ReflectionService, ReflectionServiceBuilder> {
  @BuiltValueField(wireName: r'queue')
  JsonObject? get queue;

  ReflectionService._();

  factory ReflectionService([void updates(ReflectionServiceBuilder b)]) = _$ReflectionService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(ReflectionServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<ReflectionService> get serializer => _$ReflectionServiceSerializer();
}

class _$ReflectionServiceSerializer implements PrimitiveSerializer<ReflectionService> {
  @override
  final Iterable<Type> types = const [ReflectionService, _$ReflectionService];

  @override
  final String wireName = r'ReflectionService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    ReflectionService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.queue != null) {
      yield r'queue';
      yield serializers.serialize(
        object.queue,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    ReflectionService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required ReflectionServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'queue':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.queue = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  ReflectionService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = ReflectionServiceBuilder();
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

