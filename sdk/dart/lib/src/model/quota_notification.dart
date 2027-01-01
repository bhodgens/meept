//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'quota_notification.g.dart';

/// QuotaNotification
///
/// Properties:
/// * [agentID] 
/// * [providerID] 
/// * [modelID] 
/// * [title] 
/// * [message] 
/// * [priority] 
/// * [escalation] 
@BuiltValue()
abstract class QuotaNotification implements Built<QuotaNotification, QuotaNotificationBuilder> {
  @BuiltValueField(wireName: r'AgentID')
  String? get agentID;

  @BuiltValueField(wireName: r'ProviderID')
  String? get providerID;

  @BuiltValueField(wireName: r'ModelID')
  String? get modelID;

  @BuiltValueField(wireName: r'Title')
  String? get title;

  @BuiltValueField(wireName: r'Message')
  String? get message;

  @BuiltValueField(wireName: r'Priority')
  JsonObject? get priority;

  @BuiltValueField(wireName: r'Escalation')
  String? get escalation;

  QuotaNotification._();

  factory QuotaNotification([void updates(QuotaNotificationBuilder b)]) = _$QuotaNotification;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(QuotaNotificationBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<QuotaNotification> get serializer => _$QuotaNotificationSerializer();
}

class _$QuotaNotificationSerializer implements PrimitiveSerializer<QuotaNotification> {
  @override
  final Iterable<Type> types = const [QuotaNotification, _$QuotaNotification];

  @override
  final String wireName = r'QuotaNotification';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    QuotaNotification object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.agentID != null) {
      yield r'AgentID';
      yield serializers.serialize(
        object.agentID,
        specifiedType: const FullType(String),
      );
    }
    if (object.providerID != null) {
      yield r'ProviderID';
      yield serializers.serialize(
        object.providerID,
        specifiedType: const FullType(String),
      );
    }
    if (object.modelID != null) {
      yield r'ModelID';
      yield serializers.serialize(
        object.modelID,
        specifiedType: const FullType(String),
      );
    }
    if (object.title != null) {
      yield r'Title';
      yield serializers.serialize(
        object.title,
        specifiedType: const FullType(String),
      );
    }
    if (object.message != null) {
      yield r'Message';
      yield serializers.serialize(
        object.message,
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
    if (object.escalation != null) {
      yield r'Escalation';
      yield serializers.serialize(
        object.escalation,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    QuotaNotification object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required QuotaNotificationBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'AgentID':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.agentID = valueDes;
          break;
        case r'ProviderID':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.providerID = valueDes;
          break;
        case r'ModelID':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.modelID = valueDes;
          break;
        case r'Title':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.title = valueDes;
          break;
        case r'Message':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.message = valueDes;
          break;
        case r'Priority':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.priority = valueDes;
          break;
        case r'Escalation':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.escalation = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  QuotaNotification deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = QuotaNotificationBuilder();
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

