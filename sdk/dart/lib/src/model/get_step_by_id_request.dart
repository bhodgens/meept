//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'get_step_by_id_request.g.dart';

/// GetStepByIDRequest
///
/// Properties:
/// * [id] 
@BuiltValue()
abstract class GetStepByIDRequest implements Built<GetStepByIDRequest, GetStepByIDRequestBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  GetStepByIDRequest._();

  factory GetStepByIDRequest([void updates(GetStepByIDRequestBuilder b)]) = _$GetStepByIDRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(GetStepByIDRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<GetStepByIDRequest> get serializer => _$GetStepByIDRequestSerializer();
}

class _$GetStepByIDRequestSerializer implements PrimitiveSerializer<GetStepByIDRequest> {
  @override
  final Iterable<Type> types = const [GetStepByIDRequest, _$GetStepByIDRequest];

  @override
  final String wireName = r'GetStepByIDRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    GetStepByIDRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'id';
    yield serializers.serialize(
      object.id,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    GetStepByIDRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required GetStepByIDRequestBuilder result,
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
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  GetStepByIDRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = GetStepByIDRequestBuilder();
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

