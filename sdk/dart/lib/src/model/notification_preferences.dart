//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'notification_preferences.g.dart';

/// NotificationPreferences
///
/// Properties:
/// * [perType] - PerType enables/disables specific notification types.
/// * [perChannel] - PerChannel enables/disables specific delivery channels.
/// * [doNotDisturb] - DoNotDisturb configures quiet hours.
/// * [rateLimit] - RateLimit is the maximum number of notifications per hour.
@BuiltValue()
abstract class NotificationPreferences implements Built<NotificationPreferences, NotificationPreferencesBuilder> {
  /// PerType enables/disables specific notification types.
  @BuiltValueField(wireName: r'per_type')
  String? get perType;

  /// PerChannel enables/disables specific delivery channels.
  @BuiltValueField(wireName: r'per_channel')
  String? get perChannel;

  /// DoNotDisturb configures quiet hours.
  @BuiltValueField(wireName: r'do_not_disturb')
  JsonObject get doNotDisturb;

  /// RateLimit is the maximum number of notifications per hour.
  @BuiltValueField(wireName: r'rate_limit')
  int get rateLimit;

  NotificationPreferences._();

  factory NotificationPreferences([void updates(NotificationPreferencesBuilder b)]) = _$NotificationPreferences;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(NotificationPreferencesBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<NotificationPreferences> get serializer => _$NotificationPreferencesSerializer();
}

class _$NotificationPreferencesSerializer implements PrimitiveSerializer<NotificationPreferences> {
  @override
  final Iterable<Type> types = const [NotificationPreferences, _$NotificationPreferences];

  @override
  final String wireName = r'NotificationPreferences';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    NotificationPreferences object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.perType != null) {
      yield r'per_type';
      yield serializers.serialize(
        object.perType,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.perChannel != null) {
      yield r'per_channel';
      yield serializers.serialize(
        object.perChannel,
        specifiedType: const FullType.nullable(String),
      );
    }
    yield r'do_not_disturb';
    yield serializers.serialize(
      object.doNotDisturb,
      specifiedType: const FullType(JsonObject),
    );
    yield r'rate_limit';
    yield serializers.serialize(
      object.rateLimit,
      specifiedType: const FullType(int),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    NotificationPreferences object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required NotificationPreferencesBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'per_type':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.perType = valueDes;
          break;
        case r'per_channel':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.perChannel = valueDes;
          break;
        case r'do_not_disturb':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.doNotDisturb = valueDes;
          break;
        case r'rate_limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.rateLimit = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  NotificationPreferences deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = NotificationPreferencesBuilder();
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

