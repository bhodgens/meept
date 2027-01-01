import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/client_config_provider.dart';
import '../../providers/tool_exit_guard.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/loading.dart';
import 'discard_edits_dialog.dart';
import 'settings_model.dart';
import 'settings_row.dart';
import 'settings_surface_state.dart';

/// Reads the live value for a dotted settings key; null falls back to the
/// row's `initial`.
typedef SettingsValueReader = dynamic Function(String key);

/// Writes a typed value for a dotted settings key (bool for switch, String for
/// choice/text, int for number). Leaf 02 wires this to the client config
/// store; until then the hub accepts null and edits stay local.
typedef SettingsValueWriter = Future<void> Function(String key, dynamic value);

/// Binding handed to a custom `rowBuilder` row so it applies values through
/// the hub's write/dirty model instead of writing to the client config store
/// directly. A custom row that applies through this binding gets the same
/// optimistic edit, save bar retry/discard and named error banner as the
/// generic bound rows.
class SettingsRowBinding {
  const SettingsRowBinding({
    required this.key,
    required this.boundKey,
    required this.hasPending,
    required this.pendingValue,
    required this.apply,
  });

  /// Row key the hub tracks edits under.
  final String key;

  /// Dotted client config key the edit is written to (may differ from [key]
  /// when the row spec carries a [SettingRowSpec.bindingKey]).
  final String? boundKey;

  /// Whether this row holds an unsaved edit (optimistic or failed write).
  final bool hasPending;

  /// The pending value while [hasPending] is true.
  final dynamic pendingValue;

  /// Applies [value] through the hub (optimistic state + PATCH + save bar).
  final Future<void> Function(dynamic value) apply;
}

/// Exposes the current row's [SettingsRowBinding] to its `rowBuilder` subtree.
class SettingsRowScope extends InheritedWidget {
  const SettingsRowScope({
    super.key,
    required this.binding,
    required super.child,
  });

  final SettingsRowBinding binding;

  static SettingsRowBinding? maybeOf(BuildContext context) =>
      context.dependOnInheritedWidgetOfExactType<SettingsRowScope>()?.binding;

  @override
  bool updateShouldNotify(SettingsRowScope oldWidget) =>
      oldWidget.binding.key != binding.key ||
      oldWidget.binding.boundKey != binding.boundKey ||
      oldWidget.binding.hasPending != binding.hasPending ||
      oldWidget.binding.pendingValue != binding.pendingValue;
}

/// Settings command hub: left list of high-level sections, right pane with
/// the selected section's topic cards (C1/C3, mockup variation C2).
///
/// Dotted client keys default-bind to the shared [clientConfigProvider]
/// (read through `read`, written through `setValue` with an immediate PATCH).
/// [readValue]/[writeValue] override that binding when a host supplies its
/// own. The hub never calls `load()` itself.
class SettingsHub extends ConsumerStatefulWidget {
  const SettingsHub({
    super.key,
    required this.sections,
    this.initialSectionId,
    this.onDirtyChanged,
    this.readValue,
    this.writeValue,
  });

  /// High-level sections shown in the left list.
  final List<SettingsSection> sections;

  /// Optional section id to select on mount (first-run routing opens the
  /// hub at 'setup'). Unknown ids fall back to the first section.
  final String? initialSectionId;

  /// Called with the total number of edited rows whenever the dirty set
  /// changes.
  final ValueChanged<int>? onDirtyChanged;

  /// Optional value reader for dotted client keys.
  final SettingsValueReader? readValue;

  /// Optional value writer for dotted client keys.
  final SettingsValueWriter? writeValue;

  @override
  ConsumerState<SettingsHub> createState() => _SettingsHubState();
}

class _SettingsHubState extends ConsumerState<SettingsHub> {
  /// State held outside this State object so a palette-live subtree remount
  /// (`/settings` re-keyed by PaletteLiveHost) keeps the selected section
  /// and pending edits (D-01).
  late final SettingsHubPersistedState _persisted;

  int get _selected => _persisted.selectedIndex;

  set _selected(int value) => _persisted.selectedIndex = value;

  /// Edited values, keyed by row key, not yet saved.
  Map<String, dynamic> get _edited => _persisted.edited;

