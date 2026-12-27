import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/client_config_provider.dart';
import '../../providers/tool_exit_guard.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import 'discard_edits_dialog.dart';
import 'settings_model.dart';
import 'settings_row.dart';

/// Reads the live value for a dotted settings key; null falls back to the
/// row's `initial`.
typedef SettingsValueReader = dynamic Function(String key);

/// Writes a typed value for a dotted settings key (bool for switch, String for
/// choice/text, int for number). Leaf 02 wires this to the client config
/// store; until then the hub accepts null and edits stay local.
typedef SettingsValueWriter = Future<void> Function(String key, dynamic value);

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
    this.onDirtyChanged,
    this.readValue,
    this.writeValue,
  });

  /// High-level sections shown in the left list.
  final List<SettingsSection> sections;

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
  int _selected = 0;

  /// Edited values, keyed by row key, not yet saved.
  final Map<String, dynamic> _edited = <String, dynamic>{};

  /// Last write failure, shown in the pane so a refused change is never
  /// silently reverted.
  String? _error;

  /// Text controllers per row key, created lazily and disposed on discard.
  final Map<String, TextEditingController> _controllers =
      <String, TextEditingController>{};

  late final ToolExitGuard _exitGuard = _guardExit;
  late final ToolExitGuardRegistry _guardRegistry = ref.read(
    toolExitGuardProvider,
  );

  @override
  void initState() {
    super.initState();
    _guardRegistry.register(_exitGuard);
  }

  @override
  void dispose() {
    _guardRegistry.release(_exitGuard);
    for (final controller in _controllers.values) {
      controller.dispose();
    }
    _controllers.clear();
    super.dispose();
  }

  /// A row binds to the shared config store only when its key has a dot.
  bool _isBound(SettingRowSpec row) => row.key.contains('.');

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
    return controller;
  }

  void _dropControllers(Iterable<String> keys) {
    for (final key in keys.toList()) {
      final controller = _controllers.remove(key);
      controller?.dispose();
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
    setState(() {
      _edited[row.key] = value;
      _error = null;
    });
    widget.onDirtyChanged?.call(_edited.length);
    if (!_isBound(row)) return;
    try {
      await _boundWrite(row.key, value);
      if (!mounted) return;
      setState(() {
        _edited.remove(row.key);
      });
      widget.onDirtyChanged?.call(_edited.length);
    } catch (e) {
      // Keep the optimistic edit visible so the save bar offers retry or
      // discard when the write failed, and name the failure.
      if (!mounted) return;
      setState(() {
        _error = 'could not save ${row.label}: ${_friendlyError(e)}';
      });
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
      if (!entry.key.contains('.')) {
        failed.add(entry.key);
        continue;
      }
      try {
        await _boundWrite(entry.key, entry.value);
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
    });
    widget.onDirtyChanged?.call(_edited.length);
  }

  Future<bool> _guardExit() async {
    if (_edited.isEmpty) return true;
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
    ref.watch(clientConfigProvider);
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
    return Row(
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _buildSectionList(section, selected),
        Expanded(child: _buildPane(context, section)),
      ],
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
        onTap: () =>
            setState(() => _selected = widget.sections.indexOf(section)),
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

  Widget _buildPane(BuildContext context, SettingsSection section) {
    final palette = CyberpunkColors.active;
    final sectionKeys = _sectionRowKeys(section);
    final dirtyCount = sectionKeys.where(_edited.containsKey).length;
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
        if (_error != null)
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
                    _error!,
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
                  onPressed: () => setState(() => _error = null),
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
    if (row.rowBuilder != null) return row.rowBuilder!(context);
    final dirty = _edited.containsKey(row.key);
    if (row.trailingBuilder != null) {
      return SettingsRow(
        key: ValueKey('settings-row-${row.key}'),
        label: row.label,
        help: row.help,
        hint: row.hint,
        dirty: dirty,
        trailing: row.trailingBuilder!(context),
      );
    }
    return SettingsRow(
      key: ValueKey('settings-row-${row.key}'),
      label: row.label,
      help: row.help,
      hint: row.hint,
      dirty: dirty,
      trailing: _buildControl(row),
    );
  }

  Widget _buildControl(SettingRowSpec row) {
    final palette = CyberpunkColors.active;
    final bound = _isBound(row);
    switch (row.kind) {
      case SettingKind.toggle:
        return Switch(
          value: _boolValue(row),
          onChanged: bound ? (value) => _setValue(row, value) : null,
          activeTrackColor: palette.primary.withValues(alpha: 0.35),
          activeThumbColor: palette.primary,
          inactiveThumbColor: palette.textMuted,
          inactiveTrackColor: palette.surfaceAlt,
        );
      case SettingKind.choice:
        final current = _textValue(row);
        final value = row.options.contains(current) ? current : null;
        final optionStyle = CyberpunkTypography.bodySmall.copyWith(
          color: palette.textPrimary,
          fontSize: 11,
        );
        return DropdownButton<String>(
          value: value,
          dropdownColor: palette.surfaceAlt,
          // Selected item renders as RichText so the closed dropdown does not
          // put every option label (or the current one) into the Text finder
          // tree; the open menu items stay plain Text.
          selectedItemBuilder: (context) => [
            for (final option in row.options)
              Align(
                alignment: Alignment.centerLeft,
                child: RichText(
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
            for (final option in row.options)
              DropdownMenuItem<String>(value: option, child: Text(option)),
          ],
          onChanged: bound
              ? (selected) {
                  if (selected != null) _setValue(row, selected);
                }
              : null,
        );
      case SettingKind.number:
        return SizedBox(
          width: 90,
          child: TextField(
            controller: _controllerFor(row, '${_numberValue(row)}'),
            enabled: bound,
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
            enabled: bound,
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
