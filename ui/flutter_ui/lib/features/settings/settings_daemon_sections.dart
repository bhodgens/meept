import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/loading.dart';
import 'discard_edits_dialog.dart';
import 'json5_ish.dart';
import 'session_aging_card.dart';
import 'settings_mcp_section.dart';
import 'settings_model.dart';
import 'settings_models_section.dart';
import 'settings_row.dart';
import 'settings_surface_state.dart';
import 'setup_section.dart';
import '../../widgets/command_menu.dart';

/// Daemon-side settings sections (C1/C3): orchestrator, session aging,
/// config files, users.
///
/// Every row key here is a plain id without dots, so the hub treats the rows
/// as display only and the section bodies own their own load/save behaviour:
///   * `orchestrator` groups every daemon orchestrator field (all 24 top-level
///     fields of OrchestratorConfig, nested blocks included) under its topic
///     cards and saves the whole typed block through
///     `PUT /api/v1/config/orchestrator`.
///   * `mcp` lists the configured mcp client servers and owns add, edit,
///     toggle and delete through the `/api/v1/mcp/servers` routes.
///   * `config files` shows four file cards whose raw JSON5 editor stays
///     collapsed behind an `edit raw` control; nothing raw renders until the
///     disclosure is tapped.
///   * `users` shows the read-only multi-user status row read from the
///     daemon main config.
List<SettingsSection> daemonSettingsSections() {
  return <SettingsSection>[
    SettingsSection(
      id: 'orchestrator',
      icon: Icons.account_tree_outlined,
      label: 'orchestrator',
      help: 'planner limits, handoff and thresholds (daemon config)',
      topics: _orchestratorTopics(),
      bodyBuilder: (context) => const _OrchestratorBody(),
    ),
    SettingsSection(
      id: 'session-aging',
      icon: Icons.hourglass_bottom_outlined,
      label: 'session aging',
      help: 'global retention policy for archived sessions and members',
      bodyBuilder: (context) => const SessionAgingCard(),
    ),
    SettingsSection(
      id: 'models',
      icon: Icons.memory_outlined,
      label: 'models',
      help:
          'default model slots, model aliases and provider overview from '
          'models.json5',
      bodyBuilder: (context) => const ModelsSection(),
    ),
    SettingsSection(
      id: 'mcp',
      icon: Icons.hub_outlined,
      label: 'mcp servers',
      help: 'connected mcp client servers: enable, add, edit and remove them',
      bodyBuilder: (context) => const McpServersSection(),
    ),
    SettingsSection(
      id: 'files',
      icon: Icons.description_outlined,
      label: 'config files',
      help: 'raw file editing for advanced use',
      advanced: true,
      topics: <SettingTopic>[
        SettingTopic(
          title: 'raw editors',
          help:
              'raw json5 files. hidden by default so syntax does not clutter '
              'the settings surface',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'files-client',
              label: 'client.json5',
              help:
                  'the raw client config file on this machine. edit it only '
                  'when you know the keys',
              hint: 'this client: rendering, chat, speech, keybindings',
              kind: SettingKind.file,
              rowBuilder: (context) => const _ConfigFileCard(
                kind: _ConfigFileKind.client,
                name: 'client.json5',
                hint: 'this client: rendering, chat, speech, keybindings',
                help:
                    'the raw client config file on this machine. edit it only '
                    'when you know the keys',
              ),
            ),
            SettingRowSpec(
              key: 'files-models',
              label: 'models.json5',
              help:
                  'the raw model aliases and defaults file. edit it only when '
                  'you know the keys',
              hint: 'model aliases and defaults',
              kind: SettingKind.file,
              rowBuilder: (context) => const _ConfigFileCard(
                kind: _ConfigFileKind.models,
                name: 'models.json5',
                hint: 'model aliases and defaults',
                help:
                    'the raw model aliases and defaults file. edit it only '
                    'when you know the keys',
              ),
            ),
            SettingRowSpec(
              key: 'files-menubar',
              label: 'menubar.json5',
              help:
                  'the raw menu bar items file for the desktop tray menu. '
                  'edit it only when you know the keys',
              hint: 'menu bar items',
              kind: SettingKind.file,
              rowBuilder: (context) => const _ConfigFileCard(
                kind: _ConfigFileKind.menubar,
                name: 'menubar.json5',
                hint: 'menu bar items',
                help:
                    'the raw menu bar items file for the desktop tray menu. '
                    'edit it only when you know the keys',
              ),
            ),
            SettingRowSpec(
              key: 'files-meept',
              label: 'meept.json5',
              help:
                  'the daemon main config file. reads and writes are accepted '
                  'from the same host (loopback), or from authenticated '
                  'remote clients when '
                  'transport.http.allow_remote_config=true',
              hint:
                  'daemon main config; loopback only unless '
                  'transport.http.allow_remote_config=true',
              kind: SettingKind.file,
              rowBuilder: (context) => const _ConfigFileCard(
                kind: _ConfigFileKind.main,
                name: 'meept.json5',
                hint:
                    'daemon main config; loopback only unless '
                    'transport.http.allow_remote_config=true',
                help:
                    'the daemon main config file. reads and writes are '
                    'accepted from the same host (loopback), or from '
                    'authenticated remote clients when '
                    'transport.http.allow_remote_config=true',
              ),
            ),
          ],
        ),
      ],
    ),
    SettingsSection(
      id: 'users',
      icon: Icons.people_outline,
      label: 'users',
      help: 'multi-user status (awareness only)',
      topics: <SettingTopic>[
        SettingTopic(
          title: 'multi-user',
          help: 'per-user keys and auth',
          rows: <SettingRowSpec>[
            SettingRowSpec(
              key: 'users-multi_user',
              label: 'multi-user',
              help:
                  'shows whether multi-user auth is on. user management still '
                  'runs from the command line on the daemon host',
              hint: 'daemon multi-user auth state',
              kind: SettingKind.status,
              rowBuilder: (context) => const _UsersStatusRow(),
            ),
          ],
        ),
      ],
    ),
    SettingsSection(
      id: 'setup',
      icon: Icons.rocket_launch_outlined,
      label: 'setup',
      help:
          'guided setup for this instance: model source, provider key, '
          'exposure, plan preview and verify',
      bodyBuilder: (context) => const SetupSection(),
    ),
  ];
}

// ===== orchestrator =====

/// Strips the SDK exception wrapper so error copy shows the daemon message.
String _friendlyError(Object error) {
  if (error is SdkApiException) return error.message;
  return error.toString().replaceFirst('SdkApiException: ', '');
}

/// Reads a dot-separated field path out of the orchestrator block.
dynamic _orchGetPath(Map<String, dynamic> block, String path) {
  dynamic current = block;
  for (final part in path.split('.')) {
    if (current is! Map) return null;
    current = current[part];
  }
  return current;
}

