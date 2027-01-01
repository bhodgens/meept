//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_collection/built_collection.dart';
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'log_capture_handler.g.dart';

/// LogCaptureHandler
///
/// Properties:
/// * [mu] 
/// * [records] 
@BuiltValue()
abstract class LogCaptureHandler implements Built<LogCaptureHandler, LogCaptureHandlerBuilder> {
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'records')
  BuiltList<String>? get records;

  LogCaptureHandler._();

  factory LogCaptureHandler([void updates(LogCaptureHandlerBuilder b)]) = _$LogCaptureHandler;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(LogCaptureHandlerBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<LogCaptureHandler> get serializer => _$LogCaptureHandlerSerializer();
}

class _$LogCaptureHandlerSerializer implements PrimitiveSerializer<LogCaptureHandler> {
  @override
  final Iterable<Type> types = const [LogCaptureHandler, _$LogCaptureHandler];

  @override
  final String wireName = r'LogCaptureHandler';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    LogCaptureHandler object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.records != null) {
      yield r'records';
      yield serializers.serialize(
        object.records,
        specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    LogCaptureHandler object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required LogCaptureHandlerBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'mu':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.mu = valueDes;
          break;
        case r'records':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(BuiltList, [FullType(String)]),
          ) as BuiltList<String>?;
          if (valueDes == null) continue;
          result.records.replace(valueDes);
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  LogCaptureHandler deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = LogCaptureHandlerBuilder();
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

