//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'push_request.g.dart';

/// PushRequest
///
/// Properties:
/// * [sessionIDs] - SessionIDs identifies the recipient sessions. Empty means all sessions.
/// * [source_] - Source identifies the subsystem originating the push.
/// * [type] - Type categorizes the notification.
/// * [content] - Content is the human-readable body of the notification.
/// * [priority] - Priority indicates urgency.
@BuiltValue()
abstract class PushRequest implements Built<PushRequest, PushRequestBuilder> {
  /// SessionIDs identifies the recipient sessions. Empty means all sessions.
  @BuiltValueField(wireName: r'SessionIDs')
  String? get sessionIDs;

  /// Source identifies the subsystem originating the push.
  @BuiltValueField(wireName: r'Source')
  String? get source_;

  /// Type categorizes the notification.
  @BuiltValueField(wireName: r'Type')
  JsonObject? get type;

  /// Content is the human-readable body of the notification.
  @BuiltValueField(wireName: r'Content')
  String? get content;

  /// Priority indicates urgency.
  @BuiltValueField(wireName: r'Priority')
  JsonObject? get priority;

  PushRequest._();

  factory PushRequest([void updates(PushRequestBuilder b)]) = _$PushRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PushRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PushRequest> get serializer => _$PushRequestSerializer();
}

class _$PushRequestSerializer implements PrimitiveSerializer<PushRequest> {
  @override
  final Iterable<Type> types = const [PushRequest, _$PushRequest];

  @override
  final String wireName = r'PushRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PushRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.sessionIDs != null) {
      yield r'SessionIDs';
      yield serializers.serialize(
        object.sessionIDs,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.source_ != null) {
      yield r'Source';
      yield serializers.serialize(
        object.source_,
        specifiedType: const FullType(String),
      );
    }
    if (object.type != null) {
      yield r'Type';
      yield serializers.serialize(
        object.type,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.content != null) {
      yield r'Content';
      yield serializers.serialize(
        object.content,
        specifiedType: const FullType(String),
      );
    }
    if (object.priority != null) {
      yield r'Priority';
      yield serializers.serialize(
        object.priority,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    PushRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PushRequestBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'SessionIDs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.sessionIDs = valueDes;
          break;
        case r'Source':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.source_ = valueDes;
          break;
        case r'Type':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.type = valueDes;
          break;
        case r'Content':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.content = valueDes;
          break;
        case r'Priority':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.priority = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PushRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PushRequestBuilder();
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