Map<String, dynamic> _orchDeepCopy(Map<dynamic, dynamic> map) {
  final out = <String, dynamic>{};
  map.forEach((key, value) {
    out['$key'] = _orchDeepCopyValue(value);
  });
  return out;
}

dynamic _orchDeepCopyValue(dynamic value) {
  if (value is Map) return _orchDeepCopy(value);
  if (value is List) return value.map(_orchDeepCopyValue).toList();
  return value;
}

/// Writes a dot-separated field path into the orchestrator block, creating
/// nested maps on the way so nested daemon blocks round-trip as maps.
void _orchSetPath(Map<String, dynamic> block, String path, dynamic value) {
  final parts = path.split('.');
  Map<String, dynamic> current = block;
  for (var i = 0; i < parts.length - 1; i++) {
    final key = parts[i];
    final next = current[key];
    if (next is Map) {
      final copy = next is Map<String, dynamic> ? next : _orchDeepCopy(next);
      current[key] = copy;
      current = copy;
    } else {
      final copy = <String, dynamic>{};
      current[key] = copy;
      current = copy;
    }
  }
  current[parts.last] = value;
}

/// Formats Go time.Duration nanoseconds as seconds for editing: whole
/// seconds without a decimal point, fractional seconds otherwise.
String _orchFormatSeconds(int nanoseconds) {
  if (nanoseconds % 1000000000 == 0) return '${nanoseconds ~/ 1000000000}';
  return (nanoseconds / 1000000000).toString();
}

/// One orchestrator field: the row key is a plain id, [configKey] is the
/// daemon's field path inside the orchestrator block (dot separated for
/// nested blocks; never rendered).
class _OrchField {
  const _OrchField({
    required this.rowKey,
    required this.configKey,
    required this.label,
    required this.help,
    required this.hint,
    required this.kind,
    this.isDouble = false,
    this.isDuration = false,
    this.options = const <String>[],
    required this.defaultValue,
  });

  final String rowKey;
  final String configKey;
  final String label;
  final String help;
  final String hint;
  final SettingKind kind;
  final bool isDouble;

  /// Go `time.Duration` field: the daemon serialises it as integer
  /// nanoseconds over JSON, so the field renders and edits seconds and
  /// converts back to integer nanoseconds exactly.
  final bool isDuration;

  /// Choice options for [SettingKind.choice] rows.
  final List<String> options;

  /// Daemon default mirrored from `internal/config/schema_defaults.go`
  /// (`Orchestrator: OrchestratorConfig{...}`). Hydrated when a partial GET
  /// response omits the key so the field renders the value the daemon would
  /// use, clean and valid, instead of an empty dirty error field (issue #346).
  final dynamic defaultValue;
}

class _OrchTopicSpec {
  const _OrchTopicSpec({
    required this.title,
    required this.help,
    required this.fields,
  });

  final String title;
  final String help;
  final List<_OrchField> fields;
}

