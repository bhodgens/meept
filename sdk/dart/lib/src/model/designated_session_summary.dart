//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'designated_session_summary.g.dart';

/// DesignatedSessionSummary
///
/// Properties:
/// * [id] 
/// * [name] 
/// * [lastActivity] 
/// * [designation] 
@BuiltValue()
abstract class DesignatedSessionSummary implements Built<DesignatedSessionSummary, DesignatedSessionSummaryBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  @BuiltValueField(wireName: r'name')
  String get name;

  @BuiltValueField(wireName: r'last_activity')
  String get lastActivity;

  @BuiltValueField(wireName: r'designation')
  JsonObject? get designation;

  DesignatedSessionSummary._();

  factory DesignatedSessionSummary([void updates(DesignatedSessionSummaryBuilder b)]) = _$DesignatedSessionSummary;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(DesignatedSessionSummaryBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<DesignatedSessionSummary> get serializer => _$DesignatedSessionSummarySerializer();
}

class _$DesignatedSessionSummarySerializer implements PrimitiveSerializer<DesignatedSessionSummary> {
  @override
  final Iterable<Type> types = const [DesignatedSessionSummary, _$DesignatedSessionSummary];

  @override
  final String wireName = r'DesignatedSessionSummary';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    DesignatedSessionSummary object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'id';
    yield serializers.serialize(
      object.id,
      specifiedType: const FullType(String),
    );
    yield r'name';
    yield serializers.serialize(
      object.name,
      specifiedType: const FullType(String),
    );
    yield r'last_activity';
    yield serializers.serialize(
      object.lastActivity,
      specifiedType: const FullType(String),
    );
    yield r'designation';
    yield object.designation == null ? null : serializers.serialize(
      object.designation,
      specifiedType: const FullType.nullable(JsonObject),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    DesignatedSessionSummary object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required DesignatedSessionSummaryBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.id = valueDes;
          break;
        case r'name':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.name = valueDes;
          break;
        case r'last_activity':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.lastActivity = valueDes;
          break;
        case r'designation':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.designation = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  DesignatedSessionSummary deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = DesignatedSessionSummaryBuilder();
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

