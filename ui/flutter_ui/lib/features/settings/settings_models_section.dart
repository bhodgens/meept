import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/app_palette.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/loading.dart';
import 'settings_row.dart';
import 'settings_surface_state.dart';

/// Strips the SDK exception wrapper so error copy shows the daemon message.
String _friendlyError(Object error) {
  if (error is SdkApiException) return error.message;
  return error.toString().replaceFirst('SdkApiException: ', '');
}

Map<String, dynamic> _deepCopyMap(Map<dynamic, dynamic> source) {
  final out = <String, dynamic>{};
  source.forEach((key, value) {
    out['$key'] = value is Map
        ? _deepCopyMap(value)
        : value is List
        ? value.map((item) => item is Map ? _deepCopyMap(item) : item).toList()
        : value;
  });
  return out;
}

List<String> _stringListOf(dynamic value) {
  if (value is List) {
    return value
        .map((item) => '$item'.trim())
        .where((item) => item.isNotEmpty)
        .toList(growable: false);
  }
  if (value is String) return _splitList(value);
  return const <String>[];
}

List<String> _splitList(String text) {
  return text
      .split(',')
      .map((part) => part.trim())
      .where((part) => part.isNotEmpty)
      .toList(growable: false);
}

String _listText(dynamic value) => _stringListOf(value).join(', ');

String _listKey(List<String> items) => items.join('\u0000');

num _numOf(dynamic value, {num fallback = 0}) {
  if (value is num) return value;
  if (value is String) {
    final text = value.trim();
    final asInt = int.tryParse(text);
    if (asInt != null) return asInt;
    final asDouble = double.tryParse(text);
    if (asDouble != null) return asDouble;
  }
  return fallback;
}

int _intOf(dynamic value, {int fallback = 0}) {
  if (value is int) return value;
  if (value is num) return value.toInt();
  if (value is String) return int.tryParse(value.trim()) ?? fallback;
  return fallback;
}

String _numText(dynamic value) {
  if (value == null) return '0';
  if (value is int) return '$value';
  if (value is num) {
    if (value == value.roundToDouble()) return '${value.toInt()}';
    return '$value';
  }
  return '$value';
}

num? _parseNum(String text) {
  final trimmed = text.trim();
  if (trimmed.isEmpty) return null;
  final asInt = int.tryParse(trimmed);
  if (asInt != null) return asInt;
  return double.tryParse(trimmed);
}

String _priceGroupOf(dynamic value) {
  final raw = '${value ?? ''}'.trim();
  if (raw == 'free' || raw == 'paid' || raw == 'premium') return raw;
  return '';
}

enum _SlotKind { text, number, toggle, list }

class _SlotSpec {
  const _SlotSpec({
    required this.key,
    required this.label,
    required this.help,
    required this.hint,
    required this.kind,
  });

  final String key;
  final String label;
  final String help;
  final String hint;
  final _SlotKind kind;
}

const String _modelRefHint = 'provider/model or alias name';

