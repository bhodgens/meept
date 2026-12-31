// Project scoping for the kanban surface (surface-kit pass).
//
// HONEST SCOPING — verified against the wire, not assumed:
//   * A BOARD carries no project. `internal/kanban/store.go:68-72` creates
//     `kanban_boards(id, name, updated_at)` and `KanbanBoard`
//     (`kanban_models.dart:88-102`) mirrors exactly those two payload fields.
//     Boards are therefore NOT project-owning here, so "scope by board" would
//     be a board filter wearing a project's name.
//   * A CARD carries no project either. `KanbanCard`
//     (`kanban_models.dart:142-212`) carries provenance — goal/employee/plan/
//     session/trigger — and `kanban_cards` (`store.go:83-99`) has the same
//     columns; there is no project column on the board tables at all.
//   * The sidecar REST filter is board/column only
//     (`kanban_service.dart` listCards), so no request can ask for a project.
//
// The ONE real edge from a card to a project is `card.planId` ->
// `Plan.projectId`: plans are project-owned on this daemon's wire
// (`api_models.dart` `Plan.projectID`), the projector fills `plan_id` from the
// source work item's plan (`internal/daemon/kanban_wiring.go` TaskRow/PlanRow/
// StepRow/GoalRow), and the plans surface already reads that catalog through
// `listPlans` (`plans_surface_providers.dart`).
//
// TWO SOURCES, ONE TRUTH (M10). The board follows the app-wide project (the
// shell top bar's picker, via [scopedProjectProvider]) by default; the
// surface's own selector can OVERRIDE it for this surface only. Clearing that
// selector falls back to the app-wide project — never silently to "all
// projects" — so the two scope controls on screen can never disagree about
// which one is in force: [kanbanScopeNote] names the active project AND where
// it came from.
//
// FULL CATALOG, NOT A GUESSED PAGE (H1). Attribution needs the WHOLE plans
// catalog: a card whose plan fell outside the fetched page used to be labelled
// `unattributed` and hidden from its own project (measured on the live DB:
// 480 plans against a 200-row page left 129 of 329 plan-backed cards
// unattributed). [loadPlanAttribution] drains the catalog instead of taking
// one bounded page, and when a bound is genuinely unavoidable the scope band
// says so in words instead of pretending the leftovers have no project.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart'
    show scopedProjectProvider, sdkClientProvider;
import '../../services/sdk_client.dart' show SdkApiClient;
import 'kanban_models.dart';

/// The surface's own project override. `null` = follow the app-wide project
/// (the top bar); [kanbanAllProjectsScope] = this surface shows all projects
/// regardless of the top bar; anything else = that project id.
///
/// Deliberately NOT autoDispose: an explicit override survives a remount of
/// the surface (the queue's filter providers use the same posture), and a
/// board refresh never resets it.
final kanbanProjectScopeProvider = StateProvider<String?>((ref) => null);

/// Sentinel value of [kanbanProjectScopeProvider] meaning "all projects on
/// THIS surface" — distinct from `null`, which means "follow the top bar".
/// The two are different states and the surface reports them differently.
const String kanbanAllProjectsScope = '__all__';

/// Free-text search over the board's cards (title, ref, employee, provenance,
/// labels). Cleared by the empty state's `show all` escape together with the
/// project scope.
final kanbanSearchProvider = StateProvider<String>((ref) => '');

/// Where the board's effective project scope comes from.
enum KanbanScopeSource {
  /// No project scope anywhere: every card shows.
  allProjects,

  /// The app-wide top-bar picker's project (the board follows it).
  appWide,

  /// This surface's own selector, overriding the top bar for this surface.
  local,
}

/// The project the board is actually scoped to, plus which control set it.
class KanbanEffectiveScope {
  const KanbanEffectiveScope({required this.projectId, required this.source});

  /// The project in force, or null for "all projects".
  final String? projectId;

  final KanbanScopeSource source;

  /// True when a project filter is in force (before attribution is known).
  bool get hasProject => projectId != null;

