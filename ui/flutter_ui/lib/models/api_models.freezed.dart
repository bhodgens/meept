// GENERATED CODE - DO NOT MODIFY BY HAND
// coverage:ignore-file
// ignore_for_file: type=lint, type=warning, deprecated_member_use, deprecated_member_use_from_same_package
// ignore_for_file: unused_element, deprecated_member_use, deprecated_member_use_from_same_package, use_function_type_syntax_for_parameters, unnecessary_const, avoid_init_to_null, invalid_override_different_default_values_named, prefer_expression_function_bodies, annotate_overrides, invalid_annotation_target, unnecessary_question_mark

part of 'api_models.dart';

// **************************************************************************
// FreezedGenerator
// **************************************************************************

// GENERATED CODE - DO NOT MODIFY BY HAND
// dart format off
T _$identity<T>(T value) => value;

/// @nodoc
mixin _$ChatMessage {

 String get id; String get role; String get content; DateTime get timestamp;@JsonKey(name: 'session_id') String? get sessionId;@JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson) List<ToolCallRecord>? get toolCalls; List<ChatMessagePart> get parts;@JsonKey(name: 'turn_id') String get turnId;@JsonKey(name: 'task_id') String get taskId;@JsonKey(name: 'intent_type') String get intentType;@JsonKey(name: 'handler_case') String get handlerCase;@JsonKey(name: 'classified_by') String get classifiedBy;@JsonKey(name: 'suggested_mode') String get suggestedMode;
/// Create a copy of ChatMessage
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$ChatMessageCopyWith<ChatMessage> get copyWith => _$ChatMessageCopyWithImpl<ChatMessage>(this as ChatMessage, _$identity);

  /// Serializes this ChatMessage to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as ChatMessage;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is ChatMessage&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.role, _this.role) || other.role == _this.role)&&(identical(other.content, _this.content) || other.content == _this.content)&&(identical(other.timestamp, _this.timestamp) || other.timestamp == _this.timestamp)&&(identical(other.sessionId, _this.sessionId) || other.sessionId == _this.sessionId)&&const DeepCollectionEquality().equals(other.toolCalls, _this.toolCalls)&&const DeepCollectionEquality().equals(other.parts, _this.parts)&&(identical(other.turnId, _this.turnId) || other.turnId == _this.turnId)&&(identical(other.taskId, _this.taskId) || other.taskId == _this.taskId)&&(identical(other.intentType, _this.intentType) || other.intentType == _this.intentType)&&(identical(other.handlerCase, _this.handlerCase) || other.handlerCase == _this.handlerCase)&&(identical(other.classifiedBy, _this.classifiedBy) || other.classifiedBy == _this.classifiedBy)&&(identical(other.suggestedMode, _this.suggestedMode) || other.suggestedMode == _this.suggestedMode));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as ChatMessage;
  return Object.hash(runtimeType,_this.id,_this.role,_this.content,_this.timestamp,_this.sessionId,const DeepCollectionEquality().hash(_this.toolCalls),const DeepCollectionEquality().hash(_this.parts),_this.turnId,_this.taskId,_this.intentType,_this.handlerCase,_this.classifiedBy,_this.suggestedMode);
}

@override
String toString() {
  final _this = this as ChatMessage;
  return 'ChatMessage(id: ${_this.id}, role: ${_this.role}, content: ${_this.content}, timestamp: ${_this.timestamp}, sessionId: ${_this.sessionId}, toolCalls: ${_this.toolCalls}, parts: ${_this.parts}, turnId: ${_this.turnId}, taskId: ${_this.taskId}, intentType: ${_this.intentType}, handlerCase: ${_this.handlerCase}, classifiedBy: ${_this.classifiedBy}, suggestedMode: ${_this.suggestedMode})';
}


}

/// @nodoc
abstract mixin class $ChatMessageCopyWith<$Res>  {
  factory $ChatMessageCopyWith(ChatMessage value, $Res Function(ChatMessage) _then) = _$ChatMessageCopyWithImpl;
@useResult
$Res call({
 String id, String role, String content, DateTime timestamp,@JsonKey(name: 'session_id') String? sessionId,@JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson) List<ToolCallRecord>? toolCalls, List<ChatMessagePart> parts,@JsonKey(name: 'turn_id') String turnId,@JsonKey(name: 'task_id') String taskId,@JsonKey(name: 'intent_type') String intentType,@JsonKey(name: 'handler_case') String handlerCase,@JsonKey(name: 'classified_by') String classifiedBy,@JsonKey(name: 'suggested_mode') String suggestedMode
});




}
/// @nodoc
class _$ChatMessageCopyWithImpl<$Res>
    implements $ChatMessageCopyWith<$Res> {
  _$ChatMessageCopyWithImpl(this._self, this._then);

  final ChatMessage _self;
  final $Res Function(ChatMessage) _then;

/// Create a copy of ChatMessage
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? role = null,Object? content = null,Object? timestamp = null,Object? sessionId = freezed,Object? toolCalls = freezed,Object? parts = null,Object? turnId = null,Object? taskId = null,Object? intentType = null,Object? handlerCase = null,Object? classifiedBy = null,Object? suggestedMode = null,}) {
  return _then(ChatMessage(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,role: null == role ? _self.role : role // ignore: cast_nullable_to_non_nullable
as String,content: null == content ? _self.content : content // ignore: cast_nullable_to_non_nullable
as String,timestamp: null == timestamp ? _self.timestamp : timestamp // ignore: cast_nullable_to_non_nullable
as DateTime,sessionId: freezed == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String?,toolCalls: freezed == toolCalls ? _self.toolCalls : toolCalls // ignore: cast_nullable_to_non_nullable
as List<ToolCallRecord>?,parts: null == parts ? _self.parts : parts // ignore: cast_nullable_to_non_nullable
as List<ChatMessagePart>,turnId: null == turnId ? _self.turnId : turnId // ignore: cast_nullable_to_non_nullable
as String,taskId: null == taskId ? _self.taskId : taskId // ignore: cast_nullable_to_non_nullable
as String,intentType: null == intentType ? _self.intentType : intentType // ignore: cast_nullable_to_non_nullable
as String,handlerCase: null == handlerCase ? _self.handlerCase : handlerCase // ignore: cast_nullable_to_non_nullable
as String,classifiedBy: null == classifiedBy ? _self.classifiedBy : classifiedBy // ignore: cast_nullable_to_non_nullable
as String,suggestedMode: null == suggestedMode ? _self.suggestedMode : suggestedMode // ignore: cast_nullable_to_non_nullable
as String,
  ));
}

}


/// Adds pattern-matching-related methods to [ChatMessage].
extension ChatMessagePatterns on ChatMessage {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _ChatMessage value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _ChatMessage() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _ChatMessage value)  $default,){
final _that = this;
switch (_that) {
case _ChatMessage():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _ChatMessage value)?  $default,){
final _that = this;
switch (_that) {
case _ChatMessage() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id,  String role,  String content,  DateTime timestamp, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson)  List<ToolCallRecord>? toolCalls,  List<ChatMessagePart> parts, @JsonKey(name: 'turn_id')  String turnId, @JsonKey(name: 'task_id')  String taskId, @JsonKey(name: 'intent_type')  String intentType, @JsonKey(name: 'handler_case')  String handlerCase, @JsonKey(name: 'classified_by')  String classifiedBy, @JsonKey(name: 'suggested_mode')  String suggestedMode)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _ChatMessage() when $default != null:
return $default(_that.id,_that.role,_that.content,_that.timestamp,_that.sessionId,_that.toolCalls,_that.parts,_that.turnId,_that.taskId,_that.intentType,_that.handlerCase,_that.classifiedBy,_that.suggestedMode);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id,  String role,  String content,  DateTime timestamp, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson)  List<ToolCallRecord>? toolCalls,  List<ChatMessagePart> parts, @JsonKey(name: 'turn_id')  String turnId, @JsonKey(name: 'task_id')  String taskId, @JsonKey(name: 'intent_type')  String intentType, @JsonKey(name: 'handler_case')  String handlerCase, @JsonKey(name: 'classified_by')  String classifiedBy, @JsonKey(name: 'suggested_mode')  String suggestedMode)  $default,) {final _that = this;
switch (_that) {
case _ChatMessage():
return $default(_that.id,_that.role,_that.content,_that.timestamp,_that.sessionId,_that.toolCalls,_that.parts,_that.turnId,_that.taskId,_that.intentType,_that.handlerCase,_that.classifiedBy,_that.suggestedMode);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id,  String role,  String content,  DateTime timestamp, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson)  List<ToolCallRecord>? toolCalls,  List<ChatMessagePart> parts, @JsonKey(name: 'turn_id')  String turnId, @JsonKey(name: 'task_id')  String taskId, @JsonKey(name: 'intent_type')  String intentType, @JsonKey(name: 'handler_case')  String handlerCase, @JsonKey(name: 'classified_by')  String classifiedBy, @JsonKey(name: 'suggested_mode')  String suggestedMode)?  $default,) {final _that = this;
switch (_that) {
case _ChatMessage() when $default != null:
return $default(_that.id,_that.role,_that.content,_that.timestamp,_that.sessionId,_that.toolCalls,_that.parts,_that.turnId,_that.taskId,_that.intentType,_that.handlerCase,_that.classifiedBy,_that.suggestedMode);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _ChatMessage extends ChatMessage {
  const _ChatMessage({required this.id, required this.role, required this.content, required this.timestamp, @JsonKey(name: 'session_id') this.sessionId, @JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson)  List<ToolCallRecord>? toolCalls,  List<ChatMessagePart> parts = const [], @JsonKey(name: 'turn_id') this.turnId = '', @JsonKey(name: 'task_id') this.taskId = '', @JsonKey(name: 'intent_type') this.intentType = '', @JsonKey(name: 'handler_case') this.handlerCase = '', @JsonKey(name: 'classified_by') this.classifiedBy = '', @JsonKey(name: 'suggested_mode') this.suggestedMode = ''}): _toolCalls = toolCalls,_parts = parts,super._();
  factory _ChatMessage.fromJson(Map<String, dynamic> json) => _$ChatMessageFromJson(json);

@override final  String id;
@override final  String role;
@override final  String content;
@override final  DateTime timestamp;
@override@JsonKey(name: 'session_id') final  String? sessionId;
 final  List<ToolCallRecord>? _toolCalls;
@override@JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson) List<ToolCallRecord>? get toolCalls {
  final value = _toolCalls;
  if (value == null) return null;
  if (_toolCalls is EqualUnmodifiableListView) return _toolCalls;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}

 final  List<ChatMessagePart> _parts;
@override@JsonKey() List<ChatMessagePart> get parts {
  if (_parts is EqualUnmodifiableListView) return _parts;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_parts);
}

@override@JsonKey(name: 'turn_id') final  String turnId;
@override@JsonKey(name: 'task_id') final  String taskId;
@override@JsonKey(name: 'intent_type') final  String intentType;
@override@JsonKey(name: 'handler_case') final  String handlerCase;
@override@JsonKey(name: 'classified_by') final  String classifiedBy;
@override@JsonKey(name: 'suggested_mode') final  String suggestedMode;

/// Create a copy of ChatMessage
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$ChatMessageCopyWith<_ChatMessage> get copyWith => __$ChatMessageCopyWithImpl<_ChatMessage>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$ChatMessageToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _ChatMessage&&(identical(other.id, id) || other.id == id)&&(identical(other.role, role) || other.role == role)&&(identical(other.content, content) || other.content == content)&&(identical(other.timestamp, timestamp) || other.timestamp == timestamp)&&(identical(other.sessionId, sessionId) || other.sessionId == sessionId)&&const DeepCollectionEquality().equals(other.toolCalls, _toolCalls)&&const DeepCollectionEquality().equals(other.parts, _parts)&&(identical(other.turnId, turnId) || other.turnId == turnId)&&(identical(other.taskId, taskId) || other.taskId == taskId)&&(identical(other.intentType, intentType) || other.intentType == intentType)&&(identical(other.handlerCase, handlerCase) || other.handlerCase == handlerCase)&&(identical(other.classifiedBy, classifiedBy) || other.classifiedBy == classifiedBy)&&(identical(other.suggestedMode, suggestedMode) || other.suggestedMode == suggestedMode));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,id,role,content,timestamp,sessionId,const DeepCollectionEquality().hash(_toolCalls),const DeepCollectionEquality().hash(_parts),turnId,taskId,intentType,handlerCase,classifiedBy,suggestedMode);
}

@override
String toString() {
    return 'ChatMessage(id: $id, role: $role, content: $content, timestamp: $timestamp, sessionId: $sessionId, toolCalls: $toolCalls, parts: $parts, turnId: $turnId, taskId: $taskId, intentType: $intentType, handlerCase: $handlerCase, classifiedBy: $classifiedBy, suggestedMode: $suggestedMode)';
}


}

/// @nodoc
abstract mixin class _$ChatMessageCopyWith<$Res> implements $ChatMessageCopyWith<$Res> {
  factory _$ChatMessageCopyWith(_ChatMessage value, $Res Function(_ChatMessage) _then) = __$ChatMessageCopyWithImpl;
@override @useResult
$Res call({
 String id, String role, String content, DateTime timestamp,@JsonKey(name: 'session_id') String? sessionId,@JsonKey(name: 'tool_calls', fromJson: _toolCallsFromJson, toJson: _toolCallsToJson) List<ToolCallRecord>? toolCalls, List<ChatMessagePart> parts,@JsonKey(name: 'turn_id') String turnId,@JsonKey(name: 'task_id') String taskId,@JsonKey(name: 'intent_type') String intentType,@JsonKey(name: 'handler_case') String handlerCase,@JsonKey(name: 'classified_by') String classifiedBy,@JsonKey(name: 'suggested_mode') String suggestedMode
});




}
/// @nodoc
class __$ChatMessageCopyWithImpl<$Res>
    implements _$ChatMessageCopyWith<$Res> {
  __$ChatMessageCopyWithImpl(this._self, this._then);

  final _ChatMessage _self;
  final $Res Function(_ChatMessage) _then;

/// Create a copy of ChatMessage
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? role = null,Object? content = null,Object? timestamp = null,Object? sessionId = freezed,Object? toolCalls = freezed,Object? parts = null,Object? turnId = null,Object? taskId = null,Object? intentType = null,Object? handlerCase = null,Object? classifiedBy = null,Object? suggestedMode = null,}) {
  return _then(_ChatMessage(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,role: null == role ? _self.role : role // ignore: cast_nullable_to_non_nullable
as String,content: null == content ? _self.content : content // ignore: cast_nullable_to_non_nullable
as String,timestamp: null == timestamp ? _self.timestamp : timestamp // ignore: cast_nullable_to_non_nullable
as DateTime,sessionId: freezed == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String?,toolCalls: freezed == toolCalls ? _self._toolCalls : toolCalls // ignore: cast_nullable_to_non_nullable
as List<ToolCallRecord>?,parts: null == parts ? _self._parts : parts // ignore: cast_nullable_to_non_nullable
as List<ChatMessagePart>,turnId: null == turnId ? _self.turnId : turnId // ignore: cast_nullable_to_non_nullable
as String,taskId: null == taskId ? _self.taskId : taskId // ignore: cast_nullable_to_non_nullable
as String,intentType: null == intentType ? _self.intentType : intentType // ignore: cast_nullable_to_non_nullable
as String,handlerCase: null == handlerCase ? _self.handlerCase : handlerCase // ignore: cast_nullable_to_non_nullable
as String,classifiedBy: null == classifiedBy ? _self.classifiedBy : classifiedBy // ignore: cast_nullable_to_non_nullable
as String,suggestedMode: null == suggestedMode ? _self.suggestedMode : suggestedMode // ignore: cast_nullable_to_non_nullable
as String,
  ));
}


}


/// @nodoc
mixin _$DetectionContext {

@JsonKey(name: 'cwd') String? get cwd;@JsonKey(name: 'detected_project_id') String? get detectedProjectId;@JsonKey(name: 'cli_args') List<String>? get cliArgs;
/// Create a copy of DetectionContext
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$DetectionContextCopyWith<DetectionContext> get copyWith => _$DetectionContextCopyWithImpl<DetectionContext>(this as DetectionContext, _$identity);

  /// Serializes this DetectionContext to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as DetectionContext;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is DetectionContext&&(identical(other.cwd, _this.cwd) || other.cwd == _this.cwd)&&(identical(other.detectedProjectId, _this.detectedProjectId) || other.detectedProjectId == _this.detectedProjectId)&&const DeepCollectionEquality().equals(other.cliArgs, _this.cliArgs));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as DetectionContext;
  return Object.hash(runtimeType,_this.cwd,_this.detectedProjectId,const DeepCollectionEquality().hash(_this.cliArgs));
}

@override
String toString() {
  final _this = this as DetectionContext;
  return 'DetectionContext(cwd: ${_this.cwd}, detectedProjectId: ${_this.detectedProjectId}, cliArgs: ${_this.cliArgs})';
}


}

/// @nodoc
abstract mixin class $DetectionContextCopyWith<$Res>  {
  factory $DetectionContextCopyWith(DetectionContext value, $Res Function(DetectionContext) _then) = _$DetectionContextCopyWithImpl;
@useResult
$Res call({
@JsonKey(name: 'cwd') String? cwd,@JsonKey(name: 'detected_project_id') String? detectedProjectId,@JsonKey(name: 'cli_args') List<String>? cliArgs
});




}
/// @nodoc
class _$DetectionContextCopyWithImpl<$Res>
    implements $DetectionContextCopyWith<$Res> {
  _$DetectionContextCopyWithImpl(this._self, this._then);

  final DetectionContext _self;
  final $Res Function(DetectionContext) _then;

/// Create a copy of DetectionContext
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? cwd = freezed,Object? detectedProjectId = freezed,Object? cliArgs = freezed,}) {
  return _then(DetectionContext(
cwd: freezed == cwd ? _self.cwd : cwd // ignore: cast_nullable_to_non_nullable
as String?,detectedProjectId: freezed == detectedProjectId ? _self.detectedProjectId : detectedProjectId // ignore: cast_nullable_to_non_nullable
as String?,cliArgs: freezed == cliArgs ? _self.cliArgs : cliArgs // ignore: cast_nullable_to_non_nullable
as List<String>?,
  ));
}

}


/// Adds pattern-matching-related methods to [DetectionContext].
extension DetectionContextPatterns on DetectionContext {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _DetectionContext value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _DetectionContext() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _DetectionContext value)  $default,){
final _that = this;
switch (_that) {
case _DetectionContext():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _DetectionContext value)?  $default,){
final _that = this;
switch (_that) {
case _DetectionContext() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function(@JsonKey(name: 'cwd')  String? cwd, @JsonKey(name: 'detected_project_id')  String? detectedProjectId, @JsonKey(name: 'cli_args')  List<String>? cliArgs)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _DetectionContext() when $default != null:
return $default(_that.cwd,_that.detectedProjectId,_that.cliArgs);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function(@JsonKey(name: 'cwd')  String? cwd, @JsonKey(name: 'detected_project_id')  String? detectedProjectId, @JsonKey(name: 'cli_args')  List<String>? cliArgs)  $default,) {final _that = this;
switch (_that) {
case _DetectionContext():
return $default(_that.cwd,_that.detectedProjectId,_that.cliArgs);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function(@JsonKey(name: 'cwd')  String? cwd, @JsonKey(name: 'detected_project_id')  String? detectedProjectId, @JsonKey(name: 'cli_args')  List<String>? cliArgs)?  $default,) {final _that = this;
switch (_that) {
case _DetectionContext() when $default != null:
return $default(_that.cwd,_that.detectedProjectId,_that.cliArgs);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _DetectionContext implements DetectionContext {
  const _DetectionContext({@JsonKey(name: 'cwd') this.cwd, @JsonKey(name: 'detected_project_id') this.detectedProjectId, @JsonKey(name: 'cli_args')  List<String>? cliArgs}): _cliArgs = cliArgs;
  factory _DetectionContext.fromJson(Map<String, dynamic> json) => _$DetectionContextFromJson(json);

@override@JsonKey(name: 'cwd') final  String? cwd;
@override@JsonKey(name: 'detected_project_id') final  String? detectedProjectId;
 final  List<String>? _cliArgs;
@override@JsonKey(name: 'cli_args') List<String>? get cliArgs {
  final value = _cliArgs;
  if (value == null) return null;
  if (_cliArgs is EqualUnmodifiableListView) return _cliArgs;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}


/// Create a copy of DetectionContext
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$DetectionContextCopyWith<_DetectionContext> get copyWith => __$DetectionContextCopyWithImpl<_DetectionContext>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$DetectionContextToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _DetectionContext&&(identical(other.cwd, cwd) || other.cwd == cwd)&&(identical(other.detectedProjectId, detectedProjectId) || other.detectedProjectId == detectedProjectId)&&const DeepCollectionEquality().equals(other.cliArgs, _cliArgs));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,cwd,detectedProjectId,const DeepCollectionEquality().hash(_cliArgs));
}

@override
String toString() {
    return 'DetectionContext(cwd: $cwd, detectedProjectId: $detectedProjectId, cliArgs: $cliArgs)';
}


}

/// @nodoc
abstract mixin class _$DetectionContextCopyWith<$Res> implements $DetectionContextCopyWith<$Res> {
  factory _$DetectionContextCopyWith(_DetectionContext value, $Res Function(_DetectionContext) _then) = __$DetectionContextCopyWithImpl;
@override @useResult
$Res call({
@JsonKey(name: 'cwd') String? cwd,@JsonKey(name: 'detected_project_id') String? detectedProjectId,@JsonKey(name: 'cli_args') List<String>? cliArgs
});




}
/// @nodoc
class __$DetectionContextCopyWithImpl<$Res>
    implements _$DetectionContextCopyWith<$Res> {
  __$DetectionContextCopyWithImpl(this._self, this._then);

  final _DetectionContext _self;
  final $Res Function(_DetectionContext) _then;

/// Create a copy of DetectionContext
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? cwd = freezed,Object? detectedProjectId = freezed,Object? cliArgs = freezed,}) {
  return _then(_DetectionContext(
cwd: freezed == cwd ? _self.cwd : cwd // ignore: cast_nullable_to_non_nullable
as String?,detectedProjectId: freezed == detectedProjectId ? _self.detectedProjectId : detectedProjectId // ignore: cast_nullable_to_non_nullable
as String?,cliArgs: freezed == cliArgs ? _self._cliArgs : cliArgs // ignore: cast_nullable_to_non_nullable
as List<String>?,
  ));
}


}


/// @nodoc
mixin _$Session {

 String get id;/// Backend field name is 'name'; stored as 'title' in the Dart model.
@JsonKey(name: 'name') String get title; String? get description;@JsonKey(name: 'conversation_id') String? get conversationId;@JsonKey(name: 'created_at') DateTime get createdAt;@JsonKey(name: 'last_activity') DateTime? get lastActivity;@JsonKey(name: 'attached_clients') List<String>? get attachedClients;@JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation) SessionDesignation? get designation;@JsonKey(name: 'archived') bool get archived;@JsonKey(name: 'project_id') String? get projectId;@JsonKey(name: 'project_path') String? get projectPath;/// Creation origin stamped by the daemon (session-origin-views C1):
/// 'tui' | 'cli' | 'gui' | 'voice' | 'employee' | 'agent' | 'mcp' |
/// 'telegram' | 'daemon'; '' = legacy/unknown. Old daemons omit the
/// key entirely — _normaliseSessionJson defaults it.
@JsonKey(name: 'origin') String get origin;/// Backend field 'employee_id' ('' when the session is not bound to
/// an employee). Drives the employee group-mode buckets (C4).
@JsonKey(name: 'employee_id') String get employeeId;/// DISTINCT non-empty session_messages.agent_id values (C3). Empty
/// when no agent authored messages yet. Drives the agent group-mode
/// buckets (C4) — a session repeats under every agent.
@JsonKey(name: 'agents') List<String> get agents;@JsonKey(name: 'worktree_id') String? get worktreeId;@JsonKey(name: 'worktree_path') String? get worktreePath;@JsonKey(name: 'detection_context') DetectionContext? get detectionContext;/// Backend field: leaf_message_id (*int64, omitted when null).
/// Null means the session has no messages — i.e. it's empty.
@JsonKey(name: 'leaf_message_id') int? get leafMessageId;/// Lineage links (session-fidelity C-E1/C-E2): parent session id,
/// link kind (fork|delegate|continuation), and parent message id.
/// Absent on legacy daemons/root sessions -> defaults.
@JsonKey(name: 'parent_session_id') String get parentSessionId;@JsonKey(name: 'parent_kind') String get parentKind;@JsonKey(name: 'parent_message_id') int get parentMessageId;/// Backend field: total persisted message count (issue #283). The list
/// endpoint carries it on EVERY row from one store call, so the session
/// column renders `N msgs` without a per-row count request (the N+1 this
/// replaced).
///
/// NULLABLE ON PURPOSE: an older daemon omits the key entirely. Null then
/// means "unknown", and the row HIDES the count instead of falling back
/// to a per-session fetch. 0 is a real value and renders as `0 msgs`.
@JsonKey(name: 'message_count') int? get messageCount;
/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SessionCopyWith<Session> get copyWith => _$SessionCopyWithImpl<Session>(this as Session, _$identity);

  /// Serializes this Session to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Session;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Session&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.title, _this.title) || other.title == _this.title)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.conversationId, _this.conversationId) || other.conversationId == _this.conversationId)&&(identical(other.createdAt, _this.createdAt) || other.createdAt == _this.createdAt)&&(identical(other.lastActivity, _this.lastActivity) || other.lastActivity == _this.lastActivity)&&const DeepCollectionEquality().equals(other.attachedClients, _this.attachedClients)&&(identical(other.designation, _this.designation) || other.designation == _this.designation)&&(identical(other.archived, _this.archived) || other.archived == _this.archived)&&(identical(other.projectId, _this.projectId) || other.projectId == _this.projectId)&&(identical(other.projectPath, _this.projectPath) || other.projectPath == _this.projectPath)&&(identical(other.origin, _this.origin) || other.origin == _this.origin)&&(identical(other.employeeId, _this.employeeId) || other.employeeId == _this.employeeId)&&const DeepCollectionEquality().equals(other.agents, _this.agents)&&(identical(other.worktreeId, _this.worktreeId) || other.worktreeId == _this.worktreeId)&&(identical(other.worktreePath, _this.worktreePath) || other.worktreePath == _this.worktreePath)&&(identical(other.detectionContext, _this.detectionContext) || other.detectionContext == _this.detectionContext)&&(identical(other.leafMessageId, _this.leafMessageId) || other.leafMessageId == _this.leafMessageId)&&(identical(other.parentSessionId, _this.parentSessionId) || other.parentSessionId == _this.parentSessionId)&&(identical(other.parentKind, _this.parentKind) || other.parentKind == _this.parentKind)&&(identical(other.parentMessageId, _this.parentMessageId) || other.parentMessageId == _this.parentMessageId)&&(identical(other.messageCount, _this.messageCount) || other.messageCount == _this.messageCount));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Session;
  return Object.hashAll([runtimeType,_this.id,_this.title,_this.description,_this.conversationId,_this.createdAt,_this.lastActivity,const DeepCollectionEquality().hash(_this.attachedClients),_this.designation,_this.archived,_this.projectId,_this.projectPath,_this.origin,_this.employeeId,const DeepCollectionEquality().hash(_this.agents),_this.worktreeId,_this.worktreePath,_this.detectionContext,_this.leafMessageId,_this.parentSessionId,_this.parentKind,_this.parentMessageId,_this.messageCount]);
}