const List<_OrchTopicSpec> _orchTopics = <_OrchTopicSpec>[
  _OrchTopicSpec(
    title: 'planner limits',
    help: 'step caps for one planning run',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-max_plan_steps',
        configKey: 'max_plan_steps',
        label: 'max plan steps',
        hint: 'planner step cap',
        help:
            'maximum steps the planner may take for one plan. higher values '
            'allow deeper plans and cost more tokens',
        kind: SettingKind.number,
        defaultValue: 10,
      ),
      _OrchField(
        rowKey: 'orch-max_research_steps',
        configKey: 'max_research_steps',
        label: 'max research steps',
        hint: 'research steps allowed per plan',
        help:
            'how many research or lookup steps the planner may run before it '
            'must write the plan',
        kind: SettingKind.number,
        defaultValue: 3,
      ),
      _OrchField(
        rowKey: 'orch-planner_timeout',
        configKey: 'planner_timeout',
        label: 'planner timeout',
        hint: 'seconds before the planner is stopped',
        help:
            'wall-clock limit for one planning run. when it expires the run '
            'stops and keeps what it has',
        kind: SettingKind.number,
        defaultValue: 120,
      ),
      _OrchField(
        rowKey: 'orch-max_steps_per_phase',
        configKey: 'max_steps_per_phase',
        label: 'max steps per phase',
        hint: 'steps allowed inside one phase',
        help:
            'caps the work inside a single phase so one phase cannot grow '
            'unbounded',
        kind: SettingKind.number,
        defaultValue: 8,
      ),
      _OrchField(
        rowKey: 'orch-max_phases',
        configKey: 'max_phases',
        label: 'max phases',
        hint: 'phases allowed in one plan',
        help: 'upper limit on the number of phases a plan may contain',
        kind: SettingKind.number,
        defaultValue: 12,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'handoff',
    help: 'how work passes to the next step or agent',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-max_handoff_steps',
        configKey: 'max_handoff_steps',
        label: 'max handoff steps',
        hint: 'steps allowed after a handoff',
        help:
            'how many steps the receiving side may take before the handoff is '
            'considered stalled',
        kind: SettingKind.number,
        defaultValue: 0,
      ),
      _OrchField(
        rowKey: 'orch-handoff_use_amendment',
        configKey: 'handoff_use_amendment',
        label: 'handoff uses amendment',
        hint: 'pass the amendment note with the handoff',
        help:
            'when on, the amendment text is included in the handoff context. '
            'turn off to send only the original task',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'thresholds',
    help:
        'confidence and budget limits (0.0 to 1.0 for the two ambiguity '
        'values)',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-ambiguity_threshold',
        configKey: 'ambiguity_threshold',
        label: 'ambiguity threshold',
        hint: 'ask a question when confidence is below this value (0.0 to 1.0)',
        help:
            'between 0 and 1. the planner asks you a question when its '
            'confidence is below this number. lower values mean fewer questions',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.6,
      ),
      _OrchField(
        rowKey: 'orch-interview_ambiguity_threshold',
        configKey: 'interview_ambiguity_threshold',
        label: 'interview ambiguity threshold',
        hint: 'same test for the interview step (0.0 to 1.0)',
        help:
            'between 0 and 1. used while the planner interviews you before '
            'writing the plan',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.6,
      ),
      _OrchField(
        rowKey: 'orch-token_budget_alert',
        configKey: 'token_budget_alert',
        label: 'token budget alert',
        hint: 'warn when a run passes this token count',
        help:
            'a soft warning line. when a run uses more tokens than this, the '
            'run is flagged for attention. it does not stop the run',
        kind: SettingKind.number,
        defaultValue: 5000,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'replan and approval',
    help: 'replan budget, retry sweep and the step approval gate',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-max_replan_extensions',
        configKey: 'max_replan_extensions',
        label: 'max replan extensions',
        hint: 'extra replan budget per task',
        help:
            'caps how many extra replans the progress loop may grant for one '
            'task. total replans stay within the iteration cap plus this '
            'number. zero turns extensions off',
        kind: SettingKind.number,
        defaultValue: 2,
      ),
      _OrchField(
        rowKey: 'orch-step_retry_interval',
        configKey: 'step_retry_interval',
        label: 'step retry interval',
        hint: 'seconds between retry sweeps for blocked steps',
        help:
            'how often ready steps blocked on a full semaphore are retried, '
            'in seconds. zero turns the retry sweep off',
        kind: SettingKind.number,
        defaultValue: 15,
      ),
      _OrchField(
        rowKey: 'orch-task_approval_step_threshold',
        configKey: 'task_approval_step_threshold',
        label: 'task approval step threshold',
        hint: 'planned steps that trigger approval',
        help:
            'plans with at least this many steps ask for approval before they '
            'start. zero turns the approval gate off',
        kind: SettingKind.number,
        defaultValue: 5,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'classifier',
    help: 'intent classifier failure and routing shortcuts',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-classifier_fail_fast',
        configKey: 'classifier_fail_fast',
        label: 'classifier fail fast',
        hint: 'fail the turn instead of rotating aliases',
        help:
            'when on, a classifier error fails the turn right away instead of '
            'rotating to weaker alias models. use it to make classifier '
            'failures visible while testing',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-classifier_boot_fail_fast',
        configKey: 'classifier_boot_fail_fast',
        label: 'classifier boot fail fast',
        hint: 'stop startup when a local classifier is unhealthy',
        help:
            'when on, a local classifier model that is not healthy at daemon '
            'start stops the daemon. turn off when the classifier endpoint is '
            'started outside the daemon',
        kind: SettingKind.toggle,
        defaultValue: true,
      ),
      _OrchField(
        rowKey: 'orch-trivial_fast_lane',
        configKey: 'trivial_fast_lane',
        label: 'trivial fast lane',
        hint: 'answer simple questions without the task machinery',
        help:
            'when on, simple questions and arithmetic go straight to a brief '
            'chat reply without creating a task',
        kind: SettingKind.toggle,
        defaultValue: true,
      ),
      _OrchField(
        rowKey: 'orch-session_state_upgrade',
        configKey: 'classifier.session_state_upgrade',
        label: 'session state upgrade',
        hint: 'upgrade a boundary verdict when the session has active work',
        help:
            'when on, a boundary verdict upgrades to quickplan if the session '
            'already holds an approved or running plan or active tracked '
            'tasks. session evidence never downgrades a verdict',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'prefilter',
    help: 'stage 0 embedding prefilter that can route before the model call',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-prefilter-enabled',
        configKey: 'classifier_prefilter.enabled',
        label: 'prefilter enabled',
        hint: 'route confident inputs without the classifier model call',
        help:
            'turns on the embedding prefilter. when the centroids file is '
            'missing the prefilter stays inert and every input goes through '
            'the model chain',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-base_url',
        configKey: 'classifier_prefilter.base_url',
        label: 'embeddings base url',
        hint: 'openai compatible embeddings endpoint',
        help:
            'root url of an openai compatible embeddings endpoint, for example '
            'http://127.0.0.1:8090/v1. required when the prefilter is on',
        kind: SettingKind.text,
        defaultValue: '',
      ),
      _OrchField(
        rowKey: 'orch-prefilter-model',
        configKey: 'classifier_prefilter.model',
        label: 'embeddings model',
        hint: 'model id sent to the embeddings endpoint',
        help: 'model name the embeddings endpoint serves',
        kind: SettingKind.text,
        defaultValue: '',
      ),
      _OrchField(
        rowKey: 'orch-prefilter-dimension',
        configKey: 'classifier_prefilter.dimension',
        label: 'embedding dimension',
        hint: 'expected embedding size; zero skips the check',
        help:
            'expected size of one embedding vector. zero disables the '
            'dimension check',
        kind: SettingKind.number,
        defaultValue: 0,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-threshold',
        configKey: 'classifier_prefilter.threshold',
        label: 'route threshold',
        hint: 'minimum cosine similarity for a direct route',
        help:
            'minimum cosine similarity to route without the model chain. zero '
            'uses the built-in default of 0.70. the centroid head ignores '
            'this value',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.7,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-head',
        configKey: 'classifier_prefilter.head',
        label: 'decision head',
        hint: 'knn vote or centroid gate',
        help:
            'knn uses the five nearest neighbours unanimity vote. centroid '
            'uses per-intent centroid scores with the floor and margin below',
        kind: SettingKind.choice,
        options: <String>['knn', 'centroid'],
        defaultValue: 'knn',
      ),
      _OrchField(
        rowKey: 'orch-prefilter-centroid_floor',
        configKey: 'classifier_prefilter.centroid_floor',
        label: 'centroid floor',
        hint: 'minimum centroid score to route',
        help:
            'minimum centroid score to route in centroid mode. zero uses the '
            'built-in default of 0.60',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.6,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-centroid_margin',
        configKey: 'classifier_prefilter.centroid_margin',
        label: 'centroid margin',
        hint: 'minimum gap between the top two centroid scores',
        help:
            'minimum gap between the top two centroid scores to route in '
            'centroid mode. zero uses the built-in default of 0.030',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.03,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-assert_only',
        configKey: 'classifier_prefilter.assert_only',
        label: 'assert only',
        hint: 'log the verdict but always fall through to the model chain',
        help:
            'turns the prefilter into a silent observer. it still runs and '
            'logs its verdict but every input goes through the normal chain',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-centroids_path',
        configKey: 'classifier_prefilter.centroids_path',
        label: 'centroids file',
        hint: 'empty uses the default centroids path',
        help:
            'path to the centroid store file. leave empty to use the default '
            'centroids file in the daemon home directory',
        kind: SettingKind.text,
        defaultValue: '',
      ),
      _OrchField(
        rowKey: 'orch-prefilter-timeout_seconds',
        configKey: 'classifier_prefilter.timeout_seconds',
        label: 'embeddings timeout',
        hint: 'seconds before the embeddings call is abandoned',
        help:
            'limits each embeddings call in seconds. zero uses the built-in '
            'default of 2 seconds. a timeout falls through to the model chain',
        kind: SettingKind.number,
        defaultValue: 2,
      ),
      _OrchField(
        rowKey: 'orch-prefilter-veto_path',
        configKey: 'classifier_prefilter.veto_path',
        label: 'veto model file',
        hint: 'empty disables the veto check',
        help:
            'path to the tfidf veto model. when set and loadable, a direct '
            'route needs the veto model to agree with the winning intent',
        kind: SettingKind.text,
        defaultValue: '',
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'session drift',
    help: 'temporal anomaly check on the per-session embedding stream',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-drift-enabled',
        configKey: 'session_drift.enabled',
        label: 'drift detection enabled',
        hint: 'watch sessions for sudden topic drift',
        help:
            'turns on the session drift detector. it watches the embedding '
            'stream of a session and raises a signal when the current window '
            'deviates from the earlier trajectory',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-drift-window_size',
        configKey: 'session_drift.window_size',
        label: 'drift window size',
        hint: 'turns in the rolling embedding window; zero uses the default',
        help:
            'length of the rolling embedding window in turns. zero uses the '
            'built-in default',
        kind: SettingKind.number,
        defaultValue: 0,
      ),
      _OrchField(
        rowKey: 'orch-drift-threshold',
        configKey: 'session_drift.threshold',
        label: 'drift threshold',
        hint: 'anomaly score above which drift is signaled',
        help:
            'anomaly score above which drift is signaled. zero uses the '
            'built-in default',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.0,
      ),
      _OrchField(
        rowKey: 'orch-drift-log_only',
        configKey: 'session_drift.log_only',
        label: 'drift log only',
        hint: 'log the signal without changing routing',
        help:
            'when on, drift is only logged and never changes routing. turn '
            'off to let the dispatcher act on drift signals',
        kind: SettingKind.toggle,
        defaultValue: true,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'burst detection',
    help: 'temporal anomaly check on the per-session tool outcome stream',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-burst-enabled',
        configKey: 'burst_detection.enabled',
        label: 'burst detection enabled',
        hint: 'watch sessions for sudden failure bursts',
        help:
            'turns on the tool failure burst detector. it watches resolved '
            'outcomes and raises a signal when the failure pattern shifts',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-burst-window_size',
        configKey: 'burst_detection.window_size',
        label: 'burst window size',
        hint: 'turns in the rolling outcome window; zero uses the default',
        help:
            'length of the rolling outcome window in turns. zero uses the '
            'built-in default',
        kind: SettingKind.number,
        defaultValue: 0,
      ),
      _OrchField(
        rowKey: 'orch-burst-threshold',
        configKey: 'burst_detection.threshold',
        label: 'burst threshold',
        hint: 'anomaly score above which a burst is signaled',
        help:
            'anomaly score above which a burst is signaled. zero uses the '
            'built-in default',
        kind: SettingKind.number,
        isDouble: true,
        defaultValue: 0.0,
      ),
      _OrchField(
        rowKey: 'orch-burst-log_only',
        configKey: 'burst_detection.log_only',
        label: 'burst log only',
        hint: 'log the signal without triggering replans',
        help:
            'when on, bursts are only logged and never trigger replans. turn '
            'off to let the dispatcher act on bursts',
        kind: SettingKind.toggle,
        defaultValue: true,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'turn watchdog',
    help: 'liveness reaper for submitted turns that stop making progress',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-watchdog-enabled',
        configKey: 'turn_watchdog.enabled',
        label: 'watchdog enabled',
        hint: 'reap turns that stopped making progress',
        help:
            'when on, a periodic pass marks submitted turns that stopped '
            'making progress as failed so no turn waits forever',
        kind: SettingKind.toggle,
        defaultValue: true,
      ),
      _OrchField(
        rowKey: 'orch-watchdog-interval_seconds',
        configKey: 'turn_watchdog.interval_seconds',
        label: 'watchdog interval',
        hint: 'seconds between reap passes',
        help:
            'how often the reaper runs, in seconds. zero uses the built-in '
            'default of 30 seconds',
        kind: SettingKind.number,
        defaultValue: 30,
      ),
      _OrchField(
        rowKey: 'orch-watchdog-stale_after_seconds',
        configKey: 'turn_watchdog.stale_after_seconds',
        label: 'stale after',
        hint: 'seconds without progress before a turn is reaped',
        help:
            'how long a turn may go without progress before it is reaped as '
            'failed. zero uses the built-in default of 600 seconds',
        kind: SettingKind.number,
        defaultValue: 600,
      ),
    ],
  ),
  _OrchTopicSpec(
    title: 'sync chat',
    help: 'legacy blocking chat opt-in and its wait limits',
    fields: <_OrchField>[
      _OrchField(
        rowKey: 'orch-sync_chat_enabled',
        configKey: 'sync_chat_enabled',
        label: 'sync chat enabled',
        hint: 'block chat submits until the turn finishes',
        help:
            'when on, task turns block the chat call until they finish or hit '
            'the wait limit. off is the normal async mode where results '
            'arrive when the turn terminates',
        kind: SettingKind.toggle,
        defaultValue: false,
      ),
      _OrchField(
        rowKey: 'orch-sync_wait_stall',
        configKey: 'sync_wait_stall',
        label: 'sync wait stall',
        hint: 'inactivity window in seconds; zero keeps stall detection on',
        help:
            'bounds the legacy sync wait by inactivity, in seconds. zero '
            'keeps stall detection on with the max wait as the hard cap. a '
            'negative value selects the fixed 110 second wait instead. the '
            'daemon stores this value as nanoseconds',
        kind: SettingKind.number,
        isDouble: true,
        isDuration: true,
        defaultValue: 0,
      ),
      _OrchField(
        rowKey: 'orch-sync_wait_max',
        configKey: 'sync_wait_max',
        label: 'sync wait max',
        hint: 'hard cap for the sync wait in seconds',
        help:
            'hard elapsed cap for the legacy sync wait, in seconds. the wait '
            'returns the degraded reply at this cap even if the task keeps '
            'making progress. the daemon stores this value as nanoseconds',
        kind: SettingKind.number,
        isDouble: true,
        isDuration: true,
        defaultValue: 1800000000000,
      ),
    ],
  ),
];

