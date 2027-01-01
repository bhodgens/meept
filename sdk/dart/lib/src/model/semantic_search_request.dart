//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'semantic_search_request.g.dart';

/// SemanticSearchRequest
///
/// Properties:
/// * [query] 
/// * [scope] 
/// * [limit] 
/// * [mode] - Mode selects the message search index: \"\" (default word search) or
/// * [includeArchives] - IncludeArchives opts into archive fan-out for session metadata and
@BuiltValue()
abstract class SemanticSearchRequest implements Built<SemanticSearchRequest, SemanticSearchRequestBuilder> {
  @BuiltValueField(wireName: r'query')
  String get query;

  @BuiltValueField(wireName: r'scope')
  String? get scope;

  @BuiltValueField(wireName: r'limit')
  int? get limit;

  /// Mode selects the message search index: \"\" (default word search) or
  @BuiltValueField(wireName: r'mode')
  String? get mode;

  /// IncludeArchives opts into archive fan-out for session metadata and
  @BuiltValueField(wireName: r'include_archives')
  bool? get includeArchives;

  SemanticSearchRequest._();

  factory SemanticSearchRequest([void updates(SemanticSearchRequestBuilder b)]) = _$SemanticSearchRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SemanticSearchRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SemanticSearchRequest> get serializer => _$SemanticSearchRequestSerializer();
}

class _$SemanticSearchRequestSerializer implements PrimitiveSerializer<SemanticSearchRequest> {
  @override
  final Iterable<Type> types = const [SemanticSearchRequest, _$SemanticSearchRequest];

  @override
  final String wireName = r'SemanticSearchRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SemanticSearchRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'query';
    yield serializers.serialize(
      object.query,
      specifiedType: const FullType(String),
    );
    if (object.scope != null) {
      yield r'scope';
      yield serializers.serialize(
        object.scope,
        specifiedType: const FullType(String),
      );
    }
    if (object.limit != null) {
      yield r'limit';
      yield serializers.serialize(
        object.limit,
        specifiedType: const FullType(int),
      );
    }
    if (object.mode != null) {
      yield r'mode';
      yield serializers.serialize(
        object.mode,
        specifiedType: const FullType(String),
      );
    }
    if (object.includeArchives != null) {
      yield r'include_archives';
      yield serializers.serialize(
        object.includeArchives,
        specifiedType: const FullType.nullable(bool),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    SemanticSearchRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SemanticSearchRequestBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'query':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.query = valueDes;
          break;
        case r'scope':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.scope = valueDes;
          break;
        case r'limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.limit = valueDes;
          break;
        case r'mode':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.mode = valueDes;
          break;
        case r'include_archives':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(bool),
          ) as bool?;
          if (valueDes == null) continue;
          result.includeArchives = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  SemanticSearchRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SemanticSearchRequestBuilder();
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

