/// App-scope state for the plans → projects-overview surface
/// (plans/20261226-plans-projects-overview leaf 02).
///
/// Everything the 003 mockup keeps in its `state` object lives here, NOT in
/// the route: the shell disposes route bodies on section switch, so
/// route-local toggles silently reset the operator's selection. All
/// providers below are app-scope Riverpod state:
///
///   * effectivePlansProjectIdProvider — the app-wide project context
///     (resolveActiveProjectProvider) — the single source of project
///     selection, shared with the shell top bar (no plans-local dropdown).
///   * selectedPlanIdProvider    — the table/bar/heatmap selection.
///   * planSurfaceModeProvider   — hierarchical | flat | burn (dependency
///     ships as a disabled button; never a settable mode).
///   * planStateFilterProvider   — all | hide-completed | in-flight | gate.
///   * plansDetailHiddenProvider — the detail-pane chevron.
///   * planUsageRollupProvider   — ONE batched rollup fetch per project
///     switch (never per-plan; 429 discipline).
///
/// Plans are fetched through [plansForProjectProvider] (one request per
/// project switch, raised to the daemon's 1000-row max so the catalog is not
/// silently capped at 50 — B-03; a page that SATURATES at that max is
/// disclosed by [plansLimitNoteProvider] — R1-06).
library;

import 'package:flutter/foundation.dart' show debugPrint;
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../models/api_models.dart' show Plan, Project;
import '../models/usage_rollup.dart';
import 'providers.dart';

/// Gantt modes. `dependency` is intentionally absent: no plan-to-plan dep
/// data is served, the button renders disabled with a tooltip.
enum PlansSurfaceMode { hierarchical, flat, burn }

/// State-filter values matching the mockup dropdown.
enum PlansStateFilter { all, hideCompleted, inFlight, needsGate }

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

/// The effective selected project id: the app-wide project context —
/// [scopedProjectProvider] (null in global scope, else the explicit
/// [activeProjectProvider] pick, else the daemon-active project mirrored by
/// [currentProjectProvider]). null when no project resolves OR when the
/// app-wide scope is global ("all projects" — consumers must check
/// [projectScopeProvider] to tell the two apart).
///
/// E-4 (bughunt 2026-12-27): this surface used to default to "the first
/// project in the daemon's list", ignoring the app-wide active-project
/// resolution. Plans now follow the SAME single source the shell top bar
/// writes — there is no plans-local project dropdown or override.
/// R1-02 (bughunt 2026-12-31 iter-2, relaxed): resolveActiveProjectProvider
/// delegates to [scopedProjectProvider] first and keeps the catalog active
/// row only as a pre-connect fallback; read the sync scoped value here first
/// so a resolved pick never waits an extra async hop (which returned a
/// stale-empty plans page on first read).
final effectivePlansProjectIdProvider = Provider<String?>((ref) {
  if (ref.watch(projectScopeProvider) == ProjectScope.global) return null;
  final scoped = ref.watch(scopedProjectProvider);
  if (scoped != null) return scoped.id;
  // valueOrNull (not value): an async error in the project resolution must
  // render the topbar's 'projects unavailable' branch, not throw in build.
  return ref.watch(resolveActiveProjectProvider).valueOrNull?.id;
});

/// Plans for the effective project: ONE `GET /api/v1/plans?project_id=`
/// request per project switch. In global scope the request omits
/// `project_id` (`listPlans(projectId: null)`) and returns plans across
/// every project, each row tagged with its project name when the catalog
/// resolves one.
final plansForProjectProvider = FutureProvider.autoDispose<List<PlanRow>>((
  ref,
) async {
  final global = ref.watch(projectScopeProvider) == ProjectScope.global;
  final client = ref.watch(sdkClientProvider);
  if (global) {
    // Resolve project names when the catalog is readable; a failed catalog
    // never blocks the all-projects plans fetch (rows fall back to the id).
    var projects = const <Project>[];
    try {
      projects = await ref.read(projectsListProvider.future);
    } catch (_) {
      projects = const <Project>[];
    }
    final raw = await client.listPlans(
      projectId: null,
      limit: kListEndpointMaxLimit,
    );
    final names = <String, String>{for (final p in projects) p.id: p.name};
    return raw.map((json) {
      final row = PlanRow.fromJson(json);
      final pid = row.plan.projectID;
      final name = (pid == null || pid.isEmpty) ? null : names[pid];
      return PlanRow(
        plan: row.plan,
        projectName: name ?? (pid == null || pid.isEmpty ? null : pid),
      );
    }).toList();
  }
  final projectId = ref.watch(effectivePlansProjectIdProvider);
  if (projectId == null) return const <PlanRow>[];
  final raw = await client.listPlans(
    projectId: projectId,
    limit: kListEndpointMaxLimit,
  );
  return raw.map(PlanRow.fromJson).toList();
});

/// True when the current scope's plans page came back SATURATED at the
/// daemon's maximum row count ([kListEndpointMaxLimit]).
///
/// R1-06 (bughunt 2026-12-31 iter-2): raising the request to the 1000-row
/// max removed the silent 50-row cap, but the wire has no offset cursor for
/// plans (`handlePlanList` parses only `limit`/`project_id`), so a catalog
/// with ≥ [kListEndpointMaxLimit] plans is still truncated with no signal.
/// This is the same disclosure contract the tasks section follows with
/// `tasks limited to 50`: the surface renders [plansLimitNoteProvider] when
/// this is true instead of presenting a saturated page as the whole catalog.
final plansCatalogSaturatedProvider = Provider<bool>((ref) {
  final rows = ref.watch(plansForProjectProvider).valueOrNull;
  if (rows == null) return false;
  return rows.length >= kListEndpointMaxLimit;
});

/// The `plans limited to N` disclosure line for a saturated plans page, or
/// null when the page is complete ([plansCatalogSaturatedProvider]).
final plansLimitNoteProvider = Provider<String?>((ref) {
  if (!ref.watch(plansCatalogSaturatedProvider)) return null;
  return 'plans limited to $kListEndpointMaxLimit';
});

/// The usage rollup: ONE batched request per project switch
/// (`GET /api/v1/usage/rollup?project_id=&days=30`). A 404 (leaf 01 not
/// deployed) degrades to [UsageRollup.unavailable] — visible zeros plus the
/// 'usage data unavailable' note, never a fabricated shape. In global scope
/// the rollup is per-project, so it is honestly unavailable (no request).
final planUsageRollupProvider = FutureProvider.autoDispose<UsageRollup>((
  ref,
) async {
  if (ref.watch(projectScopeProvider) == ProjectScope.global) {
    return UsageRollup.unavailable;
  }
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

/// One plan-table/gantt row: the real [Plan] plus its rollup-derived
/// tokens/cost (zero when the rollup is unavailable — rendered honestly).
class PlanRow {
  final Plan plan;
  final int tokens;
  final double costUsd;
  final List<UsageDay> days;

  /// Project name tag resolved in global scope (null in project scope,
  /// where every row belongs to the single active project).
  final String? projectName;

  const PlanRow({
    required this.plan,
    this.tokens = 0,
    this.costUsd = 0,
    this.days = const [],
    this.projectName,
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