List<_OrchField> get _allOrchFields => <_OrchField>[
  for (final topic in _orchTopics) ...topic.fields,
];

List<SettingTopic> _orchestratorTopics() {
  return <SettingTopic>[
    for (final topic in _orchTopics)
      SettingTopic(
        title: topic.title,
        help: topic.help,
        rows: <SettingRowSpec>[
          for (final field in topic.fields)
            SettingRowSpec(
              key: field.rowKey,
              label: field.label,
              help: field.help,
              hint: field.hint,
              kind: field.kind,
            ),
        ],
      ),
  ];
}

/// Orchestrator section body: three topic cards of typed rows plus a save
/// control that appears only when edits differ from the loaded block.
///
/// Loads the typed block with `GET /api/v1/config/orchestrator` and writes the
/// whole typed block (int, double, bool preserved) with
/// `PUT /api/v1/config/orchestrator`. Invalid numeric input shows an inline
/// error and blocks the save.
class _OrchestratorBody extends ConsumerStatefulWidget {
  const _OrchestratorBody();

  @override
  ConsumerState<_OrchestratorBody> createState() => _OrchestratorBodyState();
}

class _OrchestratorBodyState extends ConsumerState<_OrchestratorBody> {
  late final SdkApiClient _client;
  late final SettingsNestedDirtyTracker _dirtyTracker;
  final Map<String, TextEditingController> _controllers =
      <String, TextEditingController>{};
  final Map<String, bool> _bools = <String, bool>{};
  final Map<String, String> _choices = <String, String>{};

