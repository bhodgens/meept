//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'fake_employee_explain_resolver.g.dart';

/// FakeEmployeeExplainResolver
///
/// Properties:
/// * [view] 
@BuiltValue()
abstract class FakeEmployeeExplainResolver implements Built<FakeEmployeeExplainResolver, FakeEmployeeExplainResolverBuilder> {
  @BuiltValueField(wireName: r'view')
  JsonObject? get view;

  FakeEmployeeExplainResolver._();

  factory FakeEmployeeExplainResolver([void updates(FakeEmployeeExplainResolverBuilder b)]) = _$FakeEmployeeExplainResolver;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(FakeEmployeeExplainResolverBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<FakeEmployeeExplainResolver> get serializer => _$FakeEmployeeExplainResolverSerializer();
}

class _$FakeEmployeeExplainResolverSerializer implements PrimitiveSerializer<FakeEmployeeExplainResolver> {
  @override
  final Iterable<Type> types = const [FakeEmployeeExplainResolver, _$FakeEmployeeExplainResolver];

  @override
  final String wireName = r'FakeEmployeeExplainResolver';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    FakeEmployeeExplainResolver object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.view != null) {
      yield r'view';
      yield serializers.serialize(
        object.view,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    FakeEmployeeExplainResolver object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required FakeEmployeeExplainResolverBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'view':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.view = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  FakeEmployeeExplainResolver deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = FakeEmployeeExplainResolverBuilder();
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

