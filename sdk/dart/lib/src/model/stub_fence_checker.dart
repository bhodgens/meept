//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'stub_fence_checker.g.dart';

/// StubFenceChecker
///
/// Properties:
/// * [rejectCmd] 
@BuiltValue()
abstract class StubFenceChecker implements Built<StubFenceChecker, StubFenceCheckerBuilder> {
  @BuiltValueField(wireName: r'rejectCmd')
  String? get rejectCmd;

  StubFenceChecker._();

  factory StubFenceChecker([void updates(StubFenceCheckerBuilder b)]) = _$StubFenceChecker;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(StubFenceCheckerBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<StubFenceChecker> get serializer => _$StubFenceCheckerSerializer();
}

class _$StubFenceCheckerSerializer implements PrimitiveSerializer<StubFenceChecker> {
  @override
  final Iterable<Type> types = const [StubFenceChecker, _$StubFenceChecker];

  @override
  final String wireName = r'StubFenceChecker';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    StubFenceChecker object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.rejectCmd != null) {
      yield r'rejectCmd';
      yield serializers.serialize(
        object.rejectCmd,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    StubFenceChecker object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required StubFenceCheckerBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'rejectCmd':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.rejectCmd = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  StubFenceChecker deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = StubFenceCheckerBuilder();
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

