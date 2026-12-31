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
// So scoping is CLIENT-SIDE on plan attribution. A card whose plan the catalog
// cannot resolve is reported as unattributed (and, when a project is selected,
// hidden *and counted*) — never guessed into the selected project. While the
// catalog is unknown the surface shows every card and says so.

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart' show sdkClientProvider;
import 'kanban_models.dart';

/// The selected project scope of the kanban surface. `null` means
/// `all projects` — the default, so a freshly mounted board hides nothing.
///
/// Deliberately NOT autoDispose: the operator's scope survives a remount of
/// the surface (the queue's filter providers use the same posture), and a
/// board refresh never resets it.
final kanbanProjectScopeProvider = StateProvider<String?>((ref) => null);

/// Free-text search over the board's cards (title, ref, employee, provenance,
/// labels). Cleared by the empty state's `show all` escape together with the
/// project scope.
final kanbanSearchProvider = StateProvider<String>((ref) => '');

/// `plan id -> owning project id`, read from the SAME plans catalog the plans
/// surface consumes (`SdkApiClient.listPlans`). Watched only while a project
/// is selected, so the all-projects path issues no extra request.
///
/// The catalog read is bounded ([_planCatalogLimit]); a card backed by a plan
/// outside the page is reported as unattributed rather than assumed.
final kanbanPlanProjectProvider =
    FutureProvider.autoDispose<Map<String, String>>((ref) async {
      final client = ref.watch(sdkClientProvider);
      final raw = await client.listPlans(limit: _planCatalogLimit);
      final out = <String, String>{};
      for (final json in raw) {
        final planId = json['id'];
        final projectId = json['project_id'];
        if (planId is String &&
            planId.isNotEmpty &&
            projectId is String &&
            projectId.isNotEmpty) {
          out[planId] = projectId;
        }
      }
      return out;
    });

/// Page size for the attribution catalog. Large enough for a real workspace,
/// bounded so a long history cannot stall the surface; anything past it shows
/// up in the unattributed count instead of being silently mis-assigned.
const int _planCatalogLimit = 200;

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

/// The honest one-line note for the scope band, or null when nothing is
/// hidden. Names both hidden buckets: a card in another project is not the
/// same thing as a card the board cannot attribute.
String? kanbanScopeNote(KanbanScopedCards scoped) {
  if (scoped.hidden == 0) return null;
  final parts = <String>[
    if (scoped.outsideProject > 0)
      '${scoped.outsideProject} in other project'
          '${scoped.outsideProject == 1 ? '' : 's'}',
    if (scoped.unattributed > 0) '${scoped.unattributed} unattributed',
  ];
  final cards = scoped.hidden == 1 ? 'card' : 'cards';
  return 'hiding ${scoped.hidden} $cards: ${parts.join(', ')}';
}
