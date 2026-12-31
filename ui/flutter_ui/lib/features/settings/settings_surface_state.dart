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

  /// Live [SettingsPage] states on this container (R2-15). Per-container, not
  /// static, so two ProviderContainers (or tests) never share a counter.
  int _livePages = 0;

  /// Number of live settings pages currently mounted on this container.
  int get livePages => _livePages;

  /// Records a [SettingsPage] mount. Overlapping mounts (a palette-live
  /// remount disposes and re-inflates in the same frame) keep the count above
  /// zero so the persisted hub state survives.
  void pageMounted() => _livePages++;

  /// Records a [SettingsPage] unmount; true when this was the last live page.
  bool pageUnmounted() {
    if (_livePages > 0) _livePages--;
    return _livePages == 0;
  }

  /// Resets the hub state only if no page is live at this instant — the
  /// post-frame re-check that keeps a same-frame remount from resetting.
  void resetIfNoLivePages() {
    if (_livePages == 0) reset();
  }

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