@override
String toString() {
  final _this = this as Session;
  return 'Session(id: ${_this.id}, title: ${_this.title}, description: ${_this.description}, conversationId: ${_this.conversationId}, createdAt: ${_this.createdAt}, lastActivity: ${_this.lastActivity}, attachedClients: ${_this.attachedClients}, designation: ${_this.designation}, archived: ${_this.archived}, projectId: ${_this.projectId}, projectPath: ${_this.projectPath}, origin: ${_this.origin}, employeeId: ${_this.employeeId}, agents: ${_this.agents}, worktreeId: ${_this.worktreeId}, worktreePath: ${_this.worktreePath}, detectionContext: ${_this.detectionContext}, leafMessageId: ${_this.leafMessageId}, parentSessionId: ${_this.parentSessionId}, parentKind: ${_this.parentKind}, parentMessageId: ${_this.parentMessageId}, messageCount: ${_this.messageCount})';
}


}

/// @nodoc
abstract mixin class $SessionCopyWith<$Res>  {
  factory $SessionCopyWith(Session value, $Res Function(Session) _then) = _$SessionCopyWithImpl;
@useResult
$Res call({
 String id,@JsonKey(name: 'name') String title, String? description,@JsonKey(name: 'conversation_id') String? conversationId,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'last_activity') DateTime? lastActivity,@JsonKey(name: 'attached_clients') List<String>? attachedClients,@JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation) SessionDesignation? designation,@JsonKey(name: 'archived') bool archived,@JsonKey(name: 'project_id') String? projectId,@JsonKey(name: 'project_path') String? projectPath,@JsonKey(name: 'origin') String origin,@JsonKey(name: 'employee_id') String employeeId,@JsonKey(name: 'agents') List<String> agents,@JsonKey(name: 'worktree_id') String? worktreeId,@JsonKey(name: 'worktree_path') String? worktreePath,@JsonKey(name: 'detection_context') DetectionContext? detectionContext,@JsonKey(name: 'leaf_message_id') int? leafMessageId,@JsonKey(name: 'parent_session_id') String parentSessionId,@JsonKey(name: 'parent_kind') String parentKind,@JsonKey(name: 'parent_message_id') int parentMessageId,@JsonKey(name: 'message_count') int? messageCount
});


$DetectionContextCopyWith<$Res>? get detectionContext;

}
/// @nodoc
class _$SessionCopyWithImpl<$Res>
    implements $SessionCopyWith<$Res> {
  _$SessionCopyWithImpl(this._self, this._then);

  final Session _self;
  final $Res Function(Session) _then;

/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? title = null,Object? description = freezed,Object? conversationId = freezed,Object? createdAt = null,Object? lastActivity = freezed,Object? attachedClients = freezed,Object? designation = freezed,Object? archived = null,Object? projectId = freezed,Object? projectPath = freezed,Object? origin = null,Object? employeeId = null,Object? agents = null,Object? worktreeId = freezed,Object? worktreePath = freezed,Object? detectionContext = freezed,Object? leafMessageId = freezed,Object? parentSessionId = null,Object? parentKind = null,Object? parentMessageId = null,Object? messageCount = freezed,}) {
  return _then(Session(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: freezed == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String?,conversationId: freezed == conversationId ? _self.conversationId : conversationId // ignore: cast_nullable_to_non_nullable
as String?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,lastActivity: freezed == lastActivity ? _self.lastActivity : lastActivity // ignore: cast_nullable_to_non_nullable
as DateTime?,attachedClients: freezed == attachedClients ? _self.attachedClients : attachedClients // ignore: cast_nullable_to_non_nullable
as List<String>?,designation: freezed == designation ? _self.designation : designation // ignore: cast_nullable_to_non_nullable
as SessionDesignation?,archived: null == archived ? _self.archived : archived // ignore: cast_nullable_to_non_nullable
as bool,projectId: freezed == projectId ? _self.projectId : projectId // ignore: cast_nullable_to_non_nullable
as String?,projectPath: freezed == projectPath ? _self.projectPath : projectPath // ignore: cast_nullable_to_non_nullable
as String?,origin: null == origin ? _self.origin : origin // ignore: cast_nullable_to_non_nullable
as String,employeeId: null == employeeId ? _self.employeeId : employeeId // ignore: cast_nullable_to_non_nullable
as String,agents: null == agents ? _self.agents : agents // ignore: cast_nullable_to_non_nullable
as List<String>,worktreeId: freezed == worktreeId ? _self.worktreeId : worktreeId // ignore: cast_nullable_to_non_nullable
as String?,worktreePath: freezed == worktreePath ? _self.worktreePath : worktreePath // ignore: cast_nullable_to_non_nullable
as String?,detectionContext: freezed == detectionContext ? _self.detectionContext : detectionContext // ignore: cast_nullable_to_non_nullable
as DetectionContext?,leafMessageId: freezed == leafMessageId ? _self.leafMessageId : leafMessageId // ignore: cast_nullable_to_non_nullable
as int?,parentSessionId: null == parentSessionId ? _self.parentSessionId : parentSessionId // ignore: cast_nullable_to_non_nullable
as String,parentKind: null == parentKind ? _self.parentKind : parentKind // ignore: cast_nullable_to_non_nullable
as String,parentMessageId: null == parentMessageId ? _self.parentMessageId : parentMessageId // ignore: cast_nullable_to_non_nullable
as int,messageCount: freezed == messageCount ? _self.messageCount : messageCount // ignore: cast_nullable_to_non_nullable
as int?,
  ));
}
/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@override
@pragma('vm:prefer-inline')
$DetectionContextCopyWith<$Res>? get detectionContext {
    if (_self.detectionContext == null) {
    return null;
  }

  return $DetectionContextCopyWith<$Res>(_self.detectionContext!, (value) {
    return _then(_self.copyWith(detectionContext: value));
  });
}
}


/// Adds pattern-matching-related methods to [Session].
extension SessionPatterns on Session {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Session value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Session() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Session value)  $default,){
final _that = this;
switch (_that) {
case _Session():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Session value)?  $default,){
final _that = this;
switch (_that) {
case _Session() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'name')  String title,  String? description, @JsonKey(name: 'conversation_id')  String? conversationId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'last_activity')  DateTime? lastActivity, @JsonKey(name: 'attached_clients')  List<String>? attachedClients, @JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation)  SessionDesignation? designation, @JsonKey(name: 'archived')  bool archived, @JsonKey(name: 'project_id')  String? projectId, @JsonKey(name: 'project_path')  String? projectPath, @JsonKey(name: 'origin')  String origin, @JsonKey(name: 'employee_id')  String employeeId, @JsonKey(name: 'agents')  List<String> agents, @JsonKey(name: 'worktree_id')  String? worktreeId, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'detection_context')  DetectionContext? detectionContext, @JsonKey(name: 'leaf_message_id')  int? leafMessageId, @JsonKey(name: 'parent_session_id')  String parentSessionId, @JsonKey(name: 'parent_kind')  String parentKind, @JsonKey(name: 'parent_message_id')  int parentMessageId, @JsonKey(name: 'message_count')  int? messageCount)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Session() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.conversationId,_that.createdAt,_that.lastActivity,_that.attachedClients,_that.designation,_that.archived,_that.projectId,_that.projectPath,_that.origin,_that.employeeId,_that.agents,_that.worktreeId,_that.worktreePath,_that.detectionContext,_that.leafMessageId,_that.parentSessionId,_that.parentKind,_that.parentMessageId,_that.messageCount);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'name')  String title,  String? description, @JsonKey(name: 'conversation_id')  String? conversationId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'last_activity')  DateTime? lastActivity, @JsonKey(name: 'attached_clients')  List<String>? attachedClients, @JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation)  SessionDesignation? designation, @JsonKey(name: 'archived')  bool archived, @JsonKey(name: 'project_id')  String? projectId, @JsonKey(name: 'project_path')  String? projectPath, @JsonKey(name: 'origin')  String origin, @JsonKey(name: 'employee_id')  String employeeId, @JsonKey(name: 'agents')  List<String> agents, @JsonKey(name: 'worktree_id')  String? worktreeId, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'detection_context')  DetectionContext? detectionContext, @JsonKey(name: 'leaf_message_id')  int? leafMessageId, @JsonKey(name: 'parent_session_id')  String parentSessionId, @JsonKey(name: 'parent_kind')  String parentKind, @JsonKey(name: 'parent_message_id')  int parentMessageId, @JsonKey(name: 'message_count')  int? messageCount)  $default,) {final _that = this;
switch (_that) {
case _Session():
return $default(_that.id,_that.title,_that.description,_that.conversationId,_that.createdAt,_that.lastActivity,_that.attachedClients,_that.designation,_that.archived,_that.projectId,_that.projectPath,_that.origin,_that.employeeId,_that.agents,_that.worktreeId,_that.worktreePath,_that.detectionContext,_that.leafMessageId,_that.parentSessionId,_that.parentKind,_that.parentMessageId,_that.messageCount);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id, @JsonKey(name: 'name')  String title,  String? description, @JsonKey(name: 'conversation_id')  String? conversationId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'last_activity')  DateTime? lastActivity, @JsonKey(name: 'attached_clients')  List<String>? attachedClients, @JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation)  SessionDesignation? designation, @JsonKey(name: 'archived')  bool archived, @JsonKey(name: 'project_id')  String? projectId, @JsonKey(name: 'project_path')  String? projectPath, @JsonKey(name: 'origin')  String origin, @JsonKey(name: 'employee_id')  String employeeId, @JsonKey(name: 'agents')  List<String> agents, @JsonKey(name: 'worktree_id')  String? worktreeId, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'detection_context')  DetectionContext? detectionContext, @JsonKey(name: 'leaf_message_id')  int? leafMessageId, @JsonKey(name: 'parent_session_id')  String parentSessionId, @JsonKey(name: 'parent_kind')  String parentKind, @JsonKey(name: 'parent_message_id')  int parentMessageId, @JsonKey(name: 'message_count')  int? messageCount)?  $default,) {final _that = this;
switch (_that) {
case _Session() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.conversationId,_that.createdAt,_that.lastActivity,_that.attachedClients,_that.designation,_that.archived,_that.projectId,_that.projectPath,_that.origin,_that.employeeId,_that.agents,_that.worktreeId,_that.worktreePath,_that.detectionContext,_that.leafMessageId,_that.parentSessionId,_that.parentKind,_that.parentMessageId,_that.messageCount);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Session extends Session {
  const _Session({required this.id, @JsonKey(name: 'name') required this.title, this.description, @JsonKey(name: 'conversation_id') this.conversationId, @JsonKey(name: 'created_at') required this.createdAt, @JsonKey(name: 'last_activity') this.lastActivity, @JsonKey(name: 'attached_clients')  List<String>? attachedClients, @JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation) this.designation, @JsonKey(name: 'archived') this.archived = false, @JsonKey(name: 'project_id') this.projectId, @JsonKey(name: 'project_path') this.projectPath, @JsonKey(name: 'origin') this.origin = '', @JsonKey(name: 'employee_id') this.employeeId = '', @JsonKey(name: 'agents')  List<String> agents = const <String>[], @JsonKey(name: 'worktree_id') this.worktreeId, @JsonKey(name: 'worktree_path') this.worktreePath, @JsonKey(name: 'detection_context') this.detectionContext, @JsonKey(name: 'leaf_message_id') this.leafMessageId, @JsonKey(name: 'parent_session_id') this.parentSessionId = '', @JsonKey(name: 'parent_kind') this.parentKind = '', @JsonKey(name: 'parent_message_id') this.parentMessageId = 0, @JsonKey(name: 'message_count') this.messageCount}): _attachedClients = attachedClients,_agents = agents,super._();
  factory _Session.fromJson(Map<String, dynamic> json) => _$SessionFromJson(json);

@override final  String id;
/// Backend field name is 'name'; stored as 'title' in the Dart model.
@override@JsonKey(name: 'name') final  String title;
@override final  String? description;
@override@JsonKey(name: 'conversation_id') final  String? conversationId;
@override@JsonKey(name: 'created_at') final  DateTime createdAt;
@override@JsonKey(name: 'last_activity') final  DateTime? lastActivity;
 final  List<String>? _attachedClients;
@override@JsonKey(name: 'attached_clients') List<String>? get attachedClients {
  final value = _attachedClients;
  if (value == null) return null;
  if (_attachedClients is EqualUnmodifiableListView) return _attachedClients;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}

@override@JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation) final  SessionDesignation? designation;
@override@JsonKey(name: 'archived') final  bool archived;
@override@JsonKey(name: 'project_id') final  String? projectId;
@override@JsonKey(name: 'project_path') final  String? projectPath;
/// Creation origin stamped by the daemon (session-origin-views C1):
/// 'tui' | 'cli' | 'gui' | 'voice' | 'employee' | 'agent' | 'mcp' |
/// 'telegram' | 'daemon'; '' = legacy/unknown. Old daemons omit the
/// key entirely — _normaliseSessionJson defaults it.
@override@JsonKey(name: 'origin') final  String origin;
/// Backend field 'employee_id' ('' when the session is not bound to
/// an employee). Drives the employee group-mode buckets (C4).
@override@JsonKey(name: 'employee_id') final  String employeeId;
/// DISTINCT non-empty session_messages.agent_id values (C3). Empty
/// when no agent authored messages yet. Drives the agent group-mode
/// buckets (C4) — a session repeats under every agent.
 final  List<String> _agents;
/// DISTINCT non-empty session_messages.agent_id values (C3). Empty
/// when no agent authored messages yet. Drives the agent group-mode
/// buckets (C4) — a session repeats under every agent.
@override@JsonKey(name: 'agents') List<String> get agents {
  if (_agents is EqualUnmodifiableListView) return _agents;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_agents);
}

@override@JsonKey(name: 'worktree_id') final  String? worktreeId;
@override@JsonKey(name: 'worktree_path') final  String? worktreePath;
@override@JsonKey(name: 'detection_context') final  DetectionContext? detectionContext;
/// Backend field: leaf_message_id (*int64, omitted when null).
/// Null means the session has no messages — i.e. it's empty.
@override@JsonKey(name: 'leaf_message_id') final  int? leafMessageId;
/// Lineage links (session-fidelity C-E1/C-E2): parent session id,
/// link kind (fork|delegate|continuation), and parent message id.
/// Absent on legacy daemons/root sessions -> defaults.
@override@JsonKey(name: 'parent_session_id') final  String parentSessionId;
@override@JsonKey(name: 'parent_kind') final  String parentKind;
@override@JsonKey(name: 'parent_message_id') final  int parentMessageId;
/// Backend field: total persisted message count (issue #283). The list
/// endpoint carries it on EVERY row from one store call, so the session
/// column renders `N msgs` without a per-row count request (the N+1 this
/// replaced).
///
/// NULLABLE ON PURPOSE: an older daemon omits the key entirely. Null then
/// means "unknown", and the row HIDES the count instead of falling back
/// to a per-session fetch. 0 is a real value and renders as `0 msgs`.
@override@JsonKey(name: 'message_count') final  int? messageCount;

/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SessionCopyWith<_Session> get copyWith => __$SessionCopyWithImpl<_Session>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SessionToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Session&&(identical(other.id, id) || other.id == id)&&(identical(other.title, title) || other.title == title)&&(identical(other.description, description) || other.description == description)&&(identical(other.conversationId, conversationId) || other.conversationId == conversationId)&&(identical(other.createdAt, createdAt) || other.createdAt == createdAt)&&(identical(other.lastActivity, lastActivity) || other.lastActivity == lastActivity)&&const DeepCollectionEquality().equals(other.attachedClients, _attachedClients)&&(identical(other.designation, designation) || other.designation == designation)&&(identical(other.archived, archived) || other.archived == archived)&&(identical(other.projectId, projectId) || other.projectId == projectId)&&(identical(other.projectPath, projectPath) || other.projectPath == projectPath)&&(identical(other.origin, origin) || other.origin == origin)&&(identical(other.employeeId, employeeId) || other.employeeId == employeeId)&&const DeepCollectionEquality().equals(other.agents, _agents)&&(identical(other.worktreeId, worktreeId) || other.worktreeId == worktreeId)&&(identical(other.worktreePath, worktreePath) || other.worktreePath == worktreePath)&&(identical(other.detectionContext, detectionContext) || other.detectionContext == detectionContext)&&(identical(other.leafMessageId, leafMessageId) || other.leafMessageId == leafMessageId)&&(identical(other.parentSessionId, parentSessionId) || other.parentSessionId == parentSessionId)&&(identical(other.parentKind, parentKind) || other.parentKind == parentKind)&&(identical(other.parentMessageId, parentMessageId) || other.parentMessageId == parentMessageId)&&(identical(other.messageCount, messageCount) || other.messageCount == messageCount));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hashAll([runtimeType,id,title,description,conversationId,createdAt,lastActivity,const DeepCollectionEquality().hash(_attachedClients),designation,archived,projectId,projectPath,origin,employeeId,const DeepCollectionEquality().hash(_agents),worktreeId,worktreePath,detectionContext,leafMessageId,parentSessionId,parentKind,parentMessageId,messageCount]);
}

@override
String toString() {
    return 'Session(id: $id, title: $title, description: $description, conversationId: $conversationId, createdAt: $createdAt, lastActivity: $lastActivity, attachedClients: $attachedClients, designation: $designation, archived: $archived, projectId: $projectId, projectPath: $projectPath, origin: $origin, employeeId: $employeeId, agents: $agents, worktreeId: $worktreeId, worktreePath: $worktreePath, detectionContext: $detectionContext, leafMessageId: $leafMessageId, parentSessionId: $parentSessionId, parentKind: $parentKind, parentMessageId: $parentMessageId, messageCount: $messageCount)';
}


}

/// @nodoc
abstract mixin class _$SessionCopyWith<$Res> implements $SessionCopyWith<$Res> {
  factory _$SessionCopyWith(_Session value, $Res Function(_Session) _then) = __$SessionCopyWithImpl;
@override @useResult
$Res call({
 String id,@JsonKey(name: 'name') String title, String? description,@JsonKey(name: 'conversation_id') String? conversationId,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'last_activity') DateTime? lastActivity,@JsonKey(name: 'attached_clients') List<String>? attachedClients,@JsonKey(name: 'designation', fromJson: _parseDesignation, toJson: _serializeDesignation) SessionDesignation? designation,@JsonKey(name: 'archived') bool archived,@JsonKey(name: 'project_id') String? projectId,@JsonKey(name: 'project_path') String? projectPath,@JsonKey(name: 'origin') String origin,@JsonKey(name: 'employee_id') String employeeId,@JsonKey(name: 'agents') List<String> agents,@JsonKey(name: 'worktree_id') String? worktreeId,@JsonKey(name: 'worktree_path') String? worktreePath,@JsonKey(name: 'detection_context') DetectionContext? detectionContext,@JsonKey(name: 'leaf_message_id') int? leafMessageId,@JsonKey(name: 'parent_session_id') String parentSessionId,@JsonKey(name: 'parent_kind') String parentKind,@JsonKey(name: 'parent_message_id') int parentMessageId,@JsonKey(name: 'message_count') int? messageCount
});


@override $DetectionContextCopyWith<$Res>? get detectionContext;

}
/// @nodoc
class __$SessionCopyWithImpl<$Res>
    implements _$SessionCopyWith<$Res> {
  __$SessionCopyWithImpl(this._self, this._then);

  final _Session _self;
  final $Res Function(_Session) _then;

/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? title = null,Object? description = freezed,Object? conversationId = freezed,Object? createdAt = null,Object? lastActivity = freezed,Object? attachedClients = freezed,Object? designation = freezed,Object? archived = null,Object? projectId = freezed,Object? projectPath = freezed,Object? origin = null,Object? employeeId = null,Object? agents = null,Object? worktreeId = freezed,Object? worktreePath = freezed,Object? detectionContext = freezed,Object? leafMessageId = freezed,Object? parentSessionId = null,Object? parentKind = null,Object? parentMessageId = null,Object? messageCount = freezed,}) {
  return _then(_Session(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: freezed == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String?,conversationId: freezed == conversationId ? _self.conversationId : conversationId // ignore: cast_nullable_to_non_nullable
as String?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,lastActivity: freezed == lastActivity ? _self.lastActivity : lastActivity // ignore: cast_nullable_to_non_nullable
as DateTime?,attachedClients: freezed == attachedClients ? _self._attachedClients : attachedClients // ignore: cast_nullable_to_non_nullable
as List<String>?,designation: freezed == designation ? _self.designation : designation // ignore: cast_nullable_to_non_nullable
as SessionDesignation?,archived: null == archived ? _self.archived : archived // ignore: cast_nullable_to_non_nullable
as bool,projectId: freezed == projectId ? _self.projectId : projectId // ignore: cast_nullable_to_non_nullable
as String?,projectPath: freezed == projectPath ? _self.projectPath : projectPath // ignore: cast_nullable_to_non_nullable
as String?,origin: null == origin ? _self.origin : origin // ignore: cast_nullable_to_non_nullable
as String,employeeId: null == employeeId ? _self.employeeId : employeeId // ignore: cast_nullable_to_non_nullable
as String,agents: null == agents ? _self._agents : agents // ignore: cast_nullable_to_non_nullable
as List<String>,worktreeId: freezed == worktreeId ? _self.worktreeId : worktreeId // ignore: cast_nullable_to_non_nullable
as String?,worktreePath: freezed == worktreePath ? _self.worktreePath : worktreePath // ignore: cast_nullable_to_non_nullable
as String?,detectionContext: freezed == detectionContext ? _self.detectionContext : detectionContext // ignore: cast_nullable_to_non_nullable
as DetectionContext?,leafMessageId: freezed == leafMessageId ? _self.leafMessageId : leafMessageId // ignore: cast_nullable_to_non_nullable
as int?,parentSessionId: null == parentSessionId ? _self.parentSessionId : parentSessionId // ignore: cast_nullable_to_non_nullable
as String,parentKind: null == parentKind ? _self.parentKind : parentKind // ignore: cast_nullable_to_non_nullable
as String,parentMessageId: null == parentMessageId ? _self.parentMessageId : parentMessageId // ignore: cast_nullable_to_non_nullable
as int,messageCount: freezed == messageCount ? _self.messageCount : messageCount // ignore: cast_nullable_to_non_nullable
as int?,
  ));
}

/// Create a copy of Session
/// with the given fields replaced by the non-null parameter values.
@override
@pragma('vm:prefer-inline')
$DetectionContextCopyWith<$Res>? get detectionContext {
    if (_self.detectionContext == null) {
    return null;
  }

  return $DetectionContextCopyWith<$Res>(_self.detectionContext!, (value) {
    return _then(_self.copyWith(detectionContext: value));
  });
}
}


