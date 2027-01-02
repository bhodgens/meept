//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'steer_spy_chatter.g.dart';

/// SteerSpyChatter
///
/// Properties:
/// * [hook] 
@BuiltValue()
abstract class SteerSpyChatter implements Built<SteerSpyChatter, SteerSpyChatterBuilder> {
  @BuiltValueField(wireName: r'hook')
  JsonObject? get hook;

  SteerSpyChatter._();

  factory SteerSpyChatter([void updates(SteerSpyChatterBuilder b)]) = _$SteerSpyChatter;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SteerSpyChatterBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SteerSpyChatter> get serializer => _$SteerSpyChatterSerializer();
}

class _$SteerSpyChatterSerializer implements PrimitiveSerializer<SteerSpyChatter> {
  @override
  final Iterable<Type> types = const [SteerSpyChatter, _$SteerSpyChatter];

  @override
  final String wireName = r'SteerSpyChatter';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SteerSpyChatter object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.hook != null) {
      yield r'hook';
      yield serializers.serialize(
        object.hook,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SteerSpyChatter object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SteerSpyChatterBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'hook':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.hook = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SteerSpyChatter deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SteerSpyChatterBuilder();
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

