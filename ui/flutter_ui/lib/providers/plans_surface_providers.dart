/// App-scope state for the plans → projects-overview surface
/// (plans/20261226-plans-projects-overview leaf 02).
///
/// Everything the 003 mockup keeps in its `state` object lives here, NOT in
/// the route: the shell disposes route bodies on section switch, so
/// route-local toggles silently reset the operator's selection. All
/// providers below are app-scope Riverpod state:
///
///   * selectedProjectIdProvider — the project dropdown value (null = the
///     active project once it resolves).
///   * selectedPlanIdProvider    — the table/bar/heatmap selection.
///   * planSurfaceModeProvider   — hierarchical | flat | burn (dependency
///     ships as a disabled button; never a settable mode).
///   * planStateFilterProvider   — all | hide-completed | in-flight | gate.
///   * plansDetailHiddenProvider — the detail-pane chevron.
///   * planUsageRollupProvider   — ONE batched rollup fetch per project
///     switch (never per-plan; 429 discipline).
///   * planProjectsListProvider  — the dropdown source (one fetch).
///
/// Plans themselves stay in the existing [planProvider]; a project switch
/// re-issues its single loadPlans(projectId:) request.
library;

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/api_models.dart' show Plan;
import '../models/usage_rollup.dart';
import 'providers.dart';

/// Gantt modes. `dependency` is intentionally absent: no plan-to-plan dep
/// data is served, the button renders disabled with a tooltip.
enum PlansSurfaceMode { hierarchical, flat, burn }

/// State-filter values matching the mockup dropdown.
enum PlansStateFilter { all, hideCompleted, inFlight, needsGate }

/// The project dropdown value. null = "follow the active project".
final selectedProjectIdProvider = StateProvider<String?>((ref) => null);

/// The selected plan (table row / gantt bar / heatmap strip tap).
final selectedPlanIdProvider = StateProvider<String?>((ref) => null);

/// Chart mode toggle group value.
final planSurfaceModeProvider = StateProvider<PlansSurfaceMode>(
  (ref) => PlansSurfaceMode.hierarchical,
);

/// State filter dropdown value.
final planStateFilterProvider = StateProvider<PlansStateFilter>(
  (ref) => PlansStateFilter.all,
);

/// Detail-pane chevron (400px pane collapses to zero).
final plansDetailHiddenProvider = StateProvider<bool>((ref) => false);

/// Per-plan hierarchical expand/collapse state (mockup `state.collapsed`).
final planCollapsedProvider = StateProvider<Map<String, bool>>((ref) => {});

/// Projects list for the dropdown: ONE fetch, app-scope. Falls back to the
/// active project (resolveActiveProjectProvider) as the sole entry when the
/// list call fails, so the dropdown still names something real.
final planProjectsListProvider =
    FutureProvider.autoDispose<List<ProjectOption>>((ref) async {
      final client = ref.watch(sdkClientProvider);
      Object? listError;
      try {
        final raw = await client.listProjects();
        final options = raw
            .map(ProjectOption.fromJson)
            .where((o) => o.id.isNotEmpty)
            .toList();
        if (options.isNotEmpty) return options;
      } catch (e) {
        debugPrint('[warn] planProjectsListProvider: $e');
        listError = e;
      }
      final active = await ref.watch(resolveActiveProjectProvider.future);
      if (active != null) {
        return [ProjectOption(id: active.id, name: active.name)];
      }
      // Both the list call and the active-project fallback came up empty:
      // surface the original failure so the topbar can render
      // 'projects unavailable' instead of a misleading 'no projects'.
      if (listError != null) throw listError;
      return const <ProjectOption>[];
    });

/// The effective selected project id: the explicit dropdown pick, else the
/// first project (the daemon's list is the same source the active-project
/// resolution uses). null when no projects exist at all.
final effectivePlansProjectIdProvider = Provider<String?>((ref) {
  final explicit = ref.watch(selectedProjectIdProvider);
  if (explicit != null) return explicit;
  // E-4 (bughunt 2026-12-27): this surface used to default to "the first
  // project in the daemon's list", ignoring the app-wide active-project
  // resolution (`providers.dart` resolveActiveProjectProvider: explicit
  // activeProjectProvider, else the first project with status == active).
  // An operator who switched project in the session column kept seeing
  // project #1's plans under a topbar naming the project they chose.
  final active = ref.watch(resolveActiveProjectProvider).valueOrNull;
  if (active != null) return active.id;
  // valueOrNull (not value): an async error in the projects list must render
  // the topbar's 'projects unavailable' branch, not throw during build.
  final projects = ref.watch(planProjectsListProvider).valueOrNull;
  return (projects == null || projects.isEmpty) ? null : projects.first.id;
});