  /// Dotted client config target per edited row key, so a row whose key is a
  /// plain id (for example the background image path row) still writes its
  /// bound key on save/retry.
  Map<String, String> get _editedTargets => _persisted.editedTargets;

  /// Last write failure, shown in the pane so a refused change is never
  /// silently reverted.
  String? get _error => _persisted.error;

  set _error(String? value) => _persisted.error = value;

  /// Text controllers per row key, created lazily and disposed on discard.
  final Map<String, TextEditingController> _controllers =
      <String, TextEditingController>{};

  /// Focus nodes per text/number row so a config arrival never overwrites a
  /// field the user is actively typing in.
  final Map<String, FocusNode> _focusNodes = <String, FocusNode>{};

  /// Write generation per row key: only the newest in-flight write for a row
  /// may clear its pending edit or report an error.
  final Map<String, int> _writeSeq = <String, int>{};

  ProviderSubscription<ClientConfigState>? _configSubscription;

  late final ToolExitGuard _exitGuard = _guardExit;
  late final ToolExitGuardRegistry _guardRegistry = ref.read(
    toolExitGuardProvider,
  );

  @override
  void initState() {
    super.initState();
    _persisted = ref.read(settingsHubPersistedStateProvider);
    final initial = widget.initialSectionId;
    if (initial != null) {
      final index = widget.sections.indexWhere((s) => s.id == initial);
      if (index >= 0) _selected = index;
    }
    _guardRegistry.register(_exitGuard);
    // R2-02: a write that lands after this State is disposed mutates the
    // persisted pending map; wake a remounted hub so its dirty bar updates.
    _persisted.addListener(_onPersistedChanged);
    _configSubscription = ref.listenManual<ClientConfigState>(
      clientConfigProvider,
      (previous, next) => _syncControllersFromConfig(next),
    );
  }

  void _onPersistedChanged() {
    if (!mounted) return;
    setState(() {});
  }

  @override
  void dispose() {
    _persisted.removeListener(_onPersistedChanged);
    _configSubscription?.close();
    _guardRegistry.release(_exitGuard);
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    _controllers.clear();
    for (final node in _focusNodes.values) {
      node.dispose();
    }
    _focusNodes.clear();
    super.dispose();
  }

  /// A row binds to the shared config store only when its key has a dot.
  bool _isBound(SettingRowSpec row) => row.key.contains('.');

  /// Dotted client key a row writes: the row's own key when dotted, else a
  /// spec-supplied [SettingRowSpec.bindingKey].
  String? _targetKeyFor(SettingRowSpec row) {
    if (_isBound(row)) return row.key;
    return row.bindingKey;
  }

  /// Reads a dotted key through the host reader when supplied, else the
  /// shared client config store.
  dynamic _boundValue(String key) {
    final reader = widget.readValue;
    if (reader != null) return reader(key);
    return ref.read(clientConfigProvider).read(key);
  }

  /// Writes a dotted key through the host writer when supplied, else the
  /// shared client config store (which PATCHes immediately).
  Future<void> _boundWrite(String key, dynamic value) {
    final writer = widget.writeValue;
    if (writer != null) return writer(key, value);
    return ref.read(clientConfigProvider.notifier).setValue(key, value);
  }

  dynamic _rawValue(SettingRowSpec row) {
    if (_edited.containsKey(row.key)) return _edited[row.key];
    final bound = _isBound(row) ? _boundValue(row.key) : null;
    if (bound != null) return bound;
    return row.initial;
  }

  bool _boolValue(SettingRowSpec row) {
    final value = _rawValue(row);
    if (value is bool) return value;
    final text = (value ?? row.initial ?? '').toString().toLowerCase();
    return text == 'true' || text == '1' || text == 'on' || text == 'yes';
  }

  String _textValue(SettingRowSpec row) {
    final value = _rawValue(row);
    return value == null ? '' : value.toString();
  }

  int _numberValue(SettingRowSpec row) {
    final value = _rawValue(row);
    if (value is int) return value;
    if (value is num) return value.toInt();
    return int.tryParse((value ?? row.initial ?? '0').toString()) ?? 0;
  }

  TextEditingController _controllerFor(SettingRowSpec row, String text) {
    final existing = _controllers[row.key];
    if (existing != null) return existing;
    final controller = TextEditingController(text: text);
    _controllers[row.key] = controller;
    _focusNodeFor(row);
    return controller;
  }

