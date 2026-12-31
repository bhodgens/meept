// GENERATED CODE - DO NOT MODIFY BY HAND

part of 'api_models.dart';

// **************************************************************************
// JsonSerializableGenerator
// **************************************************************************

_$ChatMessageImpl _$$ChatMessageImplFromJson(Map<String, dynamic> json) =>
    _$ChatMessageImpl(
      id: json['id'] as String,
      role: json['role'] as String,
      content: json['content'] as String,
      timestamp: DateTime.parse(json['timestamp'] as String),
      sessionId: json['session_id'] as String?,
      toolCalls: _toolCallsFromJson(json['tool_calls'] as List?),
      parts:
          (json['parts'] as List<dynamic>?)
              ?.map((e) => ChatMessagePart.fromJson(e as Map<String, dynamic>))
              .toList() ??
          const [],
      turnId: json['turn_id'] as String? ?? '',
      taskId: json['task_id'] as String? ?? '',
      intentType: json['intent_type'] as String? ?? '',
      handlerCase: json['handler_case'] as String? ?? '',
      classifiedBy: json['classified_by'] as String? ?? '',
      suggestedMode: json['suggested_mode'] as String? ?? '',
    );

Map<String, dynamic> _$$ChatMessageImplToJson(_$ChatMessageImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'role': instance.role,
      'content': instance.content,
      'timestamp': instance.timestamp.toIso8601String(),
      'session_id': instance.sessionId,
      'tool_calls': _toolCallsToJson(instance.toolCalls),
      'parts': instance.parts,
      'turn_id': instance.turnId,
      'task_id': instance.taskId,
      'intent_type': instance.intentType,
      'handler_case': instance.handlerCase,
      'classified_by': instance.classifiedBy,
      'suggested_mode': instance.suggestedMode,
    };

_$DetectionContextImpl _$$DetectionContextImplFromJson(
  Map<String, dynamic> json,
) => _$DetectionContextImpl(
  cwd: json['cwd'] as String?,
  detectedProjectId: json['detected_project_id'] as String?,
  cliArgs: (json['cli_args'] as List<dynamic>?)
      ?.map((e) => e as String)
      .toList(),
);

Map<String, dynamic> _$$DetectionContextImplToJson(
  _$DetectionContextImpl instance,
) => <String, dynamic>{
  'cwd': instance.cwd,
  'detected_project_id': instance.detectedProjectId,
  'cli_args': instance.cliArgs,
};

_$SessionImpl _$$SessionImplFromJson(Map<String, dynamic> json) =>
    _$SessionImpl(
      id: json['id'] as String,
      title: json['name'] as String,
      description: json['description'] as String?,
      conversationId: json['conversation_id'] as String?,
      createdAt: DateTime.parse(json['created_at'] as String),
      lastActivity: json['last_activity'] == null
          ? null
          : DateTime.parse(json['last_activity'] as String),
      attachedClients: (json['attached_clients'] as List<dynamic>?)
          ?.map((e) => e as String)
          .toList(),
      designation: _parseDesignation(json['designation']),
      archived: json['archived'] as bool? ?? false,
      projectId: json['project_id'] as String?,
      projectPath: json['project_path'] as String?,
      origin: json['origin'] as String? ?? '',
      employeeId: json['employee_id'] as String? ?? '',
      agents:
          (json['agents'] as List<dynamic>?)
              ?.map((e) => e as String)
              .toList() ??
          const <String>[],
      worktreeId: json['worktree_id'] as String?,
      worktreePath: json['worktree_path'] as String?,
      detectionContext: json['detection_context'] == null
          ? null
          : DetectionContext.fromJson(
              json['detection_context'] as Map<String, dynamic>,
            ),
      leafMessageId: (json['leaf_message_id'] as num?)?.toInt(),
      parentSessionId: json['parent_session_id'] as String? ?? '',
      parentKind: json['parent_kind'] as String? ?? '',
      parentMessageId: (json['parent_message_id'] as num?)?.toInt() ?? 0,
      messageCount: (json['message_count'] as num?)?.toInt(),
    );

