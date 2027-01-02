//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'session_tool_call.g.dart';

/// SessionToolCall
///
/// Properties:
/// * [toolName] 
/// * [arguments] 
/// * [timestamp] 
@BuiltValue()
abstract class SessionToolCall implements Built<SessionToolCall, SessionToolCallBuilder> {
  @BuiltValueField(wireName: r'ToolName')
  String? get toolName;

  @BuiltValueField(wireName: r'Arguments')
  String? get arguments;

  @BuiltValueField(wireName: r'Timestamp')
  String? get timestamp;

  SessionToolCall._();

  factory SessionToolCall([void updates(SessionToolCallBuilder b)]) = _$SessionToolCall;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SessionToolCallBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SessionToolCall> get serializer => _$SessionToolCallSerializer();
}

class _$SessionToolCallSerializer implements PrimitiveSerializer<SessionToolCall> {
  @override
  final Iterable<Type> types = const [SessionToolCall, _$SessionToolCall];

  @override
  final String wireName = r'SessionToolCall';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SessionToolCall object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.toolName != null) {
      yield r'ToolName';
      yield serializers.serialize(
        object.toolName,
        specifiedType: const FullType(String),
      );
    }
    if (object.arguments != null) {
      yield r'Arguments';
      yield serializers.serialize(
        object.arguments,
        specifiedType: const FullType(String),
      );
    }
    if (object.timestamp != null) {
      yield r'Timestamp';
      yield serializers.serialize(
        object.timestamp,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SessionToolCall object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SessionToolCallBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'ToolName':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.toolName = valueDes;
          break;
        case r'Arguments':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.arguments = valueDes;
          break;
        case r'Timestamp':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.timestamp = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SessionToolCall deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SessionToolCallBuilder();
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

