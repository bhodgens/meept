//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'tier_spec.g.dart';

/// TierSpec
///
/// Properties:
/// * [label] 
/// * [dir] 
@BuiltValue()
abstract class TierSpec implements Built<TierSpec, TierSpecBuilder> {
  @BuiltValueField(wireName: r'label')
  JsonObject? get label;

  @BuiltValueField(wireName: r'dir')
  String? get dir;

  TierSpec._();

  factory TierSpec([void updates(TierSpecBuilder b)]) = _$TierSpec;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(TierSpecBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<TierSpec> get serializer => _$TierSpecSerializer();
}

class _$TierSpecSerializer implements PrimitiveSerializer<TierSpec> {
  @override
  final Iterable<Type> types = const [TierSpec, _$TierSpec];

  @override
  final String wireName = r'TierSpec';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    TierSpec object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.label != null) {
      yield r'label';
      yield serializers.serialize(
        object.label,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.dir != null) {
      yield r'dir';
      yield serializers.serialize(
        object.dir,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    TierSpec object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required TierSpecBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'label':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.label = valueDes;
          break;
        case r'dir':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.dir = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  TierSpec deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = TierSpecBuilder();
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

