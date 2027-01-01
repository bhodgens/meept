//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'push_history.g.dart';

/// PushHistory
///
/// Properties:
/// * [entries] 
/// * [mu] 
/// * [maxSize] 
@BuiltValue()
abstract class PushHistory implements Built<PushHistory, PushHistoryBuilder> {
  @BuiltValueField(wireName: r'entries')
  BuiltList<String>? get entries;

  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'maxSize')
  int? get maxSize;

  PushHistory._();

  factory PushHistory([void updates(PushHistoryBuilder b)]) = _$PushHistory;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PushHistoryBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PushHistory> get serializer => _$PushHistorySerializer();
}

class _$PushHistorySerializer implements PrimitiveSerializer<PushHistory> {
  @override
  final Iterable<Type> types = const [PushHistory, _$PushHistory];

  @override
  final String wireName = r'PushHistory';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PushHistory object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.entries != null) {
      yield r'entries';
      yield serializers.serialize(
        object.entries,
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
    if (object.maxSize != null) {
      yield r'maxSize';
      yield serializers.serialize(
        object.maxSize,
        specifiedType: const FullType(int),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    PushHistory object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PushHistoryBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'entries':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.entries.replace(valueDes);
          break;
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'maxSize':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.maxSize = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PushHistory deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PushHistoryBuilder();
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