  Map<String, dynamic> _original = <String, dynamic>{};
  bool _loading = true;
  bool _saving = false;
  String? _loadError;
  String? _saveError;
  String? _notice;

  static const String _dirtySource = 'orchestrator';

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _dirtyTracker = ref.read(settingsNestedDirtyProvider);
    _load();
  }

  @override
  void dispose() {
    _dirtyTracker.setDirty(_dirtySource, false);
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    super.dispose();
  }

  void _notifyDirty() {
    _dirtyTracker.setDirty(_dirtySource, _isDirty());
  }

  String _formatFieldValue(_OrchField field, dynamic value) {
    if (field.isDuration) {
      if (value is num) return _orchFormatSeconds(value.toInt());
      final parsed = value == null ? null : num.tryParse('$value');
      if (parsed != null) return _orchFormatSeconds(parsed.toInt());
      return '';
    }
    if (value == null) return '';
    return '$value';
  }

  void _applyBlock(Map<String, dynamic> block) {
    // A partial payload (a key omitted or null) hydrates the field's daemon
    // default instead of rendering an empty field that is both invalid and
    // immediately dirty (issue #346). Nested daemon blocks are hydrated leaf
    // by leaf and unknown block keys are preserved.
    final hydrated = _orchDeepCopy(block);
    for (final field in _allOrchFields) {
      if (_orchGetPath(hydrated, field.configKey) == null) {
        _orchSetPath(hydrated, field.configKey, field.defaultValue);
      }
    }
    _original = hydrated;
    for (final field in _allOrchFields) {
      final value = _orchGetPath(hydrated, field.configKey);
      if (field.kind == SettingKind.toggle) {
        _bools[field.configKey] = value == true;
      } else if (field.kind == SettingKind.choice) {
        final text = value == null ? '' : '$value';
        _choices[field.configKey] = text.isEmpty
            ? '${field.defaultValue}'
            : text;
      } else {
        final text = _formatFieldValue(field, value);
        final existing = _controllers[field.configKey];
        if (existing != null) {
          existing.text = text;
        } else {
          _controllers[field.configKey] = TextEditingController(text: text);
        }
      }
    }
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _loadError = null;
      _notice = null;
    });
    _dirtyTracker.setDirty(_dirtySource, false);
    try {
      final block = await _client.getOrchestratorConfig();
      if (!mounted) return;
      setState(() {
        _applyBlock(block);
        _loading = false;
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _loadError = _friendlyError(e);
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    }
  }

  String? _fieldError(_OrchField field) {
    if (field.kind == SettingKind.toggle ||
        field.kind == SettingKind.choice ||
        field.kind == SettingKind.text) {
      return null;
    }
    final text = _controllers[field.configKey]?.text.trim() ?? '';
    if (text.isEmpty) return 'enter a number';
    if (field.isDouble || field.isDuration) {
      return double.tryParse(text) == null ? 'enter a number' : null;
    }
    return int.tryParse(text) == null ? 'enter a whole number' : null;
  }

  /// The value a field currently edits, in the daemon's JSON type (nested
  /// blocks' durations convert seconds back to integer nanoseconds).
  dynamic _editedValue(_OrchField field) {
    if (field.kind == SettingKind.toggle) {
      return _bools[field.configKey] ?? false;
    }
    if (field.kind == SettingKind.choice) {
      return _choices[field.configKey] ?? '${field.defaultValue}';
    }
    if (field.kind == SettingKind.text) {
      return _controllers[field.configKey]?.text ?? '';
    }
    final text = _controllers[field.configKey]?.text.trim() ?? '';
    if (field.isDuration) {
      final seconds = double.tryParse(text);
      if (seconds == null) return null;
      return (seconds * 1000000000).round();
    }
    if (field.isDouble) return double.tryParse(text);
    return int.tryParse(text);
  }

  bool _fieldDirty(_OrchField field) {
    final original = _orchGetPath(_original, field.configKey);
    final edited = _editedValue(field);
    if (field.kind == SettingKind.toggle) {
      return (edited == true) != (original == true);
    }
    if (field.kind == SettingKind.choice) {
      // The daemon zero value for head is empty and normalizes to knn; show
      // the default as clean instead of dirty.
      final originalText = '${original ?? ''}';
      final normalized = originalText.isEmpty
          ? '${field.defaultValue}'
          : originalText;
      return '$edited' != normalized;
    }
    if (field.kind == SettingKind.text) {
      return '$edited' != '${original ?? ''}';
    }
    if (edited == null || original is! num) return true;
    if (field.isDouble || field.isDuration) {
      return (edited as num).toDouble() != original.toDouble();
    }
    return (edited as num).toInt() != original.toInt();
  }

  bool _isDirty() {
    for (final field in _allOrchFields) {
      if (_fieldDirty(field)) return true;
    }
    return false;
  }

  void _onEdited() {
    setState(() {
      _saveError = null;
      _notice = null;
    });
    _notifyDirty();
  }

  Map<String, dynamic>? _buildPayload() {
    final payload = _orchDeepCopy(_original);
    for (final field in _allOrchFields) {
      final value = _editedValue(field);
      if (value == null) return null;
      _orchSetPath(payload, field.configKey, value);
    }
    return payload;
  }

  Future<void> _save() async {
    final invalid = _allOrchFields.where((f) => _fieldError(f) != null);
    if (invalid.isNotEmpty) {
      setState(() {
        _saveError = 'invalid numeric value in one or more fields';
        _notice = null;
      });
      return;
    }
    final payload = _buildPayload();
    if (payload == null) {
      setState(() {
        _saveError = 'invalid numeric value in one or more fields';
        _notice = null;
      });
      return;
    }
    setState(() {
      _saving = true;
      _saveError = null;
      _notice = null;
    });
    try {
      final saved = await _client.saveOrchestratorConfig(payload);
      if (!mounted) return;
      setState(() {
        _saving = false;
        _applyBlock(saved);
        _notice = 'orchestrator settings saved';
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _saveError = _friendlyError(e);
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    if (_loading) {
      return Padding(
        padding: const EdgeInsets.symmetric(vertical: 24),
        child: Row(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            // ignore: prefer_const_constructors
            InlineSpinner(size: 14),
            const SizedBox(width: 8),
            Text(
              'loading orchestrator settings...',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11.5,
              ),
            ),
          ],
        ),
      );
    }
    if (_loadError != null) {
      return Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            'could not load orchestrator settings: $_loadError',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.error,
              fontSize: 11.5,
            ),
          ),
          const SizedBox(height: 8),
          OutlinedButton(
            onPressed: _load,
            child: Text(
              'retry',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 11,
              ),
            ),
          ),
        ],
      );
    }
    final dirty = _isDirty();
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < _orchTopics.length; i++) ...[
          if (i > 0) const SizedBox(height: 12),
          _buildTopicCard(_orchTopics[i]),
        ],
        if (dirty || _saveError != null || _notice != null) ...[
          const SizedBox(height: 12),
          _buildSaveRow(dirty),
        ],
      ],
    );
  }

  Widget _buildTopicCard(_OrchTopicSpec topic) {
    final palette = CyberpunkColors.active;
    return Container(
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(6),
      ),
      clipBehavior: Clip.antiAlias,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Container(
            padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
            decoration: BoxDecoration(
              border: Border(bottom: BorderSide(color: palette.border)),
            ),
            child: Row(
              children: [
                Text(
                  topic.title,
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    letterSpacing: 0.2,
                  ),
                ),
                const SizedBox(width: 8),
                InfoTip(message: topic.help),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    topic.help,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ),
          for (final field in topic.fields) _buildRow(field),
        ],
      ),
    );
  }

  Widget _buildRow(_OrchField field) {
    final dirty = _fieldDirty(field);
    final Widget trailing;
    switch (field.kind) {
      case SettingKind.toggle:
        trailing = _buildSwitch(field);
      case SettingKind.choice:
        trailing = _buildChoiceField(field);
      case SettingKind.text:
        trailing = _buildTextField(field);
      case SettingKind.number:
      case SettingKind.secret:
      case SettingKind.status:
      case SettingKind.action:
      case SettingKind.file:
        trailing = _buildNumberField(field);
    }
    return SettingsRow(
      key: ValueKey('settings-row-${field.rowKey}'),
      label: field.label,
      help: field.help,
      hint: field.hint,
      dirty: dirty,
      trailing: trailing,
    );
  }

  Widget _buildSwitch(_OrchField field) {
    final palette = CyberpunkColors.active;
    return Switch(
      key: ValueKey('orch-field-${field.rowKey}'),
      value: _bools[field.configKey] ?? false,
      onChanged: (value) {
        setState(() => _bools[field.configKey] = value);
        _onEdited();
      },
      activeTrackColor: palette.primary.withValues(alpha: 0.35),
      activeThumbColor: palette.primary,
      inactiveThumbColor: palette.textMuted,
      inactiveTrackColor: palette.surfaceAlt,
    );
  }

  Widget _buildChoiceField(_OrchField field) {
    final current = _choices[field.configKey] ?? '${field.defaultValue}';
    final options = <String>[
      if (!field.options.contains(current)) current,
      ...field.options,
    ];
    return MeeptSelect<String>(
      key: ValueKey('orch-field-${field.rowKey}'),
      value: current,
      options: [
        for (final option in options)
          MeeptMenuOption<String>(value: option, label: option),
      ],
      onSelected: (value) {
        setState(() => _choices[field.configKey] = value);
        _onEdited();
      },
    );
  }

  Widget _buildTextField(_OrchField field) {
    final palette = CyberpunkColors.active;
    return SizedBox(
      width: 210,
      child: TextField(
        key: ValueKey('orch-field-${field.rowKey}'),
        controller: _controllers[field.configKey],
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textPrimary,
          fontSize: 11,
        ),
        decoration: InputDecoration(
          isDense: true,
          contentPadding: const EdgeInsets.symmetric(
            horizontal: 9,
            vertical: 8,
          ),
          filled: true,
          fillColor: palette.background,
          enabledBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.border),
          ),
          focusedBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.primary),
          ),
        ),
        onChanged: (_) => _onEdited(),
      ),
    );
  }

  Widget _buildNumberField(_OrchField field) {
    final palette = CyberpunkColors.active;
    final error = _fieldError(field);
    return SizedBox(
      width: 110,
      child: TextField(
        key: ValueKey('orch-field-${field.rowKey}'),
        controller: _controllers[field.configKey],
        textAlign: TextAlign.right,
        keyboardType: TextInputType.numberWithOptions(
          decimal: field.isDouble || field.isDuration,
        ),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.textPrimary,
          fontSize: 11,
        ),
        decoration: InputDecoration(
          isDense: true,
          contentPadding: const EdgeInsets.symmetric(
            horizontal: 9,
            vertical: 8,
          ),
          filled: true,
          fillColor: palette.background,
          errorText: error,
          errorStyle: CyberpunkTypography.bodySmall.copyWith(
            color: palette.error,
            fontSize: 9.5,
          ),
          enabledBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.border),
          ),
          focusedBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.primary),
          ),
          errorBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.error),
          ),
          focusedErrorBorder: OutlineInputBorder(
            borderRadius: BorderRadius.circular(6),
            borderSide: BorderSide(color: palette.error),
          ),
        ),
        onChanged: (_) => _onEdited(),
      ),
    );
  }

  Widget _buildSaveRow(bool dirty) {
    final palette = CyberpunkColors.active;
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: palette.surface.withValues(alpha: 0.96),
        border: Border.all(color: palette.primary),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (_saveError != null) ...[
            Text(
              _saveError!,
              key: const ValueKey('orch-save-error'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.error,
                fontSize: 11,
              ),
            ),
            const SizedBox(height: 6),
          ],
          if (_notice != null) ...[
            Text(
              _notice!,
              key: const ValueKey('orch-save-notice'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.success,
                fontSize: 11,
              ),
            ),
            const SizedBox(height: 6),
          ],
          Row(
            children: [
              Text(
                dirty ? 'unsaved orchestrator changes' : 'orchestrator ready',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: dirty ? palette.primary : palette.textMuted,
                  fontSize: 11,
                ),
              ),
              const Spacer(),
              if (dirty)
                FilledButton(
                  key: const ValueKey('orch-save'),
                  onPressed: _saving ? null : _save,
                  style: FilledButton.styleFrom(
                    backgroundColor: palette.primary,
                    foregroundColor: palette.background,
                    padding: const EdgeInsets.symmetric(
                      horizontal: 12,
                      vertical: 6,
                    ),
                    shape: RoundedRectangleBorder(
                      borderRadius: BorderRadius.circular(6),
                    ),
                  ),
                  child: Text(
                    _saving ? 'saving...' : 'save',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.background,
                      fontSize: 11,
                      fontWeight: FontWeight.w600,
                    ),
                  ),
                ),
            ],
          ),
        ],
      ),
    );
  }
}

