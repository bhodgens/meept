//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'employee_explain.g.dart';

/// EmployeeExplain
///
/// Properties:
/// * [ID] 
/// * [constitutionPresent] 
/// * [toolsAllowed] 
/// * [toolsForbidden] 
@BuiltValue()
abstract class EmployeeExplain implements Built<EmployeeExplain, EmployeeExplainBuilder> {
  @BuiltValueField(wireName: r'ID')
  String? get ID;

  @BuiltValueField(wireName: r'ConstitutionPresent')
  bool? get constitutionPresent;

  @BuiltValueField(wireName: r'ToolsAllowed')
  String? get toolsAllowed;

  @BuiltValueField(wireName: r'ToolsForbidden')
  String? get toolsForbidden;

  EmployeeExplain._();

  factory EmployeeExplain([void updates(EmployeeExplainBuilder b)]) = _$EmployeeExplain;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(EmployeeExplainBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<EmployeeExplain> get serializer => _$EmployeeExplainSerializer();
}

class _$EmployeeExplainSerializer implements PrimitiveSerializer<EmployeeExplain> {
  @override
  final Iterable<Type> types = const [EmployeeExplain, _$EmployeeExplain];

  @override
  final String wireName = r'EmployeeExplain';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    EmployeeExplain object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.ID != null) {
      yield r'ID';
      yield serializers.serialize(
        object.ID,
        specifiedType: const FullType(String),
      );
    }
    if (object.constitutionPresent != null) {
      yield r'ConstitutionPresent';
      yield serializers.serialize(
        object.constitutionPresent,
        specifiedType: const FullType(bool),
      );
    }
    if (object.toolsAllowed != null) {
      yield r'ToolsAllowed';
      yield serializers.serialize(
        object.toolsAllowed,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.toolsForbidden != null) {
      yield r'ToolsForbidden';
      yield serializers.serialize(
        object.toolsForbidden,
        specifiedType: const FullType.nullable(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    EmployeeExplain object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required EmployeeExplainBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'ID':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.ID = valueDes;
          break;
        case r'ConstitutionPresent':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.constitutionPresent = valueDes;
          break;
        case r'ToolsAllowed':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.toolsAllowed = valueDes;
          break;
        case r'ToolsForbidden':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.toolsForbidden = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  EmployeeExplain deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = EmployeeExplainBuilder();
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