Map<String, dynamic> _$$SessionImplToJson(_$SessionImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'name': instance.title,
      'description': instance.description,
      'conversation_id': instance.conversationId,
      'created_at': instance.createdAt.toIso8601String(),
      'last_activity': instance.lastActivity?.toIso8601String(),
      'attached_clients': instance.attachedClients,
      'designation': _serializeDesignation(instance.designation),
      'archived': instance.archived,
      'project_id': instance.projectId,
      'project_path': instance.projectPath,
      'origin': instance.origin,
      'employee_id': instance.employeeId,
      'agents': instance.agents,
      'worktree_id': instance.worktreeId,
      'worktree_path': instance.worktreePath,
      'detection_context': instance.detectionContext,
      'leaf_message_id': instance.leafMessageId,
      'parent_session_id': instance.parentSessionId,
      'parent_kind': instance.parentKind,
      'parent_message_id': instance.parentMessageId,
      'message_count': instance.messageCount,
    };

_$TaskImpl _$$TaskImplFromJson(Map<String, dynamic> json) => _$TaskImpl(
  id: json['id'] as String,
  title: json['name'] as String,
  description: json['description'] as String,
  status: json['state'] as String,
  agentId: json['agent_id'] as String?,
  sessionId: json['session_id'] as String?,
  createdAt: DateTime.parse(json['created_at'] as String),
  updatedAt: json['updated_at'] == null
      ? null
      : DateTime.parse(json['updated_at'] as String),
  completedAt: json['completed_at'] == null
      ? null
      : DateTime.parse(json['completed_at'] as String),
  metadata: json['metadata'] as Map<String, dynamic>?,
  totalJobs: (json['total_jobs'] as num?)?.toInt(),
  completedJobs: (json['completed_jobs'] as num?)?.toInt(),
  failedJobs: (json['failed_jobs'] as num?)?.toInt(),
  steps: (json['steps'] as List<dynamic>?)
      ?.map((e) => TaskStep.fromJson(e as Map<String, dynamic>))
      .toList(),
  projectDir: json['project_dir'] as String?,
  goalId: json['goal_id'] as String?,
  tokenUsage: (json['token_usage'] as num?)?.toInt(),
  linkedSessions: (json['linked_sessions'] as List<dynamic>?)
      ?.map((e) => e as String)
      .toList(),
  planId: json['plan_id'] as String?,
  planName: json['plan_name'] as String?,
  startedAt: json['started_at'] == null
      ? null
      : DateTime.parse(json['started_at'] as String),
);

Map<String, dynamic> _$$TaskImplToJson(_$TaskImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'name': instance.title,
      'description': instance.description,
      'state': instance.status,
      'agent_id': instance.agentId,
      'session_id': instance.sessionId,
      'created_at': instance.createdAt.toIso8601String(),
      'updated_at': instance.updatedAt?.toIso8601String(),
      'completed_at': instance.completedAt?.toIso8601String(),
      'metadata': instance.metadata,
      'total_jobs': instance.totalJobs,
      'completed_jobs': instance.completedJobs,
      'failed_jobs': instance.failedJobs,
      'steps': instance.steps,
      'project_dir': instance.projectDir,
      'goal_id': instance.goalId,
      'token_usage': instance.tokenUsage,
      'linked_sessions': instance.linkedSessions,
      'plan_id': instance.planId,
      'plan_name': instance.planName,
      'started_at': instance.startedAt?.toIso8601String(),
    };

_$TaskStepImpl _$$TaskStepImplFromJson(Map<String, dynamic> json) =>
    _$TaskStepImpl(
      id: json['id'] as String,
      taskId: json['task_id'] as String,
      description: json['description'] as String,
      status: json['state'] as String,
      output: json['result'] as String?,
      createdAt: json['created_at'] == null
          ? null
          : DateTime.parse(json['created_at'] as String),
    );

