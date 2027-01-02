//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'worker_info.g.dart';

/// WorkerInfo
///
/// Properties:
/// * [id] 
/// * [capabilities] 
/// * [state] 
/// * [jobsComplete] 
/// * [jobsFailed] 
@BuiltValue()
abstract class WorkerInfo implements Built<WorkerInfo, WorkerInfoBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  @BuiltValueField(wireName: r'capabilities')
  String? get capabilities;

  @BuiltValueField(wireName: r'state')
  String get state;

  @BuiltValueField(wireName: r'jobs_complete')
  int get jobsComplete;

  @BuiltValueField(wireName: r'jobs_failed')
  int get jobsFailed;

  WorkerInfo._();

  factory WorkerInfo([void updates(WorkerInfoBuilder b)]) = _$WorkerInfo;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(WorkerInfoBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<WorkerInfo> get serializer => _$WorkerInfoSerializer();
}

class _$WorkerInfoSerializer implements PrimitiveSerializer<WorkerInfo> {
  @override
  final Iterable<Type> types = const [WorkerInfo, _$WorkerInfo];

  @override
  final String wireName = r'WorkerInfo';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    WorkerInfo object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'id';
    yield serializers.serialize(
      object.id,
      specifiedType: const FullType(String),
    );
    yield r'capabilities';
    yield object.capabilities == null ? null : serializers.serialize(
      object.capabilities,
      specifiedType: const FullType.nullable(String),
    );
    yield r'state';
    yield serializers.serialize(
      object.state,
      specifiedType: const FullType(String),
    );
    yield r'jobs_complete';
    yield serializers.serialize(
      object.jobsComplete,
      specifiedType: const FullType(int),
    );
    yield r'jobs_failed';
    yield serializers.serialize(
      object.jobsFailed,
      specifiedType: const FullType(int),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    WorkerInfo object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required WorkerInfoBuilder result,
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
        case r'capabilities':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.capabilities = valueDes;
          break;
        case r'state':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.state = valueDes;
          break;
        case r'jobs_complete':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.jobsComplete = valueDes;
          break;
        case r'jobs_failed':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.jobsFailed = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  WorkerInfo deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = WorkerInfoBuilder();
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

