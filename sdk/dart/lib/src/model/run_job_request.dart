//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'run_job_request.g.dart';

/// RunJobRequest
///
/// Properties:
/// * [id] 
@BuiltValue()
abstract class RunJobRequest implements Built<RunJobRequest, RunJobRequestBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  RunJobRequest._();

  factory RunJobRequest([void updates(RunJobRequestBuilder b)]) = _$RunJobRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(RunJobRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<RunJobRequest> get serializer => _$RunJobRequestSerializer();
}

class _$RunJobRequestSerializer implements PrimitiveSerializer<RunJobRequest> {
  @override
  final Iterable<Type> types = const [RunJobRequest, _$RunJobRequest];

  @override
  final String wireName = r'RunJobRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    RunJobRequest object, {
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
    RunJobRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required RunJobRequestBuilder result,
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
  RunJobRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = RunJobRequestBuilder();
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