// ===== config files =====

enum _ConfigFileKind { client, models, menubar, main }

/// Hint shown when the daemon answers 403 to a config/main request: the
/// default gate admits loopback only, so an off-host client learns which
/// daemon flag opens the route to authenticated remote clients.
const String _offhostConfigHint =
    'remote clients need transport.http.allow_remote_config=true in '
    'meept.json5 on the daemon host, then restart the daemon';

bool _isForbidden(Object error) =>
    error is SdkApiException && error.statusCode == 403;

/// One config file card: a file header with an `edit raw` disclosure. The raw
/// editor text field is not in the tree until the disclosure is tapped.
class _ConfigFileCard extends ConsumerStatefulWidget {
  const _ConfigFileCard({
    required this.kind,
    required this.name,
    required this.hint,
    required this.help,
  });

  final _ConfigFileKind kind;
  final String name;
  final String hint;
  final String help;

  @override
  ConsumerState<_ConfigFileCard> createState() => _ConfigFileCardState();
}

class _ConfigFileCardState extends ConsumerState<_ConfigFileCard> {
  late final SdkApiClient _client;
  late final SettingsNestedDirtyTracker _dirtyTracker;
  final TextEditingController _controller = TextEditingController();

  bool _open = false;
  bool _loading = false;
  bool _saving = false;
  bool _readOnly = false;
  String? _error;
  String? _notice;
  String? _loaded;
  String? _path;

