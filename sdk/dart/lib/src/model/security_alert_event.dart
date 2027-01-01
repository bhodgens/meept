//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'security_alert_event.g.dart';

/// SecurityAlertEvent
///
/// Properties:
/// * [message] 
/// * [source_] 
@BuiltValue()
abstract class SecurityAlertEvent implements Built<SecurityAlertEvent, SecurityAlertEventBuilder> {
  @BuiltValueField(wireName: r'message')
  String get message;

  @BuiltValueField(wireName: r'source')
  String get source_;

  SecurityAlertEvent._();

  factory SecurityAlertEvent([void updates(SecurityAlertEventBuilder b)]) = _$SecurityAlertEvent;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SecurityAlertEventBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SecurityAlertEvent> get serializer => _$SecurityAlertEventSerializer();
}

class _$SecurityAlertEventSerializer implements PrimitiveSerializer<SecurityAlertEvent> {
  @override
  final Iterable<Type> types = const [SecurityAlertEvent, _$SecurityAlertEvent];

  @override
  final String wireName = r'SecurityAlertEvent';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SecurityAlertEvent object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'message';
    yield serializers.serialize(
      object.message,
      specifiedType: const FullType(String),
    );
    yield r'source';
    yield serializers.serialize(
      object.source_,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    SecurityAlertEvent object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SecurityAlertEventBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'message':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.message = valueDes;
          break;
        case r'source':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.source_ = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SecurityAlertEvent deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SecurityAlertEventBuilder();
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

