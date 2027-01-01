import 'dart:convert';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../services/sdk_client.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../../widgets/loading.dart';
import 'json5_ish.dart';
import 'settings_row.dart';
import 'settings_surface_state.dart';

/// Session aging settings card: the global `[session.aging]` knobs from the
/// daemon main config file (`meept.json5`).
///
/// Reads the file through `GET /api/v1/config/main`, parses it with the shared
/// JSON5-ish decoder, and writes the edited `session.aging` block back through
/// `POST /api/v1/config/main` with every other key (other top-level blocks and
/// the aging block's sibling keys) preserved. The re-encode is plain JSON, so
/// comments in the file do not survive this card; the `config files` section's
/// raw editor stays the comment-preserving path.
///
/// Absent `session.aging` values fall back to the daemon defaults (C2):
/// aging off, keep hot 90 days, never archive hot on, roll together on,
/// prune off, archived grace 45 days, cold grace 365 days, check interval
/// 24 hours, archive directory empty, search archives off, auto thaw on.
class SessionAgingCard extends ConsumerStatefulWidget {
  const SessionAgingCard({super.key});

  @override
  ConsumerState<SessionAgingCard> createState() => _SessionAgingCardState();
}

class _SessionAgingCardState extends ConsumerState<SessionAgingCard> {
  static const String _dirtySource = 'session-aging';

  late final SdkApiClient _client;
  late final SettingsNestedDirtyTracker _dirtyTracker;

  final TextEditingController _keepHotDays = TextEditingController();
  final TextEditingController _graceDays = TextEditingController();
  final TextEditingController _coldGraceDays = TextEditingController();
  final TextEditingController _intervalHours = TextEditingController();
  final TextEditingController _archiveDir = TextEditingController();

  bool _enabled = false;
  bool _searchArchives = false;
  bool _autoThaw = true;
  bool _neverArchiveHot = true;
  bool _rollTogether = true;
  bool _pruneInsteadOfArchive = false;

  /// Decoded current main config document; every save rewrites it with the
  /// edited aging keys so unrelated blocks are preserved.
  Map<String, dynamic> _root = <String, dynamic>{};

  /// Baseline values from the last load/save, used for the dirty flag.
  Map<String, dynamic> _loaded = <String, dynamic>{};

