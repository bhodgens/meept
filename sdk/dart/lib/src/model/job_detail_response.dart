//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'job_detail_response.g.dart';

/// JobDetailResponse
///
/// Properties:
/// * [job] 
/// * [config] 
@BuiltValue()
abstract class JobDetailResponse implements Built<JobDetailResponse, JobDetailResponseBuilder> {
  @BuiltValueField(wireName: r'job')
  JsonObject get job;

  @BuiltValueField(wireName: r'config')
  JsonObject? get config;

  JobDetailResponse._();

  factory JobDetailResponse([void updates(JobDetailResponseBuilder b)]) = _$JobDetailResponse;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(JobDetailResponseBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<JobDetailResponse> get serializer => _$JobDetailResponseSerializer();
}

class _$JobDetailResponseSerializer implements PrimitiveSerializer<JobDetailResponse> {
  @override
  final Iterable<Type> types = const [JobDetailResponse, _$JobDetailResponse];

  @override
  final String wireName = r'JobDetailResponse';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    JobDetailResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'job';
    yield serializers.serialize(
      object.job,
      specifiedType: const FullType(JsonObject),
    );
    if (object.config != null) {
      yield r'config';
      yield serializers.serialize(
        object.config,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    JobDetailResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required JobDetailResponseBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'job':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.job = valueDes;
          break;
        case r'config':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.config = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  JobDetailResponse deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = JobDetailResponseBuilder();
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

