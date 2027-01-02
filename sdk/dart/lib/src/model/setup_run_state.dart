//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'setup_run_state.g.dart';

/// SetupRunState
///
/// Properties:
/// * [planID] 
/// * [done] 
/// * [result] 
/// * [err] 
@BuiltValue()
abstract class SetupRunState implements Built<SetupRunState, SetupRunStateBuilder> {
  @BuiltValueField(wireName: r'planID')
  String? get planID;

  @BuiltValueField(wireName: r'done')
  bool? get done;

  @BuiltValueField(wireName: r'result')
  JsonObject? get result;

  @BuiltValueField(wireName: r'err')
  JsonObject? get err;

  SetupRunState._();

  factory SetupRunState([void updates(SetupRunStateBuilder b)]) = _$SetupRunState;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SetupRunStateBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SetupRunState> get serializer => _$SetupRunStateSerializer();
}

class _$SetupRunStateSerializer implements PrimitiveSerializer<SetupRunState> {
  @override
  final Iterable<Type> types = const [SetupRunState, _$SetupRunState];

  @override
  final String wireName = r'SetupRunState';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SetupRunState object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.planID != null) {
      yield r'planID';
      yield serializers.serialize(
        object.planID,
        specifiedType: const FullType(String),
      );
    }
    if (object.done != null) {
      yield r'done';
      yield serializers.serialize(
        object.done,
        specifiedType: const FullType(bool),
      );
    }
    if (object.result != null) {
      yield r'result';
      yield serializers.serialize(
        object.result,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.err != null) {
      yield r'err';
      yield serializers.serialize(
        object.err,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SetupRunState object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SetupRunStateBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'planID':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.planID = valueDes;
          break;
        case r'done':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.done = valueDes;
          break;
        case r'result':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.result = valueDes;
          break;
        case r'err':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.err = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SetupRunState deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SetupRunStateBuilder();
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