  bool _loading = true;
  bool _saving = false;
  bool _readOnly = false;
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
    _keepHotDays.dispose();
    _graceDays.dispose();
    _coldGraceDays.dispose();
    _intervalHours.dispose();
    _archiveDir.dispose();
    super.dispose();
  }

  static int _intOf(dynamic value, int fallback) {
    if (value is int) return value;
    if (value is num) return value.toInt();
    if (value is String) return int.tryParse(value.trim()) ?? fallback;
    return fallback;
  }

  static bool _boolOf(dynamic value, bool fallback) {
    if (value is bool) return value;
    if (value is String) {
      final text = value.trim().toLowerCase();
      if (text == 'true') return true;
      if (text == 'false') return false;
    }
    return fallback;
  }

  static Map<String, dynamic> _stringKeyed(Map<dynamic, dynamic> map) {
    return map.map((key, value) => MapEntry('$key', value));
  }

  static String _friendlyError(Object error) {
    if (error is SdkApiException) return error.message;
    return error.toString().replaceFirst('SdkApiException: ', '');
  }

  Map<String, dynamic> _agingBlock(Map<String, dynamic> doc) {
    final session = doc['session'];
    if (session is! Map) return <String, dynamic>{};
    final aging = _stringKeyed(session)['aging'];
    if (aging is! Map) return <String, dynamic>{};
    return _stringKeyed(aging);
  }

  void _applyDocument(Map<String, dynamic> doc) {
    final aging = _agingBlock(doc);
    // C2 defaults; nil never_archive_hot / roll_together read as true;
    // aging enabled off, archive_dir empty, search_archives off, auto_thaw on.
    final enabled = _boolOf(aging['enabled'], false);
    final keepHot = _intOf(aging['keep_hot_days'], 90);
    final neverArchive = _boolOf(aging['never_archive_hot'], true);
    final rollTogether = _boolOf(aging['roll_together'], true);
    final prune = _boolOf(aging['prune_instead_of_archive'], false);
    final grace = _intOf(aging['grace_days'], 45);
    final coldGrace = _intOf(aging['cold_grace_days'], 365);
    final interval = _intOf(aging['interval_hours'], 24);
    final archiveDir = aging['archive_dir'] is String
        ? aging['archive_dir'] as String
        : '';
    final searchArchives = _boolOf(aging['search_archives'], false);
    final autoThaw = _boolOf(aging['auto_thaw'], true);
    _root = doc;
    _enabled = enabled;
    _searchArchives = searchArchives;
    _autoThaw = autoThaw;
    _neverArchiveHot = neverArchive;
    _rollTogether = rollTogether;
    _pruneInsteadOfArchive = prune;
    _keepHotDays.text = '$keepHot';
    _graceDays.text = '$grace';
    _coldGraceDays.text = '$coldGrace';
    _intervalHours.text = '$interval';
    _archiveDir.text = archiveDir;
    _loaded = <String, dynamic>{
      'enabled': enabled,
      'keep_hot_days': keepHot,
      'never_archive_hot': neverArchive,
      'roll_together': rollTogether,
      'prune_instead_of_archive': prune,
      'grace_days': grace,
      'cold_grace_days': coldGrace,
      'interval_hours': interval,
      'archive_dir': archiveDir,
      'search_archives': searchArchives,
      'auto_thaw': autoThaw,
    };
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _loadError = null;
      _notice = null;
    });
    _dirtyTracker.setDirty(_dirtySource, false);
    try {
      final file = await _client.getMainConfig();
      final doc = decodeJson5Object(file.content);
      if (!mounted) return;
      setState(() {
        _applyDocument(doc);
        _readOnly = !file.writable;
        _loading = false;
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    } on FormatException {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _loadError = 'the main config file is not valid json5';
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

  int? _intValue(TextEditingController controller) =>
      int.tryParse(controller.text.trim());

  String? _intError(TextEditingController controller) {
    final text = controller.text.trim();
    if (text.isEmpty) return 'enter a number';
    final value = int.tryParse(text);
    if (value == null) return 'enter a whole number';
    if (value < 0) return 'must be zero or more';
    return null;
  }

  bool _isDirty() {
    if (_loading || _loadError != null) return false;
    return _keepHotDays.text.trim() != '${_loaded['keep_hot_days']}' ||
        _graceDays.text.trim() != '${_loaded['grace_days']}' ||
        _coldGraceDays.text.trim() != '${_loaded['cold_grace_days']}' ||
        _intervalHours.text.trim() != '${_loaded['interval_hours']}' ||
        _archiveDir.text.trim() != '${_loaded['archive_dir']}' ||
        _enabled != _loaded['enabled'] ||
        _searchArchives != _loaded['search_archives'] ||
        _autoThaw != _loaded['auto_thaw'] ||
        _neverArchiveHot != _loaded['never_archive_hot'] ||
        _rollTogether != _loaded['roll_together'] ||
        _pruneInsteadOfArchive != _loaded['prune_instead_of_archive'];
  }

  void _onEdited() {
    setState(() {
      _saveError = null;
      _notice = null;
    });
    _dirtyTracker.setDirty(_dirtySource, _isDirty());
  }

  String? _validate() {
    final errors = <String?>[
      _intError(_keepHotDays),
      _intError(_graceDays),
      _intError(_coldGraceDays),
      _intError(_intervalHours),
    ];
    for (final error in errors) {
      if (error != null) return 'invalid value: $error';
    }
    final grace = _intValue(_graceDays)!;
    final coldGrace = _intValue(_coldGraceDays)!;
    if (grace >= coldGrace) {
      return 'archived grace must be less than cold grace';
    }
    return null;
  }

  String _composeContent() {
    final nextRoot = _stringKeyed(_root);
    final sessionRaw = nextRoot['session'];
    final nextSession = sessionRaw is Map
        ? _stringKeyed(sessionRaw)
        : <String, dynamic>{};
    final agingRaw = nextSession['aging'];
    final nextAging = agingRaw is Map
        ? _stringKeyed(agingRaw)
        : <String, dynamic>{};
    nextAging['enabled'] = _enabled;
    nextAging['keep_hot_days'] = _intValue(_keepHotDays);
    nextAging['never_archive_hot'] = _neverArchiveHot;
    nextAging['roll_together'] = _rollTogether;
    nextAging['prune_instead_of_archive'] = _pruneInsteadOfArchive;
    nextAging['grace_days'] = _intValue(_graceDays);
    nextAging['cold_grace_days'] = _intValue(_coldGraceDays);
    nextAging['interval_hours'] = _intValue(_intervalHours);
    nextAging['archive_dir'] = _archiveDir.text.trim();
    nextAging['search_archives'] = _searchArchives;
    nextAging['auto_thaw'] = _autoThaw;
    nextSession['aging'] = nextAging;
    nextRoot['session'] = nextSession;
    return const JsonEncoder.withIndent('  ').convert(nextRoot);
  }

  String _saveErrorFor(SdkApiException e) {
    if (e.statusCode == 400) {
      return 'the daemon rejected the json5: ${e.message}';
    }
    if (e.statusCode == 403) {
      return 'the daemon accepts config writes only from the same host '
          '(loopback), so meept.json5 cannot be saved from this gui. '
          'your edits are still here.';
    }
    return 'save failed: ${e.message}';
  }

  Future<void> _save() async {
    final validationError = _validate();
    if (validationError != null) {
      setState(() {
        _saveError = validationError;
        _notice = null;
      });
      return;
    }
    if (_readOnly) {
      setState(() {
        _saveError = 'this file is read only on the daemon host';
        _notice = null;
      });
      return;
    }
    final content = _composeContent();
    setState(() {
      _saving = true;
      _saveError = null;
      _notice = null;
    });
    try {
      await _client.saveMainConfig(content);
      if (!mounted) return;
      // B-12 (2026-12-31): the collections lane derives its state from this
      // policy; invalidate so a saved policy repaints without a restart.
      ref.invalidate(sessionAgingPolicyProvider);
      final doc = decodeJson5Object(content);
      setState(() {
        _saving = false;
        _applyDocument(doc);
        _notice = 'session aging saved. restart the daemon to load the change.';
      });
      _dirtyTracker.setDirty(_dirtySource, false);
    } on SdkApiException catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _saveError = _saveErrorFor(e);
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _saving = false;
        _saveError = 'save failed: ${_friendlyError(e)}';
      });
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      // Gate seam: the pinned card key lands only once the main config has
      // loaded (the controls exist then); the loading/error frames carry no
      // key so a wait on `session-aging-card` also waits for the load.
      key: (_loading || _loadError != null)
          ? null
          : const ValueKey('session-aging-card'),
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
                  'session aging',
                  style: CyberpunkTypography.label.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    letterSpacing: 0.2,
                  ),
                ),
                const SizedBox(width: 8),
                const InfoTip(
                  message:
                      'global retention policy for archived sessions and '
                      'collection members',
                ),
                const SizedBox(width: 8),
                Expanded(
                  child: Text(
                    'keep collection members hot and roll them together',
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
                    'loading session aging settings...',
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
                    'could not load session aging settings: $_loadError',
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
            ..._buildBody(),
        ],
      ),
    );
  }

  List<Widget> _buildBody() {
    return <Widget>[
      _switchRow(
        keyName: 'session-aging-enabled',
        label: 'aging enabled',
        hint: 'run the periodic archive rollover',
        help:
            'turns on the periodic rollover ticker that ages sessions into '
            'archive files. even when off, boot recovery runs and archived '
            'sessions stay readable',
        value: _enabled,
        onChanged: (value) {
          setState(() => _enabled = value);
          _onEdited();
        },
      ),
      _textRow(
        keyName: 'session-aging-archive-dir',
        controller: _archiveDir,
        label: 'archive directory',
        hint: 'empty uses the default archive folder',
        help:
            'folder where monthly archive files are written. leave empty to '
            'use the archive folder under the daemon data directory',
      ),
      _switchRow(
        keyName: 'session-aging-search-archives',
        label: 'search archives',
        hint: 'include archived sessions in search by default',
        help:
            'when on, search looks inside archive files unless the caller '
            'asks for a specific scope',
        value: _searchArchives,
        onChanged: (value) {
          setState(() => _searchArchives = value);
          _onEdited();
        },
      ),
      _switchRow(
        keyName: 'session-aging-auto-thaw',
        label: 'auto thaw',
        hint: 'move archived sessions back on read',
        help:
            'when on, reading messages from an archived session moves it back '
            'into hot storage. when off, reads of archived sessions fail',
        value: _autoThaw,
        onChanged: (value) {
          setState(() => _autoThaw = value);
          _onEdited();
        },
      ),
      _switchRow(
        keyName: 'session-aging-never-archive-hot',
        label: 'keep collection members hot',
        hint: 'never archive hot sessions',
        help:
            'when on, sessions in a collection are never archived or pruned. '
            'turn off to let them age out after the keep hot period',
        value: _neverArchiveHot,
        onChanged: (value) {
          setState(() => _neverArchiveHot = value);
          _onEdited();
        },
      ),
      _numberRow(
        keyName: 'session-aging-keep-hot-days',
        controller: _keepHotDays,
        label: 'keep hot period',
        hint: 'days after last activity',
        help:
            'days a collection member stays hot after its last activity. '
            'only applies when keep collection members hot is off',
        enabled: !_neverArchiveHot,
      ),
      _switchRow(
        keyName: 'session-aging-roll-together',
        label: 'roll collection sessions together',
        hint: 'one archive file per collection',
        help:
            'when on, all members of a collection roll into one archive file '
            'in the month of the most recently active member',
        value: _rollTogether,
        onChanged: (value) {
          setState(() => _rollTogether = value);
          _onEdited();
        },
      ),
      _numberRow(
        keyName: 'session-aging-grace-days',
        controller: _graceDays,
        label: 'archived grace',
        hint: 'days after last activity',
        help:
            'days a session stays in the archive listing before cold grace '
            'applies. must be less than cold grace',
      ),
      _numberRow(
        keyName: 'session-aging-cold-grace-days',
        controller: _coldGraceDays,
        label: 'cold grace',
        hint: 'days after last activity',
        help: 'days a session stays before it becomes eligible for removal',
      ),
      _numberRow(
        keyName: 'session-aging-interval-hours',
        controller: _intervalHours,
        label: 'check interval',
        hint: 'hours',
        help: 'how often the daemon runs the aging and archive rollover check',
      ),
      _switchRow(
        keyName: 'session-aging-prune-instead-of-archive',
        label: 'prune instead of archive',
        hint: 'delete eligible sessions instead of archiving them',
        help:
            'when on, eligible sessions are deleted instead of moved to an '
            'archive file. keep collection members hot still protects '
            'collection members',
        value: _pruneInsteadOfArchive,
        onChanged: (value) {
          setState(() => _pruneInsteadOfArchive = value);
          _onEdited();
        },
      ),
      _buildSaveRow(),
    ];
  }

  Widget _switchRow({
    required String keyName,
    required String label,
    required String hint,
    required String help,
    required bool value,
    required ValueChanged<bool> onChanged,
  }) {
    final palette = CyberpunkColors.active;
    return SettingsRow(
      key: ValueKey('settings-row-$keyName'),
      label: label,
      help: help,
      hint: hint,
      dirty: _isDirty(),
      trailing: Switch(
        key: ValueKey(keyName),
        value: value,
        onChanged: onChanged,
        activeTrackColor: palette.primary.withValues(alpha: 0.35),
        activeThumbColor: palette.primary,
        inactiveThumbColor: palette.textMuted,
        inactiveTrackColor: palette.surfaceAlt,
      ),
    );
  }

  Widget _textRow({
    required String keyName,
    required TextEditingController controller,
    required String label,
    required String hint,
    required String help,
  }) {
    final palette = CyberpunkColors.active;
    return SettingsRow(
      key: ValueKey('settings-row-$keyName'),
      label: label,
      help: help,
      hint: hint,
      dirty: _isDirty(),
      trailing: SizedBox(
        width: 200,
        child: TextField(
          key: ValueKey(keyName),
          controller: controller,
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
      ),
    );
  }

  Widget _numberRow({
    required String keyName,
    required TextEditingController controller,
    required String label,
    required String hint,
    required String help,
    bool enabled = true,
  }) {
    final palette = CyberpunkColors.active;
    return SettingsRow(
      key: ValueKey('settings-row-$keyName'),
      label: label,
      help: help,
      hint: hint,
      dirty: _isDirty(),
      trailing: SizedBox(
        width: 110,
        child: TextField(
          key: ValueKey(keyName),
          controller: controller,
          enabled: enabled,
          textAlign: TextAlign.right,
          keyboardType: TextInputType.number,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: enabled ? palette.textPrimary : palette.textMuted,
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
              borderSide: BorderSide(
                color: palette.border.withValues(alpha: 0.45),
              ),
            ),
            focusedBorder: OutlineInputBorder(
              borderRadius: BorderRadius.circular(6),
              borderSide: BorderSide(color: palette.primary),
            ),
          ),
          onChanged: (_) => _onEdited(),
        ),
      ),
    );
  }

  Widget _buildSaveRow() {
    final palette = CyberpunkColors.active;
    final dirty = _isDirty();
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 10),
      decoration: BoxDecoration(
        color: palette.surface.withValues(alpha: 0.96),
        border: Border(top: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (_saveError != null) ...[
            Text(
              _saveError!,
              key: const ValueKey('session-aging-error'),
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
              key: const ValueKey('session-aging-notice'),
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
                dirty ? 'unsaved session aging changes' : 'session aging ready',
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: dirty ? palette.primary : palette.textMuted,
                  fontSize: 11,
                ),
              ),
              const Spacer(),
              FilledButton(
                key: const ValueKey('session-aging-save'),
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
          if (_readOnly) ...[
            const SizedBox(height: 6),
            Text(
              'this file is read only on the daemon host, so it cannot be '
              'saved from here',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.warning,
                fontSize: 11,
              ),
            ),
          ],
        ],
      ),
    );
  }
}
