//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'captured_log_record.g.dart';

/// CapturedLogRecord
///
/// Properties:
/// * [level] 
/// * [msg] 
/// * [attrs] 
@BuiltValue()
abstract class CapturedLogRecord implements Built<CapturedLogRecord, CapturedLogRecordBuilder> {
  @BuiltValueField(wireName: r'level')
  JsonObject? get level;

  @BuiltValueField(wireName: r'msg')
  String? get msg;

  @BuiltValueField(wireName: r'attrs')
  String? get attrs;

  CapturedLogRecord._();

  factory CapturedLogRecord([void updates(CapturedLogRecordBuilder b)]) = _$CapturedLogRecord;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(CapturedLogRecordBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<CapturedLogRecord> get serializer => _$CapturedLogRecordSerializer();
}

class _$CapturedLogRecordSerializer implements PrimitiveSerializer<CapturedLogRecord> {
  @override
  final Iterable<Type> types = const [CapturedLogRecord, _$CapturedLogRecord];

  @override
  final String wireName = r'CapturedLogRecord';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    CapturedLogRecord object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.level != null) {
      yield r'level';
      yield serializers.serialize(
        object.level,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.msg != null) {
      yield r'msg';
      yield serializers.serialize(
        object.msg,
        specifiedType: const FullType(String),
      );
    }
    if (object.attrs != null) {
      yield r'attrs';
      yield serializers.serialize(
        object.attrs,
        specifiedType: const FullType.nullable(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    CapturedLogRecord object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required CapturedLogRecordBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'level':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.level = valueDes;
          break;
        case r'msg':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.msg = valueDes;
          break;
        case r'attrs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.attrs = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  CapturedLogRecord deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = CapturedLogRecordBuilder();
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