/// @nodoc
mixin _$Task {

 String get id;/// Backend field name is 'name'; stored as 'title' in the Dart model.
@JsonKey(name: 'name') String get title; String get description;/// Backend field name is 'state'; stored as 'status' in the Dart model.
@JsonKey(name: 'state') String get status;@JsonKey(name: 'agent_id') String? get agentId;@JsonKey(name: 'session_id') String? get sessionId;@JsonKey(name: 'created_at') DateTime get createdAt;@JsonKey(name: 'updated_at') DateTime? get updatedAt;@JsonKey(name: 'completed_at') DateTime? get completedAt; Map<String, dynamic>? get metadata;@JsonKey(name: 'total_jobs') int? get totalJobs;@JsonKey(name: 'completed_jobs') int? get completedJobs;@JsonKey(name: 'failed_jobs') int? get failedJobs; List<TaskStep>? get steps;@JsonKey(name: 'project_dir') String? get projectDir;@JsonKey(name: 'goal_id') String? get goalId;@JsonKey(name: 'token_usage') int? get tokenUsage;@JsonKey(name: 'linked_sessions') List<String>? get linkedSessions;@JsonKey(name: 'plan_id') String? get planId;@JsonKey(name: 'plan_name') String? get planName;@JsonKey(name: 'started_at') DateTime? get startedAt;
/// Create a copy of Task
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$TaskCopyWith<Task> get copyWith => _$TaskCopyWithImpl<Task>(this as Task, _$identity);

  /// Serializes this Task to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Task;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Task&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.title, _this.title) || other.title == _this.title)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.status, _this.status) || other.status == _this.status)&&(identical(other.agentId, _this.agentId) || other.agentId == _this.agentId)&&(identical(other.sessionId, _this.sessionId) || other.sessionId == _this.sessionId)&&(identical(other.createdAt, _this.createdAt) || other.createdAt == _this.createdAt)&&(identical(other.updatedAt, _this.updatedAt) || other.updatedAt == _this.updatedAt)&&(identical(other.completedAt, _this.completedAt) || other.completedAt == _this.completedAt)&&const DeepCollectionEquality().equals(other.metadata, _this.metadata)&&(identical(other.totalJobs, _this.totalJobs) || other.totalJobs == _this.totalJobs)&&(identical(other.completedJobs, _this.completedJobs) || other.completedJobs == _this.completedJobs)&&(identical(other.failedJobs, _this.failedJobs) || other.failedJobs == _this.failedJobs)&&const DeepCollectionEquality().equals(other.steps, _this.steps)&&(identical(other.projectDir, _this.projectDir) || other.projectDir == _this.projectDir)&&(identical(other.goalId, _this.goalId) || other.goalId == _this.goalId)&&(identical(other.tokenUsage, _this.tokenUsage) || other.tokenUsage == _this.tokenUsage)&&const DeepCollectionEquality().equals(other.linkedSessions, _this.linkedSessions)&&(identical(other.planId, _this.planId) || other.planId == _this.planId)&&(identical(other.planName, _this.planName) || other.planName == _this.planName)&&(identical(other.startedAt, _this.startedAt) || other.startedAt == _this.startedAt));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Task;
  return Object.hashAll([runtimeType,_this.id,_this.title,_this.description,_this.status,_this.agentId,_this.sessionId,_this.createdAt,_this.updatedAt,_this.completedAt,const DeepCollectionEquality().hash(_this.metadata),_this.totalJobs,_this.completedJobs,_this.failedJobs,const DeepCollectionEquality().hash(_this.steps),_this.projectDir,_this.goalId,_this.tokenUsage,const DeepCollectionEquality().hash(_this.linkedSessions),_this.planId,_this.planName,_this.startedAt]);
}

@override
String toString() {
  final _this = this as Task;
  return 'Task(id: ${_this.id}, title: ${_this.title}, description: ${_this.description}, status: ${_this.status}, agentId: ${_this.agentId}, sessionId: ${_this.sessionId}, createdAt: ${_this.createdAt}, updatedAt: ${_this.updatedAt}, completedAt: ${_this.completedAt}, metadata: ${_this.metadata}, totalJobs: ${_this.totalJobs}, completedJobs: ${_this.completedJobs}, failedJobs: ${_this.failedJobs}, steps: ${_this.steps}, projectDir: ${_this.projectDir}, goalId: ${_this.goalId}, tokenUsage: ${_this.tokenUsage}, linkedSessions: ${_this.linkedSessions}, planId: ${_this.planId}, planName: ${_this.planName}, startedAt: ${_this.startedAt})';
}


}

/// @nodoc
abstract mixin class $TaskCopyWith<$Res>  {
  factory $TaskCopyWith(Task value, $Res Function(Task) _then) = _$TaskCopyWithImpl;
@useResult
$Res call({
 String id,@JsonKey(name: 'name') String title, String description,@JsonKey(name: 'state') String status,@JsonKey(name: 'agent_id') String? agentId,@JsonKey(name: 'session_id') String? sessionId,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'updated_at') DateTime? updatedAt,@JsonKey(name: 'completed_at') DateTime? completedAt, Map<String, dynamic>? metadata,@JsonKey(name: 'total_jobs') int? totalJobs,@JsonKey(name: 'completed_jobs') int? completedJobs,@JsonKey(name: 'failed_jobs') int? failedJobs, List<TaskStep>? steps,@JsonKey(name: 'project_dir') String? projectDir,@JsonKey(name: 'goal_id') String? goalId,@JsonKey(name: 'token_usage') int? tokenUsage,@JsonKey(name: 'linked_sessions') List<String>? linkedSessions,@JsonKey(name: 'plan_id') String? planId,@JsonKey(name: 'plan_name') String? planName,@JsonKey(name: 'started_at') DateTime? startedAt
});




}
/// @nodoc
class _$TaskCopyWithImpl<$Res>
    implements $TaskCopyWith<$Res> {
  _$TaskCopyWithImpl(this._self, this._then);

  final Task _self;
  final $Res Function(Task) _then;

/// Create a copy of Task
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? title = null,Object? description = null,Object? status = null,Object? agentId = freezed,Object? sessionId = freezed,Object? createdAt = null,Object? updatedAt = freezed,Object? completedAt = freezed,Object? metadata = freezed,Object? totalJobs = freezed,Object? completedJobs = freezed,Object? failedJobs = freezed,Object? steps = freezed,Object? projectDir = freezed,Object? goalId = freezed,Object? tokenUsage = freezed,Object? linkedSessions = freezed,Object? planId = freezed,Object? planName = freezed,Object? startedAt = freezed,}) {
  return _then(Task(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,agentId: freezed == agentId ? _self.agentId : agentId // ignore: cast_nullable_to_non_nullable
as String?,sessionId: freezed == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,updatedAt: freezed == updatedAt ? _self.updatedAt : updatedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,completedAt: freezed == completedAt ? _self.completedAt : completedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,metadata: freezed == metadata ? _self.metadata : metadata // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,totalJobs: freezed == totalJobs ? _self.totalJobs : totalJobs // ignore: cast_nullable_to_non_nullable
as int?,completedJobs: freezed == completedJobs ? _self.completedJobs : completedJobs // ignore: cast_nullable_to_non_nullable
as int?,failedJobs: freezed == failedJobs ? _self.failedJobs : failedJobs // ignore: cast_nullable_to_non_nullable
as int?,steps: freezed == steps ? _self.steps : steps // ignore: cast_nullable_to_non_nullable
as List<TaskStep>?,projectDir: freezed == projectDir ? _self.projectDir : projectDir // ignore: cast_nullable_to_non_nullable
as String?,goalId: freezed == goalId ? _self.goalId : goalId // ignore: cast_nullable_to_non_nullable
as String?,tokenUsage: freezed == tokenUsage ? _self.tokenUsage : tokenUsage // ignore: cast_nullable_to_non_nullable
as int?,linkedSessions: freezed == linkedSessions ? _self.linkedSessions : linkedSessions // ignore: cast_nullable_to_non_nullable
as List<String>?,planId: freezed == planId ? _self.planId : planId // ignore: cast_nullable_to_non_nullable
as String?,planName: freezed == planName ? _self.planName : planName // ignore: cast_nullable_to_non_nullable
as String?,startedAt: freezed == startedAt ? _self.startedAt : startedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,
  ));
}

}


/// Adds pattern-matching-related methods to [Task].
extension TaskPatterns on Task {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Task value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Task() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Task value)  $default,){
final _that = this;
switch (_that) {
case _Task():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Task value)?  $default,){
final _that = this;
switch (_that) {
case _Task() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'name')  String title,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime? updatedAt, @JsonKey(name: 'completed_at')  DateTime? completedAt,  Map<String, dynamic>? metadata, @JsonKey(name: 'total_jobs')  int? totalJobs, @JsonKey(name: 'completed_jobs')  int? completedJobs, @JsonKey(name: 'failed_jobs')  int? failedJobs,  List<TaskStep>? steps, @JsonKey(name: 'project_dir')  String? projectDir, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'token_usage')  int? tokenUsage, @JsonKey(name: 'linked_sessions')  List<String>? linkedSessions, @JsonKey(name: 'plan_id')  String? planId, @JsonKey(name: 'plan_name')  String? planName, @JsonKey(name: 'started_at')  DateTime? startedAt)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Task() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.status,_that.agentId,_that.sessionId,_that.createdAt,_that.updatedAt,_that.completedAt,_that.metadata,_that.totalJobs,_that.completedJobs,_that.failedJobs,_that.steps,_that.projectDir,_that.goalId,_that.tokenUsage,_that.linkedSessions,_that.planId,_that.planName,_that.startedAt);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'name')  String title,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime? updatedAt, @JsonKey(name: 'completed_at')  DateTime? completedAt,  Map<String, dynamic>? metadata, @JsonKey(name: 'total_jobs')  int? totalJobs, @JsonKey(name: 'completed_jobs')  int? completedJobs, @JsonKey(name: 'failed_jobs')  int? failedJobs,  List<TaskStep>? steps, @JsonKey(name: 'project_dir')  String? projectDir, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'token_usage')  int? tokenUsage, @JsonKey(name: 'linked_sessions')  List<String>? linkedSessions, @JsonKey(name: 'plan_id')  String? planId, @JsonKey(name: 'plan_name')  String? planName, @JsonKey(name: 'started_at')  DateTime? startedAt)  $default,) {final _that = this;
switch (_that) {
case _Task():
return $default(_that.id,_that.title,_that.description,_that.status,_that.agentId,_that.sessionId,_that.createdAt,_that.updatedAt,_that.completedAt,_that.metadata,_that.totalJobs,_that.completedJobs,_that.failedJobs,_that.steps,_that.projectDir,_that.goalId,_that.tokenUsage,_that.linkedSessions,_that.planId,_that.planName,_that.startedAt);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id, @JsonKey(name: 'name')  String title,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId, @JsonKey(name: 'session_id')  String? sessionId, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime? updatedAt, @JsonKey(name: 'completed_at')  DateTime? completedAt,  Map<String, dynamic>? metadata, @JsonKey(name: 'total_jobs')  int? totalJobs, @JsonKey(name: 'completed_jobs')  int? completedJobs, @JsonKey(name: 'failed_jobs')  int? failedJobs,  List<TaskStep>? steps, @JsonKey(name: 'project_dir')  String? projectDir, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'token_usage')  int? tokenUsage, @JsonKey(name: 'linked_sessions')  List<String>? linkedSessions, @JsonKey(name: 'plan_id')  String? planId, @JsonKey(name: 'plan_name')  String? planName, @JsonKey(name: 'started_at')  DateTime? startedAt)?  $default,) {final _that = this;
switch (_that) {
case _Task() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.status,_that.agentId,_that.sessionId,_that.createdAt,_that.updatedAt,_that.completedAt,_that.metadata,_that.totalJobs,_that.completedJobs,_that.failedJobs,_that.steps,_that.projectDir,_that.goalId,_that.tokenUsage,_that.linkedSessions,_that.planId,_that.planName,_that.startedAt);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Task extends Task {
  const _Task({required this.id, @JsonKey(name: 'name') required this.title, required this.description, @JsonKey(name: 'state') required this.status, @JsonKey(name: 'agent_id') this.agentId, @JsonKey(name: 'session_id') this.sessionId, @JsonKey(name: 'created_at') required this.createdAt, @JsonKey(name: 'updated_at') this.updatedAt, @JsonKey(name: 'completed_at') this.completedAt,  Map<String, dynamic>? metadata, @JsonKey(name: 'total_jobs') this.totalJobs, @JsonKey(name: 'completed_jobs') this.completedJobs, @JsonKey(name: 'failed_jobs') this.failedJobs,  List<TaskStep>? steps, @JsonKey(name: 'project_dir') this.projectDir, @JsonKey(name: 'goal_id') this.goalId, @JsonKey(name: 'token_usage') this.tokenUsage, @JsonKey(name: 'linked_sessions')  List<String>? linkedSessions, @JsonKey(name: 'plan_id') this.planId, @JsonKey(name: 'plan_name') this.planName, @JsonKey(name: 'started_at') this.startedAt}): _metadata = metadata,_steps = steps,_linkedSessions = linkedSessions,super._();
  factory _Task.fromJson(Map<String, dynamic> json) => _$TaskFromJson(json);

@override final  String id;
/// Backend field name is 'name'; stored as 'title' in the Dart model.
@override@JsonKey(name: 'name') final  String title;
@override final  String description;
/// Backend field name is 'state'; stored as 'status' in the Dart model.
@override@JsonKey(name: 'state') final  String status;
@override@JsonKey(name: 'agent_id') final  String? agentId;
@override@JsonKey(name: 'session_id') final  String? sessionId;
@override@JsonKey(name: 'created_at') final  DateTime createdAt;
@override@JsonKey(name: 'updated_at') final  DateTime? updatedAt;
@override@JsonKey(name: 'completed_at') final  DateTime? completedAt;
 final  Map<String, dynamic>? _metadata;
@override Map<String, dynamic>? get metadata {
  final value = _metadata;
  if (value == null) return null;
  if (_metadata is EqualUnmodifiableMapView) return _metadata;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableMapView(value);
}

@override@JsonKey(name: 'total_jobs') final  int? totalJobs;
@override@JsonKey(name: 'completed_jobs') final  int? completedJobs;
@override@JsonKey(name: 'failed_jobs') final  int? failedJobs;
 final  List<TaskStep>? _steps;
@override List<TaskStep>? get steps {
  final value = _steps;
  if (value == null) return null;
  if (_steps is EqualUnmodifiableListView) return _steps;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}

@override@JsonKey(name: 'project_dir') final  String? projectDir;
@override@JsonKey(name: 'goal_id') final  String? goalId;
@override@JsonKey(name: 'token_usage') final  int? tokenUsage;
 final  List<String>? _linkedSessions;
@override@JsonKey(name: 'linked_sessions') List<String>? get linkedSessions {
  final value = _linkedSessions;
  if (value == null) return null;
  if (_linkedSessions is EqualUnmodifiableListView) return _linkedSessions;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}

@override@JsonKey(name: 'plan_id') final  String? planId;
@override@JsonKey(name: 'plan_name') final  String? planName;
@override@JsonKey(name: 'started_at') final  DateTime? startedAt;

/// Create a copy of Task
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$TaskCopyWith<_Task> get copyWith => __$TaskCopyWithImpl<_Task>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$TaskToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Task&&(identical(other.id, id) || other.id == id)&&(identical(other.title, title) || other.title == title)&&(identical(other.description, description) || other.description == description)&&(identical(other.status, status) || other.status == status)&&(identical(other.agentId, agentId) || other.agentId == agentId)&&(identical(other.sessionId, sessionId) || other.sessionId == sessionId)&&(identical(other.createdAt, createdAt) || other.createdAt == createdAt)&&(identical(other.updatedAt, updatedAt) || other.updatedAt == updatedAt)&&(identical(other.completedAt, completedAt) || other.completedAt == completedAt)&&const DeepCollectionEquality().equals(other.metadata, _metadata)&&(identical(other.totalJobs, totalJobs) || other.totalJobs == totalJobs)&&(identical(other.completedJobs, completedJobs) || other.completedJobs == completedJobs)&&(identical(other.failedJobs, failedJobs) || other.failedJobs == failedJobs)&&const DeepCollectionEquality().equals(other.steps, _steps)&&(identical(other.projectDir, projectDir) || other.projectDir == projectDir)&&(identical(other.goalId, goalId) || other.goalId == goalId)&&(identical(other.tokenUsage, tokenUsage) || other.tokenUsage == tokenUsage)&&const DeepCollectionEquality().equals(other.linkedSessions, _linkedSessions)&&(identical(other.planId, planId) || other.planId == planId)&&(identical(other.planName, planName) || other.planName == planName)&&(identical(other.startedAt, startedAt) || other.startedAt == startedAt));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hashAll([runtimeType,id,title,description,status,agentId,sessionId,createdAt,updatedAt,completedAt,const DeepCollectionEquality().hash(_metadata),totalJobs,completedJobs,failedJobs,const DeepCollectionEquality().hash(_steps),projectDir,goalId,tokenUsage,const DeepCollectionEquality().hash(_linkedSessions),planId,planName,startedAt]);
}

@override
String toString() {
    return 'Task(id: $id, title: $title, description: $description, status: $status, agentId: $agentId, sessionId: $sessionId, createdAt: $createdAt, updatedAt: $updatedAt, completedAt: $completedAt, metadata: $metadata, totalJobs: $totalJobs, completedJobs: $completedJobs, failedJobs: $failedJobs, steps: $steps, projectDir: $projectDir, goalId: $goalId, tokenUsage: $tokenUsage, linkedSessions: $linkedSessions, planId: $planId, planName: $planName, startedAt: $startedAt)';
}


}

/// @nodoc
abstract mixin class _$TaskCopyWith<$Res> implements $TaskCopyWith<$Res> {
  factory _$TaskCopyWith(_Task value, $Res Function(_Task) _then) = __$TaskCopyWithImpl;
@override @useResult
$Res call({
 String id,@JsonKey(name: 'name') String title, String description,@JsonKey(name: 'state') String status,@JsonKey(name: 'agent_id') String? agentId,@JsonKey(name: 'session_id') String? sessionId,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'updated_at') DateTime? updatedAt,@JsonKey(name: 'completed_at') DateTime? completedAt, Map<String, dynamic>? metadata,@JsonKey(name: 'total_jobs') int? totalJobs,@JsonKey(name: 'completed_jobs') int? completedJobs,@JsonKey(name: 'failed_jobs') int? failedJobs, List<TaskStep>? steps,@JsonKey(name: 'project_dir') String? projectDir,@JsonKey(name: 'goal_id') String? goalId,@JsonKey(name: 'token_usage') int? tokenUsage,@JsonKey(name: 'linked_sessions') List<String>? linkedSessions,@JsonKey(name: 'plan_id') String? planId,@JsonKey(name: 'plan_name') String? planName,@JsonKey(name: 'started_at') DateTime? startedAt
});




}
/// @nodoc
class __$TaskCopyWithImpl<$Res>
    implements _$TaskCopyWith<$Res> {
  __$TaskCopyWithImpl(this._self, this._then);

  final _Task _self;
  final $Res Function(_Task) _then;

/// Create a copy of Task
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? title = null,Object? description = null,Object? status = null,Object? agentId = freezed,Object? sessionId = freezed,Object? createdAt = null,Object? updatedAt = freezed,Object? completedAt = freezed,Object? metadata = freezed,Object? totalJobs = freezed,Object? completedJobs = freezed,Object? failedJobs = freezed,Object? steps = freezed,Object? projectDir = freezed,Object? goalId = freezed,Object? tokenUsage = freezed,Object? linkedSessions = freezed,Object? planId = freezed,Object? planName = freezed,Object? startedAt = freezed,}) {
  return _then(_Task(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,agentId: freezed == agentId ? _self.agentId : agentId // ignore: cast_nullable_to_non_nullable
as String?,sessionId: freezed == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,updatedAt: freezed == updatedAt ? _self.updatedAt : updatedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,completedAt: freezed == completedAt ? _self.completedAt : completedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,metadata: freezed == metadata ? _self._metadata : metadata // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,totalJobs: freezed == totalJobs ? _self.totalJobs : totalJobs // ignore: cast_nullable_to_non_nullable
as int?,completedJobs: freezed == completedJobs ? _self.completedJobs : completedJobs // ignore: cast_nullable_to_non_nullable
as int?,failedJobs: freezed == failedJobs ? _self.failedJobs : failedJobs // ignore: cast_nullable_to_non_nullable
as int?,steps: freezed == steps ? _self._steps : steps // ignore: cast_nullable_to_non_nullable
as List<TaskStep>?,projectDir: freezed == projectDir ? _self.projectDir : projectDir // ignore: cast_nullable_to_non_nullable
as String?,goalId: freezed == goalId ? _self.goalId : goalId // ignore: cast_nullable_to_non_nullable
as String?,tokenUsage: freezed == tokenUsage ? _self.tokenUsage : tokenUsage // ignore: cast_nullable_to_non_nullable
as int?,linkedSessions: freezed == linkedSessions ? _self._linkedSessions : linkedSessions // ignore: cast_nullable_to_non_nullable
as List<String>?,planId: freezed == planId ? _self.planId : planId // ignore: cast_nullable_to_non_nullable
as String?,planName: freezed == planName ? _self.planName : planName // ignore: cast_nullable_to_non_nullable
as String?,startedAt: freezed == startedAt ? _self.startedAt : startedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,
  ));
}


}


/// @nodoc
mixin _$TaskStep {

 String get id;@JsonKey(name: 'task_id') String get taskId; String get description;@JsonKey(name: 'state') String get status;@JsonKey(name: 'result') String? get output;@JsonKey(name: 'created_at') DateTime? get createdAt;
/// Create a copy of TaskStep
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$TaskStepCopyWith<TaskStep> get copyWith => _$TaskStepCopyWithImpl<TaskStep>(this as TaskStep, _$identity);

  /// Serializes this TaskStep to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as TaskStep;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is TaskStep&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.taskId, _this.taskId) || other.taskId == _this.taskId)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.status, _this.status) || other.status == _this.status)&&(identical(other.output, _this.output) || other.output == _this.output)&&(identical(other.createdAt, _this.createdAt) || other.createdAt == _this.createdAt));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as TaskStep;
  return Object.hash(runtimeType,_this.id,_this.taskId,_this.description,_this.status,_this.output,_this.createdAt);
}

@override
String toString() {
  final _this = this as TaskStep;
  return 'TaskStep(id: ${_this.id}, taskId: ${_this.taskId}, description: ${_this.description}, status: ${_this.status}, output: ${_this.output}, createdAt: ${_this.createdAt})';
}


}

/// @nodoc
abstract mixin class $TaskStepCopyWith<$Res>  {
  factory $TaskStepCopyWith(TaskStep value, $Res Function(TaskStep) _then) = _$TaskStepCopyWithImpl;
@useResult
$Res call({
 String id,@JsonKey(name: 'task_id') String taskId, String description,@JsonKey(name: 'state') String status,@JsonKey(name: 'result') String? output,@JsonKey(name: 'created_at') DateTime? createdAt
});




}
/// @nodoc
class _$TaskStepCopyWithImpl<$Res>
    implements $TaskStepCopyWith<$Res> {
  _$TaskStepCopyWithImpl(this._self, this._then);

  final TaskStep _self;
  final $Res Function(TaskStep) _then;

/// Create a copy of TaskStep
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? taskId = null,Object? description = null,Object? status = null,Object? output = freezed,Object? createdAt = freezed,}) {
  return _then(TaskStep(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,taskId: null == taskId ? _self.taskId : taskId // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,output: freezed == output ? _self.output : output // ignore: cast_nullable_to_non_nullable
as String?,createdAt: freezed == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime?,
  ));
}

}


/// Adds pattern-matching-related methods to [TaskStep].
extension TaskStepPatterns on TaskStep {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _TaskStep value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _TaskStep() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _TaskStep value)  $default,){
final _that = this;
switch (_that) {
case _TaskStep():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _TaskStep value)?  $default,){
final _that = this;
switch (_that) {
case _TaskStep() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'task_id')  String taskId,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'result')  String? output, @JsonKey(name: 'created_at')  DateTime? createdAt)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _TaskStep() when $default != null:
return $default(_that.id,_that.taskId,_that.description,_that.status,_that.output,_that.createdAt);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'task_id')  String taskId,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'result')  String? output, @JsonKey(name: 'created_at')  DateTime? createdAt)  $default,) {final _that = this;
switch (_that) {
case _TaskStep():
return $default(_that.id,_that.taskId,_that.description,_that.status,_that.output,_that.createdAt);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id, @JsonKey(name: 'task_id')  String taskId,  String description, @JsonKey(name: 'state')  String status, @JsonKey(name: 'result')  String? output, @JsonKey(name: 'created_at')  DateTime? createdAt)?  $default,) {final _that = this;
switch (_that) {
case _TaskStep() when $default != null:
return $default(_that.id,_that.taskId,_that.description,_that.status,_that.output,_that.createdAt);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _TaskStep implements TaskStep {
  const _TaskStep({required this.id, @JsonKey(name: 'task_id') required this.taskId, required this.description, @JsonKey(name: 'state') required this.status, @JsonKey(name: 'result') this.output, @JsonKey(name: 'created_at') this.createdAt});
  factory _TaskStep.fromJson(Map<String, dynamic> json) => _$TaskStepFromJson(json);

@override final  String id;
@override@JsonKey(name: 'task_id') final  String taskId;
@override final  String description;
@override@JsonKey(name: 'state') final  String status;
@override@JsonKey(name: 'result') final  String? output;
@override@JsonKey(name: 'created_at') final  DateTime? createdAt;

/// Create a copy of TaskStep
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$TaskStepCopyWith<_TaskStep> get copyWith => __$TaskStepCopyWithImpl<_TaskStep>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$TaskStepToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _TaskStep&&(identical(other.id, id) || other.id == id)&&(identical(other.taskId, taskId) || other.taskId == taskId)&&(identical(other.description, description) || other.description == description)&&(identical(other.status, status) || other.status == status)&&(identical(other.output, output) || other.output == output)&&(identical(other.createdAt, createdAt) || other.createdAt == createdAt));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,id,taskId,description,status,output,createdAt);
}

@override
String toString() {
    return 'TaskStep(id: $id, taskId: $taskId, description: $description, status: $status, output: $output, createdAt: $createdAt)';
}


}

/// @nodoc
abstract mixin class _$TaskStepCopyWith<$Res> implements $TaskStepCopyWith<$Res> {
  factory _$TaskStepCopyWith(_TaskStep value, $Res Function(_TaskStep) _then) = __$TaskStepCopyWithImpl;
@override @useResult
$Res call({
 String id,@JsonKey(name: 'task_id') String taskId, String description,@JsonKey(name: 'state') String status,@JsonKey(name: 'result') String? output,@JsonKey(name: 'created_at') DateTime? createdAt
});




}
/// @nodoc
class __$TaskStepCopyWithImpl<$Res>
    implements _$TaskStepCopyWith<$Res> {
  __$TaskStepCopyWithImpl(this._self, this._then);

  final _TaskStep _self;
  final $Res Function(_TaskStep) _then;

/// Create a copy of TaskStep
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? taskId = null,Object? description = null,Object? status = null,Object? output = freezed,Object? createdAt = freezed,}) {
  return _then(_TaskStep(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,taskId: null == taskId ? _self.taskId : taskId // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,output: freezed == output ? _self.output : output // ignore: cast_nullable_to_non_nullable
as String?,createdAt: freezed == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime?,
  ));
}


}


