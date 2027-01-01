//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'setup_service.g.dart';

/// SetupService
///
/// Properties:
/// * [env] 
/// * [now] 
/// * [mu] 
/// * [plans] 
/// * [planRuns] 
/// * [runs] 
/// * [baseCtx] 
/// * [cancel] 
/// * [wg] 
@BuiltValue()
abstract class SetupService implements Built<SetupService, SetupServiceBuilder> {
  @BuiltValueField(wireName: r'env')
  JsonObject? get env;

  @BuiltValueField(wireName: r'now')
  JsonObject? get now;

  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'plans')
  String? get plans;

  @BuiltValueField(wireName: r'planRuns')
  String? get planRuns;

  @BuiltValueField(wireName: r'runs')
  String? get runs;

  @BuiltValueField(wireName: r'baseCtx')
  JsonObject? get baseCtx;

  @BuiltValueField(wireName: r'cancel')
  JsonObject? get cancel;

  @BuiltValueField(wireName: r'wg')
  JsonObject? get wg;

  SetupService._();

  factory SetupService([void updates(SetupServiceBuilder b)]) = _$SetupService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SetupServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SetupService> get serializer => _$SetupServiceSerializer();
}

class _$SetupServiceSerializer implements PrimitiveSerializer<SetupService> {
  @override
  final Iterable<Type> types = const [SetupService, _$SetupService];

  @override
  final String wireName = r'SetupService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SetupService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.env != null) {
      yield r'env';
      yield serializers.serialize(
        object.env,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.now != null) {
      yield r'now';
      yield serializers.serialize(
        object.now,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.plans != null) {
      yield r'plans';
      yield serializers.serialize(
        object.plans,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.planRuns != null) {
      yield r'planRuns';
      yield serializers.serialize(
        object.planRuns,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.runs != null) {
      yield r'runs';
      yield serializers.serialize(
        object.runs,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.baseCtx != null) {
      yield r'baseCtx';
      yield serializers.serialize(
        object.baseCtx,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.cancel != null) {
      yield r'cancel';
      yield serializers.serialize(
        object.cancel,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.wg != null) {
      yield r'wg';
      yield serializers.serialize(
        object.wg,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SetupService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SetupServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'env':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.env = valueDes;
          break;
        case r'now':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.now = valueDes;
          break;
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'plans':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.plans = valueDes;
          break;
        case r'planRuns':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.planRuns = valueDes;
          break;
        case r'runs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.runs = valueDes;
          break;
        case r'baseCtx':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.baseCtx = valueDes;
          break;
        case r'cancel':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.cancel = valueDes;
          break;
        case r'wg':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.wg = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SetupService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SetupServiceBuilder();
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

