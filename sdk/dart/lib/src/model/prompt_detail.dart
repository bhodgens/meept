//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'prompt_detail.g.dart';

/// PromptDetail
///
/// Properties:
/// * [content] 
@BuiltValue()
abstract class PromptDetail implements Built<PromptDetail, PromptDetailBuilder> {
  @BuiltValueField(wireName: r'content')
  String get content;

  PromptDetail._();

  factory PromptDetail([void updates(PromptDetailBuilder b)]) = _$PromptDetail;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PromptDetailBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PromptDetail> get serializer => _$PromptDetailSerializer();
}

class _$PromptDetailSerializer implements PrimitiveSerializer<PromptDetail> {
  @override
  final Iterable<Type> types = const [PromptDetail, _$PromptDetail];

  @override
  final String wireName = r'PromptDetail';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PromptDetail object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'content';
    yield serializers.serialize(
      object.content,
      specifiedType: const FullType(String),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    PromptDetail object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PromptDetailBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'content':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.content = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PromptDetail deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PromptDetailBuilder();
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