/// @nodoc
mixin _$VoiceLeg {

 String get leg;@JsonKey(name: 'tts_voice') String get ttsVoice; bool? get haru;
/// Create a copy of VoiceLeg
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$VoiceLegCopyWith<VoiceLeg> get copyWith => _$VoiceLegCopyWithImpl<VoiceLeg>(this as VoiceLeg, _$identity);

  /// Serializes this VoiceLeg to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as VoiceLeg;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is VoiceLeg&&(identical(other.leg, _this.leg) || other.leg == _this.leg)&&(identical(other.ttsVoice, _this.ttsVoice) || other.ttsVoice == _this.ttsVoice)&&(identical(other.haru, _this.haru) || other.haru == _this.haru));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as VoiceLeg;
  return Object.hash(runtimeType,_this.leg,_this.ttsVoice,_this.haru);
}

@override
String toString() {
  final _this = this as VoiceLeg;
  return 'VoiceLeg(leg: ${_this.leg}, ttsVoice: ${_this.ttsVoice}, haru: ${_this.haru})';
}


}

/// @nodoc
abstract mixin class $VoiceLegCopyWith<$Res>  {
  factory $VoiceLegCopyWith(VoiceLeg value, $Res Function(VoiceLeg) _then) = _$VoiceLegCopyWithImpl;
@useResult
$Res call({
 String leg,@JsonKey(name: 'tts_voice') String ttsVoice, bool? haru
});




}
/// @nodoc
class _$VoiceLegCopyWithImpl<$Res>
    implements $VoiceLegCopyWith<$Res> {
  _$VoiceLegCopyWithImpl(this._self, this._then);

  final VoiceLeg _self;
  final $Res Function(VoiceLeg) _then;

/// Create a copy of VoiceLeg
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? leg = null,Object? ttsVoice = null,Object? haru = freezed,}) {
  return _then(VoiceLeg(
leg: null == leg ? _self.leg : leg // ignore: cast_nullable_to_non_nullable
as String,ttsVoice: null == ttsVoice ? _self.ttsVoice : ttsVoice // ignore: cast_nullable_to_non_nullable
as String,haru: freezed == haru ? _self.haru : haru // ignore: cast_nullable_to_non_nullable
as bool?,
  ));
}

}


/// Adds pattern-matching-related methods to [VoiceLeg].
extension VoiceLegPatterns on VoiceLeg {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _VoiceLeg value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _VoiceLeg() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _VoiceLeg value)  $default,){
final _that = this;
switch (_that) {
case _VoiceLeg():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _VoiceLeg value)?  $default,){
final _that = this;
switch (_that) {
case _VoiceLeg() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String leg, @JsonKey(name: 'tts_voice')  String ttsVoice,  bool? haru)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _VoiceLeg() when $default != null:
return $default(_that.leg,_that.ttsVoice,_that.haru);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String leg, @JsonKey(name: 'tts_voice')  String ttsVoice,  bool? haru)  $default,) {final _that = this;
switch (_that) {
case _VoiceLeg():
return $default(_that.leg,_that.ttsVoice,_that.haru);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String leg, @JsonKey(name: 'tts_voice')  String ttsVoice,  bool? haru)?  $default,) {final _that = this;
switch (_that) {
case _VoiceLeg() when $default != null:
return $default(_that.leg,_that.ttsVoice,_that.haru);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _VoiceLeg implements VoiceLeg {
  const _VoiceLeg({this.leg = '', @JsonKey(name: 'tts_voice') this.ttsVoice = '', this.haru});
  factory _VoiceLeg.fromJson(Map<String, dynamic> json) => _$VoiceLegFromJson(json);

@override@JsonKey() final  String leg;
@override@JsonKey(name: 'tts_voice') final  String ttsVoice;
@override final  bool? haru;

/// Create a copy of VoiceLeg
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$VoiceLegCopyWith<_VoiceLeg> get copyWith => __$VoiceLegCopyWithImpl<_VoiceLeg>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$VoiceLegToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _VoiceLeg&&(identical(other.leg, leg) || other.leg == leg)&&(identical(other.ttsVoice, ttsVoice) || other.ttsVoice == ttsVoice)&&(identical(other.haru, haru) || other.haru == haru));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,leg,ttsVoice,haru);
}

@override
String toString() {
    return 'VoiceLeg(leg: $leg, ttsVoice: $ttsVoice, haru: $haru)';
}


}

/// @nodoc
abstract mixin class _$VoiceLegCopyWith<$Res> implements $VoiceLegCopyWith<$Res> {
  factory _$VoiceLegCopyWith(_VoiceLeg value, $Res Function(_VoiceLeg) _then) = __$VoiceLegCopyWithImpl;
@override @useResult
$Res call({
 String leg,@JsonKey(name: 'tts_voice') String ttsVoice, bool? haru
});




}
/// @nodoc
class __$VoiceLegCopyWithImpl<$Res>
    implements _$VoiceLegCopyWith<$Res> {
  __$VoiceLegCopyWithImpl(this._self, this._then);

  final _VoiceLeg _self;
  final $Res Function(_VoiceLeg) _then;

/// Create a copy of VoiceLeg
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? leg = null,Object? ttsVoice = null,Object? haru = freezed,}) {
  return _then(_VoiceLeg(
leg: null == leg ? _self.leg : leg // ignore: cast_nullable_to_non_nullable
as String,ttsVoice: null == ttsVoice ? _self.ttsVoice : ttsVoice // ignore: cast_nullable_to_non_nullable
as String,haru: freezed == haru ? _self.haru : haru // ignore: cast_nullable_to_non_nullable
as bool?,
  ));
}


}


/// @nodoc
mixin _$Agent {

 String get id; String get name; String get description; bool get enabled; String? get prompt; Map<String, dynamic>? get frontmatter; String get type; String get status; String get role;@JsonKey(name: 'active_count') int get activeCount;@JsonKey(name: 'daily_cost_cents') int get dailyCostCents;@JsonKey(name: 'executor_agent') String get executorAgent;@JsonKey(name: 'drift_score') double get driftScore;@JsonKey(name: 'findings_count') int get findingsCount;@JsonKey(name: 'last_invocation') DateTime? get lastInvocation;@JsonKey(name: 'voice_legs') List<VoiceLeg> get voiceLegs;
/// Create a copy of Agent
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$AgentCopyWith<Agent> get copyWith => _$AgentCopyWithImpl<Agent>(this as Agent, _$identity);

  /// Serializes this Agent to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Agent;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Agent&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.enabled, _this.enabled) || other.enabled == _this.enabled)&&(identical(other.prompt, _this.prompt) || other.prompt == _this.prompt)&&const DeepCollectionEquality().equals(other.frontmatter, _this.frontmatter)&&(identical(other.type, _this.type) || other.type == _this.type)&&(identical(other.status, _this.status) || other.status == _this.status)&&(identical(other.role, _this.role) || other.role == _this.role)&&(identical(other.activeCount, _this.activeCount) || other.activeCount == _this.activeCount)&&(identical(other.dailyCostCents, _this.dailyCostCents) || other.dailyCostCents == _this.dailyCostCents)&&(identical(other.executorAgent, _this.executorAgent) || other.executorAgent == _this.executorAgent)&&(identical(other.driftScore, _this.driftScore) || other.driftScore == _this.driftScore)&&(identical(other.findingsCount, _this.findingsCount) || other.findingsCount == _this.findingsCount)&&(identical(other.lastInvocation, _this.lastInvocation) || other.lastInvocation == _this.lastInvocation)&&const DeepCollectionEquality().equals(other.voiceLegs, _this.voiceLegs));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Agent;
  return Object.hash(runtimeType,_this.id,_this.name,_this.description,_this.enabled,_this.prompt,const DeepCollectionEquality().hash(_this.frontmatter),_this.type,_this.status,_this.role,_this.activeCount,_this.dailyCostCents,_this.executorAgent,_this.driftScore,_this.findingsCount,_this.lastInvocation,const DeepCollectionEquality().hash(_this.voiceLegs));
}

@override
String toString() {
  final _this = this as Agent;
  return 'Agent(id: ${_this.id}, name: ${_this.name}, description: ${_this.description}, enabled: ${_this.enabled}, prompt: ${_this.prompt}, frontmatter: ${_this.frontmatter}, type: ${_this.type}, status: ${_this.status}, role: ${_this.role}, activeCount: ${_this.activeCount}, dailyCostCents: ${_this.dailyCostCents}, executorAgent: ${_this.executorAgent}, driftScore: ${_this.driftScore}, findingsCount: ${_this.findingsCount}, lastInvocation: ${_this.lastInvocation}, voiceLegs: ${_this.voiceLegs})';
}


}

/// @nodoc
abstract mixin class $AgentCopyWith<$Res>  {
  factory $AgentCopyWith(Agent value, $Res Function(Agent) _then) = _$AgentCopyWithImpl;
@useResult
$Res call({
 String id, String name, String description, bool enabled, String? prompt, Map<String, dynamic>? frontmatter, String type, String status, String role,@JsonKey(name: 'active_count') int activeCount,@JsonKey(name: 'daily_cost_cents') int dailyCostCents,@JsonKey(name: 'executor_agent') String executorAgent,@JsonKey(name: 'drift_score') double driftScore,@JsonKey(name: 'findings_count') int findingsCount,@JsonKey(name: 'last_invocation') DateTime? lastInvocation,@JsonKey(name: 'voice_legs') List<VoiceLeg> voiceLegs
});




}
/// @nodoc
class _$AgentCopyWithImpl<$Res>
    implements $AgentCopyWith<$Res> {
  _$AgentCopyWithImpl(this._self, this._then);

  final Agent _self;
  final $Res Function(Agent) _then;

/// Create a copy of Agent
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? name = null,Object? description = null,Object? enabled = null,Object? prompt = freezed,Object? frontmatter = freezed,Object? type = null,Object? status = null,Object? role = null,Object? activeCount = null,Object? dailyCostCents = null,Object? executorAgent = null,Object? driftScore = null,Object? findingsCount = null,Object? lastInvocation = freezed,Object? voiceLegs = null,}) {
  return _then(Agent(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,enabled: null == enabled ? _self.enabled : enabled // ignore: cast_nullable_to_non_nullable
as bool,prompt: freezed == prompt ? _self.prompt : prompt // ignore: cast_nullable_to_non_nullable
as String?,frontmatter: freezed == frontmatter ? _self.frontmatter : frontmatter // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,role: null == role ? _self.role : role // ignore: cast_nullable_to_non_nullable
as String,activeCount: null == activeCount ? _self.activeCount : activeCount // ignore: cast_nullable_to_non_nullable
as int,dailyCostCents: null == dailyCostCents ? _self.dailyCostCents : dailyCostCents // ignore: cast_nullable_to_non_nullable
as int,executorAgent: null == executorAgent ? _self.executorAgent : executorAgent // ignore: cast_nullable_to_non_nullable
as String,driftScore: null == driftScore ? _self.driftScore : driftScore // ignore: cast_nullable_to_non_nullable
as double,findingsCount: null == findingsCount ? _self.findingsCount : findingsCount // ignore: cast_nullable_to_non_nullable
as int,lastInvocation: freezed == lastInvocation ? _self.lastInvocation : lastInvocation // ignore: cast_nullable_to_non_nullable
as DateTime?,voiceLegs: null == voiceLegs ? _self.voiceLegs : voiceLegs // ignore: cast_nullable_to_non_nullable
as List<VoiceLeg>,
  ));
}

}


/// Adds pattern-matching-related methods to [Agent].
extension AgentPatterns on Agent {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Agent value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Agent() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Agent value)  $default,){
final _that = this;
switch (_that) {
case _Agent():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Agent value)?  $default,){
final _that = this;
switch (_that) {
case _Agent() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id,  String name,  String description,  bool enabled,  String? prompt,  Map<String, dynamic>? frontmatter,  String type,  String status,  String role, @JsonKey(name: 'active_count')  int activeCount, @JsonKey(name: 'daily_cost_cents')  int dailyCostCents, @JsonKey(name: 'executor_agent')  String executorAgent, @JsonKey(name: 'drift_score')  double driftScore, @JsonKey(name: 'findings_count')  int findingsCount, @JsonKey(name: 'last_invocation')  DateTime? lastInvocation, @JsonKey(name: 'voice_legs')  List<VoiceLeg> voiceLegs)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Agent() when $default != null:
return $default(_that.id,_that.name,_that.description,_that.enabled,_that.prompt,_that.frontmatter,_that.type,_that.status,_that.role,_that.activeCount,_that.dailyCostCents,_that.executorAgent,_that.driftScore,_that.findingsCount,_that.lastInvocation,_that.voiceLegs);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id,  String name,  String description,  bool enabled,  String? prompt,  Map<String, dynamic>? frontmatter,  String type,  String status,  String role, @JsonKey(name: 'active_count')  int activeCount, @JsonKey(name: 'daily_cost_cents')  int dailyCostCents, @JsonKey(name: 'executor_agent')  String executorAgent, @JsonKey(name: 'drift_score')  double driftScore, @JsonKey(name: 'findings_count')  int findingsCount, @JsonKey(name: 'last_invocation')  DateTime? lastInvocation, @JsonKey(name: 'voice_legs')  List<VoiceLeg> voiceLegs)  $default,) {final _that = this;
switch (_that) {
case _Agent():
return $default(_that.id,_that.name,_that.description,_that.enabled,_that.prompt,_that.frontmatter,_that.type,_that.status,_that.role,_that.activeCount,_that.dailyCostCents,_that.executorAgent,_that.driftScore,_that.findingsCount,_that.lastInvocation,_that.voiceLegs);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id,  String name,  String description,  bool enabled,  String? prompt,  Map<String, dynamic>? frontmatter,  String type,  String status,  String role, @JsonKey(name: 'active_count')  int activeCount, @JsonKey(name: 'daily_cost_cents')  int dailyCostCents, @JsonKey(name: 'executor_agent')  String executorAgent, @JsonKey(name: 'drift_score')  double driftScore, @JsonKey(name: 'findings_count')  int findingsCount, @JsonKey(name: 'last_invocation')  DateTime? lastInvocation, @JsonKey(name: 'voice_legs')  List<VoiceLeg> voiceLegs)?  $default,) {final _that = this;
switch (_that) {
case _Agent() when $default != null:
return $default(_that.id,_that.name,_that.description,_that.enabled,_that.prompt,_that.frontmatter,_that.type,_that.status,_that.role,_that.activeCount,_that.dailyCostCents,_that.executorAgent,_that.driftScore,_that.findingsCount,_that.lastInvocation,_that.voiceLegs);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Agent implements Agent {
  const _Agent({required this.id, required this.name, this.description = '', this.enabled = true, this.prompt,  Map<String, dynamic>? frontmatter, this.type = '', this.status = '', this.role = '', @JsonKey(name: 'active_count') this.activeCount = 0, @JsonKey(name: 'daily_cost_cents') this.dailyCostCents = 0, @JsonKey(name: 'executor_agent') this.executorAgent = '', @JsonKey(name: 'drift_score') this.driftScore = 0.0, @JsonKey(name: 'findings_count') this.findingsCount = 0, @JsonKey(name: 'last_invocation') this.lastInvocation, @JsonKey(name: 'voice_legs')  List<VoiceLeg> voiceLegs = const []}): _frontmatter = frontmatter,_voiceLegs = voiceLegs;
  factory _Agent.fromJson(Map<String, dynamic> json) => _$AgentFromJson(json);

@override final  String id;
@override final  String name;
@override@JsonKey() final  String description;
@override@JsonKey() final  bool enabled;
@override final  String? prompt;
 final  Map<String, dynamic>? _frontmatter;
@override Map<String, dynamic>? get frontmatter {
  final value = _frontmatter;
  if (value == null) return null;
  if (_frontmatter is EqualUnmodifiableMapView) return _frontmatter;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableMapView(value);
}

@override@JsonKey() final  String type;
@override@JsonKey() final  String status;
@override@JsonKey() final  String role;
@override@JsonKey(name: 'active_count') final  int activeCount;
@override@JsonKey(name: 'daily_cost_cents') final  int dailyCostCents;
@override@JsonKey(name: 'executor_agent') final  String executorAgent;
@override@JsonKey(name: 'drift_score') final  double driftScore;
@override@JsonKey(name: 'findings_count') final  int findingsCount;
@override@JsonKey(name: 'last_invocation') final  DateTime? lastInvocation;
 final  List<VoiceLeg> _voiceLegs;
@override@JsonKey(name: 'voice_legs') List<VoiceLeg> get voiceLegs {
  if (_voiceLegs is EqualUnmodifiableListView) return _voiceLegs;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_voiceLegs);
}


/// Create a copy of Agent
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$AgentCopyWith<_Agent> get copyWith => __$AgentCopyWithImpl<_Agent>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$AgentToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Agent&&(identical(other.id, id) || other.id == id)&&(identical(other.name, name) || other.name == name)&&(identical(other.description, description) || other.description == description)&&(identical(other.enabled, enabled) || other.enabled == enabled)&&(identical(other.prompt, prompt) || other.prompt == prompt)&&const DeepCollectionEquality().equals(other.frontmatter, _frontmatter)&&(identical(other.type, type) || other.type == type)&&(identical(other.status, status) || other.status == status)&&(identical(other.role, role) || other.role == role)&&(identical(other.activeCount, activeCount) || other.activeCount == activeCount)&&(identical(other.dailyCostCents, dailyCostCents) || other.dailyCostCents == dailyCostCents)&&(identical(other.executorAgent, executorAgent) || other.executorAgent == executorAgent)&&(identical(other.driftScore, driftScore) || other.driftScore == driftScore)&&(identical(other.findingsCount, findingsCount) || other.findingsCount == findingsCount)&&(identical(other.lastInvocation, lastInvocation) || other.lastInvocation == lastInvocation)&&const DeepCollectionEquality().equals(other.voiceLegs, _voiceLegs));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,id,name,description,enabled,prompt,const DeepCollectionEquality().hash(_frontmatter),type,status,role,activeCount,dailyCostCents,executorAgent,driftScore,findingsCount,lastInvocation,const DeepCollectionEquality().hash(_voiceLegs));
}

@override
String toString() {
    return 'Agent(id: $id, name: $name, description: $description, enabled: $enabled, prompt: $prompt, frontmatter: $frontmatter, type: $type, status: $status, role: $role, activeCount: $activeCount, dailyCostCents: $dailyCostCents, executorAgent: $executorAgent, driftScore: $driftScore, findingsCount: $findingsCount, lastInvocation: $lastInvocation, voiceLegs: $voiceLegs)';
}


}

/// @nodoc
abstract mixin class _$AgentCopyWith<$Res> implements $AgentCopyWith<$Res> {
  factory _$AgentCopyWith(_Agent value, $Res Function(_Agent) _then) = __$AgentCopyWithImpl;
@override @useResult
$Res call({
 String id, String name, String description, bool enabled, String? prompt, Map<String, dynamic>? frontmatter, String type, String status, String role,@JsonKey(name: 'active_count') int activeCount,@JsonKey(name: 'daily_cost_cents') int dailyCostCents,@JsonKey(name: 'executor_agent') String executorAgent,@JsonKey(name: 'drift_score') double driftScore,@JsonKey(name: 'findings_count') int findingsCount,@JsonKey(name: 'last_invocation') DateTime? lastInvocation,@JsonKey(name: 'voice_legs') List<VoiceLeg> voiceLegs
});




}
/// @nodoc
class __$AgentCopyWithImpl<$Res>
    implements _$AgentCopyWith<$Res> {
  __$AgentCopyWithImpl(this._self, this._then);

  final _Agent _self;
  final $Res Function(_Agent) _then;

/// Create a copy of Agent
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? name = null,Object? description = null,Object? enabled = null,Object? prompt = freezed,Object? frontmatter = freezed,Object? type = null,Object? status = null,Object? role = null,Object? activeCount = null,Object? dailyCostCents = null,Object? executorAgent = null,Object? driftScore = null,Object? findingsCount = null,Object? lastInvocation = freezed,Object? voiceLegs = null,}) {
  return _then(_Agent(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,enabled: null == enabled ? _self.enabled : enabled // ignore: cast_nullable_to_non_nullable
as bool,prompt: freezed == prompt ? _self.prompt : prompt // ignore: cast_nullable_to_non_nullable
as String?,frontmatter: freezed == frontmatter ? _self._frontmatter : frontmatter // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,role: null == role ? _self.role : role // ignore: cast_nullable_to_non_nullable
as String,activeCount: null == activeCount ? _self.activeCount : activeCount // ignore: cast_nullable_to_non_nullable
as int,dailyCostCents: null == dailyCostCents ? _self.dailyCostCents : dailyCostCents // ignore: cast_nullable_to_non_nullable
as int,executorAgent: null == executorAgent ? _self.executorAgent : executorAgent // ignore: cast_nullable_to_non_nullable
as String,driftScore: null == driftScore ? _self.driftScore : driftScore // ignore: cast_nullable_to_non_nullable
as double,findingsCount: null == findingsCount ? _self.findingsCount : findingsCount // ignore: cast_nullable_to_non_nullable
as int,lastInvocation: freezed == lastInvocation ? _self.lastInvocation : lastInvocation // ignore: cast_nullable_to_non_nullable
as DateTime?,voiceLegs: null == voiceLegs ? _self._voiceLegs : voiceLegs // ignore: cast_nullable_to_non_nullable
as List<VoiceLeg>,
  ));
}


}


/// @nodoc
mixin _$Job {

 String get id; String get type;/// Backend field name is 'state'; stored as 'status' in the Dart model.
@JsonKey(name: 'state') String get status;@JsonKey(name: 'agent_id') String? get agentId; Map<String, dynamic>? get payload;@JsonKey(name: 'created_at') DateTime get createdAt;@JsonKey(name: 'completed_at') DateTime? get completedAt;@JsonKey(name: 'retry_count') int get retryCount; String? get error;
/// Create a copy of Job
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$JobCopyWith<Job> get copyWith => _$JobCopyWithImpl<Job>(this as Job, _$identity);

  /// Serializes this Job to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Job;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Job&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.type, _this.type) || other.type == _this.type)&&(identical(other.status, _this.status) || other.status == _this.status)&&(identical(other.agentId, _this.agentId) || other.agentId == _this.agentId)&&const DeepCollectionEquality().equals(other.payload, _this.payload)&&(identical(other.createdAt, _this.createdAt) || other.createdAt == _this.createdAt)&&(identical(other.completedAt, _this.completedAt) || other.completedAt == _this.completedAt)&&(identical(other.retryCount, _this.retryCount) || other.retryCount == _this.retryCount)&&(identical(other.error, _this.error) || other.error == _this.error));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Job;
  return Object.hash(runtimeType,_this.id,_this.type,_this.status,_this.agentId,const DeepCollectionEquality().hash(_this.payload),_this.createdAt,_this.completedAt,_this.retryCount,_this.error);
}

@override
String toString() {
  final _this = this as Job;
  return 'Job(id: ${_this.id}, type: ${_this.type}, status: ${_this.status}, agentId: ${_this.agentId}, payload: ${_this.payload}, createdAt: ${_this.createdAt}, completedAt: ${_this.completedAt}, retryCount: ${_this.retryCount}, error: ${_this.error})';
}


}

/// @nodoc
abstract mixin class $JobCopyWith<$Res>  {
  factory $JobCopyWith(Job value, $Res Function(Job) _then) = _$JobCopyWithImpl;
@useResult
$Res call({
 String id, String type,@JsonKey(name: 'state') String status,@JsonKey(name: 'agent_id') String? agentId, Map<String, dynamic>? payload,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'completed_at') DateTime? completedAt,@JsonKey(name: 'retry_count') int retryCount, String? error
});




}
/// @nodoc
class _$JobCopyWithImpl<$Res>
    implements $JobCopyWith<$Res> {
  _$JobCopyWithImpl(this._self, this._then);

  final Job _self;
  final $Res Function(Job) _then;

/// Create a copy of Job
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? type = null,Object? status = null,Object? agentId = freezed,Object? payload = freezed,Object? createdAt = null,Object? completedAt = freezed,Object? retryCount = null,Object? error = freezed,}) {
  return _then(Job(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,agentId: freezed == agentId ? _self.agentId : agentId // ignore: cast_nullable_to_non_nullable
as String?,payload: freezed == payload ? _self.payload : payload // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,completedAt: freezed == completedAt ? _self.completedAt : completedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,retryCount: null == retryCount ? _self.retryCount : retryCount // ignore: cast_nullable_to_non_nullable
as int,error: freezed == error ? _self.error : error // ignore: cast_nullable_to_non_nullable
as String?,
  ));
}

}