Map<String, dynamic> _$$TaskStepImplToJson(_$TaskStepImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'task_id': instance.taskId,
      'description': instance.description,
      'state': instance.status,
      'result': instance.output,
      'created_at': instance.createdAt?.toIso8601String(),
    };

_$VoiceLegImpl _$$VoiceLegImplFromJson(Map<String, dynamic> json) =>
    _$VoiceLegImpl(
      leg: json['leg'] as String? ?? '',
      ttsVoice: json['tts_voice'] as String? ?? '',
      haru: json['haru'] as bool?,
    );

Map<String, dynamic> _$$VoiceLegImplToJson(_$VoiceLegImpl instance) =>
    <String, dynamic>{
      'leg': instance.leg,
      'tts_voice': instance.ttsVoice,
      'haru': instance.haru,
    };

_$AgentImpl _$$AgentImplFromJson(Map<String, dynamic> json) => _$AgentImpl(
  id: json['id'] as String,
  name: json['name'] as String,
  description: json['description'] as String? ?? '',
  enabled: json['enabled'] as bool? ?? true,
  prompt: json['prompt'] as String?,
  frontmatter: json['frontmatter'] as Map<String, dynamic>?,
  type: json['type'] as String? ?? '',
  status: json['status'] as String? ?? '',
  role: json['role'] as String? ?? '',
  activeCount: (json['active_count'] as num?)?.toInt() ?? 0,
  dailyCostCents: (json['daily_cost_cents'] as num?)?.toInt() ?? 0,
  executorAgent: json['executor_agent'] as String? ?? '',
  driftScore: (json['drift_score'] as num?)?.toDouble() ?? 0.0,
  findingsCount: (json['findings_count'] as num?)?.toInt() ?? 0,
  lastInvocation: json['last_invocation'] == null
      ? null
      : DateTime.parse(json['last_invocation'] as String),
  voiceLegs:
      (json['voice_legs'] as List<dynamic>?)
          ?.map((e) => VoiceLeg.fromJson(e as Map<String, dynamic>))
          .toList() ??
      const [],
);

Map<String, dynamic> _$$AgentImplToJson(_$AgentImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'name': instance.name,
      'description': instance.description,
      'enabled': instance.enabled,
      'prompt': instance.prompt,
      'frontmatter': instance.frontmatter,
      'type': instance.type,
      'status': instance.status,
      'role': instance.role,
      'active_count': instance.activeCount,
      'daily_cost_cents': instance.dailyCostCents,
      'executor_agent': instance.executorAgent,
      'drift_score': instance.driftScore,
      'findings_count': instance.findingsCount,
      'last_invocation': instance.lastInvocation?.toIso8601String(),
      'voice_legs': instance.voiceLegs,
    };

_$JobImpl _$$JobImplFromJson(Map<String, dynamic> json) => _$JobImpl(
  id: json['id'] as String,
  type: json['type'] as String,
  status: json['state'] as String,
  agentId: json['agent_id'] as String?,
  payload: json['payload'] as Map<String, dynamic>?,
  createdAt: DateTime.parse(json['created_at'] as String),
  completedAt: json['completed_at'] == null
      ? null
      : DateTime.parse(json['completed_at'] as String),
  retryCount: (json['retry_count'] as num?)?.toInt() ?? 0,
  error: json['error'] as String?,
);

Map<String, dynamic> _$$JobImplToJson(_$JobImpl instance) => <String, dynamic>{
  'id': instance.id,
  'type': instance.type,
  'state': instance.status,
  'agent_id': instance.agentId,
  'payload': instance.payload,
  'created_at': instance.createdAt.toIso8601String(),
  'completed_at': instance.completedAt?.toIso8601String(),
  'retry_count': instance.retryCount,
  'error': instance.error,
};

