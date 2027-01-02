import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:go_router/go_router.dart';

import '../../core/platform/platform_target.dart' show isIosPlatform;
import '../../services/sdk_client.dart';
import '../../providers/providers.dart';
import '../../models/api_models.dart' show Task;
import '../../theme/colors.dart';
import '../home/surface_kit.dart' show surfaceErrorLine;
import '../ios/ios_shell_state.dart' show kIosTouchTarget;
import '../tasks/tasks_selection.dart' show activeTaskProvider;
import 'activity_models.dart';

/// Provider for activity data
final activityProvider = StateNotifierProvider<ActivityNotifier, ActivityState>(
  (ref) => ActivityNotifier(ref.read(sdkClientProvider)),
);

/// copyWith "parameter omitted" marker (see [ActivityState.copyWith]).
const _unset = Object();

class ActivityState {
  final List<ActivityRecord> records;
  final String sortMode; // "chrono" | "task" | "plan"
  final bool isLoading;
  final String? error;

  const ActivityState({
    this.records = const [],
    this.sortMode = 'chrono',
    this.isLoading = false,
    this.error,
  });

  /// Sentinel-aware copyWith (WDG-02): the plain `String? error` parameter
  /// could not express "clear" (`error: null` was identical to omitted), so
  /// a failed load left a stale error banner through every later success.
  ///
  ///   omitted            → field preserved
  ///   explicitly `null`  → field CLEARED
  ///   a value            → field set
  ActivityState copyWith({
    List<ActivityRecord>? records,
    String? sortMode,
    bool? isLoading,
    Object? error = _unset,
  }) {
    return ActivityState(
      records: records ?? this.records,
      sortMode: sortMode ?? this.sortMode,
      isLoading: isLoading ?? this.isLoading,
      error: identical(error, _unset) ? this.error : error as String?,
    );
  }
}

class ActivityNotifier extends StateNotifier<ActivityState> {
  final SdkApiClient _client;

  ActivityNotifier(this._client) : super(const ActivityState());

  Future<void> loadActivity({String? sort}) async {
    state = state.copyWith(isLoading: true, error: null);
    try {
      final result = await _client.getActivity(sort: sort);
      final activityResult = ActivityQueryResult.fromJson(result);
      state = state.copyWith(
        records: activityResult.records,
        sortMode: sort ?? 'chrono',
        isLoading: false,
      );
    } catch (e) {
      state = state.copyWith(isLoading: false, error: surfaceErrorLine(e));
    }
  }
}

/// Activity list widget with sort modes.
///
/// [sessionFilter] (05-navigation T4): when set (from the deep-link
/// `?session=` param), the rendered list shows ONLY that session's
/// records. The notifier state stays unfiltered - the filter is a view
/// concern so a plain visit (no param) keeps showing all sessions.
class ActivityList extends ConsumerStatefulWidget {
  const ActivityList({super.key, this.sessionFilter, this.onSelect});

  final String? sessionFilter;

  /// C2 narrow-layout hook: when set, tapping a row hands the record to the
  /// caller (which swaps in the detail page with a back affordance) instead
  /// of the desktop tile's jump-to-task behavior. Null keeps desktop
  /// behavior unchanged.
  final void Function(ActivityRecord record)? onSelect;

  @override
  ConsumerState<ActivityList> createState() => _ActivityListState();
}

class _ActivityListState extends ConsumerState<ActivityList> {
  @override
  void initState() {
    super.initState();
    WidgetsBinding.instance.addPostFrameCallback((_) {
      ref.read(activityProvider.notifier).loadActivity();
    });
  }

  @override
  Widget build(BuildContext context) {
    final activityState = ref.watch(activityProvider);

    return Material(
      type: MaterialType.transparency,
      child: Container(
        constraints: const BoxConstraints(minWidth: 200),
        decoration: BoxDecoration(
          border: Border(
            right: BorderSide(
              color: CyberpunkColors.orangePrimary.withValues(alpha: 0.3),
              width: 1,
            ),
          ),
        ),
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.all(16),
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                children: [
                  Text(
                    'activity',
                    style: TextStyle(
                      color: CyberpunkColors.orangePrimary,
                      fontSize: 16,
                      fontWeight: FontWeight.bold,
                    ),
                  ),
                  const SizedBox(height: 8),
                  // Sort mode segmented control
                  _SortSegmentedControl(
                    currentSort: activityState.sortMode,
                    onSortChanged: (sort) {
                      ref
                          .read(activityProvider.notifier)
                          .loadActivity(sort: sort);
                    },
                  ),
                ],
              ),
            ),
            if (activityState.isLoading)
              const Expanded(child: Center(child: CircularProgressIndicator()))
            else if (activityState.error != null)
              Expanded(
                child: Column(
                  mainAxisAlignment: MainAxisAlignment.center,
                  children: [
                    Text(
                      'error: ${activityState.error}',
                      style: TextStyle(color: CyberpunkColors.redAlert),
                    ),
                    const SizedBox(height: 8),
                    FilledButton.tonal(
                      onPressed: () =>
                          ref.read(activityProvider.notifier).loadActivity(),
                      child: const Text(
                        'retry',
                        style: TextStyle(fontSize: 12),
                      ),
                    ),
                  ],
                ),
              )
            else if (activityState.records.isEmpty)
              const Expanded(child: Center(child: Text('no activity records')))
            else
              Expanded(
                child: Builder(
                  builder: (context) {
                    final filter = widget.sessionFilter;
                    final visible = filter == null
                        ? activityState.records
                        : activityState.records
                              .where((r) => r.sessionId == filter)
                              .toList(growable: false);
                    if (visible.isEmpty) {
                      return const Center(child: Text('no activity records'));
                    }
                    return ListView.builder(
                      itemCount: visible.length,
                      itemBuilder: (context, index) {
                        final record = visible[index];
                        return _ActivityTile(
                          record: record,
                          onSelect: widget.onSelect,
                        );
                      },
                    );
                  },
                ),
              ),
          ],
        ),
      ),
    );
  }
}

