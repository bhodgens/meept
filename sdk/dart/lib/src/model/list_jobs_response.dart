//
// AUTO-GENERATED FILE, DO NOT MODIFY!
//

// ignore_for_file: unused_element
import 'package:built_value/json_object.dart';
import 'package:built_value/built_value.dart';
import 'package:built_value/serializer.dart';

part 'list_jobs_response.g.dart';

/// ListJobsResponse
///
/// Properties:
/// * [id] 
/// * [name] 
/// * [schedule] 
/// * [enabled] 
/// * [lastRun] 
/// * [nextRun] 
/// * [lastError] 
/// * [runCount] 
/// * [isRunning] 
/// * [type] - Additive C5 fields (omitempty: legacy consumers see byte-identical
/// * [timing] 
/// * [oneShotFailed] 
/// * [target] 
/// * [lastRunSessionId] 
/// * [floorEndsAt] 
/// * [floorSeconds] 
/// * [config] 
@BuiltValue()
abstract class ListJobsResponse implements Built<ListJobsResponse, ListJobsResponseBuilder> {
  @BuiltValueField(wireName: r'id')
  String get id;

  @BuiltValueField(wireName: r'name')
  String get name;

  @BuiltValueField(wireName: r'schedule')
  String get schedule;

  @BuiltValueField(wireName: r'enabled')
  bool get enabled;

  @BuiltValueField(wireName: r'last_run')
  String? get lastRun;

  @BuiltValueField(wireName: r'next_run')
  String? get nextRun;

  @BuiltValueField(wireName: r'last_error')
  String? get lastError;

  @BuiltValueField(wireName: r'run_count')
  int get runCount;

  @BuiltValueField(wireName: r'is_running')
  bool get isRunning;

  /// Additive C5 fields (omitempty: legacy consumers see byte-identical
  @BuiltValueField(wireName: r'type')
  String? get type;

  @BuiltValueField(wireName: r'timing')
  JsonObject? get timing;

  @BuiltValueField(wireName: r'one_shot_failed')
  bool? get oneShotFailed;

  @BuiltValueField(wireName: r'target')
  JsonObject? get target;

  @BuiltValueField(wireName: r'last_run_session_id')
  String? get lastRunSessionId;

  @BuiltValueField(wireName: r'floor_ends_at')
  String? get floorEndsAt;

  @BuiltValueField(wireName: r'floor_seconds')
  int? get floorSeconds;

  @BuiltValueField(wireName: r'config')
  JsonObject? get config;

  ListJobsResponse._();

  factory ListJobsResponse([void updates(ListJobsResponseBuilder b)]) = _$ListJobsResponse;

  @BuiltValueHook(initializeBuilder: true)
  static void _defaults(ListJobsResponseBuilder b) => b;

  @BuiltValueSerializer(custom: true)
  static Serializer<ListJobsResponse> get serializer => _$ListJobsResponseSerializer();
}

class _$ListJobsResponseSerializer implements PrimitiveSerializer<ListJobsResponse> {
  @override
  final Iterable<Type> types = const [ListJobsResponse, _$ListJobsResponse];

  @override
  final String wireName = r'ListJobsResponse';

