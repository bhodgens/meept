//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'job_history_response.g.dart';

/// JobHistoryResponse
///
/// Properties:
/// * [jobId] 
/// * [deliveries] 
/// * [nextBefore] - NextBefore is the cursor for the next (older) page: the message_id
/// * [earlierRecordsUnavailable] - EarlierRecordsUnavailable reports that older receipts may have been
@BuiltValue()
abstract class JobHistoryResponse implements Built<JobHistoryResponse, JobHistoryResponseBuilder> {
  @BuiltValueField(wireName: r'job_id')
  String get jobId;

  @BuiltValueField(wireName: r'deliveries')
  BuiltList<String>? get deliveries;

  /// NextBefore is the cursor for the next (older) page: the message_id
  @BuiltValueField(wireName: r'next_before')
  String get nextBefore;

  /// EarlierRecordsUnavailable reports that older receipts may have been
  @BuiltValueField(wireName: r'earlier_records_unavailable')
  bool get earlierRecordsUnavailable;

  JobHistoryResponse._();

  factory JobHistoryResponse([void updates(JobHistoryResponseBuilder b)]) = _$JobHistoryResponse;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(JobHistoryResponseBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<JobHistoryResponse> get serializer => _$JobHistoryResponseSerializer();
}

class _$JobHistoryResponseSerializer implements PrimitiveSerializer<JobHistoryResponse> {
  @override
  final Iterable<Type> types = const [JobHistoryResponse, _$JobHistoryResponse];

  @override
  final String wireName = r'JobHistoryResponse';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    JobHistoryResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'job_id';
    yield serializers.serialize(
      object.jobId,
      specifiedType: const FullType(String),
    );
    yield r'deliveries';
    yield object.deliveries == null ? null : serializers.serialize(
      object.deliveries,
      specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
    );
    yield r'next_before';
    yield serializers.serialize(
      object.nextBefore,
      specifiedType: const FullType(String),
    );
    yield r'earlier_records_unavailable';
    yield serializers.serialize(
      object.earlierRecordsUnavailable,
      specifiedType: const FullType(bool),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    JobHistoryResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required JobHistoryResponseBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'job_id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.jobId = valueDes;
          break;
        case r'deliveries':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.deliveries.replace(valueDes);
          break;
        case r'next_before':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.nextBefore = valueDes;
          break;
        case r'earlier_records_unavailable':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.earlierRecordsUnavailable = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  JobHistoryResponse deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = JobHistoryResponseBuilder();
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