/// Adds pattern-matching-related methods to [Job].
extension JobPatterns on Job {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Job value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Job() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Job value)  $default,){
final _that = this;
switch (_that) {
case _Job():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Job value)?  $default,){
final _that = this;
switch (_that) {
case _Job() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id,  String type, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId,  Map<String, dynamic>? payload, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'completed_at')  DateTime? completedAt, @JsonKey(name: 'retry_count')  int retryCount,  String? error)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Job() when $default != null:
return $default(_that.id,_that.type,_that.status,_that.agentId,_that.payload,_that.createdAt,_that.completedAt,_that.retryCount,_that.error);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id,  String type, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId,  Map<String, dynamic>? payload, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'completed_at')  DateTime? completedAt, @JsonKey(name: 'retry_count')  int retryCount,  String? error)  $default,) {final _that = this;
switch (_that) {
case _Job():
return $default(_that.id,_that.type,_that.status,_that.agentId,_that.payload,_that.createdAt,_that.completedAt,_that.retryCount,_that.error);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id,  String type, @JsonKey(name: 'state')  String status, @JsonKey(name: 'agent_id')  String? agentId,  Map<String, dynamic>? payload, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'completed_at')  DateTime? completedAt, @JsonKey(name: 'retry_count')  int retryCount,  String? error)?  $default,) {final _that = this;
switch (_that) {
case _Job() when $default != null:
return $default(_that.id,_that.type,_that.status,_that.agentId,_that.payload,_that.createdAt,_that.completedAt,_that.retryCount,_that.error);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Job implements Job {
  const _Job({required this.id, required this.type, @JsonKey(name: 'state') required this.status, @JsonKey(name: 'agent_id') this.agentId,  Map<String, dynamic>? payload, @JsonKey(name: 'created_at') required this.createdAt, @JsonKey(name: 'completed_at') this.completedAt, @JsonKey(name: 'retry_count') this.retryCount = 0, this.error}): _payload = payload;
  factory _Job.fromJson(Map<String, dynamic> json) => _$JobFromJson(json);

@override final  String id;
@override final  String type;
/// Backend field name is 'state'; stored as 'status' in the Dart model.
@override@JsonKey(name: 'state') final  String status;
@override@JsonKey(name: 'agent_id') final  String? agentId;
 final  Map<String, dynamic>? _payload;
@override Map<String, dynamic>? get payload {
  final value = _payload;
  if (value == null) return null;
  if (_payload is EqualUnmodifiableMapView) return _payload;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableMapView(value);
}

@override@JsonKey(name: 'created_at') final  DateTime createdAt;
@override@JsonKey(name: 'completed_at') final  DateTime? completedAt;
@override@JsonKey(name: 'retry_count') final  int retryCount;
@override final  String? error;

/// Create a copy of Job
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$JobCopyWith<_Job> get copyWith => __$JobCopyWithImpl<_Job>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$JobToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Job&&(identical(other.id, id) || other.id == id)&&(identical(other.type, type) || other.type == type)&&(identical(other.status, status) || other.status == status)&&(identical(other.agentId, agentId) || other.agentId == agentId)&&const DeepCollectionEquality().equals(other.payload, _payload)&&(identical(other.createdAt, createdAt) || other.createdAt == createdAt)&&(identical(other.completedAt, completedAt) || other.completedAt == completedAt)&&(identical(other.retryCount, retryCount) || other.retryCount == retryCount)&&(identical(other.error, error) || other.error == error));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,id,type,status,agentId,const DeepCollectionEquality().hash(_payload),createdAt,completedAt,retryCount,error);
}

@override
String toString() {
    return 'Job(id: $id, type: $type, status: $status, agentId: $agentId, payload: $payload, createdAt: $createdAt, completedAt: $completedAt, retryCount: $retryCount, error: $error)';
}


}

/// @nodoc
abstract mixin class _$JobCopyWith<$Res> implements $JobCopyWith<$Res> {
  factory _$JobCopyWith(_Job value, $Res Function(_Job) _then) = __$JobCopyWithImpl;
@override @useResult
$Res call({
 String id, String type,@JsonKey(name: 'state') String status,@JsonKey(name: 'agent_id') String? agentId, Map<String, dynamic>? payload,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'completed_at') DateTime? completedAt,@JsonKey(name: 'retry_count') int retryCount, String? error
});




}
/// @nodoc
class __$JobCopyWithImpl<$Res>
    implements _$JobCopyWith<$Res> {
  __$JobCopyWithImpl(this._self, this._then);

  final _Job _self;
  final $Res Function(_Job) _then;

/// Create a copy of Job
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? type = null,Object? status = null,Object? agentId = freezed,Object? payload = freezed,Object? createdAt = null,Object? completedAt = freezed,Object? retryCount = null,Object? error = freezed,}) {
  return _then(_Job(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,status: null == status ? _self.status : status // ignore: cast_nullable_to_non_nullable
as String,agentId: freezed == agentId ? _self.agentId : agentId // ignore: cast_nullable_to_non_nullable
as String?,payload: freezed == payload ? _self._payload : payload // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,completedAt: freezed == completedAt ? _self.completedAt : completedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,retryCount: null == retryCount ? _self.retryCount : retryCount // ignore: cast_nullable_to_non_nullable
as int,error: freezed == error ? _self.error : error // ignore: cast_nullable_to_non_nullable
as String?,
  ));
}


}


/// @nodoc
mixin _$Skill {

 String get slug; String get name; String get description; String get category; List<String> get capabilities; List<String> get tags; bool get enabled;
/// Create a copy of Skill
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SkillCopyWith<Skill> get copyWith => _$SkillCopyWithImpl<Skill>(this as Skill, _$identity);

  /// Serializes this Skill to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Skill;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Skill&&(identical(other.slug, _this.slug) || other.slug == _this.slug)&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.category, _this.category) || other.category == _this.category)&&const DeepCollectionEquality().equals(other.capabilities, _this.capabilities)&&const DeepCollectionEquality().equals(other.tags, _this.tags)&&(identical(other.enabled, _this.enabled) || other.enabled == _this.enabled));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Skill;
  return Object.hash(runtimeType,_this.slug,_this.name,_this.description,_this.category,const DeepCollectionEquality().hash(_this.capabilities),const DeepCollectionEquality().hash(_this.tags),_this.enabled);
}

@override
String toString() {
  final _this = this as Skill;
  return 'Skill(slug: ${_this.slug}, name: ${_this.name}, description: ${_this.description}, category: ${_this.category}, capabilities: ${_this.capabilities}, tags: ${_this.tags}, enabled: ${_this.enabled})';
}


}

/// @nodoc
abstract mixin class $SkillCopyWith<$Res>  {
  factory $SkillCopyWith(Skill value, $Res Function(Skill) _then) = _$SkillCopyWithImpl;
@useResult
$Res call({
 String slug, String name, String description, String category, List<String> capabilities, List<String> tags, bool enabled
});




}
/// @nodoc
class _$SkillCopyWithImpl<$Res>
    implements $SkillCopyWith<$Res> {
  _$SkillCopyWithImpl(this._self, this._then);

  final Skill _self;
  final $Res Function(Skill) _then;

/// Create a copy of Skill
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? slug = null,Object? name = null,Object? description = null,Object? category = null,Object? capabilities = null,Object? tags = null,Object? enabled = null,}) {
  return _then(Skill(
slug: null == slug ? _self.slug : slug // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,category: null == category ? _self.category : category // ignore: cast_nullable_to_non_nullable
as String,capabilities: null == capabilities ? _self.capabilities : capabilities // ignore: cast_nullable_to_non_nullable
as List<String>,tags: null == tags ? _self.tags : tags // ignore: cast_nullable_to_non_nullable
as List<String>,enabled: null == enabled ? _self.enabled : enabled // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}

}


/// Adds pattern-matching-related methods to [Skill].
extension SkillPatterns on Skill {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Skill value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Skill() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Skill value)  $default,){
final _that = this;
switch (_that) {
case _Skill():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Skill value)?  $default,){
final _that = this;
switch (_that) {
case _Skill() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String slug,  String name,  String description,  String category,  List<String> capabilities,  List<String> tags,  bool enabled)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Skill() when $default != null:
return $default(_that.slug,_that.name,_that.description,_that.category,_that.capabilities,_that.tags,_that.enabled);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String slug,  String name,  String description,  String category,  List<String> capabilities,  List<String> tags,  bool enabled)  $default,) {final _that = this;
switch (_that) {
case _Skill():
return $default(_that.slug,_that.name,_that.description,_that.category,_that.capabilities,_that.tags,_that.enabled);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String slug,  String name,  String description,  String category,  List<String> capabilities,  List<String> tags,  bool enabled)?  $default,) {final _that = this;
switch (_that) {
case _Skill() when $default != null:
return $default(_that.slug,_that.name,_that.description,_that.category,_that.capabilities,_that.tags,_that.enabled);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Skill implements Skill {
  const _Skill({required this.slug, required this.name, required this.description, this.category = '',  List<String> capabilities = const [],  List<String> tags = const [], this.enabled = true}): _capabilities = capabilities,_tags = tags;
  factory _Skill.fromJson(Map<String, dynamic> json) => _$SkillFromJson(json);

@override final  String slug;
@override final  String name;
@override final  String description;
@override@JsonKey() final  String category;
 final  List<String> _capabilities;
@override@JsonKey() List<String> get capabilities {
  if (_capabilities is EqualUnmodifiableListView) return _capabilities;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_capabilities);
}

 final  List<String> _tags;
@override@JsonKey() List<String> get tags {
  if (_tags is EqualUnmodifiableListView) return _tags;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_tags);
}

@override@JsonKey() final  bool enabled;

/// Create a copy of Skill
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SkillCopyWith<_Skill> get copyWith => __$SkillCopyWithImpl<_Skill>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SkillToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Skill&&(identical(other.slug, slug) || other.slug == slug)&&(identical(other.name, name) || other.name == name)&&(identical(other.description, description) || other.description == description)&&(identical(other.category, category) || other.category == category)&&const DeepCollectionEquality().equals(other.capabilities, _capabilities)&&const DeepCollectionEquality().equals(other.tags, _tags)&&(identical(other.enabled, enabled) || other.enabled == enabled));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,slug,name,description,category,const DeepCollectionEquality().hash(_capabilities),const DeepCollectionEquality().hash(_tags),enabled);
}

@override
String toString() {
    return 'Skill(slug: $slug, name: $name, description: $description, category: $category, capabilities: $capabilities, tags: $tags, enabled: $enabled)';
}


}

/// @nodoc
abstract mixin class _$SkillCopyWith<$Res> implements $SkillCopyWith<$Res> {
  factory _$SkillCopyWith(_Skill value, $Res Function(_Skill) _then) = __$SkillCopyWithImpl;
@override @useResult
$Res call({
 String slug, String name, String description, String category, List<String> capabilities, List<String> tags, bool enabled
});




}
/// @nodoc
class __$SkillCopyWithImpl<$Res>
    implements _$SkillCopyWith<$Res> {
  __$SkillCopyWithImpl(this._self, this._then);

  final _Skill _self;
  final $Res Function(_Skill) _then;

/// Create a copy of Skill
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? slug = null,Object? name = null,Object? description = null,Object? category = null,Object? capabilities = null,Object? tags = null,Object? enabled = null,}) {
  return _then(_Skill(
slug: null == slug ? _self.slug : slug // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,category: null == category ? _self.category : category // ignore: cast_nullable_to_non_nullable
as String,capabilities: null == capabilities ? _self._capabilities : capabilities // ignore: cast_nullable_to_non_nullable
as List<String>,tags: null == tags ? _self._tags : tags // ignore: cast_nullable_to_non_nullable
as List<String>,enabled: null == enabled ? _self.enabled : enabled // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}


}


/// @nodoc
mixin _$MetricsSnapshot {

 DateTime get timestamp;@JsonKey(name: 'active_agents') int get activeAgents;@JsonKey(name: 'requests_per_sec') double get requestsPerSec;@JsonKey(name: 'token_usage_rate') double get tokenUsageRate;@JsonKey(name: 'queue_depth') int get queueDepth;@JsonKey(name: 'total_sessions') int get totalSessions;@JsonKey(name: 'total_jobs') int get totalJobs;@JsonKey(name: 'running_jobs') int get runningJobs;@JsonKey(name: 'pending_jobs') int get pendingJobs; String get version; Map<String, dynamic>? get metadata;
/// Create a copy of MetricsSnapshot
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$MetricsSnapshotCopyWith<MetricsSnapshot> get copyWith => _$MetricsSnapshotCopyWithImpl<MetricsSnapshot>(this as MetricsSnapshot, _$identity);

  /// Serializes this MetricsSnapshot to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as MetricsSnapshot;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is MetricsSnapshot&&(identical(other.timestamp, _this.timestamp) || other.timestamp == _this.timestamp)&&(identical(other.activeAgents, _this.activeAgents) || other.activeAgents == _this.activeAgents)&&(identical(other.requestsPerSec, _this.requestsPerSec) || other.requestsPerSec == _this.requestsPerSec)&&(identical(other.tokenUsageRate, _this.tokenUsageRate) || other.tokenUsageRate == _this.tokenUsageRate)&&(identical(other.queueDepth, _this.queueDepth) || other.queueDepth == _this.queueDepth)&&(identical(other.totalSessions, _this.totalSessions) || other.totalSessions == _this.totalSessions)&&(identical(other.totalJobs, _this.totalJobs) || other.totalJobs == _this.totalJobs)&&(identical(other.runningJobs, _this.runningJobs) || other.runningJobs == _this.runningJobs)&&(identical(other.pendingJobs, _this.pendingJobs) || other.pendingJobs == _this.pendingJobs)&&(identical(other.version, _this.version) || other.version == _this.version)&&const DeepCollectionEquality().equals(other.metadata, _this.metadata));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as MetricsSnapshot;
  return Object.hash(runtimeType,_this.timestamp,_this.activeAgents,_this.requestsPerSec,_this.tokenUsageRate,_this.queueDepth,_this.totalSessions,_this.totalJobs,_this.runningJobs,_this.pendingJobs,_this.version,const DeepCollectionEquality().hash(_this.metadata));
}

@override
String toString() {
  final _this = this as MetricsSnapshot;
  return 'MetricsSnapshot(timestamp: ${_this.timestamp}, activeAgents: ${_this.activeAgents}, requestsPerSec: ${_this.requestsPerSec}, tokenUsageRate: ${_this.tokenUsageRate}, queueDepth: ${_this.queueDepth}, totalSessions: ${_this.totalSessions}, totalJobs: ${_this.totalJobs}, runningJobs: ${_this.runningJobs}, pendingJobs: ${_this.pendingJobs}, version: ${_this.version}, metadata: ${_this.metadata})';
}


}

/// @nodoc
abstract mixin class $MetricsSnapshotCopyWith<$Res>  {
  factory $MetricsSnapshotCopyWith(MetricsSnapshot value, $Res Function(MetricsSnapshot) _then) = _$MetricsSnapshotCopyWithImpl;
@useResult
$Res call({
 DateTime timestamp,@JsonKey(name: 'active_agents') int activeAgents,@JsonKey(name: 'requests_per_sec') double requestsPerSec,@JsonKey(name: 'token_usage_rate') double tokenUsageRate,@JsonKey(name: 'queue_depth') int queueDepth,@JsonKey(name: 'total_sessions') int totalSessions,@JsonKey(name: 'total_jobs') int totalJobs,@JsonKey(name: 'running_jobs') int runningJobs,@JsonKey(name: 'pending_jobs') int pendingJobs, String version, Map<String, dynamic>? metadata
});




}
/// @nodoc
class _$MetricsSnapshotCopyWithImpl<$Res>
    implements $MetricsSnapshotCopyWith<$Res> {
  _$MetricsSnapshotCopyWithImpl(this._self, this._then);

  final MetricsSnapshot _self;
  final $Res Function(MetricsSnapshot) _then;

/// Create a copy of MetricsSnapshot
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? timestamp = null,Object? activeAgents = null,Object? requestsPerSec = null,Object? tokenUsageRate = null,Object? queueDepth = null,Object? totalSessions = null,Object? totalJobs = null,Object? runningJobs = null,Object? pendingJobs = null,Object? version = null,Object? metadata = freezed,}) {
  return _then(MetricsSnapshot(
timestamp: null == timestamp ? _self.timestamp : timestamp // ignore: cast_nullable_to_non_nullable
as DateTime,activeAgents: null == activeAgents ? _self.activeAgents : activeAgents // ignore: cast_nullable_to_non_nullable
as int,requestsPerSec: null == requestsPerSec ? _self.requestsPerSec : requestsPerSec // ignore: cast_nullable_to_non_nullable
as double,tokenUsageRate: null == tokenUsageRate ? _self.tokenUsageRate : tokenUsageRate // ignore: cast_nullable_to_non_nullable
as double,queueDepth: null == queueDepth ? _self.queueDepth : queueDepth // ignore: cast_nullable_to_non_nullable
as int,totalSessions: null == totalSessions ? _self.totalSessions : totalSessions // ignore: cast_nullable_to_non_nullable
as int,totalJobs: null == totalJobs ? _self.totalJobs : totalJobs // ignore: cast_nullable_to_non_nullable
as int,runningJobs: null == runningJobs ? _self.runningJobs : runningJobs // ignore: cast_nullable_to_non_nullable
as int,pendingJobs: null == pendingJobs ? _self.pendingJobs : pendingJobs // ignore: cast_nullable_to_non_nullable
as int,version: null == version ? _self.version : version // ignore: cast_nullable_to_non_nullable
as String,metadata: freezed == metadata ? _self.metadata : metadata // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,
  ));
}

}


/// Adds pattern-matching-related methods to [MetricsSnapshot].
extension MetricsSnapshotPatterns on MetricsSnapshot {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _MetricsSnapshot value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _MetricsSnapshot() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _MetricsSnapshot value)  $default,){
final _that = this;
switch (_that) {
case _MetricsSnapshot():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _MetricsSnapshot value)?  $default,){
final _that = this;
switch (_that) {
case _MetricsSnapshot() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( DateTime timestamp, @JsonKey(name: 'active_agents')  int activeAgents, @JsonKey(name: 'requests_per_sec')  double requestsPerSec, @JsonKey(name: 'token_usage_rate')  double tokenUsageRate, @JsonKey(name: 'queue_depth')  int queueDepth, @JsonKey(name: 'total_sessions')  int totalSessions, @JsonKey(name: 'total_jobs')  int totalJobs, @JsonKey(name: 'running_jobs')  int runningJobs, @JsonKey(name: 'pending_jobs')  int pendingJobs,  String version,  Map<String, dynamic>? metadata)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _MetricsSnapshot() when $default != null:
return $default(_that.timestamp,_that.activeAgents,_that.requestsPerSec,_that.tokenUsageRate,_that.queueDepth,_that.totalSessions,_that.totalJobs,_that.runningJobs,_that.pendingJobs,_that.version,_that.metadata);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( DateTime timestamp, @JsonKey(name: 'active_agents')  int activeAgents, @JsonKey(name: 'requests_per_sec')  double requestsPerSec, @JsonKey(name: 'token_usage_rate')  double tokenUsageRate, @JsonKey(name: 'queue_depth')  int queueDepth, @JsonKey(name: 'total_sessions')  int totalSessions, @JsonKey(name: 'total_jobs')  int totalJobs, @JsonKey(name: 'running_jobs')  int runningJobs, @JsonKey(name: 'pending_jobs')  int pendingJobs,  String version,  Map<String, dynamic>? metadata)  $default,) {final _that = this;
switch (_that) {
case _MetricsSnapshot():
return $default(_that.timestamp,_that.activeAgents,_that.requestsPerSec,_that.tokenUsageRate,_that.queueDepth,_that.totalSessions,_that.totalJobs,_that.runningJobs,_that.pendingJobs,_that.version,_that.metadata);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( DateTime timestamp, @JsonKey(name: 'active_agents')  int activeAgents, @JsonKey(name: 'requests_per_sec')  double requestsPerSec, @JsonKey(name: 'token_usage_rate')  double tokenUsageRate, @JsonKey(name: 'queue_depth')  int queueDepth, @JsonKey(name: 'total_sessions')  int totalSessions, @JsonKey(name: 'total_jobs')  int totalJobs, @JsonKey(name: 'running_jobs')  int runningJobs, @JsonKey(name: 'pending_jobs')  int pendingJobs,  String version,  Map<String, dynamic>? metadata)?  $default,) {final _that = this;
switch (_that) {
case _MetricsSnapshot() when $default != null:
return $default(_that.timestamp,_that.activeAgents,_that.requestsPerSec,_that.tokenUsageRate,_that.queueDepth,_that.totalSessions,_that.totalJobs,_that.runningJobs,_that.pendingJobs,_that.version,_that.metadata);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _MetricsSnapshot implements MetricsSnapshot {
  const _MetricsSnapshot({required this.timestamp, @JsonKey(name: 'active_agents') this.activeAgents = 0, @JsonKey(name: 'requests_per_sec') this.requestsPerSec = 0.0, @JsonKey(name: 'token_usage_rate') this.tokenUsageRate = 0.0, @JsonKey(name: 'queue_depth') this.queueDepth = 0, @JsonKey(name: 'total_sessions') this.totalSessions = 0, @JsonKey(name: 'total_jobs') this.totalJobs = 0, @JsonKey(name: 'running_jobs') this.runningJobs = 0, @JsonKey(name: 'pending_jobs') this.pendingJobs = 0, this.version = '',  Map<String, dynamic>? metadata}): _metadata = metadata;
  factory _MetricsSnapshot.fromJson(Map<String, dynamic> json) => _$MetricsSnapshotFromJson(json);

@override final  DateTime timestamp;
@override@JsonKey(name: 'active_agents') final  int activeAgents;
@override@JsonKey(name: 'requests_per_sec') final  double requestsPerSec;
@override@JsonKey(name: 'token_usage_rate') final  double tokenUsageRate;
@override@JsonKey(name: 'queue_depth') final  int queueDepth;
@override@JsonKey(name: 'total_sessions') final  int totalSessions;
@override@JsonKey(name: 'total_jobs') final  int totalJobs;
@override@JsonKey(name: 'running_jobs') final  int runningJobs;
@override@JsonKey(name: 'pending_jobs') final  int pendingJobs;
@override@JsonKey() final  String version;
 final  Map<String, dynamic>? _metadata;
@override Map<String, dynamic>? get metadata {
  final value = _metadata;
  if (value == null) return null;
  if (_metadata is EqualUnmodifiableMapView) return _metadata;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableMapView(value);
}


/// Create a copy of MetricsSnapshot
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$MetricsSnapshotCopyWith<_MetricsSnapshot> get copyWith => __$MetricsSnapshotCopyWithImpl<_MetricsSnapshot>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$MetricsSnapshotToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _MetricsSnapshot&&(identical(other.timestamp, timestamp) || other.timestamp == timestamp)&&(identical(other.activeAgents, activeAgents) || other.activeAgents == activeAgents)&&(identical(other.requestsPerSec, requestsPerSec) || other.requestsPerSec == requestsPerSec)&&(identical(other.tokenUsageRate, tokenUsageRate) || other.tokenUsageRate == tokenUsageRate)&&(identical(other.queueDepth, queueDepth) || other.queueDepth == queueDepth)&&(identical(other.totalSessions, totalSessions) || other.totalSessions == totalSessions)&&(identical(other.totalJobs, totalJobs) || other.totalJobs == totalJobs)&&(identical(other.runningJobs, runningJobs) || other.runningJobs == runningJobs)&&(identical(other.pendingJobs, pendingJobs) || other.pendingJobs == pendingJobs)&&(identical(other.version, version) || other.version == version)&&const DeepCollectionEquality().equals(other.metadata, _metadata));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,timestamp,activeAgents,requestsPerSec,tokenUsageRate,queueDepth,totalSessions,totalJobs,runningJobs,pendingJobs,version,const DeepCollectionEquality().hash(_metadata));
}

@override
String toString() {
    return 'MetricsSnapshot(timestamp: $timestamp, activeAgents: $activeAgents, requestsPerSec: $requestsPerSec, tokenUsageRate: $tokenUsageRate, queueDepth: $queueDepth, totalSessions: $totalSessions, totalJobs: $totalJobs, runningJobs: $runningJobs, pendingJobs: $pendingJobs, version: $version, metadata: $metadata)';
}


}

/// @nodoc
abstract mixin class _$MetricsSnapshotCopyWith<$Res> implements $MetricsSnapshotCopyWith<$Res> {
  factory _$MetricsSnapshotCopyWith(_MetricsSnapshot value, $Res Function(_MetricsSnapshot) _then) = __$MetricsSnapshotCopyWithImpl;
@override @useResult
$Res call({
 DateTime timestamp,@JsonKey(name: 'active_agents') int activeAgents,@JsonKey(name: 'requests_per_sec') double requestsPerSec,@JsonKey(name: 'token_usage_rate') double tokenUsageRate,@JsonKey(name: 'queue_depth') int queueDepth,@JsonKey(name: 'total_sessions') int totalSessions,@JsonKey(name: 'total_jobs') int totalJobs,@JsonKey(name: 'running_jobs') int runningJobs,@JsonKey(name: 'pending_jobs') int pendingJobs, String version, Map<String, dynamic>? metadata
});




}
/// @nodoc
class __$MetricsSnapshotCopyWithImpl<$Res>
    implements _$MetricsSnapshotCopyWith<$Res> {
  __$MetricsSnapshotCopyWithImpl(this._self, this._then);

  final _MetricsSnapshot _self;
  final $Res Function(_MetricsSnapshot) _then;

/// Create a copy of MetricsSnapshot
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? timestamp = null,Object? activeAgents = null,Object? requestsPerSec = null,Object? tokenUsageRate = null,Object? queueDepth = null,Object? totalSessions = null,Object? totalJobs = null,Object? runningJobs = null,Object? pendingJobs = null,Object? version = null,Object? metadata = freezed,}) {
  return _then(_MetricsSnapshot(
timestamp: null == timestamp ? _self.timestamp : timestamp // ignore: cast_nullable_to_non_nullable
as DateTime,activeAgents: null == activeAgents ? _self.activeAgents : activeAgents // ignore: cast_nullable_to_non_nullable
as int,requestsPerSec: null == requestsPerSec ? _self.requestsPerSec : requestsPerSec // ignore: cast_nullable_to_non_nullable
as double,tokenUsageRate: null == tokenUsageRate ? _self.tokenUsageRate : tokenUsageRate // ignore: cast_nullable_to_non_nullable
as double,queueDepth: null == queueDepth ? _self.queueDepth : queueDepth // ignore: cast_nullable_to_non_nullable
as int,totalSessions: null == totalSessions ? _self.totalSessions : totalSessions // ignore: cast_nullable_to_non_nullable
as int,totalJobs: null == totalJobs ? _self.totalJobs : totalJobs // ignore: cast_nullable_to_non_nullable
as int,runningJobs: null == runningJobs ? _self.runningJobs : runningJobs // ignore: cast_nullable_to_non_nullable
as int,pendingJobs: null == pendingJobs ? _self.pendingJobs : pendingJobs // ignore: cast_nullable_to_non_nullable
as int,version: null == version ? _self.version : version // ignore: cast_nullable_to_non_nullable
as String,metadata: freezed == metadata ? _self._metadata : metadata // ignore: cast_nullable_to_non_nullable
as Map<String, dynamic>?,
  ));
}


}


