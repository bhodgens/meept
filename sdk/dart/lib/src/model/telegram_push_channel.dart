//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'telegram_push_channel.g.dart';

/// TelegramPushChannel
///
/// Properties:
/// * [bot] 
/// * [sidToChat] 
/// * [broadcastCh] 
/// * [logger] 
@BuiltValue()
abstract class TelegramPushChannel implements Built<TelegramPushChannel, TelegramPushChannelBuilder> {
  @BuiltValueField(wireName: r'bot')
  JsonObject? get bot;

  @BuiltValueField(wireName: r'sidToChat')
  String? get sidToChat;

  @BuiltValueField(wireName: r'broadcastCh')
  int? get broadcastCh;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  TelegramPushChannel._();

  factory TelegramPushChannel([void updates(TelegramPushChannelBuilder b)]) = _$TelegramPushChannel;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(TelegramPushChannelBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<TelegramPushChannel> get serializer => _$TelegramPushChannelSerializer();
}

class _$TelegramPushChannelSerializer implements PrimitiveSerializer<TelegramPushChannel> {
  @override
  final Iterable<Type> types = const [TelegramPushChannel, _$TelegramPushChannel];

  @override
  final String wireName = r'TelegramPushChannel';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    TelegramPushChannel object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.bot != null) {
      yield r'bot';
      yield serializers.serialize(
        object.bot,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.sidToChat != null) {
      yield r'sidToChat';
      yield serializers.serialize(
        object.sidToChat,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.broadcastCh != null) {
      yield r'broadcastCh';
      yield serializers.serialize(
        object.broadcastCh,
        specifiedType: const FullType.nullable(int),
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
    TelegramPushChannel object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required TelegramPushChannelBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'bot':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.bot = valueDes;
          break;
        case r'sidToChat':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.sidToChat = valueDes;
          break;
        case r'broadcastCh':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(int),
          ) as int?;
          if (valueDes == null) continue;
          result.broadcastCh = valueDes;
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
  TelegramPushChannel deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = TelegramPushChannelBuilder();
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

