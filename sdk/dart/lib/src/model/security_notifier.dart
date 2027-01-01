//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'security_notifier.g.dart';

/// SecurityNotifier
///
/// Properties:
/// * [channel] 
/// * [b] 
/// * [logger] 
/// * [publisher] 
/// * [seenMu] - seenPush is the channel-B dedup ledger, keyed by source+\"|\"+message.
/// * [seenPush] 
/// * [seenOrder] 
@BuiltValue()
abstract class SecurityNotifier implements Built<SecurityNotifier, SecurityNotifierBuilder> {
  @BuiltValueField(wireName: r'channel')
  String? get channel;

  @BuiltValueField(wireName: r'b')
  JsonObject? get b;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  @BuiltValueField(wireName: r'publisher')
  JsonObject? get publisher;

  /// seenPush is the channel-B dedup ledger, keyed by source+\"|\"+message.
  @BuiltValueField(wireName: r'seenMu')
  JsonObject? get seenMu;

  @BuiltValueField(wireName: r'seenPush')
  String? get seenPush;

  @BuiltValueField(wireName: r'seenOrder')
  JsonObject? get seenOrder;

  SecurityNotifier._();

  factory SecurityNotifier([void updates(SecurityNotifierBuilder b)]) = _$SecurityNotifier;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SecurityNotifierBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SecurityNotifier> get serializer => _$SecurityNotifierSerializer();
}

class _$SecurityNotifierSerializer implements PrimitiveSerializer<SecurityNotifier> {
  @override
  final Iterable<Type> types = const [SecurityNotifier, _$SecurityNotifier];

  @override
  final String wireName = r'SecurityNotifier';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SecurityNotifier object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.channel != null) {
      yield r'channel';
      yield serializers.serialize(
        object.channel,
        specifiedType: const FullType(String),
      );
    }
    if (object.b != null) {
      yield r'b';
      yield serializers.serialize(
        object.b,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.logger != null) {
      yield r'logger';
      yield serializers.serialize(
        object.logger,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.publisher != null) {
      yield r'publisher';
      yield serializers.serialize(
        object.publisher,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.seenMu != null) {
      yield r'seenMu';
      yield serializers.serialize(
        object.seenMu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.seenPush != null) {
      yield r'seenPush';
      yield serializers.serialize(
        object.seenPush,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.seenOrder != null) {
      yield r'seenOrder';
      yield serializers.serialize(
        object.seenOrder,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SecurityNotifier object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SecurityNotifierBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'channel':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.channel = valueDes;
          break;
        case r'b':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.b = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        case r'publisher':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.publisher = valueDes;
          break;
        case r'seenMu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.seenMu = valueDes;
          break;
        case r'seenPush':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.seenPush = valueDes;
          break;
        case r'seenOrder':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.seenOrder = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SecurityNotifier deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SecurityNotifierBuilder();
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

