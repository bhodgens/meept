// Kanban surface — the board in PROJECT CONTEXT, on the shared surface kit.
//
// Structure (the kit grammar every collection surface shares):
//   topbar  `RAIL › KANBAN` / `board` + one pill per COLUMN (its card count,
//           `n/m` when the column carries a wip limit)
//   strip   board chips (only when the account has more than one board),
//           the search field, and the PROJECT selector beside it
//   body    the board renderer (board_view.dart) or the surface's empty /
//           connection / error states
//
// PROJECT SCOPING IS HONEST, and it is the whole point of this pass: the
// kanban wire has no project on a board OR on a card (see kanban_scope.dart
// for the file:line evidence), so the board cannot ask the sidecar for a
// project and cannot be filtered by one server-side. The only real edge from
// a card to a project is `card.planId` -> the plans catalog's `project_id`,
// so the scope is applied CLIENT-SIDE over that attribution, and cards the
// catalog cannot place are counted and named as `unattributed` rather than
// quietly dropped or guessed into the selected project.
//
// Mutations (tap-to-move, takeover, the card sheet) live here because they
// need a ScaffoldMessenger and a refresh; the renderer stays dumb.

import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../models/api_models.dart' show Project;
import '../../providers/providers.dart' show projectsListProvider;
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../home/surface_kit.dart';
import 'board_view.dart';
import 'card_detail_sheet.dart';
import 'kanban_models.dart';
import 'kanban_provider.dart';
import 'kanban_scope.dart';
import 'kanban_service.dart';

/// Debounce window for reactive reloads (leaf spec: ~250 ms coalescing).
const Duration kKanbanRefreshDebounce = Duration(milliseconds: 250);

/// The kanban surface: board in project context.
class KanbanTab extends ConsumerStatefulWidget {
  const KanbanTab({super.key});

  @override
  ConsumerState<KanbanTab> createState() => _KanbanTabState();
}

class _KanbanTabState extends ConsumerState<KanbanTab> {
  List<KanbanBoard> _boards = const [];
  String? _boardId;
  List<KanbanColumn> _columns = const [];
  List<KanbanCard> _cards = const [];
  bool _loading = true;
  String? _error;

  /// Lowercased message of the last transport-level load failure
  /// (KanbanConnectionException — sidecar unreachable). Non-null renders an
  /// actionable empty state instead of the generic 'kanban error' text
  /// (kanban follow-up gap #9).
  String? _connectionMessage;
  String? _linkNote;

  StreamSubscription<KanbanBoardEvent>? _eventsSub;
  Timer? _debounce;

  /// Strip-owned search text; the "show all" escape clears it (and the
  /// project scope) so the escape actually brings cards back.
  final TextEditingController _search = TextEditingController();

