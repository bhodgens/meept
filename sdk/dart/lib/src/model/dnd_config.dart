//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'dnd_config.g.dart';

/// DNDConfig
///
/// Properties:
/// * [enabled] - Enabled toggles DND mode.
/// * [startTime] - StartTime is the DND start time in \"HH:MM\" format (e.g., \"22:00\").
/// * [endTime] - EndTime is the DND end time in \"HH:MM\" format (e.g., \"07:00\").
@BuiltValue()
abstract class DNDConfig implements Built<DNDConfig, DNDConfigBuilder> {
  /// Enabled toggles DND mode.
  @BuiltValueField(wireName: r'enabled')
  bool get enabled;

  /// StartTime is the DND start time in \"HH:MM\" format (e.g., \"22:00\").
  @BuiltValueField(wireName: r'start_time')
  String get startTime;

  /// EndTime is the DND end time in \"HH:MM\" format (e.g., \"07:00\").
  @BuiltValueField(wireName: r'end_time')
  String get endTime;

  DNDConfig._();

  factory DNDConfig([void updates(DNDConfigBuilder b)]) = _$DNDConfig;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(DNDConfigBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<DNDConfig> get serializer => _$DNDConfigSerializer();
}

class _$DNDConfigSerializer implements PrimitiveSerializer<DNDConfig> {
  @override
  final Iterable<Type> types = const [DNDConfig, _$DNDConfig];

  @override
  final String wireName = r'DNDConfig';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    DNDConfig object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'enabled';
    yield serializers.serialize(
      object.enabled,
      specifiedType: const FullType(bool),
    );
    yield r'start_time';
    yield serializers.serialize(
      object.startTime,
      specifiedType: const FullType(String),
    );
    yield r'end_time';
    yield serializers.serialize(
      object.endTime,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    DNDConfig object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required DNDConfigBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'enabled':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.enabled = valueDes;
          break;
        case r'start_time':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.startTime = valueDes;
          break;
        case r'end_time':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.endTime = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  DNDConfig deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = DNDConfigBuilder();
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

