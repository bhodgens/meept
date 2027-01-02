//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'prompt_service.g.dart';

/// PromptService
///
/// Properties:
/// * [fixed] - fixed holds the runtime-immutable tiers (user, system, bundled),
/// * [mu] - mu guards projectDir. Only the project tier can change at runtime,
/// * [projectDir] 
@BuiltValue()
abstract class PromptService implements Built<PromptService, PromptServiceBuilder> {
  /// fixed holds the runtime-immutable tiers (user, system, bundled),
  @BuiltValueField(wireName: r'fixed')
  BuiltList<String>? get fixed;

  /// mu guards projectDir. Only the project tier can change at runtime,
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'projectDir')
  String? get projectDir;

  PromptService._();

  factory PromptService([void updates(PromptServiceBuilder b)]) = _$PromptService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PromptServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PromptService> get serializer => _$PromptServiceSerializer();
}

class _$PromptServiceSerializer implements PrimitiveSerializer<PromptService> {
  @override
  final Iterable<Type> types = const [PromptService, _$PromptService];

  @override
  final String wireName = r'PromptService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PromptService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.fixed != null) {
      yield r'fixed';
      yield serializers.serialize(
        object.fixed,
        specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
      );
    }
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.projectDir != null) {
      yield r'projectDir';
      yield serializers.serialize(
        object.projectDir,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    PromptService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PromptServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'fixed':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.fixed.replace(valueDes);
          break;
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'projectDir':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.projectDir = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PromptService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PromptServiceBuilder();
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