_$SkillImpl _$$SkillImplFromJson(Map<String, dynamic> json) => _$SkillImpl(
  slug: json['slug'] as String,
  name: json['name'] as String,
  description: json['description'] as String,
  category: json['category'] as String? ?? '',
  capabilities:
      (json['capabilities'] as List<dynamic>?)
          ?.map((e) => e as String)
          .toList() ??
      const [],
  tags:
      (json['tags'] as List<dynamic>?)?.map((e) => e as String).toList() ??
      const [],
  enabled: json['enabled'] as bool? ?? true,
);

Map<String, dynamic> _$$SkillImplToJson(_$SkillImpl instance) =>
    <String, dynamic>{
      'slug': instance.slug,
      'name': instance.name,
      'description': instance.description,
      'category': instance.category,
      'capabilities': instance.capabilities,
      'tags': instance.tags,
      'enabled': instance.enabled,
    };

_$MetricsSnapshotImpl _$$MetricsSnapshotImplFromJson(
  Map<String, dynamic> json,
) => _$MetricsSnapshotImpl(
  timestamp: DateTime.parse(json['timestamp'] as String),
  activeAgents: (json['active_agents'] as num?)?.toInt() ?? 0,
  requestsPerSec: (json['requests_per_sec'] as num?)?.toDouble() ?? 0.0,
  tokenUsageRate: (json['token_usage_rate'] as num?)?.toDouble() ?? 0.0,
  queueDepth: (json['queue_depth'] as num?)?.toInt() ?? 0,
  totalSessions: (json['total_sessions'] as num?)?.toInt() ?? 0,
  totalJobs: (json['total_jobs'] as num?)?.toInt() ?? 0,
  runningJobs: (json['running_jobs'] as num?)?.toInt() ?? 0,
  pendingJobs: (json['pending_jobs'] as num?)?.toInt() ?? 0,
  version: json['version'] as String? ?? '',
  metadata: json['metadata'] as Map<String, dynamic>?,
);

Map<String, dynamic> _$$MetricsSnapshotImplToJson(
  _$MetricsSnapshotImpl instance,
) => <String, dynamic>{
  'timestamp': instance.timestamp.toIso8601String(),
  'active_agents': instance.activeAgents,
  'requests_per_sec': instance.requestsPerSec,
  'token_usage_rate': instance.tokenUsageRate,
  'queue_depth': instance.queueDepth,
  'total_sessions': instance.totalSessions,
  'total_jobs': instance.totalJobs,
  'running_jobs': instance.runningJobs,
  'pending_jobs': instance.pendingJobs,
  'version': instance.version,
  'metadata': instance.metadata,
};

_$PlanImpl _$$PlanImplFromJson(Map<String, dynamic> json) => _$PlanImpl(
  id: json['id'] as String,
  title: json['title'] as String,
  description: json['description'] as String? ?? '',
  filePath: json['file_path'] as String? ?? '',
  projectID: json['project_id'] as String?,
  state: json['state'] as String,
  createdAt: DateTime.parse(json['created_at'] as String),
  updatedAt: DateTime.parse(json['updated_at'] as String),
  approvedAt: json['approved_at'] == null
      ? null
      : DateTime.parse(json['approved_at'] as String),
  confirmedAt: json['confirmed_at'] == null
      ? null
      : DateTime.parse(json['confirmed_at'] as String),
  approvedBy: json['approved_by'] as String?,
  confirmedBy: json['confirmed_by'] as String?,
  taskID: json['task_id'] as String?,
  sourceSession: json['source_session'] as String?,
  goalId: json['goal_id'] as String?,
  revisionCount: (json['revision_count'] as num?)?.toInt() ?? 0,
  worktreePath: json['worktree_path'] as String?,
  worktreeBranch: json['worktree_branch'] as String?,
  phases:
      (json['phases'] as List<dynamic>?)
          ?.map((e) => PlanPhase.fromJson(e as Map<String, dynamic>))
          .toList() ??
      const [],
);

