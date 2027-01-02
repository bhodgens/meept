//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'push_result.g.dart';

/// PushResult
///
/// Properties:
/// * [delivered] 
/// * [skipped] 
@BuiltValue()
abstract class PushResult implements Built<PushResult, PushResultBuilder> {
  @BuiltValueField(wireName: r'delivered')
  int get delivered;

  @BuiltValueField(wireName: r'skipped')
  int get skipped;

  PushResult._();

  factory PushResult([void updates(PushResultBuilder b)]) = _$PushResult;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PushResultBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PushResult> get serializer => _$PushResultSerializer();
}

class _$PushResultSerializer implements PrimitiveSerializer<PushResult> {
  @override
  final Iterable<Type> types = const [PushResult, _$PushResult];

  @override
  final String wireName = r'PushResult';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PushResult object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'delivered';
    yield serializers.serialize(
      object.delivered,
      specifiedType: const FullType(int),
    );
    yield r'skipped';
    yield serializers.serialize(
      object.skipped,
      specifiedType: const FullType(int),
    );
  }

  @override
  Object serialize(
    Serializers serializers,
    PushResult object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PushResultBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'delivered':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.delivered = valueDes;
          break;
        case r'skipped':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.skipped = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PushResult deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PushResultBuilder();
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