  Iterable<Object?> _serializeProperties(
    Serializers serializers,
    ListJobsResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) sync* {
    yield r'id';
    yield serializers.serialize(
      object.id,
      specifiedType: const FullType(String),
    );
    yield r'name';
    yield serializers.serialize(
      object.name,
      specifiedType: const FullType(String),
    );
    yield r'schedule';
    yield serializers.serialize(
      object.schedule,
      specifiedType: const FullType(String),
    );
    yield r'enabled';
    yield serializers.serialize(
      object.enabled,
      specifiedType: const FullType(bool),
    );
    if (object.lastRun != null) {
      yield r'last_run';
      yield serializers.serialize(
        object.lastRun,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.nextRun != null) {
      yield r'next_run';
      yield serializers.serialize(
        object.nextRun,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.lastError != null) {
      yield r'last_error';
      yield serializers.serialize(
        object.lastError,
        specifiedType: const FullType(String),
      );
    }
    yield r'run_count';
    yield serializers.serialize(
      object.runCount,
      specifiedType: const FullType(int),
    );
    yield r'is_running';
    yield serializers.serialize(
      object.isRunning,
      specifiedType: const FullType(bool),
    );
    if (object.type != null) {
      yield r'type';
      yield serializers.serialize(
        object.type,
        specifiedType: const FullType(String),
      );
    }
    if (object.timing != null) {
      yield r'timing';
      yield serializers.serialize(
        object.timing,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.oneShotFailed != null) {
      yield r'one_shot_failed';
      yield serializers.serialize(
        object.oneShotFailed,
        specifiedType: const FullType(bool),
      );
    }
    if (object.target != null) {
      yield r'target';
      yield serializers.serialize(
        object.target,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
    if (object.lastRunSessionId != null) {
      yield r'last_run_session_id';
      yield serializers.serialize(
        object.lastRunSessionId,
        specifiedType: const FullType(String),
      );
    }
    if (object.floorEndsAt != null) {
      yield r'floor_ends_at';
      yield serializers.serialize(
        object.floorEndsAt,
        specifiedType: const FullType.nullable(String),
      );
    }
    if (object.floorSeconds != null) {
      yield r'floor_seconds';
      yield serializers.serialize(
        object.floorSeconds,
        specifiedType: const FullType(int),
      );
    }
    if (object.config != null) {
      yield r'config';
      yield serializers.serialize(
        object.config,
        specifiedType: const FullType.nullable(JsonObject),
      );
    }
  }

  @override
  Object serialize(
    Serializers serializers,
    ListJobsResponse object, {
    FullType specifiedType = FullType.unspecified,
  }) {
    return _serializeProperties(serializers, object, specifiedType: specifiedType).toList();
  }

  void _deserializeProperties(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
    required List<Object?> serializedList,
    required ListJobsResponseBuilder result,
    required List<Object?> unhandled,
  }) {
    for (var i = 0; i < serializedList.length; i += 2) {
      final key = serializedList[i] as String;
      final value = serializedList[i + 1];
      switch (key) {
        case r'id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.id = valueDes;
          break;
        case r'name':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.name = valueDes;
          break;
        case r'schedule':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.schedule = valueDes;
          break;
        case r'enabled':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.enabled = valueDes;
          break;
        case r'last_run':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.lastRun = valueDes;
          break;
        case r'next_run':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.nextRun = valueDes;
          break;
        case r'last_error':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.lastError = valueDes;
          break;
        case r'run_count':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.runCount = valueDes;
          break;
        case r'is_running':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.isRunning = valueDes;
          break;
        case r'type':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.type = valueDes;
          break;
        case r'timing':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.timing = valueDes;
          break;
        case r'one_shot_failed':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(bool),
          ) as bool;
          result.oneShotFailed = valueDes;
          break;
        case r'target':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.target = valueDes;
          break;
        case r'last_run_session_id':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(String),
          ) as String;
          result.lastRunSessionId = valueDes;
          break;
        case r'floor_ends_at':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(String),
          ) as String?;
          if (valueDes == null) continue;
          result.floorEndsAt = valueDes;
          break;
        case r'floor_seconds':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType(int),
          ) as int;
          result.floorSeconds = valueDes;
          break;
        case r'config':
          final valueDes = serializers.deserialize(
            value,
            specifiedType: const FullType.nullable(JsonObject),
          ) as JsonObject?;
          if (valueDes == null) continue;
          result.config = valueDes;
          break;
        default:
          unhandled.add(key);
          unhandled.add(value);
          break;
      }
    }
  }

  @override
  ListJobsResponse deserialize(
    Serializers serializers,
    Object serialized, {
    FullType specifiedType = FullType.unspecified,
  }) {
    final result = ListJobsResponseBuilder();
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

