//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'list_sessions_request.g.dart';

/// ListSessionsRequest
///
/// Properties:
/// * [limit] 
/// * [designation] 
/// * [originAny] - OriginAny restricts results to sessions whose origin is in this
/// * [endReason] - EndReason restricts results to sessions whose durable end_reason
/// * [includeArchives] - IncludeArchives opts the listing into the archive-resident session
@BuiltValue()
abstract class ListSessionsRequest implements Built<ListSessionsRequest, ListSessionsRequestBuilder> {
  @BuiltValueField(wireName: r'limit')
  int? get limit;

  @BuiltValueField(wireName: r'designation')
  String? get designation;

  /// OriginAny restricts results to sessions whose origin is in this
  @BuiltValueField(wireName: r'origin_any')
  String? get originAny;

  /// EndReason restricts results to sessions whose durable end_reason
  @BuiltValueField(wireName: r'end_reason')
  String? get endReason;

  /// IncludeArchives opts the listing into the archive-resident session
  @BuiltValueField(wireName: r'include_archives')
  bool? get includeArchives;

  ListSessionsRequest._();

  factory ListSessionsRequest([void updates(ListSessionsRequestBuilder b)]) = _$ListSessionsRequest;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(ListSessionsRequestBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<ListSessionsRequest> get serializer => _$ListSessionsRequestSerializer();
}

class _$ListSessionsRequestSerializer implements PrimitiveSerializer<ListSessionsRequest> {
  @override
  final Iterable<Type> types = const [ListSessionsRequest, _$ListSessionsRequest];

  @override
  final String wireName = r'ListSessionsRequest';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    ListSessionsRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.limit != null) {
      yield r'limit';
      yield serializers.serialize(
        object.limit,
        specifiedType: const FullType(int),
      );
    }
    if (object.designation != null) {
      yield r'designation';
      yield serializers.serialize(
        object.designation,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.originAny != null) {
      yield r'origin_any';
      yield serializers.serialize(
        object.originAny,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.endReason != null) {
      yield r'end_reason';
      yield serializers.serialize(
        object.endReason,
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
    ListSessionsRequest object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required ListSessionsRequestBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'limit':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.limit = valueDes;
          break;
        case r'designation':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.designation = valueDes;
          break;
        case r'origin_any':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.originAny = valueDes;
          break;
        case r'end_reason':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.endReason = valueDes;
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
  ListSessionsRequest deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = ListSessionsRequestBuilder();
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