/// @nodoc
mixin _$Plan {

 String get id; String get title; String get description;@JsonKey(name: 'file_path') String get filePath;@JsonKey(name: 'project_id') String? get projectID; String get state;@JsonKey(name: 'created_at') DateTime get createdAt;@JsonKey(name: 'updated_at') DateTime get updatedAt;@JsonKey(name: 'approved_at') DateTime? get approvedAt;@JsonKey(name: 'confirmed_at') DateTime? get confirmedAt;@JsonKey(name: 'approved_by') String? get approvedBy;@JsonKey(name: 'confirmed_by') String? get confirmedBy;@JsonKey(name: 'task_id') String? get taskID;@JsonKey(name: 'source_session') String? get sourceSession;@JsonKey(name: 'goal_id') String? get goalId;@JsonKey(name: 'revision_count') int get revisionCount;@JsonKey(name: 'worktree_path') String? get worktreePath;@JsonKey(name: 'worktree_branch') String? get worktreeBranch; List<PlanPhase> get phases;
/// Create a copy of Plan
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$PlanCopyWith<Plan> get copyWith => _$PlanCopyWithImpl<Plan>(this as Plan, _$identity);

  /// Serializes this Plan to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as Plan;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is Plan&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.title, _this.title) || other.title == _this.title)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.filePath, _this.filePath) || other.filePath == _this.filePath)&&(identical(other.projectID, _this.projectID) || other.projectID == _this.projectID)&&(identical(other.state, _this.state) || other.state == _this.state)&&(identical(other.createdAt, _this.createdAt) || other.createdAt == _this.createdAt)&&(identical(other.updatedAt, _this.updatedAt) || other.updatedAt == _this.updatedAt)&&(identical(other.approvedAt, _this.approvedAt) || other.approvedAt == _this.approvedAt)&&(identical(other.confirmedAt, _this.confirmedAt) || other.confirmedAt == _this.confirmedAt)&&(identical(other.approvedBy, _this.approvedBy) || other.approvedBy == _this.approvedBy)&&(identical(other.confirmedBy, _this.confirmedBy) || other.confirmedBy == _this.confirmedBy)&&(identical(other.taskID, _this.taskID) || other.taskID == _this.taskID)&&(identical(other.sourceSession, _this.sourceSession) || other.sourceSession == _this.sourceSession)&&(identical(other.goalId, _this.goalId) || other.goalId == _this.goalId)&&(identical(other.revisionCount, _this.revisionCount) || other.revisionCount == _this.revisionCount)&&(identical(other.worktreePath, _this.worktreePath) || other.worktreePath == _this.worktreePath)&&(identical(other.worktreeBranch, _this.worktreeBranch) || other.worktreeBranch == _this.worktreeBranch)&&const DeepCollectionEquality().equals(other.phases, _this.phases));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as Plan;
  return Object.hashAll([runtimeType,_this.id,_this.title,_this.description,_this.filePath,_this.projectID,_this.state,_this.createdAt,_this.updatedAt,_this.approvedAt,_this.confirmedAt,_this.approvedBy,_this.confirmedBy,_this.taskID,_this.sourceSession,_this.goalId,_this.revisionCount,_this.worktreePath,_this.worktreeBranch,const DeepCollectionEquality().hash(_this.phases)]);
}

@override
String toString() {
  final _this = this as Plan;
  return 'Plan(id: ${_this.id}, title: ${_this.title}, description: ${_this.description}, filePath: ${_this.filePath}, projectID: ${_this.projectID}, state: ${_this.state}, createdAt: ${_this.createdAt}, updatedAt: ${_this.updatedAt}, approvedAt: ${_this.approvedAt}, confirmedAt: ${_this.confirmedAt}, approvedBy: ${_this.approvedBy}, confirmedBy: ${_this.confirmedBy}, taskID: ${_this.taskID}, sourceSession: ${_this.sourceSession}, goalId: ${_this.goalId}, revisionCount: ${_this.revisionCount}, worktreePath: ${_this.worktreePath}, worktreeBranch: ${_this.worktreeBranch}, phases: ${_this.phases})';
}


}

/// @nodoc
abstract mixin class $PlanCopyWith<$Res>  {
  factory $PlanCopyWith(Plan value, $Res Function(Plan) _then) = _$PlanCopyWithImpl;
@useResult
$Res call({
 String id, String title, String description,@JsonKey(name: 'file_path') String filePath,@JsonKey(name: 'project_id') String? projectID, String state,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'updated_at') DateTime updatedAt,@JsonKey(name: 'approved_at') DateTime? approvedAt,@JsonKey(name: 'confirmed_at') DateTime? confirmedAt,@JsonKey(name: 'approved_by') String? approvedBy,@JsonKey(name: 'confirmed_by') String? confirmedBy,@JsonKey(name: 'task_id') String? taskID,@JsonKey(name: 'source_session') String? sourceSession,@JsonKey(name: 'goal_id') String? goalId,@JsonKey(name: 'revision_count') int revisionCount,@JsonKey(name: 'worktree_path') String? worktreePath,@JsonKey(name: 'worktree_branch') String? worktreeBranch, List<PlanPhase> phases
});




}
/// @nodoc
class _$PlanCopyWithImpl<$Res>
    implements $PlanCopyWith<$Res> {
  _$PlanCopyWithImpl(this._self, this._then);

  final Plan _self;
  final $Res Function(Plan) _then;

/// Create a copy of Plan
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? title = null,Object? description = null,Object? filePath = null,Object? projectID = freezed,Object? state = null,Object? createdAt = null,Object? updatedAt = null,Object? approvedAt = freezed,Object? confirmedAt = freezed,Object? approvedBy = freezed,Object? confirmedBy = freezed,Object? taskID = freezed,Object? sourceSession = freezed,Object? goalId = freezed,Object? revisionCount = null,Object? worktreePath = freezed,Object? worktreeBranch = freezed,Object? phases = null,}) {
  return _then(Plan(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,filePath: null == filePath ? _self.filePath : filePath // ignore: cast_nullable_to_non_nullable
as String,projectID: freezed == projectID ? _self.projectID : projectID // ignore: cast_nullable_to_non_nullable
as String?,state: null == state ? _self.state : state // ignore: cast_nullable_to_non_nullable
as String,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,updatedAt: null == updatedAt ? _self.updatedAt : updatedAt // ignore: cast_nullable_to_non_nullable
as DateTime,approvedAt: freezed == approvedAt ? _self.approvedAt : approvedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,confirmedAt: freezed == confirmedAt ? _self.confirmedAt : confirmedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,approvedBy: freezed == approvedBy ? _self.approvedBy : approvedBy // ignore: cast_nullable_to_non_nullable
as String?,confirmedBy: freezed == confirmedBy ? _self.confirmedBy : confirmedBy // ignore: cast_nullable_to_non_nullable
as String?,taskID: freezed == taskID ? _self.taskID : taskID // ignore: cast_nullable_to_non_nullable
as String?,sourceSession: freezed == sourceSession ? _self.sourceSession : sourceSession // ignore: cast_nullable_to_non_nullable
as String?,goalId: freezed == goalId ? _self.goalId : goalId // ignore: cast_nullable_to_non_nullable
as String?,revisionCount: null == revisionCount ? _self.revisionCount : revisionCount // ignore: cast_nullable_to_non_nullable
as int,worktreePath: freezed == worktreePath ? _self.worktreePath : worktreePath // ignore: cast_nullable_to_non_nullable
as String?,worktreeBranch: freezed == worktreeBranch ? _self.worktreeBranch : worktreeBranch // ignore: cast_nullable_to_non_nullable
as String?,phases: null == phases ? _self.phases : phases // ignore: cast_nullable_to_non_nullable
as List<PlanPhase>,
  ));
}

}


/// Adds pattern-matching-related methods to [Plan].
extension PlanPatterns on Plan {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _Plan value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _Plan() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _Plan value)  $default,){
final _that = this;
switch (_that) {
case _Plan():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _Plan value)?  $default,){
final _that = this;
switch (_that) {
case _Plan() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id,  String title,  String description, @JsonKey(name: 'file_path')  String filePath, @JsonKey(name: 'project_id')  String? projectID,  String state, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime updatedAt, @JsonKey(name: 'approved_at')  DateTime? approvedAt, @JsonKey(name: 'confirmed_at')  DateTime? confirmedAt, @JsonKey(name: 'approved_by')  String? approvedBy, @JsonKey(name: 'confirmed_by')  String? confirmedBy, @JsonKey(name: 'task_id')  String? taskID, @JsonKey(name: 'source_session')  String? sourceSession, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'revision_count')  int revisionCount, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'worktree_branch')  String? worktreeBranch,  List<PlanPhase> phases)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _Plan() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.filePath,_that.projectID,_that.state,_that.createdAt,_that.updatedAt,_that.approvedAt,_that.confirmedAt,_that.approvedBy,_that.confirmedBy,_that.taskID,_that.sourceSession,_that.goalId,_that.revisionCount,_that.worktreePath,_that.worktreeBranch,_that.phases);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id,  String title,  String description, @JsonKey(name: 'file_path')  String filePath, @JsonKey(name: 'project_id')  String? projectID,  String state, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime updatedAt, @JsonKey(name: 'approved_at')  DateTime? approvedAt, @JsonKey(name: 'confirmed_at')  DateTime? confirmedAt, @JsonKey(name: 'approved_by')  String? approvedBy, @JsonKey(name: 'confirmed_by')  String? confirmedBy, @JsonKey(name: 'task_id')  String? taskID, @JsonKey(name: 'source_session')  String? sourceSession, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'revision_count')  int revisionCount, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'worktree_branch')  String? worktreeBranch,  List<PlanPhase> phases)  $default,) {final _that = this;
switch (_that) {
case _Plan():
return $default(_that.id,_that.title,_that.description,_that.filePath,_that.projectID,_that.state,_that.createdAt,_that.updatedAt,_that.approvedAt,_that.confirmedAt,_that.approvedBy,_that.confirmedBy,_that.taskID,_that.sourceSession,_that.goalId,_that.revisionCount,_that.worktreePath,_that.worktreeBranch,_that.phases);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id,  String title,  String description, @JsonKey(name: 'file_path')  String filePath, @JsonKey(name: 'project_id')  String? projectID,  String state, @JsonKey(name: 'created_at')  DateTime createdAt, @JsonKey(name: 'updated_at')  DateTime updatedAt, @JsonKey(name: 'approved_at')  DateTime? approvedAt, @JsonKey(name: 'confirmed_at')  DateTime? confirmedAt, @JsonKey(name: 'approved_by')  String? approvedBy, @JsonKey(name: 'confirmed_by')  String? confirmedBy, @JsonKey(name: 'task_id')  String? taskID, @JsonKey(name: 'source_session')  String? sourceSession, @JsonKey(name: 'goal_id')  String? goalId, @JsonKey(name: 'revision_count')  int revisionCount, @JsonKey(name: 'worktree_path')  String? worktreePath, @JsonKey(name: 'worktree_branch')  String? worktreeBranch,  List<PlanPhase> phases)?  $default,) {final _that = this;
switch (_that) {
case _Plan() when $default != null:
return $default(_that.id,_that.title,_that.description,_that.filePath,_that.projectID,_that.state,_that.createdAt,_that.updatedAt,_that.approvedAt,_that.confirmedAt,_that.approvedBy,_that.confirmedBy,_that.taskID,_that.sourceSession,_that.goalId,_that.revisionCount,_that.worktreePath,_that.worktreeBranch,_that.phases);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _Plan implements Plan {
  const _Plan({required this.id, required this.title, this.description = '', @JsonKey(name: 'file_path') this.filePath = '', @JsonKey(name: 'project_id') this.projectID, required this.state, @JsonKey(name: 'created_at') required this.createdAt, @JsonKey(name: 'updated_at') required this.updatedAt, @JsonKey(name: 'approved_at') this.approvedAt, @JsonKey(name: 'confirmed_at') this.confirmedAt, @JsonKey(name: 'approved_by') this.approvedBy, @JsonKey(name: 'confirmed_by') this.confirmedBy, @JsonKey(name: 'task_id') this.taskID, @JsonKey(name: 'source_session') this.sourceSession, @JsonKey(name: 'goal_id') this.goalId, @JsonKey(name: 'revision_count') this.revisionCount = 0, @JsonKey(name: 'worktree_path') this.worktreePath, @JsonKey(name: 'worktree_branch') this.worktreeBranch,  List<PlanPhase> phases = const []}): _phases = phases;
  factory _Plan.fromJson(Map<String, dynamic> json) => _$PlanFromJson(json);

@override final  String id;
@override final  String title;
@override@JsonKey() final  String description;
@override@JsonKey(name: 'file_path') final  String filePath;
@override@JsonKey(name: 'project_id') final  String? projectID;
@override final  String state;
@override@JsonKey(name: 'created_at') final  DateTime createdAt;
@override@JsonKey(name: 'updated_at') final  DateTime updatedAt;
@override@JsonKey(name: 'approved_at') final  DateTime? approvedAt;
@override@JsonKey(name: 'confirmed_at') final  DateTime? confirmedAt;
@override@JsonKey(name: 'approved_by') final  String? approvedBy;
@override@JsonKey(name: 'confirmed_by') final  String? confirmedBy;
@override@JsonKey(name: 'task_id') final  String? taskID;
@override@JsonKey(name: 'source_session') final  String? sourceSession;
@override@JsonKey(name: 'goal_id') final  String? goalId;
@override@JsonKey(name: 'revision_count') final  int revisionCount;
@override@JsonKey(name: 'worktree_path') final  String? worktreePath;
@override@JsonKey(name: 'worktree_branch') final  String? worktreeBranch;
 final  List<PlanPhase> _phases;
@override@JsonKey() List<PlanPhase> get phases {
  if (_phases is EqualUnmodifiableListView) return _phases;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_phases);
}


/// Create a copy of Plan
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$PlanCopyWith<_Plan> get copyWith => __$PlanCopyWithImpl<_Plan>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$PlanToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _Plan&&(identical(other.id, id) || other.id == id)&&(identical(other.title, title) || other.title == title)&&(identical(other.description, description) || other.description == description)&&(identical(other.filePath, filePath) || other.filePath == filePath)&&(identical(other.projectID, projectID) || other.projectID == projectID)&&(identical(other.state, state) || other.state == state)&&(identical(other.createdAt, createdAt) || other.createdAt == createdAt)&&(identical(other.updatedAt, updatedAt) || other.updatedAt == updatedAt)&&(identical(other.approvedAt, approvedAt) || other.approvedAt == approvedAt)&&(identical(other.confirmedAt, confirmedAt) || other.confirmedAt == confirmedAt)&&(identical(other.approvedBy, approvedBy) || other.approvedBy == approvedBy)&&(identical(other.confirmedBy, confirmedBy) || other.confirmedBy == confirmedBy)&&(identical(other.taskID, taskID) || other.taskID == taskID)&&(identical(other.sourceSession, sourceSession) || other.sourceSession == sourceSession)&&(identical(other.goalId, goalId) || other.goalId == goalId)&&(identical(other.revisionCount, revisionCount) || other.revisionCount == revisionCount)&&(identical(other.worktreePath, worktreePath) || other.worktreePath == worktreePath)&&(identical(other.worktreeBranch, worktreeBranch) || other.worktreeBranch == worktreeBranch)&&const DeepCollectionEquality().equals(other.phases, _phases));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hashAll([runtimeType,id,title,description,filePath,projectID,state,createdAt,updatedAt,approvedAt,confirmedAt,approvedBy,confirmedBy,taskID,sourceSession,goalId,revisionCount,worktreePath,worktreeBranch,const DeepCollectionEquality().hash(_phases)]);
}

@override
String toString() {
    return 'Plan(id: $id, title: $title, description: $description, filePath: $filePath, projectID: $projectID, state: $state, createdAt: $createdAt, updatedAt: $updatedAt, approvedAt: $approvedAt, confirmedAt: $confirmedAt, approvedBy: $approvedBy, confirmedBy: $confirmedBy, taskID: $taskID, sourceSession: $sourceSession, goalId: $goalId, revisionCount: $revisionCount, worktreePath: $worktreePath, worktreeBranch: $worktreeBranch, phases: $phases)';
}


}

/// @nodoc
abstract mixin class _$PlanCopyWith<$Res> implements $PlanCopyWith<$Res> {
  factory _$PlanCopyWith(_Plan value, $Res Function(_Plan) _then) = __$PlanCopyWithImpl;
@override @useResult
$Res call({
 String id, String title, String description,@JsonKey(name: 'file_path') String filePath,@JsonKey(name: 'project_id') String? projectID, String state,@JsonKey(name: 'created_at') DateTime createdAt,@JsonKey(name: 'updated_at') DateTime updatedAt,@JsonKey(name: 'approved_at') DateTime? approvedAt,@JsonKey(name: 'confirmed_at') DateTime? confirmedAt,@JsonKey(name: 'approved_by') String? approvedBy,@JsonKey(name: 'confirmed_by') String? confirmedBy,@JsonKey(name: 'task_id') String? taskID,@JsonKey(name: 'source_session') String? sourceSession,@JsonKey(name: 'goal_id') String? goalId,@JsonKey(name: 'revision_count') int revisionCount,@JsonKey(name: 'worktree_path') String? worktreePath,@JsonKey(name: 'worktree_branch') String? worktreeBranch, List<PlanPhase> phases
});




}
/// @nodoc
class __$PlanCopyWithImpl<$Res>
    implements _$PlanCopyWith<$Res> {
  __$PlanCopyWithImpl(this._self, this._then);

  final _Plan _self;
  final $Res Function(_Plan) _then;

/// Create a copy of Plan
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? title = null,Object? description = null,Object? filePath = null,Object? projectID = freezed,Object? state = null,Object? createdAt = null,Object? updatedAt = null,Object? approvedAt = freezed,Object? confirmedAt = freezed,Object? approvedBy = freezed,Object? confirmedBy = freezed,Object? taskID = freezed,Object? sourceSession = freezed,Object? goalId = freezed,Object? revisionCount = null,Object? worktreePath = freezed,Object? worktreeBranch = freezed,Object? phases = null,}) {
  return _then(_Plan(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,filePath: null == filePath ? _self.filePath : filePath // ignore: cast_nullable_to_non_nullable
as String,projectID: freezed == projectID ? _self.projectID : projectID // ignore: cast_nullable_to_non_nullable
as String?,state: null == state ? _self.state : state // ignore: cast_nullable_to_non_nullable
as String,createdAt: null == createdAt ? _self.createdAt : createdAt // ignore: cast_nullable_to_non_nullable
as DateTime,updatedAt: null == updatedAt ? _self.updatedAt : updatedAt // ignore: cast_nullable_to_non_nullable
as DateTime,approvedAt: freezed == approvedAt ? _self.approvedAt : approvedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,confirmedAt: freezed == confirmedAt ? _self.confirmedAt : confirmedAt // ignore: cast_nullable_to_non_nullable
as DateTime?,approvedBy: freezed == approvedBy ? _self.approvedBy : approvedBy // ignore: cast_nullable_to_non_nullable
as String?,confirmedBy: freezed == confirmedBy ? _self.confirmedBy : confirmedBy // ignore: cast_nullable_to_non_nullable
as String?,taskID: freezed == taskID ? _self.taskID : taskID // ignore: cast_nullable_to_non_nullable
as String?,sourceSession: freezed == sourceSession ? _self.sourceSession : sourceSession // ignore: cast_nullable_to_non_nullable
as String?,goalId: freezed == goalId ? _self.goalId : goalId // ignore: cast_nullable_to_non_nullable
as String?,revisionCount: null == revisionCount ? _self.revisionCount : revisionCount // ignore: cast_nullable_to_non_nullable
as int,worktreePath: freezed == worktreePath ? _self.worktreePath : worktreePath // ignore: cast_nullable_to_non_nullable
as String?,worktreeBranch: freezed == worktreeBranch ? _self.worktreeBranch : worktreeBranch // ignore: cast_nullable_to_non_nullable
as String?,phases: null == phases ? _self._phases : phases // ignore: cast_nullable_to_non_nullable
as List<PlanPhase>,
  ));
}


}


/// @nodoc
mixin _$PlanPhase {

 String get id;@JsonKey(name: 'plan_id') String get planID; String get name; int get sequence;@JsonKey(name: 'total_steps') int get totalSteps;@JsonKey(name: 'completed_steps') int get completedSteps;@JsonKey(name: 'failed_steps') int get failedSteps; String get state; List<PlanArtifact> get produces; List<PlanArtifact> get consumes;
/// Create a copy of PlanPhase
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$PlanPhaseCopyWith<PlanPhase> get copyWith => _$PlanPhaseCopyWithImpl<PlanPhase>(this as PlanPhase, _$identity);

  /// Serializes this PlanPhase to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as PlanPhase;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is PlanPhase&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.planID, _this.planID) || other.planID == _this.planID)&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.sequence, _this.sequence) || other.sequence == _this.sequence)&&(identical(other.totalSteps, _this.totalSteps) || other.totalSteps == _this.totalSteps)&&(identical(other.completedSteps, _this.completedSteps) || other.completedSteps == _this.completedSteps)&&(identical(other.failedSteps, _this.failedSteps) || other.failedSteps == _this.failedSteps)&&(identical(other.state, _this.state) || other.state == _this.state)&&const DeepCollectionEquality().equals(other.produces, _this.produces)&&const DeepCollectionEquality().equals(other.consumes, _this.consumes));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as PlanPhase;
  return Object.hash(runtimeType,_this.id,_this.planID,_this.name,_this.sequence,_this.totalSteps,_this.completedSteps,_this.failedSteps,_this.state,const DeepCollectionEquality().hash(_this.produces),const DeepCollectionEquality().hash(_this.consumes));
}

@override
String toString() {
  final _this = this as PlanPhase;
  return 'PlanPhase(id: ${_this.id}, planID: ${_this.planID}, name: ${_this.name}, sequence: ${_this.sequence}, totalSteps: ${_this.totalSteps}, completedSteps: ${_this.completedSteps}, failedSteps: ${_this.failedSteps}, state: ${_this.state}, produces: ${_this.produces}, consumes: ${_this.consumes})';
}


}

/// @nodoc
abstract mixin class $PlanPhaseCopyWith<$Res>  {
  factory $PlanPhaseCopyWith(PlanPhase value, $Res Function(PlanPhase) _then) = _$PlanPhaseCopyWithImpl;
@useResult
$Res call({
 String id,@JsonKey(name: 'plan_id') String planID, String name, int sequence,@JsonKey(name: 'total_steps') int totalSteps,@JsonKey(name: 'completed_steps') int completedSteps,@JsonKey(name: 'failed_steps') int failedSteps, String state, List<PlanArtifact> produces, List<PlanArtifact> consumes
});




}
/// @nodoc
class _$PlanPhaseCopyWithImpl<$Res>
    implements $PlanPhaseCopyWith<$Res> {
  _$PlanPhaseCopyWithImpl(this._self, this._then);

  final PlanPhase _self;
  final $Res Function(PlanPhase) _then;

/// Create a copy of PlanPhase
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? id = null,Object? planID = null,Object? name = null,Object? sequence = null,Object? totalSteps = null,Object? completedSteps = null,Object? failedSteps = null,Object? state = null,Object? produces = null,Object? consumes = null,}) {
  return _then(PlanPhase(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,planID: null == planID ? _self.planID : planID // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,sequence: null == sequence ? _self.sequence : sequence // ignore: cast_nullable_to_non_nullable
as int,totalSteps: null == totalSteps ? _self.totalSteps : totalSteps // ignore: cast_nullable_to_non_nullable
as int,completedSteps: null == completedSteps ? _self.completedSteps : completedSteps // ignore: cast_nullable_to_non_nullable
as int,failedSteps: null == failedSteps ? _self.failedSteps : failedSteps // ignore: cast_nullable_to_non_nullable
as int,state: null == state ? _self.state : state // ignore: cast_nullable_to_non_nullable
as String,produces: null == produces ? _self.produces : produces // ignore: cast_nullable_to_non_nullable
as List<PlanArtifact>,consumes: null == consumes ? _self.consumes : consumes // ignore: cast_nullable_to_non_nullable
as List<PlanArtifact>,
  ));
}

}


