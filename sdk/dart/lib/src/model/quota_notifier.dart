//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'quota_notifier.g.dart';

/// QuotaNotifier
///
/// Properties:
/// * [mu] 
/// * [bus] 
/// * [pushSvc] 
/// * [logger] 
/// * [seen] - seen tracks which (credential_key, escalation) pairs have already
/// * [secMu] - securitySeen is the SEPARATE dedup ledger for security.alert events,
/// * [securitySeen] 
/// * [securitySub] 
/// * [sub] - pump state (created in NewQuotaNotifier, guarded by mu)
/// * [stopCh] 
/// * [doneCh] 
@BuiltValue()
abstract class QuotaNotifier implements Built<QuotaNotifier, QuotaNotifierBuilder> {
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'bus')
  JsonObject? get bus;

  @BuiltValueField(wireName: r'pushSvc')
  JsonObject? get pushSvc;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  /// seen tracks which (credential_key, escalation) pairs have already
  @BuiltValueField(wireName: r'seen')
  String? get seen;

  /// securitySeen is the SEPARATE dedup ledger for security.alert events,
  @BuiltValueField(wireName: r'secMu')
  JsonObject? get secMu;

  @BuiltValueField(wireName: r'securitySeen')
  String? get securitySeen;

  @BuiltValueField(wireName: r'securitySub')
  JsonObject? get securitySub;

  /// pump state (created in NewQuotaNotifier, guarded by mu)
  @BuiltValueField(wireName: r'sub')
  JsonObject? get sub;

  @BuiltValueField(wireName: r'stopCh')
  JsonObject? get stopCh;

  @BuiltValueField(wireName: r'doneCh')
  JsonObject? get doneCh;

  QuotaNotifier._();

  factory QuotaNotifier([void updates(QuotaNotifierBuilder b)]) = _$QuotaNotifier;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(QuotaNotifierBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<QuotaNotifier> get serializer => _$QuotaNotifierSerializer();
}

class _$QuotaNotifierSerializer implements PrimitiveSerializer<QuotaNotifier> {
  @override
  final Iterable<Type> types = const [QuotaNotifier, _$QuotaNotifier];

  @override
  final String wireName = r'QuotaNotifier';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    QuotaNotifier object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.bus != null) {
      yield r'bus';
      yield serializers.serialize(
        object.bus,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.pushSvc != null) {
      yield r'pushSvc';
      yield serializers.serialize(
        object.pushSvc,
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
    if (object.seen != null) {
      yield r'seen';
      yield serializers.serialize(
        object.seen,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.secMu != null) {
      yield r'secMu';
      yield serializers.serialize(
        object.secMu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.securitySeen != null) {
      yield r'securitySeen';
      yield serializers.serialize(
        object.securitySeen,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.securitySub != null) {
      yield r'securitySub';
      yield serializers.serialize(
        object.securitySub,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.sub != null) {
      yield r'sub';
      yield serializers.serialize(
        object.sub,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.stopCh != null) {
      yield r'stopCh';
      yield serializers.serialize(
        object.stopCh,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.doneCh != null) {
      yield r'doneCh';
      yield serializers.serialize(
        object.doneCh,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    QuotaNotifier object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required QuotaNotifierBuilder result,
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
        case r'bus':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.bus = valueDes;
          break;
        case r'pushSvc':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.pushSvc = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        case r'seen':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.seen = valueDes;
          break;
        case r'secMu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.secMu = valueDes;
          break;
        case r'securitySeen':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.securitySeen = valueDes;
          break;
        case r'securitySub':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.securitySub = valueDes;
          break;
        case r'sub':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.sub = valueDes;
          break;
        case r'stopCh':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.stopCh = valueDes;
          break;
        case r'doneCh':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.doneCh = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  QuotaNotifier deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = QuotaNotifierBuilder();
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

