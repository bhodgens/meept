//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'stampable_queue.g.dart';

/// StampableQueue
///
/// Properties:
/// * [jobs] 
@BuiltValue()
abstract class StampableQueue implements Built<StampableQueue, StampableQueueBuilder> {
  @BuiltValueField(wireName: r'jobs')
  BuiltList<String>? get jobs;

  StampableQueue._();

  factory StampableQueue([void updates(StampableQueueBuilder b)]) = _$StampableQueue;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(StampableQueueBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<StampableQueue> get serializer => _$StampableQueueSerializer();
}

class _$StampableQueueSerializer implements PrimitiveSerializer<StampableQueue> {
  @override
  final Iterable<Type> types = const [StampableQueue, _$StampableQueue];

  @override
  final String wireName = r'StampableQueue';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    StampableQueue object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.jobs != null) {
      yield r'jobs';
      yield serializers.serialize(
        object.jobs,
        specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    StampableQueue object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required StampableQueueBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'jobs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.jobs.replace(valueDes);
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  StampableQueue deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = StampableQueueBuilder();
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

