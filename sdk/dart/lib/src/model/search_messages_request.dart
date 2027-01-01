//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'search_messages_request.g.dart';

/// SearchMessagesRequest
///
/// Properties:
/// * [query] 
/// * [limit] 
@BuiltValue()
abstract class SearchMessagesRequest implements Built<SearchMessagesRequest, SearchMessagesRequestBuilder> {
  @BuiltValueField(wireName: r'query')
  String get query;

  @BuiltValueField(wireName: r'limit')
  int? get limit;

  SearchMessagesRequest._();

  factory SearchMessagesRequest([void updates(SearchMessagesRequestBuilder b)]) = _$SearchMessagesRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(SearchMessagesRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<SearchMessagesRequest> get serializer => _$SearchMessagesRequestSerializer();
}

class _$SearchMessagesRequestSerializer implements PrimitiveSerializer<SearchMessagesRequest> {
  @override
  final Iterable<Type> types = const [SearchMessagesRequest, _$SearchMessagesRequest];

  @override
  final String wireName = r'SearchMessagesRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    SearchMessagesRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'query';
    yield serializers.serialize(
      object.query,
      specifiedType: const FullType(String),
    );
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
    SearchMessagesRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required SearchMessagesRequestBuilder result,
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
  SearchMessagesRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = SearchMessagesRequestBuilder();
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