  @override
  void initState() {
    super.initState();
    _subscribeBoardEvents(ref.read(kanbanServiceProvider));
    // Deferred one frame: the first load paints the spinner, then fetches.
    // Never touch provider/state during the first build.
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (mounted) _refresh();
    });
  }

  @override
  void dispose() {
    _debounce?.cancel();
    _eventsSub?.cancel();
    _search.dispose();
    super.dispose();
  }

  /// C8 interim: subscribe to boardEvents() only. The bridge's stream is
  /// single-subscription by construction (one socket per service, this
  /// surface is its sole consumer), so a remount while a previous listener is
  /// still active would throw StateError — tolerated here with a skip: manual
  /// refresh still works. Wanted seam (reported, not edited — bridge is
  /// frozen): make [KanbanService.boardEvents] return a broadcast stream.
  void _subscribeBoardEvents(KanbanService service) {
    try {
      _eventsSub = service.boardEvents().listen(_onBoardEvent);
    } on StateError {
      _eventsSub = null;
    }
  }

  void _onBoardEvent(KanbanBoardEvent event) {
    if (!mounted) return;
    if (event.linkError != null) {
      setState(() => _linkNote = event.linkError);
      return;
    }
    // A live frame means the link recovered since the last error note.
    if (_linkNote != null) setState(() => _linkNote = null);
    // WSBoard (C8) relevance filter: a typed frame that names a different
    // board is not ours; interim frames without board keys pass through.
    final boardId = event.boardId;
    if (boardId != null && _boardId != null && boardId != _boardId) return;
    // coalesce: each frame re-arms the debounce; one reload per burst.
    _debounce?.cancel();
    _debounce = Timer(kKanbanRefreshDebounce, () {
      if (mounted) _refresh();
    });
  }

  // ------------------------------------------------------------------
  // Load
  // ------------------------------------------------------------------

  Future<void> _refresh() async {
    final service = ref.read(kanbanServiceProvider);
    if (_columns.isEmpty && !_loading) setState(() => _loading = true);
    try {
      final boards = await service.listBoards();
      if (boards.isEmpty) {
        if (mounted) {
          setState(() {
            _loading = false;
            _error = 'no boards found';
            _connectionMessage = null;
            _boards = const [];
          });
        }
        return;
      }
      final keep = _boardId;
      final boardId = boards.any((b) => b.id == keep) ? keep! : boards.first.id;
      final columns = await service.listColumns(boardId);
      final cards = await service.listCards(boardId: boardId);
      if (!mounted) return;
      // sort a copy: the bridge returns fixed-length lists and test fakes
      // may hand back const ones — never mutate an input list in place.
      final sortedColumns = [...columns]
        ..sort((a, b) => a.position.compareTo(b.position));
      setState(() {
        _boards = boards;
        _boardId = boardId;
        _columns = sortedColumns;
        _cards = cards;
        _loading = false;
        _error = null;
        _connectionMessage = null;
      });
    } on KanbanApiException catch (e) {
      if (mounted) {
        setState(() {
          _loading = false;
          if (e is KanbanConnectionException) {
            // Transport failure: the sidecar gateway is unreachable. Show the
            // actionable empty state instead of the generic error (kanban
            // follow-up gap #9); keep the raw message for detail.
            _error = null;
            _connectionMessage = e.message.toLowerCase();
          } else {
            _error = e.message.toLowerCase();
            _connectionMessage = null;
          }
        });
      }
    }
  }

  Future<void> _selectBoard(String boardId) async {
    if (boardId == _boardId) return;
    setState(() => _boardId = boardId);
    await _refresh();
  }

  KanbanColumn? _columnById(String id) {
    for (final c in _columns) {
      if (c.id == id) return c;
    }
    return null;
  }

  // ------------------------------------------------------------------
  // Move / takeover (C10)
  // ------------------------------------------------------------------

  Future<void> _moveCard(String cardId, String targetColumnId) async {
    final service = ref.read(kanbanServiceProvider);
    final card = _cards.where((c) => c.id == cardId).firstOrNull;
    final target = _columnById(targetColumnId);
    try {
      await service.moveCard(cardId, targetColumnId);
      _showMessage(
        'moved${card == null ? '' : ' "${card.title}"'} to '
        '${(target?.name ?? targetColumnId).toLowerCase()}',
      );
      await _refresh();
    } on KanbanLeaseHeldException catch (e) {
      _showLeaseSnackbar(card, target, e, service);
    } on KanbanWipFullException catch (e) {
      final name = _columnById(e.columnId)?.name ?? target?.name ?? e.columnId;
      _showMessage('wip full: column ${name.toLowerCase()} limit ${e.limit}');
    } on KanbanForbiddenException catch (e) {
      _showMessage(
        'forbidden: token is missing the ${e.grant.isEmpty ? 'board' : e.grant} grant',
      );
    } on KanbanApiException catch (e) {
      _showMessage('move failed: ${e.message.toLowerCase()}');
    }
  }

  /// C10 lease refusals name the holder and its age IN WORDS (never colour
  /// only) and offer the one bypass.
  void _showLeaseSnackbar(
    KanbanCard? card,
    KanbanColumn? target,
    KanbanLeaseHeldException e,
    KanbanService service,
  ) {
    final holder = e.holder.isEmpty ? 'an episode' : e.holder.toLowerCase();
    final age = humanizeLeaseAge(e.age);
    ScaffoldMessenger.of(context)
      ..removeCurrentSnackBar()
      ..showSnackBar(
        SnackBar(
          content: Text('lease held by $holder ($age) - takeover overrides'),
          action: card == null || target == null
              ? null
              : SnackBarAction(
                  label: 'takeover',
                  onPressed: () => _takeoverCard(service, card.id, target.id),
                ),
        ),
      );
  }

  Future<void> _takeoverCard(
    KanbanService service,
    String cardId,
    String toColumnId,
  ) async {
    final target = _columnById(toColumnId);
    try {
      await service.takeoverCard(cardId, toColumnId: toColumnId);
      _showMessage(
        'took over and moved to '
        '${(target?.name ?? toColumnId).toLowerCase()}',
      );
      await _refresh();
    } on KanbanForbiddenException catch (e) {
      _showMessage(
        'forbidden: takeover needs the ${e.grant.isEmpty ? 'board.takeover' : e.grant} grant',
      );
    } on KanbanApiException catch (e) {
      _showMessage('takeover failed: ${e.message.toLowerCase()}');
    }
  }

  Future<void> _openDetail(KanbanCard card) async {
    final service = ref.read(kanbanServiceProvider);
    await showModalBottomSheet<void>(
      context: context,
      isScrollControlled: true,
      showDragHandle: true,
      backgroundColor: CyberpunkColors.darkGray,
      builder: (sheetContext) => CardDetailSheet(
        service: service,
        card: card,
        columnName: _columnById(card.columnId)?.name ?? '',
        onChanged: _refresh,
      ),
    );
  }

  void _showMessage(String message) {
    if (!mounted) return;
    ScaffoldMessenger.of(context)
      ..removeCurrentSnackBar()
      ..showSnackBar(SnackBar(content: Text(message)));
  }

  /// The empty state's escape: drop the PROJECT scope AND the search text, so
  /// the escape actually brings cards back (queue/automations grammar).
  ///
  /// The escape forces ALL PROJECTS for this surface rather than clearing the
  /// override: clearing would fall back to the app-wide project, which may be
  /// exactly the scope that hid the cards the operator is asking to see.
  void _showAll() {
    _search.clear();
    ref.read(kanbanSearchProvider.notifier).state = '';
    ref.read(kanbanProjectScopeProvider.notifier).state =
        kanbanAllProjectsScope;
  }

  // ------------------------------------------------------------------
  // Build
  // ------------------------------------------------------------------

  @override
  Widget build(BuildContext context) {
    // ONE source of truth: the surface's own selector when it has one, else
    // the app-wide top-bar picker (M10). The scope note names which.
    final scope = ref.watch(kanbanEffectiveScopeProvider);
    final projectId = scope.projectId;
    final query = ref.watch(kanbanSearchProvider);
    // The attribution catalog is only needed while a project is selected:
    // the all-projects path issues no plans request at all.
    final AsyncValue<PlanAttribution> attribution = projectId == null
        ? const AsyncData<PlanAttribution>(PlanAttribution.empty)
        : ref.watch(kanbanPlanProjectProvider);
    final attributionKnown = projectId == null || attribution.hasValue;
    final scoped = scopeKanbanCards(
      cards: _cards,
      projectId: projectId,
      planProjects:
          attribution.valueOrNull?.planProjects ?? const <String, String>{},
      attributionKnown: attributionKnown,
      query: query,
    );
    // A filter that is actually in force: the project scope once attribution
    // is known, or any non-empty search. While the plans catalog is still
    // resolving the scope hides nothing, so the surface must not claim a
    // "no cards match" state.
    final filterActive = scoped.projectApplied || query.trim().isNotEmpty;
    final projectsAsync = ref.watch(projectsListProvider);
    final projects = projectsAsync.valueOrNull ?? const <Project>[];
    final appWideName = _appWideProjectName(projects);
    final note = kanbanScopeNote(
      scoped,
      scope: scope,
      projectName: _scopeLabel(projectId, projects, projectsAsync),
      catalogNote: attribution.valueOrNull?.limitation,
    );

    return Container(
      color: CyberpunkColors.blackTransparent(0.0),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          SurfaceTopbar(
            eyebrow: 'kanban',
            title: 'board',
            pills: _pills(scoped.visible),
          ),
          SurfaceFilterStrip(
            chips: _boardChips(),
            active: _boardId ?? '',
            onPick: (id) => unawaited(_selectBoard(id)),
            searchHint: 'filter by title, ref, agent…',
            searchController: _search,
            onSearch: (value) =>
                ref.read(kanbanSearchProvider.notifier).state = value,
            trailing: [
              SurfaceScopeSelector(
                label: 'project',
                value: _scopeLabel(projectId, projects, projectsAsync),
                // Which control is driving the board: the surface's own pick
                // (`chosen here`) or `top bar`, the cleared state that
                // follows the app-wide picker.
                selectedId: _selectorId(ref.watch(kanbanProjectScopeProvider)),
                options: [
                  SurfaceScopeOption(
                    _followAppWideId,
                    'top bar · $appWideName',
                  ),
                  const SurfaceScopeOption(_allProjectsId, 'all projects'),
                  for (final project in projects)
                    SurfaceScopeOption(
                      project.id,
                      project.name.isEmpty
                          ? project.id.toLowerCase()
                          : project.name.toLowerCase(),
                    ),
                ],
                onSelected: (id) =>
                    ref
                        .read(kanbanProjectScopeProvider.notifier)
                        .state = id == _followAppWideId
                    // Clearing the surface override FALLS BACK to the
                    // app-wide project, never to "all projects".
                    ? null
                    : (id == _allProjectsId ? kanbanAllProjectsScope : id),
              ),
              IconButton(
                key: const ValueKey('kanban-refresh'),
                tooltip: 'refresh',
                iconSize: 16,
                color: CyberpunkColors.active.textMuted,
                padding: EdgeInsets.zero,
                constraints: const BoxConstraints(minWidth: 28, minHeight: 28),
                onPressed: _loading ? null : _refresh,
                icon: _loading
                    ? const SizedBox(
                        width: 14,
                        height: 14,
                        child: CircularProgressIndicator(strokeWidth: 2),
                      )
                    : const Icon(Icons.refresh),
              ),
            ],
          ),
          if (_linkNote != null)
            _NoteBand(
              noteKey: 'kanban-link-note',
              text: _linkNote!.toLowerCase(),
              tone: SurfaceTone.warn,
            ),
          if (projectId != null && !attributionKnown)
            _NoteBand(
              noteKey: 'kanban-scope-note',
              // Never claim a scope it could not apply: the board is showing
              // every card and this line says why.
              text: attribution.hasError
                  ? 'project attribution unavailable - showing every card'
                  : 'loading project attribution…',
              tone: SurfaceTone.warn,
            )
          else if (note != null)
            _NoteBand(
              noteKey: 'kanban-scope-note',
              text: note,
              tone: SurfaceTone.neutral,
            ),
          Expanded(child: _buildBody(scoped, filterActive: filterActive)),
        ],
      ),
    );
  }

  Widget _buildBody(KanbanScopedCards scoped, {required bool filterActive}) {
    if (_loading && _columns.isEmpty) {
      return const Center(child: CircularProgressIndicator());
    }
    if (_connectionMessage != null && _columns.isEmpty) {
      // Gap #9: connection refused / sidecar unreachable is actionable —
      // name the fix (opt-in sidecar) instead of a generic 'board error'.
      return Center(
        child: Column(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Text(
              'sidecar not running',
              style: TextStyle(
                color: CyberpunkColors.orangePrimary,
                fontSize: 13,
              ),
            ),
            const SizedBox(height: 4),
            Text(
              'set [kanban].enabled=true and [kanban].sidecar_enabled=true, then restart the daemon',
              style: TextStyle(
                color: CyberpunkColors.veryLightGray.withValues(alpha: 0.7),
                fontSize: 12,
              ),
            ),
            const SizedBox(height: 4),
            Padding(
              padding: const EdgeInsets.symmetric(horizontal: 24),
              child: Text(
                _connectionMessage!,
                textAlign: TextAlign.center,
                style: TextStyle(
                  color: CyberpunkColors.lightGray,
                  fontSize: 11,
                ), // TX-1: white38 -> border-muted (AX-3 contrast)
              ),
            ),
            const SizedBox(height: 8),
            FilledButton.tonal(
              key: const ValueKey('kanban-connection-retry'),
              onPressed: _refresh,
              child: const Text('retry', style: TextStyle(fontSize: 12)),
            ),
          ],
        ),
      );
    }
    if (_error != null && _columns.isEmpty) {
      return Center(
        child: Column(
          mainAxisAlignment: MainAxisAlignment.center,
          children: [
            Text(
              'kanban error: $_error',
              style: TextStyle(color: CyberpunkColors.redAlert, fontSize: 12),
            ),
            const SizedBox(height: 8),
            FilledButton.tonal(
              onPressed: _refresh,
              child: const Text('retry', style: TextStyle(fontSize: 12)),
            ),
          ],
        ),
      );
    }
    if (_columns.isEmpty) {
      return Center(
        child: Text(
          'no columns yet',
          style: TextStyle(
            color: CyberpunkColors.veryLightGray.withValues(alpha: 0.54),
            fontSize: 12,
          ),
        ),
      );
    }
    if (_cards.isNotEmpty && filterActive && scoped.visible.isEmpty) {
      // Nothing matches the filter the operator set (and the board is not
      // empty) — the kit's one-line empty state with the combined escape.
      return Center(
        child: SurfaceEmptyState(
          message: 'no cards match this filter',
          escapeLabel: 'show all',
          onEscape: _showAll,
        ),
      );
    }
    return KanbanBoardView(
      columns: _columns,
      cards: scoped.visible,
      onMove: (card, targetColumnId) =>
          unawaited(_moveCard(card.id, targetColumnId)),
      onOpenDetail: (card) => unawaited(_openDetail(card)),
    );
  }

  /// Board chips — one per board, only when the account has more than one
  /// (a single board needs no picker, the same rule the old dropdown had).
  List<SurfaceFilterChip> _boardChips() {
    if (_boards.length < 2) return const [];
    return [
      for (final board in _boards)
        SurfaceFilterChip(
          board.id,
          board.name.isEmpty
              ? board.id.toLowerCase()
              : board.name.toLowerCase(),
        ),
    ];
  }

  /// Topbar counts: one pill per column, counted from the cards the board is
  /// actually showing (so the topbar and the columns never disagree). The
  /// value is `n/m` when the column carries a wip limit — the same datum the
  /// column legend spells out in words.
  List<SurfacePill> _pills(List<KanbanCard> visible) {
    final counts = <String, int>{for (final c in _columns) c.id: 0};
    for (final card in visible) {
      final current = counts[card.columnId];
      if (current != null) counts[card.columnId] = current + 1;
    }
    return [
      for (final column in _columns)
        SurfacePill(
          column.name.toLowerCase(),
          column.wip > 0
              ? '${counts[column.id] ?? 0}/${column.wip}'
              : '${counts[column.id] ?? 0}',
          // Emphasis only, never the meaning: the column legend and the pill
          // label already say the column's name and its wip limit in words.
          tone: column.wip > 0 && (counts[column.id] ?? 0) >= column.wip
              ? SurfaceTone.warn
              : SurfaceTone.neutral,
        ),
    ];
  }

  /// The selector's word for the active scope. A project whose name the
  /// catalog has not resolved is shown by its ID — never a guessed name, and
  /// never "all projects" (that would misreport the scope in force).
  String _scopeLabel(
    String? projectId,
    List<Project> projects,
    AsyncValue<List<Project>> projectsAsync,
  ) {
    if (projectId == null) {
      if (projectsAsync.hasError) return 'projects unavailable';
      return 'all projects';
    }
    for (final project in projects) {
      if (project.id == projectId) {
        return project.name.isEmpty
            ? project.id.toLowerCase()
            : project.name.toLowerCase();
      }
    }
    return projectId.toLowerCase();
  }

  /// The selector's word for the app-wide project (the `top bar · X` option):
  /// the catalog's name, else the raw id, else `all projects` when the shell
  /// carries no project scope at all.
  String _appWideProjectName(List<Project> projects) {
    final appWide = ref.watch(kanbanAppWideProjectIdProvider);
    if (appWide == null || appWide.isEmpty) return 'all projects';
    for (final project in projects) {
      if (project.id == appWide) {
        return project.name.isEmpty
            ? project.id.toLowerCase()
            : project.name.toLowerCase();
      }
    }
    return appWide.toLowerCase();
  }

  /// Which option the selector marks as active: the surface's own override
  /// (`all`, a project id) or the cleared `top bar` state.
  String _selectorId(String? localOverride) {
    if (localOverride == null) return _followAppWideId;
    if (localOverride == kanbanAllProjectsScope) return _allProjectsId;
    return localOverride;
  }

  static const String _followAppWideId = 'topbar';
  static const String _allProjectsId = 'all';
}

/// A full-width one-line note band under the filter strip (link state, the
/// scope's hidden-card accounting). Words only — the tone is emphasis.
class _NoteBand extends StatelessWidget {
  const _NoteBand({
    required this.noteKey,
    required this.text,
    required this.tone,
  });

  final String noteKey;
  final String text;
  final SurfaceTone tone;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      width: double.infinity,
      padding: const EdgeInsets.fromLTRB(14, 5, 14, 5),
      color: tone == SurfaceTone.warn
          ? palette.warning.withValues(alpha: 0.08)
          : palette.surfaceAlt,
      child: Text(
        text,
        // The key rides the WORD, so a test can read exactly what the band
        // claims (and never has to reach through a Container).
        key: ValueKey(noteKey),
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 11,
          color: tone == SurfaceTone.warn ? palette.warning : palette.textMuted,
        ),
      ),
    );
  }
}