  @override
  bool operator ==(Object other) =>
      other is KanbanEffectiveScope &&
      other.projectId == projectId &&
      other.source == source;

  @override
  int get hashCode => Object.hash(projectId, source);

  @override
  String toString() => 'KanbanEffectiveScope($projectId, ${source.name})';
}

const KanbanEffectiveScope kanbanScopeAll = KanbanEffectiveScope(
  projectId: null,
  source: KanbanScopeSource.allProjects,
);

/// The precedence rule, as a pure function so it can be pinned without a tree.
///
///   1. the surface's own override ([local]) wins — `chosen here`;
///   2. else the app-wide project ([appWideProjectId]) — `from the top bar`;
///   3. else all projects.
///
/// An explicit all-projects override ([kanbanAllProjectsScope]) is a local
/// choice, not "nothing chosen": it keeps the board on all projects even while
/// the top bar is scoped to one.
KanbanEffectiveScope resolveKanbanScope({
  required String? local,
  required String? appWideProjectId,
}) {
  if (local != null) {
    if (local == kanbanAllProjectsScope) {
      return const KanbanEffectiveScope(
        projectId: null,
        source: KanbanScopeSource.local,
      );
    }
    return KanbanEffectiveScope(
      projectId: local,
      source: KanbanScopeSource.local,
    );
  }
  final appWide = appWideProjectId ?? '';
  if (appWide.isNotEmpty) {
    return KanbanEffectiveScope(
      projectId: appWide,
      source: KanbanScopeSource.appWide,
    );
  }
  return kanbanScopeAll;
}

/// The app-wide project the shell top-bar picker is showing, or null when the
/// app-wide scope is "all projects" ([ProjectScope.global]) or no project
/// resolves. This is the ONE app-wide source the board follows by default.
final kanbanAppWideProjectIdProvider = Provider<String?>((ref) {
  return ref.watch(scopedProjectProvider)?.id;
});

/// The one project scope in force on the board: the surface override, else the
/// app-wide top-bar project, else all projects.
final kanbanEffectiveScopeProvider = Provider<KanbanEffectiveScope>((ref) {
  final local = ref.watch(kanbanProjectScopeProvider);
  final appWide = ref.watch(kanbanAppWideProjectIdProvider);
  return resolveKanbanScope(local: local, appWideProjectId: appWide);
});

/// Page size for the attribution catalog. It is the DAEMON'S OWN maximum:
/// `handlePlanList` (`internal/comm/http/api_handlers.go:3743`) parses `limit`
/// with `parseIntParam(r, "limit", 50, 1, 1000)`, so 1000 is the widest page
/// the wire will ever return and asking for more would be a lie.
const int kPlanCatalogPageSize = 1000;

/// The fetched plans catalog, as attribution data plus the truth about how
/// complete it is.
///
/// [exhaustive] is false only when the daemon refuses to yield the rest of the
/// catalog: the global page saturated at the server's maximum AND the
/// per-project partition could not complete it (a saturated project page, or
/// an unreadable projects catalog). The scope band then says
/// `catalog limited to N plans` — the board never reports the invisible tail
/// as `unattributed`, which would be a fabricated fact.
class PlanAttribution {
  const PlanAttribution({
    required this.planProjects,
    required this.planCount,
    required this.exhaustive,
  });

  /// `plan id -> owning project id` for every plan the catalog resolved.
  final Map<String, String> planProjects;

  /// Plans read from the catalog (including project-less ones).
  final int planCount;

  /// True when the catalog was drained: no plan is missing from
  /// [planProjects] for want of a page.
  final bool exhaustive;

  static const PlanAttribution empty = PlanAttribution(
    planProjects: <String, String>{},
    planCount: 0,
    exhaustive: true,
  );

  /// The honest one-liner for the scope band, or null when the catalog is
  /// complete.
  String? get limitation =>
      exhaustive ? null : 'catalog limited to $planCount plans';
}

