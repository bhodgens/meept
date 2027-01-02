//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'prompt_dirs.g.dart';

/// PromptDirs
///
/// Properties:
/// * [project] 
/// * [user] 
/// * [system] 
/// * [bundled] 
@BuiltValue()
abstract class PromptDirs implements Built<PromptDirs, PromptDirsBuilder> {
  @BuiltValueField(wireName: r'Project')
  String? get project;

  @BuiltValueField(wireName: r'User')
  String? get user;

  @BuiltValueField(wireName: r'System')
  String? get system;

  @BuiltValueField(wireName: r'Bundled')
  String? get bundled;

  PromptDirs._();

  factory PromptDirs([void updates(PromptDirsBuilder b)]) = _$PromptDirs;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(PromptDirsBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<PromptDirs> get serializer => _$PromptDirsSerializer();
}

class _$PromptDirsSerializer implements PrimitiveSerializer<PromptDirs> {
  @override
  final Iterable<Type> types = const [PromptDirs, _$PromptDirs];

  @override
  final String wireName = r'PromptDirs';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    PromptDirs object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.project != null) {
      yield r'Project';
      yield serializers.serialize(
        object.project,
        specifiedType: const FullType(String),
      );
    }
    if (object.user != null) {
      yield r'User';
      yield serializers.serialize(
        object.user,
        specifiedType: const FullType(String),
      );
    }
    if (object.system != null) {
      yield r'System';
      yield serializers.serialize(
        object.system,
        specifiedType: const FullType(String),
      );
    }
    if (object.bundled != null) {
      yield r'Bundled';
      yield serializers.serialize(
        object.bundled,
        specifiedType: const FullType(String),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    PromptDirs object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required PromptDirsBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'Project':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.project = valueDes;
          break;
        case r'User':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.user = valueDes;
          break;
        case r'System':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.system = valueDes;
          break;
        case r'Bundled':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.bundled = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  PromptDirs deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = PromptDirsBuilder();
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

