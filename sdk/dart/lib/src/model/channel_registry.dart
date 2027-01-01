//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'channel_registry.g.dart';

/// ChannelRegistry
///
/// Properties:
/// * [mu] 
/// * [channels] 
/// * [logger] 
@BuiltValue()
abstract class ChannelRegistry implements Built<ChannelRegistry, ChannelRegistryBuilder> {
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'channels')
  BuiltList<String>? get channels;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  ChannelRegistry._();

  factory ChannelRegistry([void updates(ChannelRegistryBuilder b)]) = _$ChannelRegistry;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(ChannelRegistryBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<ChannelRegistry> get serializer => _$ChannelRegistrySerializer();
}

class _$ChannelRegistrySerializer implements PrimitiveSerializer<ChannelRegistry> {
  @override
  final Iterable<Type> types = const [ChannelRegistry, _$ChannelRegistry];

  @override
  final String wireName = r'ChannelRegistry';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    ChannelRegistry object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.channels != null) {
      yield r'channels';
      yield serializers.serialize(
        object.channels,
        specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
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
    ChannelRegistry object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required ChannelRegistryBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'channels':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.channels.replace(valueDes);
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
  ChannelRegistry deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = ChannelRegistryBuilder();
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