  FocusNode _focusNodeFor(SettingRowSpec row) {
    return _focusNodes.putIfAbsent(row.key, () {
      final node = FocusNode();
      node.addListener(() {
        if (!node.hasFocus && mounted) {
          WidgetsBinding.instance.addPostFrameCallback((_) {
            if (!mounted || node.hasFocus) return;
            _syncRowController(row, ref.read(clientConfigProvider));
          });
        }
      });
      return node;
    });
  }

  /// Dotted text/number rows rendered through the default client config
  /// binding (custom-builder rows own their controls).
  Iterable<SettingRowSpec> get _boundTextRows sync* {
    for (final section in widget.sections) {
      for (final topic in section.topics) {
        for (final row in topic.rows) {
          if (row.rowBuilder != null || row.trailingBuilder != null) continue;
          if (row.kind != SettingKind.text &&
              row.kind != SettingKind.secret &&
              row.kind != SettingKind.number) {
            continue;
          }
          if (!row.key.contains('.')) continue;
          yield row;
        }
      }
    }
  }

  String _desiredTextFor(SettingRowSpec row, dynamic value) {
    if (row.kind == SettingKind.number) {
      if (value is int) return '$value';
      if (value is num) return '${value.toInt()}';
      final raw = value ?? row.initial ?? '0';
      return '${int.tryParse(raw.toString()) ?? 0}';
    }
    final resolved = value ?? row.initial ?? '';
    return resolved.toString();
  }

  /// Bring [row]'s text controller in line with the stored value, unless the
  /// row has a pending edit or the user is focused in the field.
  void _syncRowController(SettingRowSpec row, ClientConfigState state) {
    final controller = _controllers[row.key];
    if (controller == null) return;
    if (_edited.containsKey(row.key)) return;
    final node = _focusNodes[row.key];
    if (node != null && node.hasFocus) return;
    final value = widget.readValue != null
        ? widget.readValue!(row.key)
        : state.read(row.key);
    final desired = _desiredTextFor(row, value);
    if (controller.text == desired) return;
    controller.value = TextEditingValue(
      text: desired,
      selection: TextSelection.collapsed(offset: desired.length),
    );
  }

  void _syncControllersFromConfig(ClientConfigState state) {
    // A host-supplied reader owns its own values and rebuilds.
    if (widget.readValue != null) return;
    for (final row in _boundTextRows) {
      _syncRowController(row, state);
    }
  }

  void _dropControllers(Iterable<String> keys) {
    for (final key in keys.toList()) {
      final controller = _controllers.remove(key);
      controller?.dispose();
      _focusNodes.remove(key)?.dispose();
      _writeSeq.remove(key);
      _editedTargets.remove(key);
    }
  }

  /// Row keys that live in [section]'s topic cards.
  Set<String> _sectionRowKeys(SettingsSection section) {
    final keys = <String>{};
    for (final topic in section.topics) {
      for (final row in topic.rows) {
        keys.add(row.key);
      }
    }
    return keys;
  }

  /// Records a row edit. Bound rows write immediately through the value
  /// binder (the client config store applies the value optimistically, then
  /// PATCHes it) and then rely on the provider state for the displayed value;
  /// unbound rows stay in the dirty set for the save bar.
  Future<void> _setValue(SettingRowSpec row, dynamic value) async {
    // Tui-only rows are disabled; ignore any stray call so a no-op key can
    // never be patched from this surface.
    if (row.tuiOnly) return;
    final target = _targetKeyFor(row);
    final seq = (_writeSeq[row.key] ?? 0) + 1;
    _writeSeq[row.key] = seq;
    if (ref.read(settingsRowWriteErrorProvider) != null) {
      ref.read(settingsRowWriteErrorProvider.notifier).state = null;
    }
    setState(() {
      _edited[row.key] = value;
      if (target != null) _editedTargets[row.key] = target;
      _error = null;
    });
    widget.onDirtyChanged?.call(_edited.length);
    if (target == null) return;
    try {
      await _boundWrite(target, value);
      if (_writeSeq[row.key] != seq) return;
      // R2-02: the pending map is persisted across palette remounts, so it
      // must be cleared even when this State was disposed mid-write; only
      // the rebuild is skipped when unmounted.
      _edited.remove(row.key);
      _editedTargets.remove(row.key);
      _writeSeq.remove(row.key);
      widget.onDirtyChanged?.call(_edited.length);
      if (!mounted) {
        _persisted.notifyChanged();
        return;
      }
      setState(() {});
    } catch (e) {
      // Keep the optimistic edit visible so the save bar offers retry or
      // discard when the write failed, and name the failure. A newer edit for
      // the same row owns the error state once it is in flight.
      if (_writeSeq[row.key] != seq) return;
      _error = 'could not save ${row.label}: ${_friendlyError(e)}';
      if (!mounted) {
        _persisted.notifyChanged();
        return;
      }
      setState(() {});
    }
  }