/// Sort mode segmented control
class _SortSegmentedControl extends StatelessWidget {
  final String currentSort;
  final ValueChanged<String> onSortChanged;

  const _SortSegmentedControl({
    required this.currentSort,
    required this.onSortChanged,
  });

  @override
  Widget build(BuildContext context) {
    return Row(
      children: [
        _SortButton(
          label: 'chrono',
          isActive: currentSort == 'chrono',
          onTap: () => onSortChanged('chrono'),
        ),
        const SizedBox(width: 4),
        _SortButton(
          label: 'by task',
          isActive: currentSort == 'task',
          onTap: () => onSortChanged('task'),
        ),
        const SizedBox(width: 4),
        _SortButton(
          label: 'by plan',
          isActive: currentSort == 'plan',
          onTap: () => onSortChanged('plan'),
        ),
      ],
    );
  }
}

class _SortButton extends StatelessWidget {
  final String label;
  final bool isActive;
  final VoidCallback onTap;

  const _SortButton({
    required this.label,
    required this.isActive,
    required this.onTap,
  });

  @override
  Widget build(BuildContext context) {
    final touch = isIosPlatform;
    return Semantics(
      button: true,
      selected: isActive,
      label: 'sort $label',
      child: InkWell(
        onTap: onTap,
        child: Container(
          // C4: 44pt hit target on iOS; desktop keeps the compact 22pt chip.
          constraints: touch
              ? const BoxConstraints(
                  minWidth: kIosTouchTarget,
                  minHeight: kIosTouchTarget,
                )
              : null,
          alignment: touch ? Alignment.center : null,
          padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
          decoration: BoxDecoration(
            color: isActive
                ? CyberpunkColors.orangePrimary.withValues(alpha: 0.3)
                : null,
            border: Border(
              left: BorderSide(
                color: isActive
                    ? CyberpunkColors.orangePrimary
                    : CyberpunkColors.blackTransparent(0.0),
                width: 2,
              ),
            ),
          ),
          child: Text(
            label,
            style: TextStyle(
              color: CyberpunkColors.active.textPrimary.withValues(alpha: 0.7),
              fontSize: 10,
              fontFamily: 'SourceCodePro',
            ),
          ),
        ),
      ),
    );
  }
}

/// Activity tile for individual records
class _ActivityTile extends StatelessWidget {
  final ActivityRecord record;
  final void Function(ActivityRecord record)? onSelect;

  const _ActivityTile({required this.record, this.onSelect});

  @override
  Widget build(BuildContext context) {
    // 05-navigation T4: tile tap-through. A task/step record opens its
    // task detail (activeTaskProvider, the same seam the tasks list and
    // the reply chip use) and navigates to /tasks. C2 narrow layout: when
    // [onSelect] is set the tap opens the caller's detail page instead.
    final taskId = record.taskId;
    final selectable = taskId != null && taskId.isNotEmpty;
    final select = onSelect;
    final onTap = select != null
        ? () => select(record)
        : selectable
        ? () {
            final ref = ProviderScope.containerOf(context);
            ref.read(activeTaskProvider.notifier).state = Task(
              id: taskId,
              title: taskId,
              description: '',
              status: 'pending',
              createdAt: record.at,
            );
            GoRouter.maybeOf(context)?.goNamed('tasks');
          }
        : null;
    return Semantics(
      button: onTap != null,
      label: record.summary.toLowerCase(),
      child: InkWell(
        onTap: onTap,
        child: Container(
          padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 12),
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Text(
                record.summary.toLowerCase(),
                style: TextStyle(
                  color: CyberpunkColors.greenSuccess,
                  fontSize: 14,
                ),
              ),
              const SizedBox(height: 4),
              Row(
                children: [
                  Container(
                    padding: const EdgeInsets.symmetric(
                      horizontal: 6,
                      vertical: 2,
                    ),
                    decoration: BoxDecoration(
                      color: CyberpunkColors.orangePrimary.withValues(
                        alpha: 0.2,
                      ),
                      borderRadius: BorderRadius.circular(3),
                    ),
                    child: Text(
                      record.kind.toLowerCase(),
                      style: TextStyle(
                        color: CyberpunkColors.orangePrimary,
                        fontSize: 10,
                        fontFamily: 'SourceCodePro',
                      ),
                    ),
                  ),
                  const Spacer(),
                  Text(
                    record.at.toLocal().toString().substring(11, 16),
                    style: TextStyle(
                      color: CyberpunkColors.active.textMuted,
                      fontSize: 10,
                    ),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}