/// Reads `plan id -> project id` from the plans catalog.
///
/// One page of [kPlanCatalogPageSize] (the server's maximum) drains every real
/// catalog in one request — the live DB holds 480 plans. If that page comes
/// back saturated the wire has no offset cursor (`handlePlanList` parses only
/// `limit` and `project_id`), so the remainder is reached by PARTITION: one
/// read per project, each capped at the same maximum. A project that saturates
/// its own page is the only genuinely unreachable case, and it flips
/// [PlanAttribution.exhaustive] to false so the surface states the limit
/// instead of mislabelling cards.
PlanAttribution attributionFromPlans(
  Iterable<Map<String, dynamic>> plans, {
  required PlanAttribution into,
}) {
  final map = <String, String>{...into.planProjects};
  var count = into.planCount;
  for (final json in plans) {
    final planId = json['id'];
    if (planId is! String || planId.isEmpty) continue;
    count++;
    final projectId = json['project_id'];
    if (projectId is String && projectId.isNotEmpty) {
      map[planId] = projectId;
    }
  }
  return PlanAttribution(
    planProjects: map,
    planCount: count,
    exhaustive: into.exhaustive,
  );
}

/// Drains the plans catalog for attribution (see the file header for why a
/// single bounded page is not enough).
Future<PlanAttribution> loadPlanAttribution(SdkApiClient client) async {
  final first = await _readPage(client, null);
  if (first.exhaustive) return first;
  // The global page is saturated at the server's maximum, and the wire has no
  // offset, so read the catalog one project at a time. A project whose own
  // page is short is fully known; only a saturated PROJECT page leaves the
  // read non-exhaustive. (The global page's own saturation is not evidence of
  // incompleteness once every project has been read: it is exactly the case
  // the partition exists to repair.)
  final planProjects = <String, String>{...first.planProjects};
  var planCount = first.planCount;
  var complete = true;
  List<Map<String, dynamic>> projects;
  try {
    projects = await client.listProjects();
  } catch (_) {
    // Without the project partition there is no way to reach the tail; say so
    // rather than claim a complete catalog.
    projects = const <Map<String, dynamic>>[];
    complete = false;
  }
  for (final project in projects) {
    final id = project['id'];
    if (id is! String || id.isEmpty) continue;
    final page = await _readPage(client, id);
    planProjects.addAll(page.planProjects);
    if (page.planCount > planCount) planCount = page.planCount;
    if (!page.exhaustive) complete = false;
  }
  return PlanAttribution(
    planProjects: planProjects,
    planCount: planCount,
    exhaustive: complete,
  );
}

/// One catalog page. `exhaustive` is decided by the page's own width: a page
/// shorter than [kPlanCatalogPageSize] IS the end of the catalog.
Future<PlanAttribution> _readPage(
  SdkApiClient client,
  String? projectId,
) async {
  final rows = await client.listPlans(
    projectId: projectId,
    limit: kPlanCatalogPageSize,
  );
  return attributionFromPlans(
    rows,
    into: PlanAttribution(
      planProjects: const <String, String>{},
      planCount: 0,
      exhaustive: rows.length < kPlanCatalogPageSize,
    ),
  );
}

/// `plan id -> owning project id`, read from the SAME plans catalog the plans
/// surface consumes (`SdkApiClient.listPlans`). Watched only while a project
/// is selected, so the all-projects path issues no extra request.
final kanbanPlanProjectProvider = FutureProvider.autoDispose<PlanAttribution>((
  ref,
) async {
  final client = ref.watch(sdkClientProvider);
  return loadPlanAttribution(client);
});

/// The project a card can be attributed to, or null when the wire gives
/// nothing to attribute it by.
String? kanbanCardProject(KanbanCard card, Map<String, String> planProjects) {
  final planId = card.planId;
  if (planId.isEmpty) return null;
  return planProjects[planId];
}

