//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'tui_push_channel.g.dart';

/// TUIPushChannel
///
/// Properties:
/// * [notifier] 
/// * [logger] 
@BuiltValue()
abstract class TUIPushChannel implements Built<TUIPushChannel, TUIPushChannelBuilder> {
  @BuiltValueField(wireName: r'notifier')
  JsonObject? get notifier;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  TUIPushChannel._();

  factory TUIPushChannel([void updates(TUIPushChannelBuilder b)]) = _$TUIPushChannel;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(TUIPushChannelBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<TUIPushChannel> get serializer => _$TUIPushChannelSerializer();
}

class _$TUIPushChannelSerializer implements PrimitiveSerializer<TUIPushChannel> {
  @override
  final Iterable<Type> types = const [TUIPushChannel, _$TUIPushChannel];

  @override
  final String wireName = r'TUIPushChannel';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    TUIPushChannel object, {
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
    TUIPushChannel object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required TUIPushChannelBuilder result,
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
  TUIPushChannel deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = TUIPushChannelBuilder();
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

