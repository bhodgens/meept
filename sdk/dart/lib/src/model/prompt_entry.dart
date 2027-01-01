//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'prompt_entry.g.dart';

/// PromptEntry
///
/// Properties:
/// * [name] 
/// * [tier] 
/// * [sourcePath] 
/// * [modified] 
@BuiltValue()
abstract class PromptEntry implements Built<PromptEntry, PromptEntryBuilder> {
  @BuiltValueField(wireName: r'name')
  String get name;

  @BuiltValueField(wireName: r'tier')
  JsonObject get tier;

  @BuiltValueField(wireName: r'source_path')
  String get sourcePath;

  @BuiltValueField(wireName: r'modified')
  String get modified;

  PromptEntry._();

  factory PromptEntry([void updates(PromptEntryBuilder b)]) = _$PromptEntry;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PromptEntryBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PromptEntry> get serializer => _$PromptEntrySerializer();
}

class _$PromptEntrySerializer implements PrimitiveSerializer<PromptEntry> {
  @override
  final Iterable<Type> types = const [PromptEntry, _$PromptEntry];

  @override
  final String wireName = r'PromptEntry';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PromptEntry object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'name';
    yield serializers.serialize(
      object.name,
      specifiedType: const FullType(String),
    );
    yield r'tier';
    yield serializers.serialize(
      object.tier,
      specifiedType: const FullType(JsonObject),
    );
    yield r'source_path';
    yield serializers.serialize(
      object.sourcePath,
      specifiedType: const FullType(String),
    );
    yield r'modified';
    yield serializers.serialize(
      object.modified,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    PromptEntry object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PromptEntryBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'name':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.name = valueDes;
          break;
        case r'tier':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.tier = valueDes;
          break;
        case r'source_path':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.sourcePath = valueDes;
          break;
        case r'modified':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.modified = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PromptEntry deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PromptEntryBuilder();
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

