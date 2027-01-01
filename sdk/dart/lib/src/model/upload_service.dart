//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'upload_service.g.dart';

/// UploadService
///
/// Properties:
/// * [mu] 
/// * [dir] 
/// * [maxSizeBytes] 
/// * [allowedTypes] 
/// * [dbPath] 
/// * [logger] 
@BuiltValue()
abstract class UploadService implements Built<UploadService, UploadServiceBuilder> {
  @BuiltValueField(wireName: r'mu')
  JsonObject? get mu;

  @BuiltValueField(wireName: r'dir')
  String? get dir;

  @BuiltValueField(wireName: r'maxSizeBytes')
  int? get maxSizeBytes;

  @BuiltValueField(wireName: r'allowedTypes')
  String? get allowedTypes;

  @BuiltValueField(wireName: r'dbPath')
  String? get dbPath;

  @BuiltValueField(wireName: r'logger')
  JsonObject? get logger;

  UploadService._();

  factory UploadService([void updates(UploadServiceBuilder b)]) = _$UploadService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(UploadServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<UploadService> get serializer => _$UploadServiceSerializer();
}

class _$UploadServiceSerializer implements PrimitiveSerializer<UploadService> {
  @override
  final Iterable<Type> types = const [UploadService, _$UploadService];

  @override
  final String wireName = r'UploadService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    UploadService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.mu != null) {
      yield r'mu';
      yield serializers.serialize(
        object.mu,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.dir != null) {
      yield r'dir';
      yield serializers.serialize(
        object.dir,
        specifiedType: const FullType(String),
      );
    }
    if (object.maxSizeBytes != null) {
      yield r'maxSizeBytes';
      yield serializers.serialize(
        object.maxSizeBytes,
        specifiedType: const FullType(int),
      );
    }
    if (object.allowedTypes != null) {
      yield r'allowedTypes';
      yield serializers.serialize(
        object.allowedTypes,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.dbPath != null) {
      yield r'dbPath';
      yield serializers.serialize(
        object.dbPath,
        specifiedType: const FullType(String),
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
    UploadService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required UploadServiceBuilder result,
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
        case r'dir':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.dir = valueDes;
          break;
        case r'maxSizeBytes':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.maxSizeBytes = valueDes;
          break;
        case r'allowedTypes':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.allowedTypes = valueDes;
          break;
        case r'dbPath':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.dbPath = valueDes;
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
  UploadService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = UploadServiceBuilder();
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