  Future<void> _save(SettingsSection section) async {
    final keys = _sectionRowKeys(section);
    final pending = <String, dynamic>{
      for (final entry in _edited.entries)
        if (keys.contains(entry.key)) entry.key: entry.value,
    };
    final failed = <String>[];
    for (final entry in pending.entries) {
      final target = _editedTargets[entry.key] ?? entry.key;
      if (!target.contains('.')) {
        failed.add(entry.key);
        continue;
      }
      try {
        await _boundWrite(target, entry.value);
      } catch (_) {
        failed.add(entry.key);
      }
    }
    if (!mounted) return;
    final saved = pending.keys.where((k) => !failed.contains(k)).toList();
    setState(() {
      _edited.removeWhere((key, _) => saved.contains(key));
      _dropControllers(saved);
      _error = failed.isEmpty
          ? null
          : 'could not save ${failed.length} change'
                '${failed.length == 1 ? '' : 's'}; they are still unsaved';
    });
    if (failed.isEmpty && ref.read(settingsRowWriteErrorProvider) != null) {
      ref.read(settingsRowWriteErrorProvider.notifier).state = null;
    }
    widget.onDirtyChanged?.call(_edited.length);
  }

  /// Strips the exception wrapper so the banner shows the daemon message.
  static String _friendlyError(Object e) =>
      e.toString().replaceFirst('SdkApiException: ', '');

  void _discard(SettingsSection section) {
    final keys = _sectionRowKeys(section);
    setState(() {
      _edited.removeWhere((key, _) => keys.contains(key));
      _dropControllers(keys);
      _error = null;
    });
    if (ref.read(settingsRowWriteErrorProvider) != null) {
      ref.read(settingsRowWriteErrorProvider.notifier).state = null;
    }
    widget.onDirtyChanged?.call(_edited.length);
  }