Map<String, dynamic> _$$PlanImplToJson(_$PlanImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'title': instance.title,
      'description': instance.description,
      'file_path': instance.filePath,
      'project_id': instance.projectID,
      'state': instance.state,
      'created_at': instance.createdAt.toIso8601String(),
      'updated_at': instance.updatedAt.toIso8601String(),
      'approved_at': instance.approvedAt?.toIso8601String(),
      'confirmed_at': instance.confirmedAt?.toIso8601String(),
      'approved_by': instance.approvedBy,
      'confirmed_by': instance.confirmedBy,
      'task_id': instance.taskID,
      'source_session': instance.sourceSession,
      'goal_id': instance.goalId,
      'revision_count': instance.revisionCount,
      'worktree_path': instance.worktreePath,
      'worktree_branch': instance.worktreeBranch,
      'phases': instance.phases,
    };

_$PlanPhaseImpl _$$PlanPhaseImplFromJson(Map<String, dynamic> json) =>
    _$PlanPhaseImpl(
      id: json['id'] as String,
      planID: json['plan_id'] as String,
      name: json['name'] as String,
      sequence: (json['sequence'] as num).toInt(),
      totalSteps: (json['total_steps'] as num?)?.toInt() ?? 0,
      completedSteps: (json['completed_steps'] as num?)?.toInt() ?? 0,
      failedSteps: (json['failed_steps'] as num?)?.toInt() ?? 0,
      state: json['state'] as String,
      produces:
          (json['produces'] as List<dynamic>?)
              ?.map((e) => PlanArtifact.fromJson(e as Map<String, dynamic>))
              .toList() ??
          const [],
      consumes:
          (json['consumes'] as List<dynamic>?)
              ?.map((e) => PlanArtifact.fromJson(e as Map<String, dynamic>))
              .toList() ??
          const [],
    );

Map<String, dynamic> _$$PlanPhaseImplToJson(_$PlanPhaseImpl instance) =>
    <String, dynamic>{
      'id': instance.id,
      'plan_id': instance.planID,
      'name': instance.name,
      'sequence': instance.sequence,
      'total_steps': instance.totalSteps,
      'completed_steps': instance.completedSteps,
      'failed_steps': instance.failedSteps,
      'state': instance.state,
      'produces': instance.produces,
      'consumes': instance.consumes,
    };

_$PlanArtifactImpl _$$PlanArtifactImplFromJson(Map<String, dynamic> json) =>
    _$PlanArtifactImpl(
      name: json['name'] as String,
      kind: json['kind'] as String,
      description: json['description'] as String? ?? '',
      required: json['required'] as bool? ?? false,
    );

Map<String, dynamic> _$$PlanArtifactImplToJson(_$PlanArtifactImpl instance) =>
    <String, dynamic>{
      'name': instance.name,
      'kind': instance.kind,
      'description': instance.description,
      'required': instance.required,
    };

_$SearchResultsImpl _$$SearchResultsImplFromJson(Map<String, dynamic> json) =>
    _$SearchResultsImpl(
      results:
          (json['results'] as List<dynamic>?)
              ?.map((e) => SearchResultItem.fromJson(e as Map<String, dynamic>))
              .toList() ??
          const [],
    );

Map<String, dynamic> _$$SearchResultsImplToJson(_$SearchResultsImpl instance) =>
    <String, dynamic>{'results': instance.results};

_$SearchResultItemImpl _$$SearchResultItemImplFromJson(
  Map<String, dynamic> json,
) => _$SearchResultItemImpl(
  type: $enumDecode(_$SearchResultTypeEnumMap, json['type']),
  id: json['id'] as String,
  title: json['title'] as String,
  snippet: json['snippet'] as String? ?? '',
  relevance: (json['relevance'] as num?)?.toDouble() ?? 0.0,
  sessionId: json['session_id'] as String? ?? '',
);