/// Whether [card] matches the free-text [query]. Empty query matches all.
bool kanbanCardMatches(KanbanCard card, String query) {
  final q = query.trim().toLowerCase();
  if (q.isEmpty) return true;
  final fields = <String>[
    card.title,
    card.ref.kind,
    card.ref.id,
    card.employeeId,
    card.goalId,
    card.planId,
    card.triggerRef,
    ...card.labels,
  ];
  return fields.any((value) => value.toLowerCase().contains(q));
}

/// The result of applying the surface filters to the board's cards.
///
/// [visible] is what the board renders; the two hidden buckets are separate
/// because they mean different things and the surface says both: a card
/// attributed to ANOTHER project is genuinely elsewhere, while an
/// UNATTRIBUTED card is one the wire cannot place at all.
class KanbanScopedCards {
  const KanbanScopedCards({
    required this.visible,
    this.outsideProject = 0,
    this.unattributed = 0,
    this.projectApplied = false,
  });

  final List<KanbanCard> visible;
  final int outsideProject;
  final int unattributed;

  /// True when a project scope was actually enforced (a project is selected
  /// AND attribution is known).
  final bool projectApplied;

  int get hidden => outsideProject + unattributed;
}

/// Applies the project scope and the search to [cards].
///
/// Order: project scope first (it is the coarse filter), then search, so the
/// hidden counts describe the scope alone and do not move while the operator
/// types. When [attributionKnown] is false the project scope is NOT enforced
/// (every card stays visible) — the surface reports that instead of silently
/// emptying the board while the plans catalog loads or fails.
KanbanScopedCards scopeKanbanCards({
  required List<KanbanCard> cards,
  required String? projectId,
  required Map<String, String> planProjects,
  required bool attributionKnown,
  required String query,
}) {
  final scoped = <KanbanCard>[];
  var outside = 0;
  var unattributed = 0;
  final applying = projectId != null && attributionKnown;
  for (final card in cards) {
    if (!applying) {
      scoped.add(card);
      continue;
    }
    final owner = kanbanCardProject(card, planProjects);
    if (owner == null) {
      unattributed++;
    } else if (owner != projectId) {
      outside++;
    } else {
      scoped.add(card);
    }
  }
  final visible = query.trim().isEmpty
      ? scoped
      : scoped.where((card) => kanbanCardMatches(card, query)).toList();
  return KanbanScopedCards(
    visible: visible,
    outsideProject: outside,
    unattributed: unattributed,
    projectApplied: applying,
  );
}

/// The honest one-line note for the scope band, or null when there is nothing
/// to say.
///
/// It names THREE separate facts, never conflated:
///   * WHICH project scope is in force and which control set it —
///     `scoped to alpha project (chosen here)` vs `(from the top bar)`;
///   * what that scope hid, split into `in other project` and `unattributed`;
///   * when the plans catalog itself was bounded, that limit in words
///     (`catalog limited to N plans`) instead of counting its invisible tail
///     as unattributed.
String? kanbanScopeNote(
  KanbanScopedCards scoped, {
  KanbanEffectiveScope scope = kanbanScopeAll,
  String? projectName,
  String? catalogNote,
}) {
  final parts = <String>[];
  final projectId = scope.projectId;
  if (projectId != null) {
    final name = (projectName == null || projectName.isEmpty)
        ? projectId.toLowerCase()
        : projectName.toLowerCase();
    final source = scope.source == KanbanScopeSource.local
        ? 'chosen here'
        : 'from the top bar';
    parts.add('scoped to $name ($source)');
  }
  if (scoped.hidden > 0) {
    final hiddenParts = <String>[
      if (scoped.outsideProject > 0)
        '${scoped.outsideProject} in other project'
            '${scoped.outsideProject == 1 ? '' : 's'}',
      if (scoped.unattributed > 0) '${scoped.unattributed} unattributed',
    ];
    final cards = scoped.hidden == 1 ? 'card' : 'cards';
    parts.add('hiding ${scoped.hidden} $cards: ${hiddenParts.join(', ')}');
  }
  if (catalogNote != null && catalogNote.isNotEmpty) {
    parts.add(catalogNote);
  }
  if (parts.isEmpty) return null;
  return parts.join(' · ');
}