  Future<bool> _guardExit() async {
    final nestedDirty = ref.read(settingsNestedDirtyProvider).isDirty;
    if (_edited.isEmpty && !nestedDirty) return true;
    return showDiscardEditsDialog(
      context,
      message:
          'you have unsaved changes in settings. '
          'leaving discards them.',
      confirmLabel: 'discard and exit',
    );
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    // Rebuild when the shared client config store changes (initial load or a
    // write's re-read) so bound rows show the stored value.
    final configState = ref.watch(clientConfigProvider);
    final rowWriteError = ref.watch(settingsRowWriteErrorProvider);
    final sections = widget.sections;
    if (sections.isEmpty) {
      return Center(
        child: Text(
          'no settings sections loaded',
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
          ),
        ),
      );
    }
    final selected = _selected.clamp(0, sections.length - 1);
    final section = sections[selected];
    return LayoutBuilder(
      builder: (context, constraints) {
        // D-06: the fixed 272px section list alone overflows any width
        // below 272. Below the side-list breakpoint (272 + a 160px usable
        // pane), stack a compact horizontal section strip above the pane.
        if (constraints.maxWidth < 432) {
          return Column(
            crossAxisAlignment: CrossAxisAlignment.stretch,
            children: [
              _buildCompactSectionStrip(section),
              Expanded(
                child: _buildPane(
                  context,
                  section,
                  configState,
                  _error ?? rowWriteError,
                ),
              ),
            ],
          );
        }
        return Row(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            _buildSectionList(section, selected),
            Expanded(
              child: _buildPane(
                context,
                section,
                configState,
                _error ?? rowWriteError,
              ),
            ),
          ],
        );
      },
    );
  }

  /// Narrow-width section switcher (D-06): the same sections as the side
  /// list, laid out as a horizontal scroll strip so nothing overflows.
  Widget _buildCompactSectionStrip(SettingsSection selected) {
    final palette = CyberpunkColors.active;
    return DecoratedBox(
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: SizedBox(
        height: 40,
        child: ListView.builder(
          scrollDirection: Axis.horizontal,
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 4),
          itemCount: widget.sections.length,
          itemBuilder: (context, index) {
            final section = widget.sections[index];
            final active = section.id == selected.id;
            final count = section.topics.fold<int>(
              0,
              (total, topic) => total + topic.rows.length,
            );
            return Semantics(
              button: true,
              selected: active,
              label: section.label,
              child: InkWell(
                key: ValueKey('settings-section-compact-${section.id}'),
                onTap: () => _selectSection(section),
                child: Container(
                  padding: const EdgeInsets.symmetric(
                    horizontal: 8,
                    vertical: 6,
                  ),
                  decoration: BoxDecoration(
                    color: active
                        ? palette.primary.withValues(alpha: 0.12)
                        : palette.background.withValues(alpha: 0.0),
                    border: Border(
                      bottom: BorderSide(
                        color: active
                            ? palette.primary
                            : palette.border.withValues(alpha: 0.0),
                        width: 2,
                      ),
                    ),
                  ),
                  child: Row(
                    mainAxisSize: MainAxisSize.min,
                    children: [
                      Icon(
                        section.icon,
                        size: 14,
                        color: active ? palette.primary : palette.textMuted,
                      ),
                      const SizedBox(width: 6),
                      Text(
                        section.label,
                        style: CyberpunkTypography.bodyMedium.copyWith(
                          color: active ? palette.primary : palette.textPrimary,
                          fontSize: 11,
                        ),
                      ),
                      const SizedBox(width: 6),
                      Text(
                        '$count',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 10,
                        ),
                      ),
                    ],
                  ),
                ),
              ),
            );
          },
        ),
      ),
    );
  }

  Widget _buildSectionList(SettingsSection selected, int selectedIndex) {
    final palette = CyberpunkColors.active;
    return SizedBox(
      width: 272,
      child: DecoratedBox(
        decoration: BoxDecoration(
          border: Border(right: BorderSide(color: palette.border)),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          children: [
            Container(
              padding: const EdgeInsets.fromLTRB(12, 10, 12, 10),
              decoration: BoxDecoration(
                border: Border(bottom: BorderSide(color: palette.border)),
              ),
              child: Text(
                'settings',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  letterSpacing: 0.8,
                  fontWeight: FontWeight.w600,
                ),
              ),
            ),
            Expanded(
              child: ListView.builder(
                padding: const EdgeInsets.symmetric(vertical: 6),
                itemCount: widget.sections.length,
                itemBuilder: (context, index) {
                  final section = widget.sections[index];
                  return _buildSectionEntry(section, index == selectedIndex);
                },
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _buildSectionEntry(SettingsSection section, bool active) {
    final palette = CyberpunkColors.active;
    final count = section.topics.fold<int>(
      0,
      (total, topic) => total + topic.rows.length,
    );
    return Semantics(
      button: true,
      selected: active,
      label: section.label,
      child: InkWell(
        key: ValueKey('settings-section-${section.id}'),
        onTap: () => _selectSection(section),
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 8),
          decoration: BoxDecoration(
            color: active
                ? palette.primary.withValues(alpha: 0.12)
                : palette.background.withValues(alpha: 0.0),
            border: Border(
              left: BorderSide(
                color: active
                    ? palette.primary
                    : palette.border.withValues(alpha: 0.0),
                width: 3,
              ),
            ),
          ),
          child: Row(
            children: [
              Icon(
                section.icon,
                size: 16,
                color: active ? palette.primary : palette.textMuted,
              ),
              const SizedBox(width: 9),
              Expanded(
                child: Text(
                  section.label,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodyMedium.copyWith(
                    color: active ? palette.primary : palette.textPrimary,
                    fontSize: 12,
                  ),
                ),
              ),
              const SizedBox(width: 6),
              Text(
                '$count',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 10,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  /// Switch the visible section, warning first when a nested section body
  /// (the orchestrator block or a raw config file card) holds unsaved edits:
  /// only the selected section is mounted, so switching would drop them.
  Future<void> _selectSection(SettingsSection section) async {
    final index = widget.sections.indexOf(section);
    if (index < 0 || index == _selected) return;
    if (ref.read(settingsNestedDirtyProvider).isDirty) {
      final discard = await showDiscardEditsDialog(
        context,
        message:
            'you have unsaved changes in settings. '
            'switching sections discards them.',
      );
      if (!discard || !mounted) return;
    }
    setState(() => _selected = index);
  }

  Widget _buildPane(
    BuildContext context,
    SettingsSection section,
    ClientConfigState configState,
    String? shownError,
  ) {
    final palette = CyberpunkColors.active;
    final sectionKeys = _sectionRowKeys(section);
    final dirtyCount = sectionKeys.where(_edited.containsKey).length;
    // The hub's default binding talks to the shared client config store;
    // a host-supplied reader/writer owns its own load state.
    final usesClientConfig =
        widget.readValue == null && widget.writeValue == null;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        Container(
          padding: const EdgeInsets.fromLTRB(20, 16, 20, 12),
          decoration: BoxDecoration(
            border: Border(bottom: BorderSide(color: palette.border)),
          ),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Row(
                children: [
                  Flexible(
                    child: Text(
                      section.label,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.headlineSmall.copyWith(
                        color: palette.textPrimary,
                      ),
                    ),
                  ),
                  const SizedBox(width: 8),
                  if (section.advanced)
                    Container(
                      padding: const EdgeInsets.symmetric(
                        horizontal: 6,
                        vertical: 2,
                      ),
                      decoration: BoxDecoration(
                        border: Border.all(color: palette.border),
                        borderRadius: BorderRadius.circular(3),
                      ),
                      child: Text(
                        'advanced',
                        style: CyberpunkTypography.bodySmall.copyWith(
                          color: palette.textMuted,
                          fontSize: 10,
                        ),
                      ),
                    ),
                ],
              ),
              const SizedBox(height: 4),
              Text(
                section.help,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: palette.textMuted,
                  fontSize: 11.5,
                ),
              ),
            ],
          ),
        ),
        if (usesClientConfig && configState.loading)
          Container(
            key: const ValueKey('settings-loading-strip'),
            width: double.infinity,
            padding: const EdgeInsets.fromLTRB(20, 6, 20, 6),
            decoration: BoxDecoration(
              border: Border(
                bottom: BorderSide(
                  color: palette.border.withValues(alpha: 0.6),
                ),
              ),
            ),
            child: Row(
              children: [
                // ignore: prefer_const_constructors
                InlineSpinner(size: 11),
                const SizedBox(width: 8),
                Text(
                  'loading saved settings...',
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 11,
                  ),
                ),
              ],
            ),
          )
        else if (usesClientConfig && configState.loadError != null)
          Container(
            key: const ValueKey('settings-load-error-banner'),
            width: double.infinity,
            padding: const EdgeInsets.fromLTRB(20, 6, 12, 6),
            decoration: BoxDecoration(
              color: palette.error.withValues(alpha: 0.12),
              border: Border(
                bottom: BorderSide(color: palette.error.withValues(alpha: 0.5)),
              ),
            ),
            child: Row(
              children: [
                Icon(Icons.cloud_off_outlined, size: 14, color: palette.error),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'could not load saved settings: '
                    '${_friendlyError(configState.loadError!)}',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.error,
                      fontSize: 11,
                    ),
                  ),
                ),
                TextButton(
                  onPressed: configState.loading
                      ? null
                      : () => ref.read(clientConfigProvider.notifier).load(),
                  child: Text(
                    'retry',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.error,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ),
        if (shownError != null)
          Container(
            key: const ValueKey('settings-error-banner'),
            width: double.infinity,
            padding: const EdgeInsets.fromLTRB(20, 8, 20, 8),
            decoration: BoxDecoration(
              color: palette.error.withValues(alpha: 0.12),
              border: Border(
                bottom: BorderSide(color: palette.error.withValues(alpha: 0.5)),
              ),
            ),
            child: Row(
              children: [
                Icon(Icons.error_outline, size: 14, color: palette.error),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    shownError,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.error,
                      fontSize: 11,
                    ),
                  ),
                ),
                IconButton(
                  visualDensity: VisualDensity.compact,
                  iconSize: 14,
                  tooltip: 'dismiss',
                  icon: Icon(Icons.close, size: 14, color: palette.error),
                  onPressed: () {
                    setState(() => _error = null);
                    ref.read(settingsRowWriteErrorProvider.notifier).state =
                        null;
                  },
                ),
              ],
            ),
          ),
        Expanded(
          child: SingleChildScrollView(
            padding: const EdgeInsets.fromLTRB(20, 16, 20, 24),
            child: Align(
              alignment: Alignment.topLeft,
              child: ConstrainedBox(
                constraints: const BoxConstraints(maxWidth: 820),
                child: section.bodyBuilder != null
                    ? section.bodyBuilder!(context)
                    : _buildTopics(context, section),
              ),
            ),
          ),
        ),
        if (dirtyCount > 0) _buildSaveBar(section, dirtyCount),
      ],
    );
  }

  Widget _buildTopics(BuildContext context, SettingsSection section) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (var i = 0; i < section.topics.length; i++) ...[
          if (i > 0) const SizedBox(height: 12),
          _buildTopicCard(context, section.topics[i]),
        ],
        if (section.topics.isEmpty)
          Text(
            'this section has no settings yet',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
            ),
          ),
      ],
    );
  }

  Widget _buildTopicCard(BuildContext context, SettingTopic topic) {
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
          for (final row in topic.rows) _buildRow(context, row),
        ],
      ),
    );
  }

  Widget _buildRow(BuildContext context, SettingRowSpec row) {
    if (row.rowBuilder != null) {
      final target = _targetKeyFor(row);
      final binding = SettingsRowBinding(
        key: row.key,
        boundKey: target,
        hasPending: _edited.containsKey(row.key),
        pendingValue: _edited[row.key],
        apply: (value) => _setValue(row, value),
      );
      return KeyedSubtree(
        key: ValueKey('settings-row-${row.key}'),
        child: SettingsRowScope(
          binding: binding,
          child: row.rowBuilder!(context),
        ),
      );
    }
    final dirty = _edited.containsKey(row.key);
    final hint = _rowHint(row);
    if (row.trailingBuilder != null) {
      return SettingsRow(
        key: ValueKey('settings-row-${row.key}'),
        label: row.label,
        help: row.help,
        hint: hint,
        dirty: dirty,
        trailing: row.trailingBuilder!(context),
      );
    }
    return SettingsRow(
      key: ValueKey('settings-row-${row.key}'),
      label: row.label,
      help: row.help,
      hint: hint,
      dirty: dirty,
      trailing: _buildControl(row),
    );
  }

  /// Row hint shown under the label. A tui-only row (no consumer in this app)
  /// and a choice row whose stored value is outside the offered options both
  /// get an explicit marker instead of the plain hint so the user is told
  /// what the row means rather than left with a silent no-op or a value that
  /// looks normally supported.
  String? _rowHint(SettingRowSpec row) {
    final parts = <String>[];
    if (row.tuiOnly) {
      parts.add('tui only - affects the terminal client, not this app');
    }
    if (row.kind == SettingKind.choice) {
      final current = _textValue(row);
      if (current.isNotEmpty && !row.options.contains(current)) {
        parts.add(
          "stored value '$current' is not a supported option; pick a "
          'supported option to replace it',
        );
      }
    }
    return parts.isEmpty ? row.hint : parts.join('. ');
  }

  Widget _buildControl(SettingRowSpec row) {
    final palette = CyberpunkColors.active;
    final bound = _isBound(row);
    final editable = bound && !row.tuiOnly;
    switch (row.kind) {
      case SettingKind.toggle:
        return Switch(
          value: _boolValue(row),
          onChanged: editable ? (value) => _setValue(row, value) : null,
          activeTrackColor: palette.primary.withValues(alpha: 0.35),
          activeThumbColor: palette.primary,
          inactiveThumbColor: palette.textMuted,
          inactiveTrackColor: palette.surfaceAlt,
        );
      case SettingKind.choice:
        final current = _textValue(row);
        // A stored value outside the offered list (for example an older
        // config's "cancel" or a custom voice name) still renders as the
        // current choice instead of an empty dropdown.
        final options = <String>[
          if (current.isNotEmpty && !row.options.contains(current)) current,
          ...row.options,
        ];
        final value = options.contains(current) ? current : null;
        final optionStyle = CyberpunkTypography.bodySmall.copyWith(
          color: palette.textPrimary,
          fontSize: 11,
        );
        return LayoutBuilder(
          builder: (context, constraints) {
            // Expanded only when the bounded trailing slot is narrower than
            // the dropdown's natural width; wide rows keep intrinsic sizing.
            final expanded = constraints.maxWidth < 320;
            return DropdownButton<String>(
              value: value,
              isExpanded: expanded,
              dropdownColor: palette.surfaceAlt,
              // Selected item renders as RichText so the closed dropdown does not
              // put every option label (or the current one) into the Text finder
              // tree; the open menu items stay plain Text.
              selectedItemBuilder: (context) => [
                for (final option in options)
                  Align(
                    alignment: Alignment.centerLeft,
                    child: RichText(
                      overflow: TextOverflow.ellipsis,
                      maxLines: 1,
                      text: TextSpan(text: option, style: optionStyle),
                    ),
                  ),
              ],
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 11,
              ),
              underline: Container(height: 1, color: palette.border),
              iconEnabledColor: palette.textMuted,
              items: [
                for (final option in options)
                  DropdownMenuItem<String>(value: option, child: Text(option)),
              ],
              onChanged: editable
                  ? (selected) {
                      if (selected != null) _setValue(row, selected);
                    }
                  : null,
            );
          },
        );
      case SettingKind.number:
        return SizedBox(
          width: 90,
          child: TextField(
            controller: _controllerFor(row, '${_numberValue(row)}'),
            focusNode: _focusNodeFor(row),
            enabled: editable,
            textAlign: TextAlign.right,
            keyboardType: TextInputType.number,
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
              disabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: palette.border),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: palette.primary),
              ),
            ),
            onChanged: (text) => _setValue(row, int.tryParse(text) ?? 0),
          ),
        );
      case SettingKind.text:
      case SettingKind.secret:
        return SizedBox(
          width: 180,
          child: TextField(
            controller: _controllerFor(row, _textValue(row)),
            focusNode: _focusNodeFor(row),
            enabled: editable,
            obscureText: row.kind == SettingKind.secret,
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
              disabledBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: palette.border),
              ),
              focusedBorder: OutlineInputBorder(
                borderRadius: BorderRadius.circular(6),
                borderSide: BorderSide(color: palette.primary),
              ),
            ),
            onChanged: (text) => _setValue(row, text),
          ),
        );
      case SettingKind.status:
        return Container(
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
          decoration: BoxDecoration(
            border: Border.all(color: palette.border),
            borderRadius: BorderRadius.circular(3),
          ),
          child: Text(
            _textValue(row),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 10.5,
            ),
          ),
        );
      case SettingKind.action:
        return OutlinedButton(
          onPressed: null,
          style: OutlinedButton.styleFrom(
            foregroundColor: palette.textPrimary,
            side: BorderSide(color: palette.border),
            padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
            shape: RoundedRectangleBorder(
              borderRadius: BorderRadius.circular(6),
            ),
          ),
          child: Text(
            row.label,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11,
            ),
          ),
        );
      case SettingKind.file:
        return Text(
          _textValue(row),
          style: CyberpunkTypography.code.copyWith(
            color: palette.textMuted,
            fontSize: 11,
          ),
        );
    }
  }

  Widget _buildSaveBar(SettingsSection section, int dirtyCount) {
    final palette = CyberpunkColors.active;
    final label = dirtyCount == 1
        ? '1 unsaved change'
        : '$dirtyCount unsaved changes';
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 9),
      decoration: BoxDecoration(
        color: palette.surface.withValues(alpha: 0.96),
        border: Border(top: BorderSide(color: palette.primary)),
      ),
      child: Row(
        children: [
          Text(
            label,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.primary,
              fontSize: 11,
            ),
          ),
          const Spacer(),
          TextButton(
            onPressed: () => _discard(section),
            child: Text(
              'discard',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 11,
              ),
            ),
          ),
          const SizedBox(width: 6),
          FilledButton(
            onPressed: () => _save(section),
            style: FilledButton.styleFrom(
              backgroundColor: palette.primary,
              foregroundColor: palette.background,
              padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 6),
              shape: RoundedRectangleBorder(
                borderRadius: BorderRadius.circular(6),
              ),
            ),
            child: Text(
              'save',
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
  }
}
