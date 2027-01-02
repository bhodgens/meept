//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'employee_service.g.dart';

/// EmployeeService
///
/// Properties:
/// * [manager] 
/// * [logger] 
@BuiltValue()
abstract class EmployeeService implements Built<EmployeeService, EmployeeServiceBuilder> {
  @BuiltValueField(wireName: r'manager')
  JsonObject? get manager;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  EmployeeService._();

  factory EmployeeService([void updates(EmployeeServiceBuilder b)]) = _$EmployeeService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(EmployeeServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<EmployeeService> get serializer => _$EmployeeServiceSerializer();
}

class _$EmployeeServiceSerializer implements PrimitiveSerializer<EmployeeService> {
  @override
  final Iterable<Type> types = const [EmployeeService, _$EmployeeService];

  @override
  final String wireName = r'EmployeeService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    EmployeeService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.manager != null) {
      yield r'manager';
      yield serializers.serialize(
        object.manager,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.logger != null) {
      yield r'logger';
      yield serializers.serialize(
        object.logger,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    EmployeeService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required EmployeeServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'manager':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.manager = valueDes;
          break;
        case r'logger':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.logger = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  EmployeeService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = EmployeeServiceBuilder();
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