Map<String, dynamic> _$$SearchResultItemImplToJson(
  _$SearchResultItemImpl instance,
) => <String, dynamic>{
  'type': _$SearchResultTypeEnumMap[instance.type]!,
  'id': instance.id,
  'title': instance.title,
  'snippet': instance.snippet,
  'relevance': instance.relevance,
  'session_id': instance.sessionId,
};

const _$SearchResultTypeEnumMap = {
  SearchResultType.session: 'session',
  SearchResultType.message: 'message',
  SearchResultType.task: 'task',
  SearchResultType.memory: 'memory',
  SearchResultType.plan: 'plan',
};

_$SemanticSearchResultsImpl _$$SemanticSearchResultsImplFromJson(
  Map<String, dynamic> json,
) => _$SemanticSearchResultsImpl(
  results:
      (json['results'] as List<dynamic>?)
          ?.map((e) => SearchResultItem.fromJson(e as Map<String, dynamic>))
          .toList() ??
      const [],
  mode: json['mode'] as String? ?? 'semantic',
  err: json['err'] as String? ?? '',
);

Map<String, dynamic> _$$SemanticSearchResultsImplToJson(
  _$SemanticSearchResultsImpl instance,
) => <String, dynamic>{
  'results': instance.results,
  'mode': instance.mode,
  'err': instance.err,
};

_$BranchInfoImpl _$$BranchInfoImplFromJson(Map<String, dynamic> json) =>
    _$BranchInfoImpl(
      name: json['name'] as String,
      isCurrent: json['is_current'] as bool? ?? false,
      isHead: json['is_head'] as bool? ?? false,
    );

Map<String, dynamic> _$$BranchInfoImplToJson(_$BranchInfoImpl instance) =>
    <String, dynamic>{
      'name': instance.name,
      'is_current': instance.isCurrent,
      'is_head': instance.isHead,
    };

_$SkillFormFieldImpl _$$SkillFormFieldImplFromJson(Map<String, dynamic> json) =>
    _$SkillFormFieldImpl(
      name: json['name'] as String,
      label: json['label'] as String,
      type: json['type'] as String? ?? 'text',
      required: json['required'] as bool? ?? false,
      defaultValue: json['default_value'] as String?,
      options:
          (json['options'] as List<dynamic>?)
              ?.map((e) => e as String)
              .toList() ??
          const [],
    );

Map<String, dynamic> _$$SkillFormFieldImplToJson(
  _$SkillFormFieldImpl instance,
) => <String, dynamic>{
  'name': instance.name,
  'label': instance.label,
  'type': instance.type,
  'required': instance.required,
  'default_value': instance.defaultValue,
  'options': instance.options,
};

_$SkillUiDescriptorImpl _$$SkillUiDescriptorImplFromJson(
  Map<String, dynamic> json,
) => _$SkillUiDescriptorImpl(
  uiType: json['ui_type'] as String? ?? 'form',
  formFields:
      (json['form_fields'] as List<dynamic>?)
          ?.map((e) => SkillFormField.fromJson(e as Map<String, dynamic>))
          .toList() ??
      const [],
  actions: (json['actions'] as List<dynamic>?)
      ?.map((e) => e as String)
      .toList(),
);

Map<String, dynamic> _$$SkillUiDescriptorImplToJson(
  _$SkillUiDescriptorImpl instance,
) => <String, dynamic>{
  'ui_type': instance.uiType,
  'form_fields': instance.formFields,
  'actions': instance.actions,
};

_$SkillExecuteResultImpl _$$SkillExecuteResultImplFromJson(
  Map<String, dynamic> json,
) => _$SkillExecuteResultImpl(
  output: json['output'] as String,
  success: json['success'] as bool,
  error: json['error'] as String?,
);

Map<String, dynamic> _$$SkillExecuteResultImplToJson(
  _$SkillExecuteResultImpl instance,
) => <String, dynamic>{
  'output': instance.output,
  'success': instance.success,
  'error': instance.error,
};