const List<_SlotSpec> _chatWorkSlots = <_SlotSpec>[
  _SlotSpec(
    key: 'model',
    label: 'default model',
    help:
        'default model used for general chat and work when no alias or agent '
        'override applies',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'small_model',
    label: 'small model',
    help: 'fast and cheap model for summarization and small helper calls',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'classifier_model',
    label: 'classifier model',
    help:
        'model used to classify incoming requests. an alias name is allowed '
        'so failover works',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'summarizer_model',
    label: 'summarizer model',
    help:
        'model used to summarize sessions and tool output. an alias name is '
        'allowed',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'extract_model',
    label: 'extract model',
    help:
        'model for the json extract tool. empty turns structured extraction '
        'off',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'memory_model',
    label: 'memory model',
    help:
        'model for background memory extraction and summaries. empty uses '
        'the chat model',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'planner_model',
    label: 'planner model',
    help:
        'model used by the planner agent. empty uses the usual planner alias '
        'chain',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'critic_model',
    label: 'critic model',
    help:
        'model for the first fresh-context plan critic pass. empty reuses '
        'the planner model',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'hostile_critic_model',
    label: 'hostile critic model',
    help:
        'model for the second hostile critic pass. empty skips that pass '
        'instead of falling back to the planner',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'vision_model',
    label: 'vision model',
    help: 'model used for image understanding tasks',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'image_model',
    label: 'image model',
    help: 'model used for image generation',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'video_model',
    label: 'video model',
    help: 'model used for video generation',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
];

const List<_SlotSpec> _decisionSlots = <_SlotSpec>[
  _SlotSpec(
    key: 'decision_model',
    label: 'decision model',
    help:
        'model that answers the typed decision endpoint. empty turns '
        'decision model features off',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'decision_escalation_threshold',
    label: 'escalation threshold',
    help:
        'confidence above which a decision answer is trusted without '
        'escalation. zero escalates every answer',
    hint: 'confidence cutoff, 0 to 1',
    kind: _SlotKind.number,
  ),
  _SlotSpec(
    key: 'decision_gate_enabled',
    label: 'decision gate',
    help:
        'ask the decision model before destructive tool calls. requires a '
        'decision model',
    hint: 'off by default',
    kind: _SlotKind.toggle,
  ),
  _SlotSpec(
    key: 'decision_gate_tools',
    label: 'gate tools',
    help:
        'comma separated tool names the decision gate checks. empty uses '
        'the gate defaults',
    hint: 'comma separated tool names',
    kind: _SlotKind.list,
  ),
  _SlotSpec(
    key: 'refusal_model',
    label: 'refusal model',
    help:
        'model that retries a refused turn once. empty leaves no global '
        'refusal fallback',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
  _SlotSpec(
    key: 'supervisor_model',
    label: 'supervisor model',
    help:
        'judge model for refusal supervision. empty falls back to the '
        'classifier model',
    hint: _modelRefHint,
    kind: _SlotKind.text,
  ),
];

const _SlotSpec _disabledProvidersSlot = _SlotSpec(
  key: 'disabled_providers',
  label: 'disabled providers',
  help: 'comma separated provider names the daemon should not call',
  hint: 'comma separated provider names',
  kind: _SlotKind.list,
);

const List<_SlotSpec> _allSlots = <_SlotSpec>[
  ..._chatWorkSlots,
  ..._decisionSlots,
  _disabledProvidersSlot,
];

class _AliasEdit {
  _AliasEdit({
    required this.name,
    required this.models,
    required this.defaultModel,
    required this.timeout,
    required this.maxFails,
    required this.balancedSticky,
    required this.priceGroup,
  });

  factory _AliasEdit.fromRaw(String name, Map<String, dynamic> raw) {
    return _AliasEdit(
      name: name,
      models: TextEditingController(text: _listText(raw['models'])),
      defaultModel: TextEditingController(
        text: '${raw['default_model'] ?? ''}',
      ),
      timeout: TextEditingController(text: '${_intOf(raw['timeout'])}'),
      maxFails: TextEditingController(text: '${_intOf(raw['max_fails'])}'),
      balancedSticky: raw['balanced_sticky_requests'] == true,
      priceGroup: _priceGroupOf(raw['price_group']),
    );
  }

  factory _AliasEdit.empty(String name) {
    return _AliasEdit(
      name: name,
      models: TextEditingController(),
      defaultModel: TextEditingController(),
      timeout: TextEditingController(text: '0'),
      maxFails: TextEditingController(text: '0'),
      balancedSticky: false,
      priceGroup: '',
    );
  }

  final String name;
  final TextEditingController models;
  final TextEditingController defaultModel;
  final TextEditingController timeout;
  final TextEditingController maxFails;
  bool balancedSticky;
  String priceGroup;

  void dispose() {
    models.dispose();
    defaultModel.dispose();
    timeout.dispose();
    maxFails.dispose();
  }

  Map<String, dynamic> toJson() {
    return <String, dynamic>{
      'models': _splitList(models.text),
      'timeout': int.tryParse(timeout.text.trim()),
      'max_fails': int.tryParse(maxFails.text.trim()),
      'default_model': defaultModel.text.trim(),
      'balanced_sticky_requests': balancedSticky,
      'price_group': priceGroup,
    };
  }
}

/// Structured models settings section: model slots, model aliases and a
/// read-only provider overview loaded from `GET /api/v1/config/models/structured`
/// and written with `PUT /api/v1/config/models/structured`.
///
/// Only changed slot keys and changed, added or deleted aliases are sent; a
/// deleted alias is sent as `null`. Provider credentials are never returned by
/// the daemon and stay managed in setup; per-model options stay in the raw
/// models.json5 editor.
class ModelsSection extends ConsumerStatefulWidget {
  const ModelsSection({super.key});

  @override
  ConsumerState<ModelsSection> createState() => _ModelsSectionState();
}

class _ModelsSectionState extends ConsumerState<ModelsSection> {
  static const String _dirtySource = 'models';

  late final SdkApiClient _client;
  late final SettingsNestedDirtyTracker _dirtyTracker;

  final Map<String, TextEditingController> _slotControllers =
      <String, TextEditingController>{};
  final Map<String, bool> _slotBools = <String, bool>{};
  final Map<String, _AliasEdit> _aliasEdits = <String, _AliasEdit>{};
  final Set<String> _deletedAliases = <String>{};

  Map<String, dynamic> _originalSlots = <String, dynamic>{};
  Map<String, dynamic> _originalAliases = <String, dynamic>{};
  List<Map<String, dynamic>> _providers = <Map<String, dynamic>>[];

  bool _loading = true;
  bool _saving = false;
  String? _loadError;
  String? _saveError;
  String? _notice;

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
    for (final controller in _slotControllers.values) {
      controller.dispose();
    }
    _disposeAliasEdits();
    super.dispose();
  }

  void _disposeAliasEdits() {
    for (final edit in _aliasEdits.values) {
      edit.dispose();
    }
    _aliasEdits.clear();
  }

  void _notifyDirty() {
    _dirtyTracker.setDirty(_dirtySource, _isDirty());
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _loadError = null;
      _notice = null;
    });
    _dirtyTracker.setDirty(_dirtySource, false);
    try {
      final payload = await _client.getModelsStructured();
      if (!mounted) return;
      setState(() {
        _applyPayload(payload);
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

  void _applyPayload(Map<String, dynamic> payload) {
    final rawSlots = payload['slots'] is Map
        ? Map<String, dynamic>.from(payload['slots'] as Map)
        : <String, dynamic>{};
    final hydrated = <String, dynamic>{};
    for (final spec in _allSlots) {
      final raw = rawSlots[spec.key];
      switch (spec.kind) {
        case _SlotKind.text:
          hydrated[spec.key] = raw == null ? '' : '$raw';
        case _SlotKind.number:
          hydrated[spec.key] = _numOf(raw);
        case _SlotKind.toggle:
          hydrated[spec.key] = raw == true;
        case _SlotKind.list:
          hydrated[spec.key] = _stringListOf(raw);
      }
    }
    _originalSlots = hydrated;
    for (final spec in _allSlots) {
      final value = hydrated[spec.key];
      if (spec.kind == _SlotKind.toggle) {
        _slotBools[spec.key] = value == true;
        continue;
      }
      final String text;
      switch (spec.kind) {
        case _SlotKind.text:
          text = value == null ? '' : '$value';
        case _SlotKind.number:
          text = _numText(value);
        case _SlotKind.list:
          text = _listText(value);
        case _SlotKind.toggle:
          text = '';
      }
      final existing = _slotControllers[spec.key];
      if (existing != null) {
        existing.text = text;
      } else {
        _slotControllers[spec.key] = TextEditingController(text: text);
      }
    }

    final rawAliases = payload['aliases'] is Map
        ? Map<String, dynamic>.from(payload['aliases'] as Map)
        : <String, dynamic>{};
    _originalAliases = _deepCopyMap(rawAliases);
    _disposeAliasEdits();
    _deletedAliases.clear();
    final names = rawAliases.keys.toList()..sort();
    for (final name in names) {
      final raw = rawAliases[name];
      final rawMap = raw is Map
          ? Map<String, dynamic>.from(raw)
          : <String, dynamic>{};
      _aliasEdits[name] = _AliasEdit.fromRaw(name, rawMap);
    }

    final rawProviders = payload['providers'];
    if (rawProviders is List) {
      _providers = rawProviders
          .whereType<Map>()
          .map((entry) => Map<String, dynamic>.from(entry))
          .toList(growable: false);
    } else {
      _providers = <Map<String, dynamic>>[];
    }
  }

  // ===== slots =====

  bool _slotDirty(_SlotSpec spec) {
    final original = _originalSlots[spec.key];
    switch (spec.kind) {
      case _SlotKind.toggle:
        return (_slotBools[spec.key] ?? false) != (original == true);
      case _SlotKind.number:
        final text = _slotControllers[spec.key]?.text ?? '';
        final edited = _parseNum(text);
        if (edited == null) return true;
        return edited.toDouble() != _numOf(original).toDouble();
      case _SlotKind.list:
        final text = _slotControllers[spec.key]?.text ?? '';
        final edited = _splitList(text);
        final base = _stringListOf(original);
        return _listKey(edited) != _listKey(base);
      case _SlotKind.text:
        final text = (_slotControllers[spec.key]?.text ?? '').trim();
        return text != '${original ?? ''}';
    }
  }

  String? _slotNumberError(_SlotSpec spec) {
    if (spec.kind != _SlotKind.number) return null;
    final text = _slotControllers[spec.key]?.text.trim() ?? '';
    if (text.isEmpty) return 'enter a number';
    return double.tryParse(text) == null ? 'enter a number' : null;
  }

  dynamic _slotValue(_SlotSpec spec) {
    switch (spec.kind) {
      case _SlotKind.toggle:
        return _slotBools[spec.key] ?? false;
      case _SlotKind.number:
        return _parseNum(_slotControllers[spec.key]?.text ?? '');
      case _SlotKind.list:
        return _splitList(_slotControllers[spec.key]?.text ?? '');
      case _SlotKind.text:
        return (_slotControllers[spec.key]?.text ?? '').trim();
    }
  }

  Map<String, dynamic> _changedSlots() {
    final out = <String, dynamic>{};
    for (final spec in _allSlots) {
      if (!_slotDirty(spec)) continue;
      out[spec.key] = _slotValue(spec);
    }
    return out;
  }

  // ===== aliases =====

  bool _aliasMatches(_AliasEdit edit, Map<String, dynamic> raw) {
    final originalModels = _stringListOf(raw['models']);
    final editedModels = _splitList(edit.models.text);
    if (_listKey(originalModels) != _listKey(editedModels)) return false;
    if ('${raw['default_model'] ?? ''}'.trim() !=
        edit.defaultModel.text.trim()) {
      return false;
    }
    final editedTimeout = int.tryParse(edit.timeout.text.trim());
    if (editedTimeout == null || editedTimeout != _intOf(raw['timeout'])) {
      return false;
    }
    final editedMaxFails = int.tryParse(edit.maxFails.text.trim());
    if (editedMaxFails == null || editedMaxFails != _intOf(raw['max_fails'])) {
      return false;
    }
    if (edit.balancedSticky != (raw['balanced_sticky_requests'] == true)) {
      return false;
    }
    if (edit.priceGroup != _priceGroupOf(raw['price_group'])) return false;
    return true;
  }

  bool _aliasDirty(String name) {
    final edit = _aliasEdits[name];
    if (edit == null) return false;
    if (!_originalAliases.containsKey(name)) return true;
    final raw = _originalAliases[name];
    final rawMap = raw is Map
        ? Map<String, dynamic>.from(raw)
        : <String, dynamic>{};
    return !_aliasMatches(edit, rawMap);
  }

  String? _aliasIntError(String keyName) {
    final edit = _aliasEdits[keyName];
    if (edit == null) return null;
    return _intTextError(edit.timeout.text) ??
        _intTextError(edit.maxFails.text);
  }

  String? _intTextError(String text) {
    final trimmed = text.trim();
    if (trimmed.isEmpty) return 'enter a whole number';
    final value = int.tryParse(trimmed);
    if (value == null) return 'enter a whole number';
    if (value < 0) return 'must be zero or more';
    return null;
  }

  Map<String, dynamic> _changedAliases() {
    final out = <String, dynamic>{};
    final names = _aliasEdits.keys.toList()..sort();
    for (final name in names) {
      if (_aliasDirty(name)) {
        out[name] = _aliasEdits[name]!.toJson();
      }
    }
    for (final name in _deletedAliases) {
      out[name] = null;
    }
    return out;
  }

  bool _isDirty() {
    if (_loading || _loadError != null) return false;
    for (final spec in _allSlots) {
      if (_slotDirty(spec)) return true;
    }
    for (final name in _aliasEdits.keys) {
      if (_aliasDirty(name)) return true;
    }
    return _deletedAliases.isNotEmpty;
  }

  void _onEdited() {
    setState(() {
      _saveError = null;
      _notice = null;
    });
    _notifyDirty();
  }

  bool _hasInvalidNumbers() {
    for (final spec in _allSlots) {
      if (_slotNumberError(spec) != null) return true;
    }
    for (final edit in _aliasEdits.values) {
      if (_intTextError(edit.timeout.text) != null) return true;
      if (_intTextError(edit.maxFails.text) != null) return true;
    }
    return false;
  }

  Future<void> _save() async {
    if (_hasInvalidNumbers()) {
      setState(() {
        _saveError = 'invalid numeric value in one or more fields';
        _notice = null;
      });
      return;
    }
    final slots = _changedSlots();
    final aliases = _changedAliases();
    if (slots.isEmpty && aliases.isEmpty) {
      _notifyDirty();
      return;
    }
    setState(() {
      _saving = true;
      _saveError = null;
      _notice = null;
    });
    try {
      final saved = await _client.saveModelsStructured(
        slots: slots.isEmpty ? null : slots,
        aliases: aliases.isEmpty ? null : aliases,
      );
      if (!mounted) return;
      setState(() {
        _saving = false;
        _applyPayload(saved);
        _notice = 'model settings saved';
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _saveError = _friendlyError(e);
      });
      _dirtyTracker.setDirty(_dirtySource, _isDirty());
    }
  }

  Future<void> _deleteAlias(String name) async {
    final palette = CyberpunkColors.active;
    final confirmed = await showDialog<bool>(
      context: context,
      builder: (dialogContext) => AlertDialog(
        backgroundColor: palette.surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(8),
          side: BorderSide(color: palette.border),
        ),
        title: Text(
          'delete alias?',
          style: CyberpunkTypography.bodyMedium.copyWith(
            color: palette.textPrimary,
            fontSize: 14,
          ),
        ),
        content: Text(
          'remove $name from the model aliases?',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 11.5,
          ),
        ),
        actions: [
          TextButton(
            key: ValueKey('models-alias-delete-cancel-$name'),
            onPressed: () => Navigator.of(dialogContext).pop(false),
            child: Text(
              'cancel',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
          FilledButton(
            key: ValueKey('models-alias-delete-confirm-$name'),
            onPressed: () => Navigator.of(dialogContext).pop(true),
            style: FilledButton.styleFrom(
              backgroundColor: palette.error,
              foregroundColor: palette.background,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(6),
              ),
            ),
            child: Text(
              'delete',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.background,
                fontSize: 11,
                fontWeight: FontWeight.w600,
              ),
            ),
          ),
        ],
      ),
    );
    if (confirmed != true || !mounted) return;
    setState(() {
      final edit = _aliasEdits.remove(name);
      edit?.dispose();
      if (_originalAliases.containsKey(name)) {
        _deletedAliases.add(name);
      }
      _saveError = null;
      _notice = null;
    });
    _notifyDirty();
  }

  Future<void> _openAddAlias() async {
    final existing = <String>{..._aliasEdits.keys, ..._originalAliases.keys};
    final name = await showDialog<String>(
      context: context,
      builder: (dialogContext) => _AddAliasDialog(existing: existing),
    );
    if (name == null || !mounted) return;
    if (_aliasEdits.containsKey(name) || _originalAliases.containsKey(name)) {
      return;
    }
    setState(() {
      _aliasEdits[name] = _AliasEdit.empty(name);
      _saveError = null;
      _notice = null;
    });
    _notifyDirty();
  }

  // ===== rendering =====

  String _refsLine() {
    final refs = <String>[];
    for (final provider in _providers) {
      final name = '${provider['name'] ?? ''}'.trim();
      if (name.isEmpty) continue;
      final models = _stringListOf(provider['models']);
      if (models.isEmpty) {
        refs.add(name);
        continue;
      }
      for (final model in models) {
        if (model.startsWith('$name/')) {
          refs.add(model);
        } else {
          refs.add('$name/$model');
        }
      }
    }
    final aliasNames = _aliasEdits.keys.toList()..sort();
    final parts = <String>[...refs];
    if (aliasNames.isNotEmpty) {
      parts.add('alias: ${aliasNames.join(', ')}');
    }
    if (parts.isEmpty) return 'refs: none reported yet';
    return 'refs: ${parts.join(', ')}';
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('models-section'),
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
                  'models',
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    letterSpacing: 0.2,
                  ),
                ),
                const SizedBox(width: 8),
                const InfoTip(
                  message:
                      'default model slots, model aliases and provider '
                      'overview from models.json5',
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'model slots, aliases and providers',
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
          if (_loading)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 24),
              child: Row(
                mainAxisAlignment: MainAxisAlignment.center,
                children: [
                  // ignore: prefer_const_constructors
                  InlineSpinner(size: 14),
                  const SizedBox(width: 8),
                  Text(
                    'loading model settings...',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11.5,
                    ),
                  ),
                ],
              ),
            )
          else if (_loadError != null)
            Padding(
              padding: const EdgeInsets.all(14),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'could not load model settings: $_loadError',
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
              ),
            )
          else
            Padding(
              padding: const EdgeInsets.all(12),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.stretch,
                children: [
                  _buildSlotTopic(
                    title: 'chat and work models',
                    help:
                        'default model slots for chat, summaries, planning and '
                        'media. any value may be a provider/model ref or an '
                        'alias name',
                    slots: _chatWorkSlots,
                  ),
                  const SizedBox(height: 12),
                  _buildSlotTopic(
                    title: 'decision and safety',
                    help:
                        'decision model slots, the destructive tool gate and '
                        'refusal handling',
                    slots: _decisionSlots,
                  ),
                  const SizedBox(height: 12),
                  _buildProvidersSlotTopic(),
                  const SizedBox(height: 12),
                  _buildAliasesTopic(),
                  const SizedBox(height: 12),
                  _buildProviderOverviewTopic(),
                  const SizedBox(height: 12),
                  _buildSaveRow(),
                ],
              ),
            ),
        ],
      ),
    );
  }

  Widget _buildSlotTopic({
    required String title,
    required String help,
    required List<_SlotSpec> slots,
  }) {
    return _TopicCard(
      title: title,
      help: help,
      children: [for (final spec in slots) _buildSlotRow(spec)],
    );
  }

  Widget _buildProvidersSlotTopic() {
    final palette = CyberpunkColors.active;
    return _TopicCard(
      title: 'providers',
      help:
          'providers disabled for every caller plus quick reference names '
          'for model refs',
      children: [
        _buildSlotRow(_disabledProvidersSlot),
        Padding(
          padding: const EdgeInsets.fromLTRB(14, 4, 14, 10),
          child: Text(
            _refsLine(),
            key: const ValueKey('models-slot-refs'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 10.5,
            ),
          ),
        ),
      ],
    );
  }

  Widget _buildSlotRow(_SlotSpec spec) {
    final palette = CyberpunkColors.active;
    final dirty = _slotDirty(spec);
    final Widget trailing;
    switch (spec.kind) {
      case _SlotKind.toggle:
        trailing = Switch(
          key: ValueKey('models-slot-${spec.key}'),
          value: _slotBools[spec.key] ?? false,
          onChanged: (value) {
            setState(() => _slotBools[spec.key] = value);
            _onEdited();
          },
          activeTrackColor: palette.primary.withValues(alpha: 0.35),
          activeThumbColor: palette.primary,
          inactiveThumbColor: palette.textMuted,
          inactiveTrackColor: palette.surfaceAlt,
        );
      case _SlotKind.number:
        trailing = SizedBox(
          width: 120,
          child: TextField(
            key: ValueKey('models-slot-${spec.key}'),
            controller: _slotControllers[spec.key],
            textAlign: TextAlign.right,
            keyboardType: const TextInputType.numberWithOptions(decimal: true),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11,
            ),
            decoration: _fieldDecoration(
              palette,
              hintText: spec.hint,
              errorText: _slotNumberError(spec),
            ),
            onChanged: (_) => _onEdited(),
          ),
        );
      case _SlotKind.list:
        trailing = SizedBox(
          width: 240,
          child: TextField(
            key: ValueKey('models-slot-${spec.key}'),
            controller: _slotControllers[spec.key],
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11,
            ),
            decoration: _fieldDecoration(palette, hintText: spec.hint),
            onChanged: (_) => _onEdited(),
          ),
        );
      case _SlotKind.text:
        trailing = SizedBox(
          width: 210,
          child: TextField(
            key: ValueKey('models-slot-${spec.key}'),
            controller: _slotControllers[spec.key],
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11,
            ),
            decoration: _fieldDecoration(palette, hintText: spec.hint),
            onChanged: (_) => _onEdited(),
          ),
        );
    }
    return SettingsRow(
      key: ValueKey('settings-row-models-slot-${spec.key}'),
      label: spec.label,
      help: spec.help,
      hint: spec.hint,
      dirty: dirty,
      trailing: trailing,
    );
  }

  Widget _buildAliasesTopic() {
    final palette = CyberpunkColors.active;
    final names = _aliasEdits.keys.toList()..sort();
    return _TopicCard(
      title: 'model aliases',
      help:
          'named failover groups of models. members are tried in order and a '
          'failing model cools down',
      trailing: FilledButton(
        key: const ValueKey('models-alias-add'),
        onPressed: _openAddAlias,
        style: FilledButton.styleFrom(
          backgroundColor: palette.primary,
          foregroundColor: palette.background,
          padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(6)),
        ),
        child: Text(
          'add alias',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.background,
            fontSize: 11,
            fontWeight: FontWeight.w600,
          ),
        ),
      ),
      children: [
        if (names.isEmpty)
          Padding(
            padding: const EdgeInsets.all(14),
            child: Text(
              'no model aliases defined yet. use add alias to create one.',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11.5,
              ),
            ),
          )
        else
          for (final name in names) _buildAliasCard(name),
      ],
    );
  }

  Widget _buildAliasCard(String name) {
    final palette = CyberpunkColors.active;
    final edit = _aliasEdits[name]!;
    final dirty = _aliasDirty(name);
    final intError = _aliasIntError(name);
    return Container(
      key: ValueKey('models-alias-row-$name'),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.55)),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Padding(
            padding: const EdgeInsets.fromLTRB(14, 8, 8, 4),
            child: Row(
              children: [
                Flexible(
                  child: Text(
                    name,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodyMedium.copyWith(
                      color: palette.textPrimary,
                      fontSize: 12,
                    ),
                  ),
                ),
                const SizedBox(width: 8),
                InfoTip(
                  message:
                      'alias $name: models are tried in order with failover',
                ),
                const Spacer(),
                IconButton(
                  key: ValueKey('models-alias-delete-$name'),
                  tooltip: 'delete alias',
                  visualDensity: VisualDensity.compact,
                  padding: EdgeInsets.zero,
                  constraints: const BoxConstraints(),
                  iconSize: 16,
                  icon: Icon(
                    Icons.delete_outline,
                    size: 16,
                    color: palette.error,
                  ),
                  onPressed: () => _deleteAlias(name),
                ),
              ],
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-models'),
            label: 'models',
            help:
                'comma separated model refs or provider/model ids tried in '
                'order for this alias',
            hint: 'comma separated provider/model refs',
            dirty: dirty,
            trailing: SizedBox(
              width: 240,
              child: TextField(
                key: ValueKey('models-alias-models-$name'),
                controller: edit.models,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                decoration: _fieldDecoration(
                  palette,
                  hintText: 'comma separated provider/model refs',
                ),
                onChanged: (_) => _onEdited(),
              ),
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-default-model'),
            label: 'default model',
            help:
                'model used first when this alias is resolved. empty uses the '
                'first listed model',
            hint: _modelRefHint,
            dirty: dirty,
            trailing: SizedBox(
              width: 210,
              child: TextField(
                key: ValueKey('models-alias-default-model-$name'),
                controller: edit.defaultModel,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                decoration: _fieldDecoration(palette, hintText: _modelRefHint),
                onChanged: (_) => _onEdited(),
              ),
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-timeout'),
            label: 'timeout',
            help:
                'seconds allowed for one try before the next model in the '
                'alias is used',
            hint: 'seconds',
            dirty: dirty,
            trailing: SizedBox(
              width: 110,
              child: TextField(
                key: ValueKey('models-alias-timeout-$name'),
                controller: edit.timeout,
                textAlign: TextAlign.right,
                keyboardType: TextInputType.number,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                decoration: _fieldDecoration(
                  palette,
                  hintText: 'seconds',
                  errorText: intError,
                ),
                onChanged: (_) => _onEdited(),
              ),
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-max-fails'),
            label: 'max fails',
            help:
                'failed tries before a model cools down and the alias skips '
                'it',
            hint: 'failed tries',
            dirty: dirty,
            trailing: SizedBox(
              width: 110,
              child: TextField(
                key: ValueKey('models-alias-max-fails-$name'),
                controller: edit.maxFails,
                textAlign: TextAlign.right,
                keyboardType: TextInputType.number,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textPrimary,
                  fontSize: 11,
                ),
                decoration: _fieldDecoration(
                  palette,
                  hintText: 'failed tries',
                  errorText: intError,
                ),
                onChanged: (_) => _onEdited(),
              ),
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-price-group'),
            label: 'price group',
            help: 'cost bucket used for routing and quota decisions',
            hint: 'empty, free, paid or premium',
            dirty: dirty,
            trailing: DropdownButton<String>(
              key: ValueKey('models-alias-price-group-$name'),
              value: edit.priceGroup,
              isDense: true,
              dropdownColor: palette.surface,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 11,
              ),
              underline: Container(height: 1, color: palette.border),
              items: const <DropdownMenuItem<String>>[
                DropdownMenuItem<String>(value: '', child: Text('not set')),
                DropdownMenuItem<String>(value: 'free', child: Text('free')),
                DropdownMenuItem<String>(value: 'paid', child: Text('paid')),
                DropdownMenuItem<String>(
                  value: 'premium',
                  child: Text('premium'),
                ),
              ],
              onChanged: (value) {
                if (value == null) return;
                setState(() => edit.priceGroup = value);
                _onEdited();
              },
            ),
          ),
          SettingsRow(
            key: ValueKey('settings-row-models-alias-$name-balanced-sticky'),
            label: 'balanced sticky requests',
            help:
                'pin each caller to one model in this alias while spreading '
                'different callers across the list',
            hint: 'pin a caller to one model',
            dirty: dirty,
            trailing: Switch(
              key: ValueKey('models-alias-balanced-sticky-$name'),
              value: edit.balancedSticky,
              onChanged: (value) {
                setState(() => edit.balancedSticky = value);
                _onEdited();
              },
              activeTrackColor: palette.primary.withValues(alpha: 0.35),
              activeThumbColor: palette.primary,
              inactiveThumbColor: palette.textMuted,
              inactiveTrackColor: palette.surfaceAlt,
            ),
          ),
        ],
      ),
    );
  }

  Widget _buildProviderOverviewTopic() {
    final palette = CyberpunkColors.active;
    final providers = _providers.toList()
      ..sort((a, b) => '${a['name'] ?? ''}'.compareTo('${b['name'] ?? ''}'));
    return _TopicCard(
      title: 'providers',
      help: 'read-only view of the providers the daemon knows about',
      children: [
        if (providers.isEmpty)
          Padding(
            padding: const EdgeInsets.all(14),
            child: Text(
              'no providers reported by the daemon.',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11.5,
              ),
            ),
          )
        else
          for (final provider in providers) _buildProviderRow(provider),
        Padding(
          padding: const EdgeInsets.fromLTRB(14, 8, 14, 10),
          child: Text(
            'provider credentials are managed in setup; context limits show '
            'the effective value (config wins over detected, then catalog). '
            'per-model costs and other per-model options stay in the raw '
            'models.json5 editor (config files).',
            key: const ValueKey('models-providers-note'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 10.5,
            ),
          ),
        ),
      ],
    );
  }

  Widget _buildProviderRow(Map<String, dynamic> provider) {
    final palette = CyberpunkColors.active;
    final name = '${provider['name'] ?? ''}'.trim();
    final api = '${provider['api'] ?? ''}'.trim();
    final baseUrl = '${provider['base_url'] ?? ''}'.trim();
    final defaultModel = '${provider['default_model'] ?? ''}'.trim();
    final noAuth = provider['no_auth'] == true;
    final hasApiKey = provider['has_api_key'] == true;
    final disabled = provider['disabled'] == true;
    final models = _stringListOf(provider['models']);
    final modelMeta = provider['model_meta'] is Map
        ? Map<String, dynamic>.from(provider['model_meta'] as Map)
        : const <String, dynamic>{};
    final detailStyle = CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 10.5,
    );
    return Container(
      key: ValueKey('models-provider-row-$name'),
      padding: const EdgeInsets.fromLTRB(14, 8, 14, 8),
      decoration: BoxDecoration(
        border: Border(
          bottom: BorderSide(color: palette.border.withValues(alpha: 0.55)),
        ),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            name,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: palette.textPrimary,
              fontSize: 12,
            ),
          ),
          const SizedBox(height: 4),
          Wrap(
            spacing: 12,
            runSpacing: 4,
            children: [
              Text('api: $api', style: detailStyle),
              Text(
                'base url: ${baseUrl.isEmpty ? 'not set' : baseUrl}',
                style: detailStyle,
              ),
              Text(
                'default model: ${defaultModel.isEmpty ? 'not set' : defaultModel}',
                style: detailStyle,
              ),
              Text('no auth: ${noAuth ? 'yes' : 'no'}', style: detailStyle),
              Text(
                'api key: ${hasApiKey ? 'configured' : 'missing'}',
                style: detailStyle,
              ),
              Text('disabled: ${disabled ? 'yes' : 'no'}', style: detailStyle),
              Text(
                'models: ${models.isEmpty ? 'none' : models.join(', ')}',
                style: detailStyle,
              ),
              // Effective context limit per model (issue #599): config wins,
              // discovered metadata fills blank config, catalog is last.
              Text(
                _providerContextLine(models, modelMeta),
                key: ValueKey('models-provider-context-$name'),
                style: detailStyle,
              ),
            ],
          ),
        ],
      ),
    );
  }

  static String _providerContextLine(
    List<String> models,
    Map<String, dynamic> modelMeta,
  ) {
    if (models.isEmpty) return 'context: none';
    final parts = <String>[];
    for (final model in models) {
      final raw = modelMeta[model];
      final meta = raw is Map ? raw : null;
      final limitRaw = meta?['context_limit'];
      final limit = limitRaw is num ? limitRaw.toInt() : 0;
      final source = '${meta?['context_source'] ?? 'unknown'}';
      final shown = limit > 0 ? _formatContextLimit(limit) : 'unknown';
      parts.add('$model: $shown ($source)');
    }
    return 'context: ${parts.join(', ')}';
  }

  static String _formatContextLimit(int limit) {
    final digits = limit.toString();
    final out = StringBuffer();
    for (var i = 0; i < digits.length; i++) {
      if (i > 0 && (digits.length - i) % 3 == 0) out.write(',');
      out.write(digits[i]);
    }
    return out.toString();
  }

  Widget _buildSaveRow() {
    final palette = CyberpunkColors.active;
    final dirty = _isDirty();
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 10),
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
              key: const ValueKey('models-save-error'),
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
              key: const ValueKey('models-save-notice'),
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
                dirty ? 'unsaved model changes' : 'model settings ready',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: dirty ? palette.primary : palette.textMuted,
                  fontSize: 11,
                ),
              ),
              const Spacer(),
              FilledButton(
                key: const ValueKey('models-save-button'),
                onPressed: (dirty && !_saving) ? _save : null,
                style: FilledButton.styleFrom(
                  backgroundColor: palette.primary,
                  foregroundColor: palette.background,
                  disabledBackgroundColor: palette.surfaceAlt,
                  disabledForegroundColor: palette.textMuted,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 12,
                    vertical: 6,
                  ),
                  shape: RoundedRectangleBorder(
                    borderRadius: BorderRadius.circular(6),
                  ),
                ),
                child: Text(
                  _saving ? 'saving...' : 'save model settings',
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

InputDecoration _fieldDecoration(
  AppPalette palette, {
  String? hintText,
  String? errorText,
}) {
  return InputDecoration(
    isDense: true,
    hintText: hintText,
    hintStyle: CyberpunkTypography.bodySmall.copyWith(
      color: palette.textMuted,
      fontSize: 10.5,
    ),
    contentPadding: const EdgeInsets.symmetric(horizontal: 9, vertical: 8),
    filled: true,
    fillColor: palette.background,
    errorText: errorText,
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
  );
}

class _TopicCard extends StatelessWidget {
  const _TopicCard({
    required this.title,
    required this.help,
    required this.children,
    this.trailing,
  });

  final String title;
  final String help;
  final List<Widget> children;
  final Widget? trailing;

  @override
  Widget build(BuildContext context) {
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
                  title,
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    letterSpacing: 0.2,
                  ),
                ),
                const SizedBox(width: 8),
                InfoTip(message: help),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    help,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11,
                    ),
                  ),
                ),
                if (trailing != null) ...[const SizedBox(width: 8), trailing!],
              ],
            ),
          ),
          ...children,
        ],
      ),
    );
  }
}