  String get _dirtySource => 'config-file-${widget.kind.name}';

  bool get _dirty => _open && !_loading && _controller.text != (_loaded ?? '');

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _dirtyTracker = ref.read(settingsNestedDirtyProvider);
  }

  @override
  void dispose() {
    _dirtyTracker.setDirty(_dirtySource, false);
    _controller.dispose();
    super.dispose();
  }

  void _notifyDirty() {
    _dirtyTracker.setDirty(_dirtySource, _dirty);
  }

  Future<void> _toggle() async {
    if (_open) {
      if (_dirty) {
        final discard = await showDiscardEditsDialog(
          context,
          message:
              'you have unsaved changes in ${widget.name}. hiding the raw '
              'editor discards them.',
        );
        if (!discard || !mounted) return;
        _controller.text = _loaded ?? '';
      }
      setState(() {
        _open = false;
        _error = null;
        _notice = null;
      });
      _notifyDirty();
      return;
    }
    setState(() {
      _open = true;
      _loading = true;
      _error = null;
      _notice = null;
    });
    _notifyDirty();
    await _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
      _notice = null;
    });
    _dirtyTracker.setDirty(_dirtySource, false);
    try {
      var content = '';
      var writable = true;
      String? path;
      switch (widget.kind) {
        case _ConfigFileKind.client:
          content = await _client.getClientConfig();
        case _ConfigFileKind.models:
          content = await _client.getModelsConfig();
        case _ConfigFileKind.menubar:
          content = await _client.getMenubarConfig();
        case _ConfigFileKind.main:
          final file = await _client.getMainConfig();
          content = file.content;
          writable = file.writable;
          path = file.path;
      }
      if (!mounted) return;
      setState(() {
        _controller.text = content;
        _loaded = content;
        _readOnly = !writable;
        _path = path;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = _loadErrorFor(e);
      });
    }
    _notifyDirty();
  }

  String _loadErrorFor(Object e) {
    if (widget.kind == _ConfigFileKind.main && _isForbidden(e)) {
      return 'the daemon serves meept.json5 only to the same host '
          '(loopback). $_offhostConfigHint';
    }
    return _friendlyError(e);
  }

  Future<void> _reloadFromDaemon() async {
    if (_dirty) {
      final discard = await showDiscardEditsDialog(
        context,
        message:
            'reloading fetches ${widget.name} from the daemon again and '
            'discards the edits you have not saved.',
        confirmLabel: 'discard and reload',
      );
      if (!discard || !mounted) return;
    }
    await _load();
  }

  Future<void> _save() async {
    final text = _controller.text;
    setState(() {
      _saving = true;
      _error = null;
      _notice = null;
    });
    try {
      switch (widget.kind) {
        case _ConfigFileKind.client:
          await _client.saveClientConfig(text);
        case _ConfigFileKind.models:
          await _client.saveModelsConfig(text);
        case _ConfigFileKind.menubar:
          await _client.saveMenubarConfig(text);
        case _ConfigFileKind.main:
          await _client.saveMainConfig(text);
      }
      if (!mounted) return;
      setState(() {
        _saving = false;
        _loaded = text;
        _notice = widget.kind == _ConfigFileKind.main
            ? 'saved to ${_path ?? 'the main config file'}. '
                  'restart the daemon to load the change.'
            : 'saved ${widget.name}';
      });
      _notifyDirty();
      if (widget.kind == _ConfigFileKind.client) {
        // Raw save replaces the whole client file; refresh the shared store so
        // the structured sections and live providers show the saved values.
        await ref.read(clientConfigProvider.notifier).load();
      }
    } on SdkApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = _saveErrorFor(e);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _error = 'save failed: ${_friendlyError(e)}';
      });
    }
  }

  String _saveErrorFor(SdkApiException e) {
    if (widget.kind != _ConfigFileKind.main) {
      return 'save failed: ${e.message}';
    }
    if (e.statusCode == 400) {
      // The daemon's json5 parser message, verbatim, so the user can see the
      // exact line/column it rejected.
      return 'the daemon rejected the json5: ${e.message}';
    }
    if (e.statusCode == 403) {
      return 'the daemon accepts config writes only from the same host '
          '(loopback), so meept.json5 cannot be saved from this gui. '
          '$_offhostConfigHint. your edits are still here.';
    }
    return 'save failed: ${e.message}';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final dirty = _dirty;
    return Container(
      key: ValueKey('config-file-${widget.kind.name}'),
      padding: const EdgeInsets.fromLTRB(14, 10, 14, 10),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.55)),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            children: [
              Text(
                widget.name,
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: palette.textPrimary,
                ),
              ),
              const SizedBox(width: 6),
              InfoTip(message: widget.help),
              const SizedBox(width: 10),
              Expanded(
                child: Text(
                  widget.hint,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10.5,
                  ),
                ),
              ),
              const SizedBox(width: 10),
              OutlinedButton(
                key: ValueKey('config-file-raw-${widget.kind.name}'),
                onPressed: _toggle,
                style: OutlinedButton.styleFrom(
                  foregroundColor: palette.textPrimary,
                  side: BorderSide(color: palette.border),
                  padding: const EdgeInsets.symmetric(
                    horizontal: 10,
                    vertical: 6,
                  ),
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(6),
                  ),
                ),
                child: Text(
                  _open ? 'hide raw' : 'edit raw',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                  ),
                ),
              ),
            ],
          ),
          if (_open) ...[
            const SizedBox(height: 8),
            if (_loading)
              Row(
                children: [
                  // ignore: prefer_const_constructors
                  InlineSpinner(size: 12),
                  const SizedBox(width: 8),
                  Text(
                    'loading ${widget.name}...',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ],
              )
            else ...[
              if (_error != null) ...[
                Text(
                  _error!,
                  key: ValueKey('config-file-error-${widget.kind.name}'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.error,
                    fontSize: 11,
                  ),
                ),
                const SizedBox(height: 6),
              ],
              if (_notice != null) ...[
                Text(
                  _notice!,
                  key: ValueKey('config-file-notice-${widget.kind.name}'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.success,
                    fontSize: 11,
                  ),
                ),
                const SizedBox(height: 6),
              ],
              if (_readOnly) ...[
                Text(
                  'this file is read only on the daemon host, so it cannot '
                  'be saved from here',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.warning,
                    fontSize: 11,
                  ),
                ),
                const SizedBox(height: 6),
              ],
              TextField(
                key: ValueKey('config-file-raw-text-${widget.kind.name}'),
                controller: _controller,
                minLines: 8,
                maxLines: 18,
                style: CyberpunkTypography.code.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                onChanged: (_) {
                  setState(() {
                    _error = null;
                    _notice = null;
                  });
                  _notifyDirty();
                },
                decoration: InputDecoration(
                  isDense: true,
                  contentPadding: const EdgeInsets.all(10),
                  filled: true,
                  fillColor: palette.background,
                  enabledBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: palette.border),
                  ),
                  focusedBorder: OutlineInputBorder(
                    borderRadius: BorderRadius.circular(6),
                    borderSide: BorderSide(color: palette.primary),
                  ),
                ),
              ),
              const SizedBox(height: 8),
              Row(
                children: [
                  if (dirty)
                    Text(
                      'unsaved changes',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.primary,
                        fontSize: 11,
                      ),
                    ),
                  const Spacer(),
                  if (_error != null)
                    TextButton(
                      onPressed: _loading ? null : _reloadFromDaemon,
                      child: Text(
                        'reload from daemon',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 11,
                        ),
                      ),
                    ),
                  const SizedBox(width: 6),
                  FilledButton(
                    key: ValueKey('config-file-save-${widget.kind.name}'),
                    onPressed: (_saving || _readOnly) ? null : _save,
                    style: FilledButton.styleFrom(
                      backgroundColor: palette.primary,
                      foregroundColor: palette.background,
                      padding: const EdgeInsets.symmetric(
                        horizontal: 12,
                        vertical: 6,
                      ),
                      shape: RoundedRectangleBorder(
                        borderRadius: BorderRadius.circular(6),
                      ),
                    ),
                    child: Text(
                      _saving ? 'saving...' : 'save',
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.background,
                        fontSize: 11,
                        fontWeight: FontWeight.w600,
                      ),
                    ),
                  ),
                ],
              ),
            ],
          ],
        ],
      ),
    );
  }
}