/// Adds pattern-matching-related methods to [PlanPhase].
extension PlanPhasePatterns on PlanPhase {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _PlanPhase value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _PlanPhase() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _PlanPhase value)  $default,){
final _that = this;
switch (_that) {
case _PlanPhase():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _PlanPhase value)?  $default,){
final _that = this;
switch (_that) {
case _PlanPhase() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'plan_id')  String planID,  String name,  int sequence, @JsonKey(name: 'total_steps')  int totalSteps, @JsonKey(name: 'completed_steps')  int completedSteps, @JsonKey(name: 'failed_steps')  int failedSteps,  String state,  List<PlanArtifact> produces,  List<PlanArtifact> consumes)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _PlanPhase() when $default != null:
return $default(_that.id,_that.planID,_that.name,_that.sequence,_that.totalSteps,_that.completedSteps,_that.failedSteps,_that.state,_that.produces,_that.consumes);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String id, @JsonKey(name: 'plan_id')  String planID,  String name,  int sequence, @JsonKey(name: 'total_steps')  int totalSteps, @JsonKey(name: 'completed_steps')  int completedSteps, @JsonKey(name: 'failed_steps')  int failedSteps,  String state,  List<PlanArtifact> produces,  List<PlanArtifact> consumes)  $default,) {final _that = this;
switch (_that) {
case _PlanPhase():
return $default(_that.id,_that.planID,_that.name,_that.sequence,_that.totalSteps,_that.completedSteps,_that.failedSteps,_that.state,_that.produces,_that.consumes);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String id, @JsonKey(name: 'plan_id')  String planID,  String name,  int sequence, @JsonKey(name: 'total_steps')  int totalSteps, @JsonKey(name: 'completed_steps')  int completedSteps, @JsonKey(name: 'failed_steps')  int failedSteps,  String state,  List<PlanArtifact> produces,  List<PlanArtifact> consumes)?  $default,) {final _that = this;
switch (_that) {
case _PlanPhase() when $default != null:
return $default(_that.id,_that.planID,_that.name,_that.sequence,_that.totalSteps,_that.completedSteps,_that.failedSteps,_that.state,_that.produces,_that.consumes);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _PlanPhase implements PlanPhase {
  const _PlanPhase({required this.id, @JsonKey(name: 'plan_id') required this.planID, required this.name, required this.sequence, @JsonKey(name: 'total_steps') this.totalSteps = 0, @JsonKey(name: 'completed_steps') this.completedSteps = 0, @JsonKey(name: 'failed_steps') this.failedSteps = 0, required this.state,  List<PlanArtifact> produces = const [],  List<PlanArtifact> consumes = const []}): _produces = produces,_consumes = consumes;
  factory _PlanPhase.fromJson(Map<String, dynamic> json) => _$PlanPhaseFromJson(json);

@override final  String id;
@override@JsonKey(name: 'plan_id') final  String planID;
@override final  String name;
@override final  int sequence;
@override@JsonKey(name: 'total_steps') final  int totalSteps;
@override@JsonKey(name: 'completed_steps') final  int completedSteps;
@override@JsonKey(name: 'failed_steps') final  int failedSteps;
@override final  String state;
 final  List<PlanArtifact> _produces;
@override@JsonKey() List<PlanArtifact> get produces {
  if (_produces is EqualUnmodifiableListView) return _produces;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_produces);
}

 final  List<PlanArtifact> _consumes;
@override@JsonKey() List<PlanArtifact> get consumes {
  if (_consumes is EqualUnmodifiableListView) return _consumes;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_consumes);
}


/// Create a copy of PlanPhase
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$PlanPhaseCopyWith<_PlanPhase> get copyWith => __$PlanPhaseCopyWithImpl<_PlanPhase>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$PlanPhaseToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _PlanPhase&&(identical(other.id, id) || other.id == id)&&(identical(other.planID, planID) || other.planID == planID)&&(identical(other.name, name) || other.name == name)&&(identical(other.sequence, sequence) || other.sequence == sequence)&&(identical(other.totalSteps, totalSteps) || other.totalSteps == totalSteps)&&(identical(other.completedSteps, completedSteps) || other.completedSteps == completedSteps)&&(identical(other.failedSteps, failedSteps) || other.failedSteps == failedSteps)&&(identical(other.state, state) || other.state == state)&&const DeepCollectionEquality().equals(other.produces, _produces)&&const DeepCollectionEquality().equals(other.consumes, _consumes));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,id,planID,name,sequence,totalSteps,completedSteps,failedSteps,state,const DeepCollectionEquality().hash(_produces),const DeepCollectionEquality().hash(_consumes));
}

@override
String toString() {
    return 'PlanPhase(id: $id, planID: $planID, name: $name, sequence: $sequence, totalSteps: $totalSteps, completedSteps: $completedSteps, failedSteps: $failedSteps, state: $state, produces: $produces, consumes: $consumes)';
}


}

/// @nodoc
abstract mixin class _$PlanPhaseCopyWith<$Res> implements $PlanPhaseCopyWith<$Res> {
  factory _$PlanPhaseCopyWith(_PlanPhase value, $Res Function(_PlanPhase) _then) = __$PlanPhaseCopyWithImpl;
@override @useResult
$Res call({
 String id,@JsonKey(name: 'plan_id') String planID, String name, int sequence,@JsonKey(name: 'total_steps') int totalSteps,@JsonKey(name: 'completed_steps') int completedSteps,@JsonKey(name: 'failed_steps') int failedSteps, String state, List<PlanArtifact> produces, List<PlanArtifact> consumes
});




}
/// @nodoc
class __$PlanPhaseCopyWithImpl<$Res>
    implements _$PlanPhaseCopyWith<$Res> {
  __$PlanPhaseCopyWithImpl(this._self, this._then);

  final _PlanPhase _self;
  final $Res Function(_PlanPhase) _then;

/// Create a copy of PlanPhase
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? id = null,Object? planID = null,Object? name = null,Object? sequence = null,Object? totalSteps = null,Object? completedSteps = null,Object? failedSteps = null,Object? state = null,Object? produces = null,Object? consumes = null,}) {
  return _then(_PlanPhase(
id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,planID: null == planID ? _self.planID : planID // ignore: cast_nullable_to_non_nullable
as String,name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,sequence: null == sequence ? _self.sequence : sequence // ignore: cast_nullable_to_non_nullable
as int,totalSteps: null == totalSteps ? _self.totalSteps : totalSteps // ignore: cast_nullable_to_non_nullable
as int,completedSteps: null == completedSteps ? _self.completedSteps : completedSteps // ignore: cast_nullable_to_non_nullable
as int,failedSteps: null == failedSteps ? _self.failedSteps : failedSteps // ignore: cast_nullable_to_non_nullable
as int,state: null == state ? _self.state : state // ignore: cast_nullable_to_non_nullable
as String,produces: null == produces ? _self._produces : produces // ignore: cast_nullable_to_non_nullable
as List<PlanArtifact>,consumes: null == consumes ? _self._consumes : consumes // ignore: cast_nullable_to_non_nullable
as List<PlanArtifact>,
  ));
}


}


/// @nodoc
mixin _$PlanArtifact {

 String get name; String get kind; String get description; bool get required;
/// Create a copy of PlanArtifact
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$PlanArtifactCopyWith<PlanArtifact> get copyWith => _$PlanArtifactCopyWithImpl<PlanArtifact>(this as PlanArtifact, _$identity);

  /// Serializes this PlanArtifact to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as PlanArtifact;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is PlanArtifact&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.kind, _this.kind) || other.kind == _this.kind)&&(identical(other.description, _this.description) || other.description == _this.description)&&(identical(other.required, _this.required) || other.required == _this.required));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as PlanArtifact;
  return Object.hash(runtimeType,_this.name,_this.kind,_this.description,_this.required);
}

@override
String toString() {
  final _this = this as PlanArtifact;
  return 'PlanArtifact(name: ${_this.name}, kind: ${_this.kind}, description: ${_this.description}, required: ${_this.required})';
}


}

/// @nodoc
abstract mixin class $PlanArtifactCopyWith<$Res>  {
  factory $PlanArtifactCopyWith(PlanArtifact value, $Res Function(PlanArtifact) _then) = _$PlanArtifactCopyWithImpl;
@useResult
$Res call({
 String name, String kind, String description, bool required
});




}
/// @nodoc
class _$PlanArtifactCopyWithImpl<$Res>
    implements $PlanArtifactCopyWith<$Res> {
  _$PlanArtifactCopyWithImpl(this._self, this._then);

  final PlanArtifact _self;
  final $Res Function(PlanArtifact) _then;

/// Create a copy of PlanArtifact
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? name = null,Object? kind = null,Object? description = null,Object? required = null,}) {
  return _then(PlanArtifact(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,kind: null == kind ? _self.kind : kind // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,required: null == required ? _self.required : required // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}

}


/// Adds pattern-matching-related methods to [PlanArtifact].
extension PlanArtifactPatterns on PlanArtifact {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _PlanArtifact value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _PlanArtifact() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _PlanArtifact value)  $default,){
final _that = this;
switch (_that) {
case _PlanArtifact():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _PlanArtifact value)?  $default,){
final _that = this;
switch (_that) {
case _PlanArtifact() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String name,  String kind,  String description,  bool required)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _PlanArtifact() when $default != null:
return $default(_that.name,_that.kind,_that.description,_that.required);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String name,  String kind,  String description,  bool required)  $default,) {final _that = this;
switch (_that) {
case _PlanArtifact():
return $default(_that.name,_that.kind,_that.description,_that.required);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String name,  String kind,  String description,  bool required)?  $default,) {final _that = this;
switch (_that) {
case _PlanArtifact() when $default != null:
return $default(_that.name,_that.kind,_that.description,_that.required);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _PlanArtifact implements PlanArtifact {
  const _PlanArtifact({required this.name, required this.kind, this.description = '', this.required = false});
  factory _PlanArtifact.fromJson(Map<String, dynamic> json) => _$PlanArtifactFromJson(json);

@override final  String name;
@override final  String kind;
@override@JsonKey() final  String description;
@override@JsonKey() final  bool required;

/// Create a copy of PlanArtifact
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$PlanArtifactCopyWith<_PlanArtifact> get copyWith => __$PlanArtifactCopyWithImpl<_PlanArtifact>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$PlanArtifactToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _PlanArtifact&&(identical(other.name, name) || other.name == name)&&(identical(other.kind, kind) || other.kind == kind)&&(identical(other.description, description) || other.description == description)&&(identical(other.required, required) || other.required == required));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,name,kind,description,required);
}

@override
String toString() {
    return 'PlanArtifact(name: $name, kind: $kind, description: $description, required: $required)';
}


}

/// @nodoc
abstract mixin class _$PlanArtifactCopyWith<$Res> implements $PlanArtifactCopyWith<$Res> {
  factory _$PlanArtifactCopyWith(_PlanArtifact value, $Res Function(_PlanArtifact) _then) = __$PlanArtifactCopyWithImpl;
@override @useResult
$Res call({
 String name, String kind, String description, bool required
});




}
/// @nodoc
class __$PlanArtifactCopyWithImpl<$Res>
    implements _$PlanArtifactCopyWith<$Res> {
  __$PlanArtifactCopyWithImpl(this._self, this._then);

  final _PlanArtifact _self;
  final $Res Function(_PlanArtifact) _then;

/// Create a copy of PlanArtifact
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? name = null,Object? kind = null,Object? description = null,Object? required = null,}) {
  return _then(_PlanArtifact(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,kind: null == kind ? _self.kind : kind // ignore: cast_nullable_to_non_nullable
as String,description: null == description ? _self.description : description // ignore: cast_nullable_to_non_nullable
as String,required: null == required ? _self.required : required // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}


}


/// @nodoc
mixin _$SearchResults {

 List<SearchResultItem> get results;
/// Create a copy of SearchResults
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SearchResultsCopyWith<SearchResults> get copyWith => _$SearchResultsCopyWithImpl<SearchResults>(this as SearchResults, _$identity);

  /// Serializes this SearchResults to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SearchResults;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SearchResults&&const DeepCollectionEquality().equals(other.results, _this.results));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SearchResults;
  return Object.hash(runtimeType,const DeepCollectionEquality().hash(_this.results));
}

@override
String toString() {
  final _this = this as SearchResults;
  return 'SearchResults(results: ${_this.results})';
}


}

/// @nodoc
abstract mixin class $SearchResultsCopyWith<$Res>  {
  factory $SearchResultsCopyWith(SearchResults value, $Res Function(SearchResults) _then) = _$SearchResultsCopyWithImpl;
@useResult
$Res call({
 List<SearchResultItem> results
});




}
/// @nodoc
class _$SearchResultsCopyWithImpl<$Res>
    implements $SearchResultsCopyWith<$Res> {
  _$SearchResultsCopyWithImpl(this._self, this._then);

  final SearchResults _self;
  final $Res Function(SearchResults) _then;

/// Create a copy of SearchResults
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? results = null,}) {
  return _then(SearchResults(
results: null == results ? _self.results : results // ignore: cast_nullable_to_non_nullable
as List<SearchResultItem>,
  ));
}

}


/// Adds pattern-matching-related methods to [SearchResults].
extension SearchResultsPatterns on SearchResults {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SearchResults value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SearchResults() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SearchResults value)  $default,){
final _that = this;
switch (_that) {
case _SearchResults():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SearchResults value)?  $default,){
final _that = this;
switch (_that) {
case _SearchResults() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( List<SearchResultItem> results)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SearchResults() when $default != null:
return $default(_that.results);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( List<SearchResultItem> results)  $default,) {final _that = this;
switch (_that) {
case _SearchResults():
return $default(_that.results);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( List<SearchResultItem> results)?  $default,) {final _that = this;
switch (_that) {
case _SearchResults() when $default != null:
return $default(_that.results);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SearchResults implements SearchResults {
  const _SearchResults({ List<SearchResultItem> results = const []}): _results = results;
  factory _SearchResults.fromJson(Map<String, dynamic> json) => _$SearchResultsFromJson(json);

 final  List<SearchResultItem> _results;
@override@JsonKey() List<SearchResultItem> get results {
  if (_results is EqualUnmodifiableListView) return _results;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_results);
}


/// Create a copy of SearchResults
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SearchResultsCopyWith<_SearchResults> get copyWith => __$SearchResultsCopyWithImpl<_SearchResults>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SearchResultsToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SearchResults&&const DeepCollectionEquality().equals(other.results, _results));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,const DeepCollectionEquality().hash(_results));
}

@override
String toString() {
    return 'SearchResults(results: $results)';
}


}

/// @nodoc
abstract mixin class _$SearchResultsCopyWith<$Res> implements $SearchResultsCopyWith<$Res> {
  factory _$SearchResultsCopyWith(_SearchResults value, $Res Function(_SearchResults) _then) = __$SearchResultsCopyWithImpl;
@override @useResult
$Res call({
 List<SearchResultItem> results
});




}
/// @nodoc
class __$SearchResultsCopyWithImpl<$Res>
    implements _$SearchResultsCopyWith<$Res> {
  __$SearchResultsCopyWithImpl(this._self, this._then);

  final _SearchResults _self;
  final $Res Function(_SearchResults) _then;

/// Create a copy of SearchResults
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? results = null,}) {
  return _then(_SearchResults(
results: null == results ? _self._results : results // ignore: cast_nullable_to_non_nullable
as List<SearchResultItem>,
  ));
}


}


/// @nodoc
mixin _$SearchResultItem {

 SearchResultType get type; String get id; String get title; String get snippet; double get relevance;@JsonKey(name: 'session_id') String get sessionId;
/// Create a copy of SearchResultItem
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SearchResultItemCopyWith<SearchResultItem> get copyWith => _$SearchResultItemCopyWithImpl<SearchResultItem>(this as SearchResultItem, _$identity);

  /// Serializes this SearchResultItem to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SearchResultItem;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SearchResultItem&&(identical(other.type, _this.type) || other.type == _this.type)&&(identical(other.id, _this.id) || other.id == _this.id)&&(identical(other.title, _this.title) || other.title == _this.title)&&(identical(other.snippet, _this.snippet) || other.snippet == _this.snippet)&&(identical(other.relevance, _this.relevance) || other.relevance == _this.relevance)&&(identical(other.sessionId, _this.sessionId) || other.sessionId == _this.sessionId));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SearchResultItem;
  return Object.hash(runtimeType,_this.type,_this.id,_this.title,_this.snippet,_this.relevance,_this.sessionId);
}

@override
String toString() {
  final _this = this as SearchResultItem;
  return 'SearchResultItem(type: ${_this.type}, id: ${_this.id}, title: ${_this.title}, snippet: ${_this.snippet}, relevance: ${_this.relevance}, sessionId: ${_this.sessionId})';
}


}

/// @nodoc
abstract mixin class $SearchResultItemCopyWith<$Res>  {
  factory $SearchResultItemCopyWith(SearchResultItem value, $Res Function(SearchResultItem) _then) = _$SearchResultItemCopyWithImpl;
@useResult
$Res call({
 SearchResultType type, String id, String title, String snippet, double relevance,@JsonKey(name: 'session_id') String sessionId
});




}
/// @nodoc
class _$SearchResultItemCopyWithImpl<$Res>
    implements $SearchResultItemCopyWith<$Res> {
  _$SearchResultItemCopyWithImpl(this._self, this._then);

  final SearchResultItem _self;
  final $Res Function(SearchResultItem) _then;

/// Create a copy of SearchResultItem
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? type = null,Object? id = null,Object? title = null,Object? snippet = null,Object? relevance = null,Object? sessionId = null,}) {
  return _then(SearchResultItem(
type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as SearchResultType,id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,snippet: null == snippet ? _self.snippet : snippet // ignore: cast_nullable_to_non_nullable
as String,relevance: null == relevance ? _self.relevance : relevance // ignore: cast_nullable_to_non_nullable
as double,sessionId: null == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String,
  ));
}

}


/// Adds pattern-matching-related methods to [SearchResultItem].
extension SearchResultItemPatterns on SearchResultItem {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SearchResultItem value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SearchResultItem() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SearchResultItem value)  $default,){
final _that = this;
switch (_that) {
case _SearchResultItem():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SearchResultItem value)?  $default,){
final _that = this;
switch (_that) {
case _SearchResultItem() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( SearchResultType type,  String id,  String title,  String snippet,  double relevance, @JsonKey(name: 'session_id')  String sessionId)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SearchResultItem() when $default != null:
return $default(_that.type,_that.id,_that.title,_that.snippet,_that.relevance,_that.sessionId);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( SearchResultType type,  String id,  String title,  String snippet,  double relevance, @JsonKey(name: 'session_id')  String sessionId)  $default,) {final _that = this;
switch (_that) {
case _SearchResultItem():
return $default(_that.type,_that.id,_that.title,_that.snippet,_that.relevance,_that.sessionId);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( SearchResultType type,  String id,  String title,  String snippet,  double relevance, @JsonKey(name: 'session_id')  String sessionId)?  $default,) {final _that = this;
switch (_that) {
case _SearchResultItem() when $default != null:
return $default(_that.type,_that.id,_that.title,_that.snippet,_that.relevance,_that.sessionId);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SearchResultItem implements SearchResultItem {
  const _SearchResultItem({required this.type, required this.id, required this.title, this.snippet = '', this.relevance = 0.0, @JsonKey(name: 'session_id') this.sessionId = ''});
  factory _SearchResultItem.fromJson(Map<String, dynamic> json) => _$SearchResultItemFromJson(json);

@override final  SearchResultType type;
@override final  String id;
@override final  String title;
@override@JsonKey() final  String snippet;
@override@JsonKey() final  double relevance;
@override@JsonKey(name: 'session_id') final  String sessionId;

/// Create a copy of SearchResultItem
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SearchResultItemCopyWith<_SearchResultItem> get copyWith => __$SearchResultItemCopyWithImpl<_SearchResultItem>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SearchResultItemToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SearchResultItem&&(identical(other.type, type) || other.type == type)&&(identical(other.id, id) || other.id == id)&&(identical(other.title, title) || other.title == title)&&(identical(other.snippet, snippet) || other.snippet == snippet)&&(identical(other.relevance, relevance) || other.relevance == relevance)&&(identical(other.sessionId, sessionId) || other.sessionId == sessionId));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,type,id,title,snippet,relevance,sessionId);
}

@override
String toString() {
    return 'SearchResultItem(type: $type, id: $id, title: $title, snippet: $snippet, relevance: $relevance, sessionId: $sessionId)';
}


}

/// @nodoc
abstract mixin class _$SearchResultItemCopyWith<$Res> implements $SearchResultItemCopyWith<$Res> {
  factory _$SearchResultItemCopyWith(_SearchResultItem value, $Res Function(_SearchResultItem) _then) = __$SearchResultItemCopyWithImpl;
@override @useResult
$Res call({
 SearchResultType type, String id, String title, String snippet, double relevance,@JsonKey(name: 'session_id') String sessionId
});




}
/// @nodoc
class __$SearchResultItemCopyWithImpl<$Res>
    implements _$SearchResultItemCopyWith<$Res> {
  __$SearchResultItemCopyWithImpl(this._self, this._then);

  final _SearchResultItem _self;
  final $Res Function(_SearchResultItem) _then;

/// Create a copy of SearchResultItem
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? type = null,Object? id = null,Object? title = null,Object? snippet = null,Object? relevance = null,Object? sessionId = null,}) {
  return _then(_SearchResultItem(
type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as SearchResultType,id: null == id ? _self.id : id // ignore: cast_nullable_to_non_nullable
as String,title: null == title ? _self.title : title // ignore: cast_nullable_to_non_nullable
as String,snippet: null == snippet ? _self.snippet : snippet // ignore: cast_nullable_to_non_nullable
as String,relevance: null == relevance ? _self.relevance : relevance // ignore: cast_nullable_to_non_nullable
as double,sessionId: null == sessionId ? _self.sessionId : sessionId // ignore: cast_nullable_to_non_nullable
as String,
  ));
}


}


/// @nodoc
mixin _$SemanticSearchResults {

 List<SearchResultItem> get results; String get mode; String get err;
/// Create a copy of SemanticSearchResults
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SemanticSearchResultsCopyWith<SemanticSearchResults> get copyWith => _$SemanticSearchResultsCopyWithImpl<SemanticSearchResults>(this as SemanticSearchResults, _$identity);

  /// Serializes this SemanticSearchResults to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SemanticSearchResults;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SemanticSearchResults&&const DeepCollectionEquality().equals(other.results, _this.results)&&(identical(other.mode, _this.mode) || other.mode == _this.mode)&&(identical(other.err, _this.err) || other.err == _this.err));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SemanticSearchResults;
  return Object.hash(runtimeType,const DeepCollectionEquality().hash(_this.results),_this.mode,_this.err);
}

@override
String toString() {
  final _this = this as SemanticSearchResults;
  return 'SemanticSearchResults(results: ${_this.results}, mode: ${_this.mode}, err: ${_this.err})';
}


}

/// @nodoc
abstract mixin class $SemanticSearchResultsCopyWith<$Res>  {
  factory $SemanticSearchResultsCopyWith(SemanticSearchResults value, $Res Function(SemanticSearchResults) _then) = _$SemanticSearchResultsCopyWithImpl;
@useResult
$Res call({
 List<SearchResultItem> results, String mode, String err
});




}
/// @nodoc
class _$SemanticSearchResultsCopyWithImpl<$Res>
    implements $SemanticSearchResultsCopyWith<$Res> {
  _$SemanticSearchResultsCopyWithImpl(this._self, this._then);

  final SemanticSearchResults _self;
  final $Res Function(SemanticSearchResults) _then;

/// Create a copy of SemanticSearchResults
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? results = null,Object? mode = null,Object? err = null,}) {
  return _then(SemanticSearchResults(
results: null == results ? _self.results : results // ignore: cast_nullable_to_non_nullable
as List<SearchResultItem>,mode: null == mode ? _self.mode : mode // ignore: cast_nullable_to_non_nullable
as String,err: null == err ? _self.err : err // ignore: cast_nullable_to_non_nullable
as String,
  ));
}

}


/// Adds pattern-matching-related methods to [SemanticSearchResults].
extension SemanticSearchResultsPatterns on SemanticSearchResults {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SemanticSearchResults value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SemanticSearchResults() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SemanticSearchResults value)  $default,){
final _that = this;
switch (_that) {
case _SemanticSearchResults():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SemanticSearchResults value)?  $default,){
final _that = this;
switch (_that) {
case _SemanticSearchResults() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( List<SearchResultItem> results,  String mode,  String err)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SemanticSearchResults() when $default != null:
return $default(_that.results,_that.mode,_that.err);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( List<SearchResultItem> results,  String mode,  String err)  $default,) {final _that = this;
switch (_that) {
case _SemanticSearchResults():
return $default(_that.results,_that.mode,_that.err);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( List<SearchResultItem> results,  String mode,  String err)?  $default,) {final _that = this;
switch (_that) {
case _SemanticSearchResults() when $default != null:
return $default(_that.results,_that.mode,_that.err);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SemanticSearchResults implements SemanticSearchResults {
  const _SemanticSearchResults({ List<SearchResultItem> results = const [], this.mode = 'semantic', this.err = ''}): _results = results;
  factory _SemanticSearchResults.fromJson(Map<String, dynamic> json) => _$SemanticSearchResultsFromJson(json);

 final  List<SearchResultItem> _results;
@override@JsonKey() List<SearchResultItem> get results {
  if (_results is EqualUnmodifiableListView) return _results;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_results);
}

@override@JsonKey() final  String mode;
@override@JsonKey() final  String err;

/// Create a copy of SemanticSearchResults
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SemanticSearchResultsCopyWith<_SemanticSearchResults> get copyWith => __$SemanticSearchResultsCopyWithImpl<_SemanticSearchResults>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SemanticSearchResultsToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SemanticSearchResults&&const DeepCollectionEquality().equals(other.results, _results)&&(identical(other.mode, mode) || other.mode == mode)&&(identical(other.err, err) || other.err == err));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,const DeepCollectionEquality().hash(_results),mode,err);
}

@override
String toString() {
    return 'SemanticSearchResults(results: $results, mode: $mode, err: $err)';
}


}

/// @nodoc
abstract mixin class _$SemanticSearchResultsCopyWith<$Res> implements $SemanticSearchResultsCopyWith<$Res> {
  factory _$SemanticSearchResultsCopyWith(_SemanticSearchResults value, $Res Function(_SemanticSearchResults) _then) = __$SemanticSearchResultsCopyWithImpl;
@override @useResult
$Res call({
 List<SearchResultItem> results, String mode, String err
});




}
/// @nodoc
class __$SemanticSearchResultsCopyWithImpl<$Res>
    implements _$SemanticSearchResultsCopyWith<$Res> {
  __$SemanticSearchResultsCopyWithImpl(this._self, this._then);

  final _SemanticSearchResults _self;
  final $Res Function(_SemanticSearchResults) _then;

/// Create a copy of SemanticSearchResults
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? results = null,Object? mode = null,Object? err = null,}) {
  return _then(_SemanticSearchResults(
results: null == results ? _self._results : results // ignore: cast_nullable_to_non_nullable
as List<SearchResultItem>,mode: null == mode ? _self.mode : mode // ignore: cast_nullable_to_non_nullable
as String,err: null == err ? _self.err : err // ignore: cast_nullable_to_non_nullable
as String,
  ));
}


}


