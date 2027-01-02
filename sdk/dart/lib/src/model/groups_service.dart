//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'groups_service.g.dart';

/// GroupsService
///
/// Properties:
/// * [cfg] - cfg is the loaded daemon config ([security.groups] source of truth).
/// * [bundledAgentsDir] - bundledAgentsDir is the bundled roster root (\"config/agents\"); it
/// * [extraDiscoverDirs] - extraDiscoverDirs are extra discovery tier roots (test injection);
/// * [employeeExplain] - employeeExplain resolves an employee id when the discovered roster
/// * [groupsSectionProvider] - groupsSectionProvider (issue #183): lock-held snapshot reader for
@BuiltValue()
abstract class GroupsService implements Built<GroupsService, GroupsServiceBuilder> {
  /// cfg is the loaded daemon config ([security.groups] source of truth).
  @BuiltValueField(wireName: r'cfg')
  JsonObject? get cfg;

  /// bundledAgentsDir is the bundled roster root (\"config/agents\"); it
  @BuiltValueField(wireName: r'bundledAgentsDir')
  String? get bundledAgentsDir;

  /// extraDiscoverDirs are extra discovery tier roots (test injection);
  @BuiltValueField(wireName: r'extraDiscoverDirs')
  String? get extraDiscoverDirs;

  /// employeeExplain resolves an employee id when the discovered roster
  @BuiltValueField(wireName: r'employeeExplain')
  JsonObject? get employeeExplain;

  /// groupsSectionProvider (issue #183): lock-held snapshot reader for
  @BuiltValueField(wireName: r'groupsSectionProvider')
  JsonObject? get groupsSectionProvider;

  GroupsService._();

  factory GroupsService([void updates(GroupsServiceBuilder b)]) = _$GroupsService;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(GroupsServiceBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<GroupsService> get serializer => _$GroupsServiceSerializer();
}

class _$GroupsServiceSerializer implements PrimitiveSerializer<GroupsService> {
  @override
  final Iterable<Type> types = const [GroupsService, _$GroupsService];

  @override
  final String wireName = r'GroupsService';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    GroupsService object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    if (object.cfg != null) {
      yield r'cfg';
      yield serializers.serialize(
        object.cfg,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.bundledAgentsDir != null) {
      yield r'bundledAgentsDir';
      yield serializers.serialize(
        object.bundledAgentsDir,
        specifiedType: const FullType(String),
      );
    }
    if (object.extraDiscoverDirs != null) {
      yield r'extraDiscoverDirs';
      yield serializers.serialize(
        object.extraDiscoverDirs,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.employeeExplain != null) {
      yield r'employeeExplain';
      yield serializers.serialize(
        object.employeeExplain,
        specifiedType: const FullType(JsonObject),
      );
    }
    if (object.groupsSectionProvider != null) {
      yield r'groupsSectionProvider';
      yield serializers.serialize(
        object.groupsSectionProvider,
        specifiedType: const FullType(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    GroupsService object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required GroupsServiceBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'cfg':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.cfg = valueDes;
          break;
        case r'bundledAgentsDir':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.bundledAgentsDir = valueDes;
          break;
        case r'extraDiscoverDirs':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.extraDiscoverDirs = valueDes;
          break;
        case r'employeeExplain':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.employeeExplain = valueDes;
          break;
        case r'groupsSectionProvider':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(JsonObject),
          ) as JsonObject;
          result.groupsSectionProvider = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  GroupsService deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = GroupsServiceBuilder();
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