// ===== users =====

/// Read-only multi-user status row driven by `multiuser.enabled` in the
/// daemon main config (one read on mount, no polling).
class _UsersStatusRow extends ConsumerStatefulWidget {
  const _UsersStatusRow();

  @override
  ConsumerState<_UsersStatusRow> createState() => _UsersStatusRowState();
}

class _UsersStatusRowState extends ConsumerState<_UsersStatusRow> {
  late final SdkApiClient _client;

  bool _loading = true;
  bool? _multiUserEnabled;
  String _failure = '';

  @override
  void initState() {
    super.initState();
    _client = ref.read(sdkClientProvider);
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _failure = '';
    });
    try {
      final file = await _client.getMainConfig();
      if (!mounted) return;
      final cfg = decodeJson5Object(file.content);
      final mu = cfg['multiuser'];
      setState(() {
        _loading = false;
        _multiUserEnabled = mu is Map && mu['enabled'] == true;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _multiUserEnabled = null;
        _failure = _isForbidden(e) ? _offhostConfigHint : _friendlyError(e);
      });
    }
  }

  String _friendlyError(Object error) {
    if (error is SdkApiException) return error.message;
    return error.toString().replaceFirst('SdkApiException: ', '');
  }

  String get _statusText {
    if (_loading) return 'unknown';
    return switch (_multiUserEnabled) {
      true => 'on',
      false => 'off',
      null => 'unknown',
    };
  }

  String get _hint {
    if (_loading) return 'checking the daemon main config file...';
    if (_failure.isNotEmpty) {
      return 'could not read the daemon main config file: $_failure';
    }
    return switch (_multiUserEnabled) {
      true => 'multi-user auth is on. each user signs in with their own key',
      false =>
        'multi-user auth is off. turn it on in the daemon config file and '
            'restart the daemon',
      null => 'could not read the daemon main config file',
    };
  }

  Color _statusColor() {
    final palette = CyberpunkColors.active;
    if (_loading) return palette.textMuted;
    return switch (_multiUserEnabled) {
      true => palette.success,
      false => palette.textMuted,
      null => palette.error,
    };
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return SettingsRow(
      key: const ValueKey('settings-row-users-multi_user'),
      label: 'multi-user',
      help:
          'shows whether multi-user auth is on. user management still runs '
          'from the command line on the daemon host',
      hint: _hint,
      trailing: Row(
        mainAxisSize: MainAxisSize.min,
        children: [
          Container(
            key: const ValueKey('users-multi_user-status'),
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
            decoration: BoxDecoration(
              border: Border.all(color: _statusColor()),
              borderRadius: BorderRadius.circular(3),
            ),
            child: Text(
              _statusText,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: _statusColor(),
                fontSize: 10.5,
              ),
            ),
          ),
          const SizedBox(width: 6),
          if (_loading)
            // ignore: prefer_const_constructors
            InlineSpinner(size: 12)
          else
            IconButton(
              visualDensity: VisualDensity.compact,
              iconSize: 14,
              tooltip: 'refresh the multi-user status',
              padding: EdgeInsets.zero,
              constraints: const BoxConstraints(),
              icon: Icon(Icons.refresh, size: 14, color: palette.primary),
              onPressed: _load,
            ),
        ],
      ),
    );
  }
}
