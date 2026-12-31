import 'package:flutter/foundation.dart' show ChangeNotifier;
import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Unsaved-edit flags published by settings section bodies that own their own
/// save control (the orchestrator block and the raw config file cards).
///
/// [SettingsHub]'s exit guard and section-switch guard read this imperatively
/// so leaving the settings modal or switching sections with an unsaved
/// orchestrator or raw-file edit still asks before discarding. A plain object
/// behind a [Provider] (not reactive state) because it is consulted only at
/// the moment of an exit or switch, and nested editors update it from
/// `dispose` where provider state mutation is forbidden.
class SettingsNestedDirtyTracker {
  final Set<String> _sources = <String>{};

  /// Set or clear the dirty flag for [source] ('orchestrator', a config file
  /// card id).
  void setDirty(String source, bool dirty) {
    if (dirty) {
      _sources.add(source);
    } else {
      _sources.remove(source);
    }
  }

  /// True when any nested editor holds unsaved edits.
  bool get isDirty => _sources.isNotEmpty;

  /// Number of nested editors currently holding unsaved edits.
  int get count => _sources.length;
}

final settingsNestedDirtyProvider = Provider<SettingsNestedDirtyTracker>(
  (ref) => SettingsNestedDirtyTracker(),
);

/// Last write failure reported by a settings row that talks to a provider
/// directly (the background image rows). Shown by the settings hub's error
/// banner so a failed write is named instead of becoming an unhandled
/// exception or a silent revert.
final settingsRowWriteErrorProvider = StateProvider<String?>((ref) => null);

/// Section id the next [SettingsPage] mount should open at. First-run routing
/// sets this to 'setup' when `setup/status` reports `complete: false`;
/// [SettingsPage] reads and clears it so a later manual open lands on the
/// normal first section.
final initialSettingsSectionProvider = StateProvider<String?>((ref) => null);

/// Mutable hub state that must survive the palette-live subtree remount
/// (D-01, 2026-12-31).
///
/// `PaletteLiveHost` re-keys the whole `/settings` page subtree whenever the
/// palette variant or revision changes, so `SettingsHub`'s own State is
/// dropped on a palette swap or a palette-editor save. Holding the selected
/// section and the pending edit map here keeps the user on the same section
/// with the same unsaved/dirty rows across that remount. [SettingsPage] calls
/// [reset] when the settings route itself unmounts (not a palette remount).
/// R2-02 (2026-12-31): a bound write that lands after a palette remount
/// mutates [edited] from the disposed State; [notifyChanged] wakes the
/// remounted hub so the dirty bar drops the row immediately.
class SettingsHubPersistedState extends ChangeNotifier {
  int selectedIndex = 0;
  final Map<String, dynamic> edited = <String, dynamic>{};
  final Map<String, String> editedTargets = <String, String>{};
  String? error;

  void notifyChanged() => notifyListeners();

  void reset() {
    selectedIndex = 0;
    edited.clear();
    editedTargets.clear();
    error = null;
  }
}

/// One persisted [SettingsHubPersistedState] per provider container.
final settingsHubPersistedStateProvider = Provider<SettingsHubPersistedState>(
  (ref) => SettingsHubPersistedState(),
);

/// Strips the SDK exception wrapper so a banner shows the daemon's message.
String friendlySettingsError(Object error) =>
    error.toString().replaceFirst('SdkApiException: ', '');
