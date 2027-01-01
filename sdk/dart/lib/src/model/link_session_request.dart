//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'link_session_request.g.dart';

/// LinkSessionRequest
///
/// Properties:
/// * [taskId] 
/// * [sessionId] 
@BuiltValue()
abstract class LinkSessionRequest implements Built<LinkSessionRequest, LinkSessionRequestBuilder> {
  @BuiltValueField(wireName: r'task_id')
  String get taskId;

  @BuiltValueField(wireName: r'session_id')
  String get sessionId;

  LinkSessionRequest._();

  factory LinkSessionRequest([void updates(LinkSessionRequestBuilder b)]) = _$LinkSessionRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(LinkSessionRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<LinkSessionRequest> get serializer => _$LinkSessionRequestSerializer();
}

class _$LinkSessionRequestSerializer implements PrimitiveSerializer<LinkSessionRequest> {
  @override
  final Iterable<Type> types = const [LinkSessionRequest, _$LinkSessionRequest];

  @override
  final String wireName = r'LinkSessionRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    LinkSessionRequest object, {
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
    LinkSessionRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required LinkSessionRequestBuilder result,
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
  LinkSessionRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = LinkSessionRequestBuilder();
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

