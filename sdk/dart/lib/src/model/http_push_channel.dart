//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'http_push_channel.g.dart';

/// HTTPPushChannel
///
/// Properties:
/// * [notifier] 
/// * [logger] 
@BuiltValue()
abstract class HTTPPushChannel implements Built<HTTPPushChannel, HTTPPushChannelBuilder> {
  @BuiltValueField(wireName: r'notifier')
  JsonObject? get notifier;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  HTTPPushChannel._();

  factory HTTPPushChannel([void updates(HTTPPushChannelBuilder b)]) = _$HTTPPushChannel;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(HTTPPushChannelBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<HTTPPushChannel> get serializer => _$HTTPPushChannelSerializer();
}

class _$HTTPPushChannelSerializer implements PrimitiveSerializer<HTTPPushChannel> {
  @override
  final Iterable<Type> types = const [HTTPPushChannel, _$HTTPPushChannel];

  @override
  final String wireName = r'HTTPPushChannel';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    HTTPPushChannel object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.notifier != null) {
      yield r'notifier';
      yield serializers.serialize(
        object.notifier,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.logger != null) {
      yield r'logger';
      yield serializers.serialize(
        object.logger,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    HTTPPushChannel object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required HTTPPushChannelBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'notifier':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.notifier = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  HTTPPushChannel deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = HTTPPushChannelBuilder();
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