class _AddAliasDialog extends StatefulWidget {
  const _AddAliasDialog({required this.existing});

  final Set<String> existing;

  @override
  State<_AddAliasDialog> createState() => _AddAliasDialogState();
}

class _AddAliasDialogState extends State<_AddAliasDialog> {
  final TextEditingController _name = TextEditingController();
  String? _error;

  static final RegExp _validName = RegExp(r'^[a-z0-9][a-z0-9_-]*$');

  @override
  void dispose() {
    _name.dispose();
    super.dispose();
  }

  void _submit() {
    final name = _name.text.trim();
    if (name.isEmpty) {
      setState(() => _error = 'enter an alias name');
      return;
    }
    if (!_validName.hasMatch(name)) {
      setState(
        () => _error =
            'use lowercase letters, numbers, hyphens and underscores, '
            'starting with a letter or number',
      );
      return;
    }
    if (widget.existing.contains(name)) {
      setState(() => _error = 'an alias named $name already exists');
      return;
    }
    Navigator.of(context).pop(name);
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return AlertDialog(
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: palette.border),
      ),
      title: Text(
        'add alias',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: palette.textPrimary,
          fontSize: 14,
        ),
      ),
      content: SizedBox(
        width: 360,
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            TextField(
              key: const ValueKey('models-alias-name'),
              controller: _name,
              autofocus: true,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 11,
              ),
              decoration: _fieldDecoration(
                palette,
                hintText: 'lowercase alias name',
                errorText: _error,
              ),
              onSubmitted: (_) => _submit(),
              onChanged: (_) {
                if (_error != null) setState(() => _error = null);
              },
            ),
          ],
        ),
      ),
      actions: [
        TextButton(
          key: const ValueKey('models-alias-add-cancel'),
          onPressed: () => Navigator.of(context).pop(),
          child: Text(
            'cancel',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 11,
            ),
          ),
        ),
        FilledButton(
          key: const ValueKey('models-alias-add-confirm'),
          onPressed: _submit,
          style: FilledButton.styleFrom(
            backgroundColor: palette.primary,
            foregroundColor: palette.background,
            padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(6),
            ),
          ),
          child: Text(
            'add',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.background,
              fontSize: 11,
              fontWeight: FontWeight.w600,
            ),
          ),
        ),
      ],
    );
  }
}