/// @nodoc
mixin _$BranchInfo {

 String get name;@JsonKey(name: 'is_current') bool get isCurrent;@JsonKey(name: 'is_head') bool get isHead;
/// Create a copy of BranchInfo
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$BranchInfoCopyWith<BranchInfo> get copyWith => _$BranchInfoCopyWithImpl<BranchInfo>(this as BranchInfo, _$identity);

  /// Serializes this BranchInfo to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as BranchInfo;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is BranchInfo&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.isCurrent, _this.isCurrent) || other.isCurrent == _this.isCurrent)&&(identical(other.isHead, _this.isHead) || other.isHead == _this.isHead));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as BranchInfo;
  return Object.hash(runtimeType,_this.name,_this.isCurrent,_this.isHead);
}

@override
String toString() {
  final _this = this as BranchInfo;
  return 'BranchInfo(name: ${_this.name}, isCurrent: ${_this.isCurrent}, isHead: ${_this.isHead})';
}


}

/// @nodoc
abstract mixin class $BranchInfoCopyWith<$Res>  {
  factory $BranchInfoCopyWith(BranchInfo value, $Res Function(BranchInfo) _then) = _$BranchInfoCopyWithImpl;
@useResult
$Res call({
 String name,@JsonKey(name: 'is_current') bool isCurrent,@JsonKey(name: 'is_head') bool isHead
});




}
/// @nodoc
class _$BranchInfoCopyWithImpl<$Res>
    implements $BranchInfoCopyWith<$Res> {
  _$BranchInfoCopyWithImpl(this._self, this._then);

  final BranchInfo _self;
  final $Res Function(BranchInfo) _then;

/// Create a copy of BranchInfo
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? name = null,Object? isCurrent = null,Object? isHead = null,}) {
  return _then(BranchInfo(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,isCurrent: null == isCurrent ? _self.isCurrent : isCurrent // ignore: cast_nullable_to_non_nullable
as bool,isHead: null == isHead ? _self.isHead : isHead // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}

}


/// Adds pattern-matching-related methods to [BranchInfo].
extension BranchInfoPatterns on BranchInfo {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _BranchInfo value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _BranchInfo() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _BranchInfo value)  $default,){
final _that = this;
switch (_that) {
case _BranchInfo():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _BranchInfo value)?  $default,){
final _that = this;
switch (_that) {
case _BranchInfo() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String name, @JsonKey(name: 'is_current')  bool isCurrent, @JsonKey(name: 'is_head')  bool isHead)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _BranchInfo() when $default != null:
return $default(_that.name,_that.isCurrent,_that.isHead);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String name, @JsonKey(name: 'is_current')  bool isCurrent, @JsonKey(name: 'is_head')  bool isHead)  $default,) {final _that = this;
switch (_that) {
case _BranchInfo():
return $default(_that.name,_that.isCurrent,_that.isHead);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String name, @JsonKey(name: 'is_current')  bool isCurrent, @JsonKey(name: 'is_head')  bool isHead)?  $default,) {final _that = this;
switch (_that) {
case _BranchInfo() when $default != null:
return $default(_that.name,_that.isCurrent,_that.isHead);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _BranchInfo implements BranchInfo {
  const _BranchInfo({required this.name, @JsonKey(name: 'is_current') this.isCurrent = false, @JsonKey(name: 'is_head') this.isHead = false});
  factory _BranchInfo.fromJson(Map<String, dynamic> json) => _$BranchInfoFromJson(json);

@override final  String name;
@override@JsonKey(name: 'is_current') final  bool isCurrent;
@override@JsonKey(name: 'is_head') final  bool isHead;

/// Create a copy of BranchInfo
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$BranchInfoCopyWith<_BranchInfo> get copyWith => __$BranchInfoCopyWithImpl<_BranchInfo>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$BranchInfoToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _BranchInfo&&(identical(other.name, name) || other.name == name)&&(identical(other.isCurrent, isCurrent) || other.isCurrent == isCurrent)&&(identical(other.isHead, isHead) || other.isHead == isHead));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,name,isCurrent,isHead);
}

@override
String toString() {
    return 'BranchInfo(name: $name, isCurrent: $isCurrent, isHead: $isHead)';
}


}

/// @nodoc
abstract mixin class _$BranchInfoCopyWith<$Res> implements $BranchInfoCopyWith<$Res> {
  factory _$BranchInfoCopyWith(_BranchInfo value, $Res Function(_BranchInfo) _then) = __$BranchInfoCopyWithImpl;
@override @useResult
$Res call({
 String name,@JsonKey(name: 'is_current') bool isCurrent,@JsonKey(name: 'is_head') bool isHead
});




}
/// @nodoc
class __$BranchInfoCopyWithImpl<$Res>
    implements _$BranchInfoCopyWith<$Res> {
  __$BranchInfoCopyWithImpl(this._self, this._then);

  final _BranchInfo _self;
  final $Res Function(_BranchInfo) _then;

/// Create a copy of BranchInfo
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? name = null,Object? isCurrent = null,Object? isHead = null,}) {
  return _then(_BranchInfo(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,isCurrent: null == isCurrent ? _self.isCurrent : isCurrent // ignore: cast_nullable_to_non_nullable
as bool,isHead: null == isHead ? _self.isHead : isHead // ignore: cast_nullable_to_non_nullable
as bool,
  ));
}


}


/// @nodoc
mixin _$SkillFormField {

 String get name; String get label; String get type; bool get required;@JsonKey(name: 'default_value') String? get defaultValue; List<String> get options;
/// Create a copy of SkillFormField
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SkillFormFieldCopyWith<SkillFormField> get copyWith => _$SkillFormFieldCopyWithImpl<SkillFormField>(this as SkillFormField, _$identity);

  /// Serializes this SkillFormField to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SkillFormField;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SkillFormField&&(identical(other.name, _this.name) || other.name == _this.name)&&(identical(other.label, _this.label) || other.label == _this.label)&&(identical(other.type, _this.type) || other.type == _this.type)&&(identical(other.required, _this.required) || other.required == _this.required)&&(identical(other.defaultValue, _this.defaultValue) || other.defaultValue == _this.defaultValue)&&const DeepCollectionEquality().equals(other.options, _this.options));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SkillFormField;
  return Object.hash(runtimeType,_this.name,_this.label,_this.type,_this.required,_this.defaultValue,const DeepCollectionEquality().hash(_this.options));
}

@override
String toString() {
  final _this = this as SkillFormField;
  return 'SkillFormField(name: ${_this.name}, label: ${_this.label}, type: ${_this.type}, required: ${_this.required}, defaultValue: ${_this.defaultValue}, options: ${_this.options})';
}


}

/// @nodoc
abstract mixin class $SkillFormFieldCopyWith<$Res>  {
  factory $SkillFormFieldCopyWith(SkillFormField value, $Res Function(SkillFormField) _then) = _$SkillFormFieldCopyWithImpl;
@useResult
$Res call({
 String name, String label, String type, bool required,@JsonKey(name: 'default_value') String? defaultValue, List<String> options
});




}
/// @nodoc
class _$SkillFormFieldCopyWithImpl<$Res>
    implements $SkillFormFieldCopyWith<$Res> {
  _$SkillFormFieldCopyWithImpl(this._self, this._then);

  final SkillFormField _self;
  final $Res Function(SkillFormField) _then;

/// Create a copy of SkillFormField
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? name = null,Object? label = null,Object? type = null,Object? required = null,Object? defaultValue = freezed,Object? options = null,}) {
  return _then(SkillFormField(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,label: null == label ? _self.label : label // ignore: cast_nullable_to_non_nullable
as String,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,required: null == required ? _self.required : required // ignore: cast_nullable_to_non_nullable
as bool,defaultValue: freezed == defaultValue ? _self.defaultValue : defaultValue // ignore: cast_nullable_to_non_nullable
as String?,options: null == options ? _self.options : options // ignore: cast_nullable_to_non_nullable
as List<String>,
  ));
}

}


/// Adds pattern-matching-related methods to [SkillFormField].
extension SkillFormFieldPatterns on SkillFormField {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SkillFormField value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SkillFormField() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SkillFormField value)  $default,){
final _that = this;
switch (_that) {
case _SkillFormField():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SkillFormField value)?  $default,){
final _that = this;
switch (_that) {
case _SkillFormField() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String name,  String label,  String type,  bool required, @JsonKey(name: 'default_value')  String? defaultValue,  List<String> options)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SkillFormField() when $default != null:
return $default(_that.name,_that.label,_that.type,_that.required,_that.defaultValue,_that.options);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String name,  String label,  String type,  bool required, @JsonKey(name: 'default_value')  String? defaultValue,  List<String> options)  $default,) {final _that = this;
switch (_that) {
case _SkillFormField():
return $default(_that.name,_that.label,_that.type,_that.required,_that.defaultValue,_that.options);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String name,  String label,  String type,  bool required, @JsonKey(name: 'default_value')  String? defaultValue,  List<String> options)?  $default,) {final _that = this;
switch (_that) {
case _SkillFormField() when $default != null:
return $default(_that.name,_that.label,_that.type,_that.required,_that.defaultValue,_that.options);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SkillFormField implements SkillFormField {
  const _SkillFormField({required this.name, required this.label, this.type = 'text', this.required = false, @JsonKey(name: 'default_value') this.defaultValue,  List<String> options = const []}): _options = options;
  factory _SkillFormField.fromJson(Map<String, dynamic> json) => _$SkillFormFieldFromJson(json);

@override final  String name;
@override final  String label;
@override@JsonKey() final  String type;
@override@JsonKey() final  bool required;
@override@JsonKey(name: 'default_value') final  String? defaultValue;
 final  List<String> _options;
@override@JsonKey() List<String> get options {
  if (_options is EqualUnmodifiableListView) return _options;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_options);
}


/// Create a copy of SkillFormField
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SkillFormFieldCopyWith<_SkillFormField> get copyWith => __$SkillFormFieldCopyWithImpl<_SkillFormField>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SkillFormFieldToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SkillFormField&&(identical(other.name, name) || other.name == name)&&(identical(other.label, label) || other.label == label)&&(identical(other.type, type) || other.type == type)&&(identical(other.required, required) || other.required == required)&&(identical(other.defaultValue, defaultValue) || other.defaultValue == defaultValue)&&const DeepCollectionEquality().equals(other.options, _options));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,name,label,type,required,defaultValue,const DeepCollectionEquality().hash(_options));
}

@override
String toString() {
    return 'SkillFormField(name: $name, label: $label, type: $type, required: $required, defaultValue: $defaultValue, options: $options)';
}


}

/// @nodoc
abstract mixin class _$SkillFormFieldCopyWith<$Res> implements $SkillFormFieldCopyWith<$Res> {
  factory _$SkillFormFieldCopyWith(_SkillFormField value, $Res Function(_SkillFormField) _then) = __$SkillFormFieldCopyWithImpl;
@override @useResult
$Res call({
 String name, String label, String type, bool required,@JsonKey(name: 'default_value') String? defaultValue, List<String> options
});




}
/// @nodoc
class __$SkillFormFieldCopyWithImpl<$Res>
    implements _$SkillFormFieldCopyWith<$Res> {
  __$SkillFormFieldCopyWithImpl(this._self, this._then);

  final _SkillFormField _self;
  final $Res Function(_SkillFormField) _then;

/// Create a copy of SkillFormField
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? name = null,Object? label = null,Object? type = null,Object? required = null,Object? defaultValue = freezed,Object? options = null,}) {
  return _then(_SkillFormField(
name: null == name ? _self.name : name // ignore: cast_nullable_to_non_nullable
as String,label: null == label ? _self.label : label // ignore: cast_nullable_to_non_nullable
as String,type: null == type ? _self.type : type // ignore: cast_nullable_to_non_nullable
as String,required: null == required ? _self.required : required // ignore: cast_nullable_to_non_nullable
as bool,defaultValue: freezed == defaultValue ? _self.defaultValue : defaultValue // ignore: cast_nullable_to_non_nullable
as String?,options: null == options ? _self._options : options // ignore: cast_nullable_to_non_nullable
as List<String>,
  ));
}


}


/// @nodoc
mixin _$SkillUiDescriptor {

@JsonKey(name: 'ui_type') String get uiType;@JsonKey(name: 'form_fields') List<SkillFormField> get formFields; List<String>? get actions;
/// Create a copy of SkillUiDescriptor
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SkillUiDescriptorCopyWith<SkillUiDescriptor> get copyWith => _$SkillUiDescriptorCopyWithImpl<SkillUiDescriptor>(this as SkillUiDescriptor, _$identity);

  /// Serializes this SkillUiDescriptor to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SkillUiDescriptor;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SkillUiDescriptor&&(identical(other.uiType, _this.uiType) || other.uiType == _this.uiType)&&const DeepCollectionEquality().equals(other.formFields, _this.formFields)&&const DeepCollectionEquality().equals(other.actions, _this.actions));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SkillUiDescriptor;
  return Object.hash(runtimeType,_this.uiType,const DeepCollectionEquality().hash(_this.formFields),const DeepCollectionEquality().hash(_this.actions));
}

@override
String toString() {
  final _this = this as SkillUiDescriptor;
  return 'SkillUiDescriptor(uiType: ${_this.uiType}, formFields: ${_this.formFields}, actions: ${_this.actions})';
}


}

/// @nodoc
abstract mixin class $SkillUiDescriptorCopyWith<$Res>  {
  factory $SkillUiDescriptorCopyWith(SkillUiDescriptor value, $Res Function(SkillUiDescriptor) _then) = _$SkillUiDescriptorCopyWithImpl;
@useResult
$Res call({
@JsonKey(name: 'ui_type') String uiType,@JsonKey(name: 'form_fields') List<SkillFormField> formFields, List<String>? actions
});




}
/// @nodoc
class _$SkillUiDescriptorCopyWithImpl<$Res>
    implements $SkillUiDescriptorCopyWith<$Res> {
  _$SkillUiDescriptorCopyWithImpl(this._self, this._then);

  final SkillUiDescriptor _self;
  final $Res Function(SkillUiDescriptor) _then;

/// Create a copy of SkillUiDescriptor
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? uiType = null,Object? formFields = null,Object? actions = freezed,}) {
  return _then(SkillUiDescriptor(
uiType: null == uiType ? _self.uiType : uiType // ignore: cast_nullable_to_non_nullable
as String,formFields: null == formFields ? _self.formFields : formFields // ignore: cast_nullable_to_non_nullable
as List<SkillFormField>,actions: freezed == actions ? _self.actions : actions // ignore: cast_nullable_to_non_nullable
as List<String>?,
  ));
}

}


/// Adds pattern-matching-related methods to [SkillUiDescriptor].
extension SkillUiDescriptorPatterns on SkillUiDescriptor {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SkillUiDescriptor value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SkillUiDescriptor() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SkillUiDescriptor value)  $default,){
final _that = this;
switch (_that) {
case _SkillUiDescriptor():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SkillUiDescriptor value)?  $default,){
final _that = this;
switch (_that) {
case _SkillUiDescriptor() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function(@JsonKey(name: 'ui_type')  String uiType, @JsonKey(name: 'form_fields')  List<SkillFormField> formFields,  List<String>? actions)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SkillUiDescriptor() when $default != null:
return $default(_that.uiType,_that.formFields,_that.actions);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function(@JsonKey(name: 'ui_type')  String uiType, @JsonKey(name: 'form_fields')  List<SkillFormField> formFields,  List<String>? actions)  $default,) {final _that = this;
switch (_that) {
case _SkillUiDescriptor():
return $default(_that.uiType,_that.formFields,_that.actions);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function(@JsonKey(name: 'ui_type')  String uiType, @JsonKey(name: 'form_fields')  List<SkillFormField> formFields,  List<String>? actions)?  $default,) {final _that = this;
switch (_that) {
case _SkillUiDescriptor() when $default != null:
return $default(_that.uiType,_that.formFields,_that.actions);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SkillUiDescriptor implements SkillUiDescriptor {
  const _SkillUiDescriptor({@JsonKey(name: 'ui_type') this.uiType = 'form', @JsonKey(name: 'form_fields')  List<SkillFormField> formFields = const [],  List<String>? actions}): _formFields = formFields,_actions = actions;
  factory _SkillUiDescriptor.fromJson(Map<String, dynamic> json) => _$SkillUiDescriptorFromJson(json);

@override@JsonKey(name: 'ui_type') final  String uiType;
 final  List<SkillFormField> _formFields;
@override@JsonKey(name: 'form_fields') List<SkillFormField> get formFields {
  if (_formFields is EqualUnmodifiableListView) return _formFields;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(_formFields);
}

 final  List<String>? _actions;
@override List<String>? get actions {
  final value = _actions;
  if (value == null) return null;
  if (_actions is EqualUnmodifiableListView) return _actions;
  // ignore: implicit_dynamic_type
  return EqualUnmodifiableListView(value);
}


/// Create a copy of SkillUiDescriptor
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SkillUiDescriptorCopyWith<_SkillUiDescriptor> get copyWith => __$SkillUiDescriptorCopyWithImpl<_SkillUiDescriptor>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SkillUiDescriptorToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SkillUiDescriptor&&(identical(other.uiType, uiType) || other.uiType == uiType)&&const DeepCollectionEquality().equals(other.formFields, _formFields)&&const DeepCollectionEquality().equals(other.actions, _actions));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,uiType,const DeepCollectionEquality().hash(_formFields),const DeepCollectionEquality().hash(_actions));
}

@override
String toString() {
    return 'SkillUiDescriptor(uiType: $uiType, formFields: $formFields, actions: $actions)';
}


}

/// @nodoc
abstract mixin class _$SkillUiDescriptorCopyWith<$Res> implements $SkillUiDescriptorCopyWith<$Res> {
  factory _$SkillUiDescriptorCopyWith(_SkillUiDescriptor value, $Res Function(_SkillUiDescriptor) _then) = __$SkillUiDescriptorCopyWithImpl;
@override @useResult
$Res call({
@JsonKey(name: 'ui_type') String uiType,@JsonKey(name: 'form_fields') List<SkillFormField> formFields, List<String>? actions
});




}
/// @nodoc
class __$SkillUiDescriptorCopyWithImpl<$Res>
    implements _$SkillUiDescriptorCopyWith<$Res> {
  __$SkillUiDescriptorCopyWithImpl(this._self, this._then);

  final _SkillUiDescriptor _self;
  final $Res Function(_SkillUiDescriptor) _then;

/// Create a copy of SkillUiDescriptor
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? uiType = null,Object? formFields = null,Object? actions = freezed,}) {
  return _then(_SkillUiDescriptor(
uiType: null == uiType ? _self.uiType : uiType // ignore: cast_nullable_to_non_nullable
as String,formFields: null == formFields ? _self._formFields : formFields // ignore: cast_nullable_to_non_nullable
as List<SkillFormField>,actions: freezed == actions ? _self._actions : actions // ignore: cast_nullable_to_non_nullable
as List<String>?,
  ));
}


}


/// @nodoc
mixin _$SkillExecuteResult {

 String get output; bool get success; String? get error;
/// Create a copy of SkillExecuteResult
/// with the given fields replaced by the non-null parameter values.
@JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
$SkillExecuteResultCopyWith<SkillExecuteResult> get copyWith => _$SkillExecuteResultCopyWithImpl<SkillExecuteResult>(this as SkillExecuteResult, _$identity);

  /// Serializes this SkillExecuteResult to a JSON map.
  Map<String, dynamic> toJson();


@override
bool operator ==(Object other) {
  final _this = this as SkillExecuteResult;
  return identical(this, other) || (other.runtimeType == runtimeType&&other is SkillExecuteResult&&(identical(other.output, _this.output) || other.output == _this.output)&&(identical(other.success, _this.success) || other.success == _this.success)&&(identical(other.error, _this.error) || other.error == _this.error));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
  final _this = this as SkillExecuteResult;
  return Object.hash(runtimeType,_this.output,_this.success,_this.error);
}

@override
String toString() {
  final _this = this as SkillExecuteResult;
  return 'SkillExecuteResult(output: ${_this.output}, success: ${_this.success}, error: ${_this.error})';
}


}

/// @nodoc
abstract mixin class $SkillExecuteResultCopyWith<$Res>  {
  factory $SkillExecuteResultCopyWith(SkillExecuteResult value, $Res Function(SkillExecuteResult) _then) = _$SkillExecuteResultCopyWithImpl;
@useResult
$Res call({
 String output, bool success, String? error
});




}
/// @nodoc
class _$SkillExecuteResultCopyWithImpl<$Res>
    implements $SkillExecuteResultCopyWith<$Res> {
  _$SkillExecuteResultCopyWithImpl(this._self, this._then);

  final SkillExecuteResult _self;
  final $Res Function(SkillExecuteResult) _then;

/// Create a copy of SkillExecuteResult
/// with the given fields replaced by the non-null parameter values.
@pragma('vm:prefer-inline') @override $Res call({Object? output = null,Object? success = null,Object? error = freezed,}) {
  return _then(SkillExecuteResult(
output: null == output ? _self.output : output // ignore: cast_nullable_to_non_nullable
as String,success: null == success ? _self.success : success // ignore: cast_nullable_to_non_nullable
as bool,error: freezed == error ? _self.error : error // ignore: cast_nullable_to_non_nullable
as String?,
  ));
}

}


/// Adds pattern-matching-related methods to [SkillExecuteResult].
extension SkillExecuteResultPatterns on SkillExecuteResult {
/// A variant of `map` that fallback to returning `orElse`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeMap<TResult extends Object?>(TResult Function( _SkillExecuteResult value)?  $default,{required TResult orElse(),}){
final _that = this;
switch (_that) {
case _SkillExecuteResult() when $default != null:
return $default(_that);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// Callbacks receives the raw object, upcasted.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case final Subclass2 value:
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult map<TResult extends Object?>(TResult Function( _SkillExecuteResult value)  $default,){
final _that = this;
switch (_that) {
case _SkillExecuteResult():
return $default(_that);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `map` that fallback to returning `null`.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case final Subclass value:
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? mapOrNull<TResult extends Object?>(TResult? Function( _SkillExecuteResult value)?  $default,){
final _that = this;
switch (_that) {
case _SkillExecuteResult() when $default != null:
return $default(_that);case _:
  return null;

}
}
/// A variant of `when` that fallback to an `orElse` callback.
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return orElse();
/// }
/// ```

@optionalTypeArgs TResult maybeWhen<TResult extends Object?>(TResult Function( String output,  bool success,  String? error)?  $default,{required TResult orElse(),}) {final _that = this;
switch (_that) {
case _SkillExecuteResult() when $default != null:
return $default(_that.output,_that.success,_that.error);case _:
  return orElse();

}
}
/// A `switch`-like method, using callbacks.
///
/// As opposed to `map`, this offers destructuring.
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case Subclass2(:final field2):
///     return ...;
/// }
/// ```

@optionalTypeArgs TResult when<TResult extends Object?>(TResult Function( String output,  bool success,  String? error)  $default,) {final _that = this;
switch (_that) {
case _SkillExecuteResult():
return $default(_that.output,_that.success,_that.error);case _:
  throw StateError('Unexpected subclass');

}
}
/// A variant of `when` that fallback to returning `null`
///
/// It is equivalent to doing:
/// ```dart
/// switch (sealedClass) {
///   case Subclass(:final field):
///     return ...;
///   case _:
///     return null;
/// }
/// ```

@optionalTypeArgs TResult? whenOrNull<TResult extends Object?>(TResult? Function( String output,  bool success,  String? error)?  $default,) {final _that = this;
switch (_that) {
case _SkillExecuteResult() when $default != null:
return $default(_that.output,_that.success,_that.error);case _:
  return null;

}
}

}

/// @nodoc
@JsonSerializable()

class _SkillExecuteResult implements SkillExecuteResult {
  const _SkillExecuteResult({required this.output, required this.success, this.error});
  factory _SkillExecuteResult.fromJson(Map<String, dynamic> json) => _$SkillExecuteResultFromJson(json);

@override final  String output;
@override final  bool success;
@override final  String? error;

/// Create a copy of SkillExecuteResult
/// with the given fields replaced by the non-null parameter values.
@override @JsonKey(includeFromJson: false, includeToJson: false)
@pragma('vm:prefer-inline')
_$SkillExecuteResultCopyWith<_SkillExecuteResult> get copyWith => __$SkillExecuteResultCopyWithImpl<_SkillExecuteResult>(this, _$identity);

@override
Map<String, dynamic> toJson() {
  return _$SkillExecuteResultToJson(this, );
}

@override
bool operator ==(Object other) {
    return identical(this, other) || (other.runtimeType == runtimeType&&other is _SkillExecuteResult&&(identical(other.output, output) || other.output == output)&&(identical(other.success, success) || other.success == success)&&(identical(other.error, error) || other.error == error));
}

@JsonKey(includeFromJson: false, includeToJson: false)
@override
int get hashCode {
    return Object.hash(runtimeType,output,success,error);
}

@override
String toString() {
    return 'SkillExecuteResult(output: $output, success: $success, error: $error)';
}


}

/// @nodoc
abstract mixin class _$SkillExecuteResultCopyWith<$Res> implements $SkillExecuteResultCopyWith<$Res> {
  factory _$SkillExecuteResultCopyWith(_SkillExecuteResult value, $Res Function(_SkillExecuteResult) _then) = __$SkillExecuteResultCopyWithImpl;
@override @useResult
$Res call({
 String output, bool success, String? error
});




}
/// @nodoc
class __$SkillExecuteResultCopyWithImpl<$Res>
    implements _$SkillExecuteResultCopyWith<$Res> {
  __$SkillExecuteResultCopyWithImpl(this._self, this._then);

  final _SkillExecuteResult _self;
  final $Res Function(_SkillExecuteResult) _then;

/// Create a copy of SkillExecuteResult
/// with the given fields replaced by the non-null parameter values.
@override @pragma('vm:prefer-inline') $Res call({Object? output = null,Object? success = null,Object? error = freezed,}) {
  return _then(_SkillExecuteResult(
output: null == output ? _self.output : output // ignore: cast_nullable_to_non_nullable
as String,success: null == success ? _self.success : success // ignore: cast_nullable_to_non_nullable
as bool,error: freezed == error ? _self.error : error // ignore: cast_nullable_to_non_nullable
as String?,
  ));
}


}

// dart format on
