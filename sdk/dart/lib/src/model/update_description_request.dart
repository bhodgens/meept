//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'update_description_request.g.dart';

/// UpdateDescriptionRequest
///
/// Properties:
/// * [id] 
/// * [description] 
@BuiltValue()
abstract class UpdateDescriptionRequest implements Built<UpdateDescriptionRequest, UpdateDescriptionRequestBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  @BuiltValueField(wireName: r'description')
  String get description;

  UpdateDescriptionRequest._();

  factory UpdateDescriptionRequest([void updates(UpdateDescriptionRequestBuilder b)]) = _$UpdateDescriptionRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(UpdateDescriptionRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<UpdateDescriptionRequest> get serializer => _$UpdateDescriptionRequestSerializer();
}

class _$UpdateDescriptionRequestSerializer implements PrimitiveSerializer<UpdateDescriptionRequest> {
  @override
  final Iterable<Type> types = const [UpdateDescriptionRequest, _$UpdateDescriptionRequest];

  @override
  final String wireName = r'UpdateDescriptionRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    UpdateDescriptionRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'id';
    yield serializers.serialize(
      object.id,
      specifiedType: const FullType(String),
    );
    yield r'description';
    yield serializers.serialize(
      object.description,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    UpdateDescriptionRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required UpdateDescriptionRequestBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.id = valueDes;
          break;
        case r'description':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.description = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  UpdateDescriptionRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = UpdateDescriptionRequestBuilder();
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

