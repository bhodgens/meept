//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'semantic_search_response.g.dart';

/// SemanticSearchResponse
///
/// Properties:
/// * [results] 
/// * [mode] 
/// * [err] 
@BuiltValue()
abstract class SemanticSearchResponse implements Built<SemanticSearchResponse, SemanticSearchResponseBuilder> {
  @BuiltValueField(wireName: r'results')
  BuiltList<String>? get results;

  @BuiltValueField(wireName: r'mode')
  String get mode;

  @BuiltValueField(wireName: r'err')
  String? get err;

  SemanticSearchResponse._();

  factory SemanticSearchResponse([void updates(SemanticSearchResponseBuilder b)]) = _$SemanticSearchResponse;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SemanticSearchResponseBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SemanticSearchResponse> get serializer => _$SemanticSearchResponseSerializer();
}

class _$SemanticSearchResponseSerializer implements PrimitiveSerializer<SemanticSearchResponse> {
  @override
  final Iterable<Type> types = const [SemanticSearchResponse, _$SemanticSearchResponse];

  @override
  final String wireName = r'SemanticSearchResponse';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SemanticSearchResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'results';
    yield object.results == null ? null : serializers.serialize(
      object.results,
      specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
    );
    yield r'mode';
    yield serializers.serialize(
      object.mode,
      specifiedType: const FullType(String),
    );
    if (object.err != null) {
      yield r'err';
      yield serializers.serialize(
        object.err,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SemanticSearchResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SemanticSearchResponseBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'results':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.results.replace(valueDes);
          break;
        case r'mode':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.mode = valueDes;
          break;
        case r'err':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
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
  SemanticSearchResponse deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SemanticSearchResponseBuilder();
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

