//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'daemon_status.g.dart';

/// DaemonStatus
///
/// Properties:
/// * [status] 
/// * [pid] 
/// * [uptimeSeconds] 
/// * [model] 
/// * [tokensUsed] 
/// * [tokensRemaining] 
/// * [hourlyTokenLimit] - HourlyTokenLimit and DailyTokenLimit are the configured token caps; 0
/// * [dailyTokenLimit] 
/// * [budgetUsed] 
/// * [budgetRemaining] 
/// * [registeredMethods] 
/// * [busSubscribers] 
/// * [runtimes] 
@BuiltValue()
abstract class DaemonStatus implements Built<DaemonStatus, DaemonStatusBuilder> {
  @BuiltValueField(wireName: r'status')
  String get status;

  @BuiltValueField(wireName: r'pid')
  int? get pid;

  @BuiltValueField(wireName: r'uptime_seconds')
  num? get uptimeSeconds;

  @BuiltValueField(wireName: r'model')
  String? get model;

  @BuiltValueField(wireName: r'tokens_used')
  int get tokensUsed;

  @BuiltValueField(wireName: r'tokens_remaining')
  int get tokensRemaining;

  /// HourlyTokenLimit and DailyTokenLimit are the configured token caps; 0
  @BuiltValueField(wireName: r'hourly_token_limit')
  int get hourlyTokenLimit;

  @BuiltValueField(wireName: r'daily_token_limit')
  int get dailyTokenLimit;

  @BuiltValueField(wireName: r'budget_used')
  num get budgetUsed;

  @BuiltValueField(wireName: r'budget_remaining')
  num get budgetRemaining;

  @BuiltValueField(wireName: r'registered_methods')
  int get registeredMethods;

  @BuiltValueField(wireName: r'bus_subscribers')
  int get busSubscribers;

  @BuiltValueField(wireName: r'runtimes')
  String? get runtimes;

  DaemonStatus._();

  factory DaemonStatus([void updates(DaemonStatusBuilder b)]) = _$DaemonStatus;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(DaemonStatusBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<DaemonStatus> get serializer => _$DaemonStatusSerializer();
}

class _$DaemonStatusSerializer implements PrimitiveSerializer<DaemonStatus> {
  @override
  final Iterable<Type> types = const [DaemonStatus, _$DaemonStatus];

  @override
  final String wireName = r'DaemonStatus';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    DaemonStatus object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'status';
    yield serializers.serialize(
      object.status,
      specifiedType: const FullType(String),
    );
    if (object.pid != null) {
      yield r'pid';
      yield serializers.serialize(
        object.pid,
        specifiedType: const FullType(int),
      );
    }
    if (object.uptimeSeconds != null) {
      yield r'uptime_seconds';
      yield serializers.serialize(
        object.uptimeSeconds,
        specifiedType: const FullType(num),
      );
    }
    if (object.model != null) {
      yield r'model';
      yield serializers.serialize(
        object.model,
        specifiedType: const FullType(String),
      );
    }
    yield r'tokens_used';
    yield serializers.serialize(
      object.tokensUsed,
      specifiedType: const FullType(int),
    );
    yield r'tokens_remaining';
    yield serializers.serialize(
      object.tokensRemaining,
      specifiedType: const FullType(int),
    );
    yield r'hourly_token_limit';
    yield serializers.serialize(
      object.hourlyTokenLimit,
      specifiedType: const FullType(int),
    );
    yield r'daily_token_limit';
    yield serializers.serialize(
      object.dailyTokenLimit,
      specifiedType: const FullType(int),
    );
    yield r'budget_used';
    yield serializers.serialize(
      object.budgetUsed,
      specifiedType: const FullType(num),
    );
    yield r'budget_remaining';
    yield serializers.serialize(
      object.budgetRemaining,
      specifiedType: const FullType(num),
    );
    yield r'registered_methods';
    yield serializers.serialize(
      object.registeredMethods,
      specifiedType: const FullType(int),
    );
    yield r'bus_subscribers';
    yield serializers.serialize(
      object.busSubscribers,
      specifiedType: const FullType(int),
    );
    if (object.runtimes != null) {
      yield r'runtimes';
      yield serializers.serialize(
        object.runtimes,
        specifiedType: const FullType.nullable(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    DaemonStatus object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required DaemonStatusBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'status':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.status = valueDes;
          break;
        case r'pid':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.pid = valueDes;
          break;
        case r'uptime_seconds':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(num),
          ) as num;
          result.uptimeSeconds = valueDes;
          break;
        case r'model':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.model = valueDes;
          break;
        case r'tokens_used':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.tokensUsed = valueDes;
          break;
        case r'tokens_remaining':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.tokensRemaining = valueDes;
          break;
        case r'hourly_token_limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.hourlyTokenLimit = valueDes;
          break;
        case r'daily_token_limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.dailyTokenLimit = valueDes;
          break;
        case r'budget_used':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(num),
          ) as num;
          result.budgetUsed = valueDes;
          break;
        case r'budget_remaining':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(num),
          ) as num;
          result.budgetRemaining = valueDes;
          break;
        case r'registered_methods':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.registeredMethods = valueDes;
          break;
        case r'bus_subscribers':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.busSubscribers = valueDes;
          break;
        case r'runtimes':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.runtimes = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  DaemonStatus deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = DaemonStatusBuilder();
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