/// Plans for the effective project: ONE `GET /api/v1/plans?project_id=`
/// request per project switch.
final plansForProjectProvider = FutureProvider.autoDispose<List<PlanRow>>((
  ref,
) async {
  final projectId = ref.watch(effectivePlansProjectIdProvider);
  if (projectId == null) return const <PlanRow>[];
  final client = ref.watch(sdkClientProvider);
  final raw = await client.listPlans(projectId: projectId);
  return raw.map(PlanRow.fromJson).toList();
});

/// The usage rollup: ONE batched request per project switch
/// (`GET /api/v1/usage/rollup?project_id=&days=30`). A 404 (leaf 01 not
/// deployed) degrades to [UsageRollup.unavailable] — visible zeros plus the
/// 'usage data unavailable' note, never a fabricated shape.
final planUsageRollupProvider = FutureProvider.autoDispose<UsageRollup>((
  ref,
) async {
  final projectId = ref.watch(effectivePlansProjectIdProvider);
  if (projectId == null) return UsageRollup.unavailable;
  final client = ref.watch(sdkClientProvider);
  try {
    final raw = await client.getUsageRollup(projectId: projectId, days: 30);
    if (raw == null) return UsageRollup.unavailable;
    if (raw['plans'] == null && raw['totals'] == null) {
      return UsageRollup.unavailable;
    }
    return UsageRollup.fromJson(raw);
  } catch (e) {
    debugPrint('[warn] planUsageRollupProvider($projectId): $e');
    return UsageRollup.unavailable;
  }
});

/// A dropdown option row (id + name) from the projects feed.
class ProjectOption {
  final String id;
  final String name;

  const ProjectOption({required this.id, required this.name});

  static ProjectOption fromJson(Map<String, dynamic> json) {
    final id = json['id'] as String? ?? '';
    return ProjectOption(id: id, name: json['name'] as String? ?? id);
  }
}

/// One plan-table/gantt row: the real [Plan] plus its rollup-derived
/// tokens/cost (zero when the rollup is unavailable — rendered honestly).
class PlanRow {
  final Plan plan;
  final int tokens;
  final double costUsd;
  final List<UsageDay> days;

  const PlanRow({
    required this.plan,
    this.tokens = 0,
    this.costUsd = 0,
    this.days = const [],
  });

  static PlanRow fromJson(Map<String, dynamic> json) =>
      PlanRow(plan: Plan.fromJson(json));

  /// Real completion %: sum(completedSteps) / sum(totalSteps), summed over
  /// phases (master.md field contract). Zero when no phases carry steps.
  int percentComplete() {
    var done = 0;
    var total = 0;
    for (final phase in plan.phases) {
      done += phase.completedSteps;
      total += phase.totalSteps;
    }
    if (total <= 0) return 0;
    return ((done / total) * 100).round().clamp(0, 100);
  }

  /// Window span in whole days (created -> updated; confirmed replaces
  /// updated when complete — the master's timeline rule), minimum 1.
  int spanDays() {
    final end = endOfWindow();
    final days = end.difference(plan.createdAt).inDays;
    return days < 1 ? 1 : days;
  }

  /// The window's right edge: confirmedAt when the plan is complete,
  /// updatedAt otherwise.
  DateTime endOfWindow() {
    final state = plan.state.toLowerCase();
    final complete =
        state == 'completed' || state == 'confirmed' || state == 'merged';
    return (complete && plan.confirmedAt != null)
        ? plan.confirmedAt!
        : plan.updatedAt;
  }

  /// True when a strategic gate parks this plan (pending_approval /
  /// awaiting_approval shapes) — the `needs gate` filter value.
  /// Case-insensitive like [doneLike] (bughunt 2026-12-27 E-12): daemon
  /// states are lowercase today, but a capitalised state must not silently
  /// disappear from this filter while `hide completed` still matches it.
  bool get needsGate {
    final s = plan.state.toLowerCase();
    return s == 'pending_approval' || s == 'awaiting_approval';
  }

  /// In-flight = approved or executing (the mockup's `inflight` filter).
  /// Case-insensitive for the same reason as [needsGate].
  bool get inFlight {
    final s = plan.state.toLowerCase();
    return s == 'approved' || s == 'executing';
  }

  /// Done enough to hide under `hide completed`: completed / confirmed /
  /// merged / cancelled.
  bool get doneLike {
    final s = plan.state.toLowerCase();
    return s == 'completed' ||
        s == 'confirmed' ||
        s == 'merged' ||
        s == 'cancelled';
  }

  bool matchesFilter(PlansStateFilter filter) {
    switch (filter) {
      case PlansStateFilter.all:
        return true;
      case PlansStateFilter.hideCompleted:
        return !doneLike;
      case PlansStateFilter.inFlight:
        return inFlight;
      case PlansStateFilter.needsGate:
        return needsGate;
    }
  }
}
