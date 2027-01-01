//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'unlink_session_request.g.dart';

/// UnlinkSessionRequest
///
/// Properties:
/// * [taskId] 
/// * [sessionId] 
@BuiltValue()
abstract class UnlinkSessionRequest implements Built<UnlinkSessionRequest, UnlinkSessionRequestBuilder> {
  @BuiltValueField(wireName: r'task_id')
  String get taskId;

  @BuiltValueField(wireName: r'session_id')
  String get sessionId;

  UnlinkSessionRequest._();

  factory UnlinkSessionRequest([void updates(UnlinkSessionRequestBuilder b)]) = _$UnlinkSessionRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(UnlinkSessionRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<UnlinkSessionRequest> get serializer => _$UnlinkSessionRequestSerializer();
}

class _$UnlinkSessionRequestSerializer implements PrimitiveSerializer<UnlinkSessionRequest> {
  @override
  final Iterable<Type> types = const [UnlinkSessionRequest, _$UnlinkSessionRequest];

  @override
  final String wireName = r'UnlinkSessionRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    UnlinkSessionRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'task_id';
    yield serializers.serialize(
      object.taskId,
      specifiedType: const FullType(String),
    );
    yield r'session_id';
    yield serializers.serialize(
      object.sessionId,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    UnlinkSessionRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required UnlinkSessionRequestBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'task_id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.taskId = valueDes;
          break;
        case r'session_id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.sessionId = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  UnlinkSessionRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = UnlinkSessionRequestBuilder();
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

