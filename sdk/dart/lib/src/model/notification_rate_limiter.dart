//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'notification_rate_limiter.g.dart';

/// NotificationRateLimiter
///
/// Properties:
/// * [window] 
/// * [limit] 
@BuiltValue()
abstract class NotificationRateLimiter implements Built<NotificationRateLimiter, NotificationRateLimiterBuilder> {
  @BuiltValueField(wireName: r'window')
  String? get window;

  @BuiltValueField(wireName: r'limit')
  int? get limit;

  NotificationRateLimiter._();

  factory NotificationRateLimiter([void updates(NotificationRateLimiterBuilder b)]) = _$NotificationRateLimiter;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(NotificationRateLimiterBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<NotificationRateLimiter> get serializer => _$NotificationRateLimiterSerializer();
}

class _$NotificationRateLimiterSerializer implements PrimitiveSerializer<NotificationRateLimiter> {
  @override
  final Iterable<Type> types = const [NotificationRateLimiter, _$NotificationRateLimiter];

  @override
  final String wireName = r'NotificationRateLimiter';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    NotificationRateLimiter object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.window != null) {
      yield r'window';
      yield serializers.serialize(
        object.window,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.limit != null) {
      yield r'limit';
      yield serializers.serialize(
        object.limit,
        specifiedType: const FullType(int),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    NotificationRateLimiter object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required NotificationRateLimiterBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'window':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.window = valueDes;
          break;
        case r'limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.limit = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  NotificationRateLimiter deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = NotificationRateLimiterBuilder();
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

