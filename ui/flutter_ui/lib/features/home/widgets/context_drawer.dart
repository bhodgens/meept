import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:dio/dio.dart' show CancelToken;

import '../../../features/changes/changes_models.dart'
    show ChangeJournalEntry, PendingChange;
import '../../../models/api_models.dart' show Plan, PlanPhase, Session, Task;
import '../../../providers/providers.dart';
import '../../../services/sdk_client.dart' show SdkApiException;
import '../../overwatch/overwatch_provider.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';
import '../../../widgets/loading.dart' show LoadingNote;
import '../surface_kit.dart' show surfaceErrorLine;
import 'drawer_branches_tab.dart' show DrawerBranchesTabBody;
import 'drawer_session_tab.dart' show DrawerSessionTabBody;
import 'drawer_trace_tab.dart' show DrawerTraceTabBody;

/// GUI-C2: drawer width when open. The shell owns the 0-when-closed half of
/// the contract (`gui_shell.dart`), so this widget always fills its slot.
const double kContextDrawerWidth = 340;

/// Drawer tabs, in render order.
///
/// Wave B (2026-12-26, session-consolidation owner ruling): the surface
/// started as the 5-tab consolidation shape — `session | plans | trace |
/// tasks | changes`. `tools` folded away (the tools dropdown stays reachable
/// from the rail/top bar).
///
/// Owner ruling (302-tree-outline ship): the `tasks` tab is RETIRED. Tasks
/// have exactly one surface — the full-width rail section
/// `features/tasks/tasks_section.dart` (`GuiSection.tasks`) — so the drawer
/// keeps four tabs: `session | plans | trace | changes`. Keeping a second
/// mounted tasks pane in the drawer duplicated the tree/inspector and split
/// ownership of the same providers.
///
/// `branches` (2026-12-30) slots in where `tasks` used to sit — after
/// `plans`, before `trace`: branches are project-scoped, so they belong next
/// to the plan whose project they describe.
enum ContextTab { session, plans, branches, trace, changes }

/// Stable test handle for the drawer container.
const Key kContextDrawerKey = ValueKey('context-drawer');

Key contextTabKey(ContextTab tab) => ValueKey('drawer-tab-${tab.name}');

Key contextTabBodyKey(ContextTab tab) => ValueKey('drawer-body-${tab.name}');

/// Collapsible plan | tools | changes drawer.
///
/// The shell mounts this at [kContextDrawerWidth] and renders the slot at
/// exactly 0 width while collapsed, so this widget never has to know whether
/// it is visible. Tab selection lives in the shell ([tab] + [onTab]) so the
/// open/closed toggle can unmount the body without losing the chosen tab.
/// One-shot activation delay for the changes tab's feed read (POL-05).
///
/// `@visibleForTesting` seam: production keeps the documented 1s timer; a test
/// that asserts the PRE-activation state (no registry read at mount) raises it
/// so wall-clock load cannot fire the timer mid-assertion.
@visibleForTesting
Duration changesTabActivationDelay = const Duration(seconds: 1);

class ContextDrawer extends ConsumerWidget {
  const ContextDrawer({
    super.key,
    required this.tab,
    required this.onTab,
    required this.onClose,
  });

  /// Selected tab.
  final ContextTab tab;

  /// Tab pick. The shell stores the new value.
  final ValueChanged<ContextTab> onTab;

  /// Close button pick. The shell owns the collapsed state.
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;

    return Container(
      key: kContextDrawerKey,
      decoration: BoxDecoration(
        // Owner ruling 2026-12-25: whole-app gui-bg.png background — the
        // drawer is transparent over the shell-level BackgroundImage, not
        // an opaque surface.
        // Right edge of the grid: the drawer sits against the window.
        border: Border(left: BorderSide(color: palette.border)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          _DrawerHeader(tab: tab, onTab: onTab, onClose: onClose),
          // The body scrolls on its own so the header stays put.
          Expanded(
            child: SingleChildScrollView(
              padding: const EdgeInsets.fromLTRB(12, 8, 12, 16),
              child: KeyedSubtree(
                key: contextTabBodyKey(tab),
                child: switch (tab) {
                  ContextTab.session => const DrawerSessionTabBody(),
                  // ignore: prefer_const_constructors
                  ContextTab.plans => _PlanBody(),
                  // Palette-repaint law: this body reads CyberpunkColors.*, so
                  // a const instance would freeze its colours.
                  // ignore: prefer_const_constructors
                  ContextTab.branches => DrawerBranchesTabBody(),
                  ContextTab.trace => const DrawerTraceTabBody(),
                  ContextTab.changes => const _ChangesBody(),
                },
              ),
            ),
          ),
        ],
      ),
    );
  }
}

/// Scrolls the pill strip so the pill inside [child] is on screen whenever it
/// takes focus.
///
/// WHY NOT THE TRAVERSAL CALLBACK: the policy that walks the drawer's groups is
/// the app's reading-order one, and its default `requestFocusCallback` reveals
/// the target with `Scrollable.ensureVisible(alignment: 1)` — trailing-edge
/// aligned. For a strip already scrolled to its end that leaves the FIRST pill
/// parked outside the window on the left when focus wraps back to it: focus
/// moves, nothing visible changes, and a keyboard user loses their place. Doing
/// the reveal on the pill's own focus change covers EVERY way focus can arrive
/// (forward Tab, wrap-around from the collapse control, programmatic focus) and
/// centers the target so it is never half-clipped.
///
/// The wrapper is not a control: `canRequestFocus: false` + `skipTraversal:
/// true` keep it out of the Tab order (and out of the semantics tree).
class _PillRevealer extends StatelessWidget {
  const _PillRevealer({required this.child});

  final Widget child;

  @override
  Widget build(BuildContext context) {
    return Focus(
      canRequestFocus: false,
      skipTraversal: true,
      onFocusChange: (hasFocus) {
        if (!hasFocus) return;
        Scrollable.ensureVisible(
          context,
          alignment: 0.5,
          alignmentPolicy: ScrollPositionAlignmentPolicy.explicit,
          duration: Duration.zero,
        );
      },
      child: child,
    );
  }
}

/// Three pill tabs plus the close affordance.
class _DrawerHeader extends StatelessWidget {
  const _DrawerHeader({
    required this.tab,
    required this.onTab,
    required this.onClose,
  });

  final ContextTab tab;
  final ValueChanged<ContextTab> onTab;
  final VoidCallback onClose;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      // #349: zero vertical padding + 44px control keeps the header compact
      // while the collapse control meets the 44px touch-target minimum.
      padding: const EdgeInsets.fromLTRB(10, 0, 0, 0),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border)),
      ),
      child: Row(
        children: [
          // Wave B (2026-12-26; four pills since the tasks tab retired):
          // the pill strip scrolls horizontally instead of overflowing a
          // 340px drawer.
          //
          // Keyboard reachability (2026-12-30): a plain horizontal scroll view
          // leaves the traversal order up to the geometry. The strip is wider
          // than the ~286px the header gives it (five pills ≈ 456px), so the
          // pills that start outside the viewport keep LAYOUT rects that run
          // past the drawer's right edge and overlap the collapse control's
          // band. Reading-order traversal then interleaves the collapse
          // control BETWEEN the pills — Tab went session → plans → branches →
          // collapse → trace → collapse → changes, so `trace` and `changes`
          // were unreachable in the pill row and two of five tabs could not be
          // picked from the keyboard. The strip is therefore its own traversal
          // group ordered by WIDGET order: Tab walks the pills in the order
          // they render (session, plans, branches, trace, changes) and reaches
          // the collapse control after them. The group's own rect is the
          // viewport, so the parent's reading order still puts it before the
          // collapse control. Each stop goes through the default traversal
          // callback, which calls `Scrollable.ensureVisible`, so a pill that
          // starts off-screen is scrolled into the visible window as it takes
          // focus — keyboard users see what they landed on.
          Expanded(
            child: FocusTraversalGroup(
              policy: WidgetOrderTraversalPolicy(),
              child: SingleChildScrollView(
                scrollDirection: Axis.horizontal,
                child: Row(
                  children: [
                    for (final value in ContextTab.values)
                      Padding(
                        padding: const EdgeInsets.only(right: 4),
                        child: _PillRevealer(
                          child: _TabPill(
                            key: contextTabKey(value),
                            label: value.name,
                            selected: value == tab,
                            onTap: () => onTab(value),
                          ),
                        ),
                      ),
                  ],
                ),
              ),
            ),
          ),
          // Owner ruling 2026-12-25: the close control is a '>' COLLAPSE
          // chevron, not an 'x'. Collapsing leaves the shell's reopen strip
          // (a '<' chevron) in place, so the drawer can always be expanded
          // again with a single click.
          Semantics(
            label: 'collapse context panel',
            button: true,
            child: IconButton(
              key: const ValueKey('drawer-close'),
              tooltip: 'collapse context panel',
              iconSize: 14,
              visualDensity: VisualDensity.standard,
              padding: EdgeInsets.zero,
              // #349: 44x44 hit target (visual glyph stays 14).
              constraints: const BoxConstraints.tightFor(width: 44, height: 44),
              icon: Icon(Icons.chevron_right, color: palette.textMuted),
              onPressed: onClose,
            ),
          ),
        ],
      ),
    );
  }
}

/// One header tab. `InkWell` gives the focus ring and the Enter/Space
/// activation for free; the transparent `Material` keeps it usable when the
/// drawer is pumped without a `Material` ancestor.
class _TabPill extends StatelessWidget {
  const _TabPill({
    super.key,
    required this.label,
    required this.selected,
    required this.onTap,
  });

  final String label;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final foreground = selected ? palette.primary : palette.textMuted;

    return Semantics(
      button: true,
      selected: selected,
      label: label,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(10),
          focusColor: palette.primary.withValues(alpha: 0.12),
          child: Container(
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 3),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              borderRadius: BorderRadius.circular(10),
            ),
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: foreground,
                fontSize: 11,
                fontWeight: selected ? FontWeight.w600 : FontWeight.w400,
              ),
            ),
          ),
        ),
      ),
    );
  }
}

/// Small uppercase-free section heading (`leaves`, `blockers`).
class _SectionLabel extends StatelessWidget {
  const _SectionLabel(this.text, {required this.color});

  final String text;
  final Color color;

  @override
  Widget build(BuildContext context) {
    return Text(
      text,
      style: CyberpunkTypography.label.copyWith(
        color: color,
        fontSize: 10,
        letterSpacing: 0.8,
      ),
    );
  }
}

/// label / value grid: 56px label column, value ellipsised.
class _KeyValueGrid extends StatelessWidget {
  const _KeyValueGrid({required this.rows});

  final List<(String, String)> rows;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        for (final row in rows)
          Padding(
            padding: const EdgeInsets.only(bottom: 3),
            child: Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                SizedBox(
                  width: 52,
                  child: Text(
                    row.$1,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 10,
                    ),
                  ),
                ),
                Expanded(
                  child: Text(
                    row.$2,
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                    ),
                  ),
                ),
              ],
            ),
          ),
      ],
    );
  }
}

/// One leaf row: status dot + name + the status word.
class _StatusRow extends StatelessWidget {
  const _StatusRow({required this.name, required this.status, this.detail});

  final String name;

  /// `done | run | todo`.
  final String status;

  /// Optional trailing count (`completed/total`).
  final String? detail;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = switch (status) {
      'done' => palette.secondary,
      'run' => palette.warning,
      _ => palette.textMuted,
    };
    return Padding(
      padding: const EdgeInsets.only(bottom: 3),
      child: Row(
        children: [
          Container(
            width: 6,
            height: 6,
            decoration: BoxDecoration(color: color, shape: BoxShape.circle),
          ),
          const SizedBox(width: 6),
          Expanded(
            child: Text(
              name,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontSize: 11,
              ),
            ),
          ),
          if (detail != null && detail!.isNotEmpty) ...[
            const SizedBox(width: 6),
            Text(
              detail!,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 10,
                fontFamily: 'monospace',
              ),
            ),
          ],
          const SizedBox(width: 6),
          Text(
            status,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: color,
              fontSize: 10,
            ),
          ),
        ],
      ),
    );
  }
}

// ---------------------------------------------------------------------------
// plan tab
// ---------------------------------------------------------------------------

/// Plan snapshot projected from the providers `PlansTab` already loads:
/// `planProvider` (plan rows + phases), `taskProvider` (the plan's bound task,
/// used for its owner) and `activeSessionProvider` (session scoping).
///
/// No load is triggered here and no RPC is added: the plans section owns
/// fetching, and an empty provider renders `no active plan`.
class _PlanBody extends ConsumerWidget {
  const _PlanBody();

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final planState = ref.watch(planProvider);
    final tasks = ref.watch(taskProvider).tasks;

    if (planState.isLoading) {
      // ignore: prefer_const_constructors
      return LoadingNote('loading plans');
    }
    if (planState.error != null) {
      return Text(
        'plans unavailable: ${surfaceErrorLine(planState.error!)}',
        key: const ValueKey('drawer-plan-error'),
        style: _note(palette.error),
      );
    }

    // The selection is shared with the branches tab (one derivation, so the
    // two panes can never describe different plans).
    final plan = ref.watch(drawerActivePlanProvider);
    if (plan == null) {
      return Text('no active plan', style: _note(palette.textMuted));
    }

    final phase = _activePhase(plan);
    final owner = _ownerOf(plan, tasks);
    final blockers = [
      for (final p in plan.phases)
        if (p.state == 'failed') 'phase ${p.name.toLowerCase()} failed',
    ];

    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _KeyValueGrid(
          rows: [
            ('plan', plan.title.toLowerCase()),
            ('phase', phase == null ? '-' : _phaseLabel(phase)),
            ('leaf', _leafLabel(phase)),
            ('owner', owner ?? '-'),
            ('gate', '-'),
          ],
        ),
        const SizedBox(height: 14),
        _SectionLabel('leaves', color: palette.primary),
        const SizedBox(height: 4),
        if (plan.phases.isEmpty)
          Text('none.', style: _note(palette.textMuted))
        else
          for (final p in plan.phases)
            _StatusRow(
              name: p.name.toLowerCase(),
              status: _phaseStatus(p.state),
              detail: '${p.completedSteps}/${p.totalSteps}',
            ),
        const SizedBox(height: 14),
        _SectionLabel('blockers', color: palette.primary),
        const SizedBox(height: 4),
        if (blockers.isEmpty)
          Text('none.', style: _note(palette.textMuted))
        else
          for (final line in blockers)
            Padding(
              padding: const EdgeInsets.only(bottom: 2),
              child: Text(line, style: _note(palette.warning)),
            ),
      ],
    );
  }

  static TextStyle _note(Color color) =>
      CyberpunkTypography.bodySmall.copyWith(color: color, fontSize: 11);
}

/// Public entry to the plans tab body: the iOS context sheet renders the same
/// body the desktop drawer shows (no forked tab logic).
class DrawerPlansTabBody extends StatelessWidget {
  const DrawerPlansTabBody({super.key});

  @override
  // Palette-repaint law: _PlanBody reads CyberpunkColors.*, so a const
  // instance would freeze its colours.
  // ignore: prefer_const_constructors
  Widget build(BuildContext context) => _PlanBody();
}

/// The plan the drawer describes (live plan first, then the session-bound
/// plan, then the newest) now lives in `plan_provider.dart` as
/// [activeDrawerPlan] / [drawerActivePlanProvider] — the branches tab reads
/// the same selection.

/// First phase that has not finished, else the last one.
PlanPhase? _activePhase(Plan plan) {
  if (plan.phases.isEmpty) return null;
  for (final phase in plan.phases) {
    if (phase.state != 'completed' && phase.state != 'confirmed') {
      return phase;
    }
  }
  return plan.phases.last;
}

String _phaseLabel(PlanPhase phase) =>
    '${phase.sequence} ${phase.name.toLowerCase()}';

/// A phase's leaves are its steps, and the plans API ships step COUNTS rather
/// than named steps, so the leaf row reports where execution sits inside the
/// active phase.
String _leafLabel(PlanPhase? phase) {
  if (phase == null || phase.totalSteps <= 0) return '-';
  final index = phase.completedSteps >= phase.totalSteps
      ? phase.totalSteps
      : phase.completedSteps + 1;
  return 'step $index/${phase.totalSteps}';
}

/// `done | run | todo` — the drawer's three status words.
String _phaseStatus(String state) {
  switch (state) {
    case 'completed':
    case 'confirmed':
      return 'done';
    case 'approved':
    case 'executing':
    case 'in_progress':
    case 'running':
      return 'run';
    default:
      return 'todo';
  }
}

/// Owner of the plan: the agent the plan's bound task is assigned to. The
/// plans API carries no owner field of its own.
String? _ownerOf(Plan plan, List<Task> tasks) {
  final taskId = plan.taskID;
  if (taskId == null || taskId.isEmpty) return null;
  for (final task in tasks) {
    if (task.id != taskId) continue;
    final agentId = task.agentId;
    if (agentId != null && agentId.isNotEmpty) return agentId.toLowerCase();
  }
  return null;
}

// ---------------------------------------------------------------------------
// tools tab (retired, wave B 2026-12-26)
// ---------------------------------------------------------------------------

// The current-turn tool-call list tab was folded away with the consolidation
// (owner ruling): the drawer's surface is session | plans | branches | trace
// | changes (tasks retired 2026-12-29), and tool calls remain visible in the
// transcript bubbles plus the tools dropdown (rail/top bar). Its body and
// helpers were deleted with the tab.

// ---------------------------------------------------------------------------
// changes tab
// ---------------------------------------------------------------------------

/// Public entry to the changes tab body: the iOS context sheet renders the
/// same body the desktop drawer shows (no forked tab logic).
class DrawerChangesTabBody extends StatelessWidget {
  const DrawerChangesTabBody({super.key});

  @override
  Widget build(BuildContext context) => const _ChangesBody();
}

/// Changes tab: the review surface for this session's staged writes.
///
/// Master/detail inside the drawer (sketch contextual-moves/04-changes,
/// variant B): a summary header (total plus counts by add/modify/delete), one
/// row per staged file (status dot + status WORD + path + `+a/-r`), and a
/// detail pane showing the selected file's unified diff with the per-file
/// `accept` / `reject` decision.
///
/// Data seam (issue #286, kept): the ROWS and their decision envelopes are the
/// OW-C2 attention feed's `changes` kind ([changeCardsProvider]) — one item per
/// staged file, session-scoped, each carrying its option-level resolve rpcs. The
/// feed carries no diff BYTES, so the file bodies come from the pending-changes
/// registry (the same `listPendingChanges` the changes tool panel reads) — one
/// aggregate read per activation, joined by change id. A row the registry does
/// not list (or a registry read that failed) still renders: its status word
/// falls back to `modify`, its counts to the feed's own facts line, and its diff
/// pane says the bytes are unavailable — never an invented diff.
///
/// Activation contract (POL-05, kept): `overwatch_provider`'s
/// `setPollingActive` doc forbids a mount-time HTTP call (it would leave a Dio
/// timeout timer pending at teardown), so the tab's reads ride the one-shot 1s
/// timer: the feed refresh AND the registry read both fire there, and
/// `dispose()` cancels the timer plus any in-flight registry request.
///
/// Reject: `changes.reject` EXISTS (internal/daemon/changes_rpc.go registers the
/// RPC; `SdkApiClient.rejectPendingChange` is its HTTP twin; the feed names it
/// at option level), so the surface wires it. [changesRejectRpcProvider] is the
/// seam that keeps the "no verb" posture renderable: when it is null a row shows
/// no live reject control and one note line instead of an invented call.
class _ChangesBody extends ConsumerStatefulWidget {
  const _ChangesBody();

  @override
  ConsumerState<_ChangesBody> createState() => _ChangesBodyState();
}

/// Files the drawer lists before folding the tail into a `+n more` line.
///
/// The drawer is 340px wide and its body is one scrolling column, so an
/// unbounded row list would push the diff pane out of the viewport. The cap
/// keeps master and detail visible together; since the 2026-12-30 retirement
/// of `/tools/changes` this body is the ONLY changes review list, so the
/// `+n more` line names the remainder instead of pointing at a panel.
const int _kDrawerMaxChangeRows = 8;

/// How many accepted entries the journal view asks the daemon for.
///
/// The journal is append-only and unbounded server-side, so the read carries
/// an explicit `limit` (`GET /api/v1/changes/journal?limit=`) and the surface
/// renders exactly what came back — never an implied "all".
const int _kDrawerJournalLimit = 50;

/// Which half of the changes surface is showing.
///
/// `pending` (the default) keeps every pre-existing review behaviour: the
/// attention-feed rows, the diff detail pane and accept/reject. `journal`
/// lists ACCEPTED entries with per-entry revert — the surface the retired
/// `features/changes/changes_panel.dart` was the only home of.
enum DrawerChangesMode { pending, journal }

/// Stable key for one half's switch pill
/// (`drawer-changes-mode-pending` / `-journal`).
Key _modeKey(DrawerChangesMode mode) =>
    ValueKey('drawer-changes-mode-${mode.name}');

/// One drawer session's view of the changes surface.
///
/// WHY THIS IS A PROVIDER, NOT [_ChangesBodyState] FIELDS: the drawer mounts
/// one body per tab (`KeyedSubtree(key: contextTabBodyKey(tab))`), so a tab
/// switch unmounts the changes body and its State with it. Held locally, the
/// half (`pending | journal`) and the selected row died on the way out:
/// changes → branches → changes came back on `pending` with the first row
/// selected, silently losing what the operator was reading. The view state
/// therefore lives here, app-scope, and the body reads and writes it.
///
/// [revertedIds] is the LOCAL memory of reverts this drawer session
/// dispatched. The journal's wire rows carry no status after a revert — the
/// daemon keeps the entry (`Journal.Revert` restores the file, it does not
/// delete the row) — so a re-read hands the entry back looking revertable and
/// a retry fails with 409 `changed since apply`. Remembering the ids lets the
/// surface render the row as already reverted (the word, no action) instead of
/// hiding the fact that it is still in the log.
@immutable
class DrawerChangesView {
  const DrawerChangesView({
    this.mode = DrawerChangesMode.pending,
    this.selectedId,
    this.revertedIds = const <String>{},
  });

  /// Which half of the surface is showing.
  final DrawerChangesMode mode;

  /// Selected pending row's change id; null selects the first row.
  final String? selectedId;

  /// Journal entry ids this drawer session already reverted.
  final Set<String> revertedIds;

  DrawerChangesView withMode(DrawerChangesMode value) => DrawerChangesView(
    mode: value,
    selectedId: selectedId,
    revertedIds: revertedIds,
  );

  DrawerChangesView withSelection(String? value) => DrawerChangesView(
    mode: mode,
    selectedId: value,
    revertedIds: revertedIds,
  );

  DrawerChangesView withReverted(String entryId) => DrawerChangesView(
    mode: mode,
    selectedId: selectedId,
    revertedIds: <String>{...revertedIds, entryId},
  );
}

/// Holds [DrawerChangesView] for the drawer's CURRENT session.
///
/// [build] watches the active session id, so switching sessions recreates the
/// view: a selection and the locally-reverted ids belong to ONE drawer session
/// and can never leak onto another session's rows.
class DrawerChangesViewNotifier extends Notifier<DrawerChangesView> {
  @override
  DrawerChangesView build() {
    ref.watch(activeSessionProvider.select((session) => session?.id));
    return const DrawerChangesView();
  }

  /// Select [changeId]; null clears the selection (the first row wins).
  void select(String? changeId) => state = state.withSelection(changeId);

  /// Switch halves without touching the pending selection.
  void setMode(DrawerChangesMode mode) => state = state.withMode(mode);

  /// Remember that this drawer session reverted [entryId].
  void markReverted(String entryId) => state = state.withReverted(entryId);
}

/// The drawer session's changes view (see [DrawerChangesView]).
final drawerChangesViewProvider =
    NotifierProvider<DrawerChangesViewNotifier, DrawerChangesView>(
      DrawerChangesViewNotifier.new,
    );

/// One reviewable file: the feed card (decision envelopes) joined with the
/// registry entry (diff bytes), projected onto what the surface renders.
class _ChangeRow {
  const _ChangeRow({
    required this.changeId,
    required this.card,
    required this.path,
    required this.status,
    required this.added,
    required this.removed,
    required this.diff,
  });

  /// Registry handle (`chg-1`): what `changes.accept` / `changes.reject` bind.
  final String changeId;

  /// The feed card this row was projected from; null only for a hand-built
  /// row (tests / previews). Never null for a row the drawer renders today.
  final ChangeCardModel? card;

  /// File path, lowercase (UI string parity mandate).
  final String path;

  /// `add` | `modify` | `delete`, derived from the diff's file headers.
  final String status;

  final int added;
  final int removed;

  /// Unified diff body; '' when the registry supplied no bytes for this file.
  final String diff;
}

class _ChangesBodyState extends ConsumerState<_ChangesBody> {
  /// `changes.accept`: the verb with a dedicated client call (the accept path
  /// the changes tool panel uses).
  static const String _acceptRpc = 'changes.accept';

  /// The session-scoped view (half + selection + locally-reverted ids).
  DrawerChangesView get _view => ref.read(drawerChangesViewProvider);

  DrawerChangesViewNotifier get _viewNotifier =>
      ref.read(drawerChangesViewProvider.notifier);

  /// The active session id right now ('' when none).
  String get _sessionId => ref.read(activeSessionProvider)?.id ?? '';

  /// Timer armed on mount that performs the one feed read (POL-05). The refresh
  /// must NOT fire at mount time: overwatch_provider's activation contract (its
  /// `setPollingActive` doc) forbids a mount-time HTTP call — it would leave a
  /// Dio timeout timer pending at teardown. A one-shot 1s timer is the
  /// documented activation shape; dispose() cancels it. The registry diff read
  /// rides the same tick, so the tab still opens with exactly one activation
  /// point.
  Timer? _feedReadTimer;

  /// True once the activation timer fired — the registry read is gated on it so
  /// no HTTP call can start before activation.
  bool _activated = false;

  /// Registry bytes for the rows, keyed by change id.
  Map<String, PendingChange> _entries = const {};

  /// The session [_entries] was read for. Bytes from another session are never
  /// rendered (see [sessionScopedEntries]).
  String? _entriesSession;

  /// In-flight registry read; cancelled by dispose so no dio timer outlives the
  /// drawer.
  CancelToken? _diffCancel;
  bool _diffsInFlight = false;

  /// Change ids the surface already asked the registry for — the guard that
  /// keeps a card with no registry row from re-triggering the read on every
  /// rebuild.
  final Set<String> _diffAttempted = <String>{};

  /// Last diff-bytes read failure ([surfaceErrorLine]), or null. A failure
  /// is shown in the detail pane with a retry instead of masquerading as
  /// "no diff bytes yet", and is NOT memoized in [_diffAttempted].
  String? _diffError;

  /// True while a per-file decision (or the bulk accept) is in flight: the
  /// controls stay disabled so one file can never be accepted twice by a
  /// double click.
  bool _deciding = false;

  /// Accepted entries from the journal, newest first as the daemon orders
  /// them. Empty until the activation timer's read lands.
  List<ChangeJournalEntry> _journal = [];

  /// The session [_journal] was read for. Rows read for another session are
  /// never rendered: switching sessions mid-read (or after one) must not leave
  /// the previous session's accepted entries on screen with a live revert.
  String? _journalSession;

  /// True while the journal read is in flight (`change journal not enabled`
  /// and failures are separate states, below).
  bool _journalLoading = true;

  /// The one-line journal failure ([surfaceErrorLine]).
  String? _journalError;

  /// The daemon answered 503 `change journal not enabled` — a first-class
  /// state, not an error: the journal registry is off for this install, so
  /// the surface says so once and never retries on its own.
  bool _journalDisabled = false;

  /// True once a journal read has completed (success or 503). Switching to
  /// the journal view re-reads only when this is false, so a disabled journal
  /// cannot spin a retry loop.
  bool _journalLoaded = false;

  /// Entry whose revert is awaiting confirmation (the confirm gate), or null.
  String? _confirmRevertId;

  /// Entry whose revert RPC is in flight; the controls stay inert so a
  /// double click can never dispatch the revert twice.
  String? _revertingId;

  /// One-line outcome of the last revert (`reverted: <path>` / a failure).
  String? _revertLine;
  bool _revertOk = true;

  @override
  void initState() {
    super.initState();
    // One feed read when the tab opens, deferred onto a one-shot timer per
    // the overwatch activation contract (see [_feedReadTimer]). A failure
    // leaves the stale/error treatment to the provider's own state.
    _feedReadTimer = Timer(changesTabActivationDelay, () {
      _feedReadTimer = null;
      if (!mounted) return;
      setState(() => _activated = true);
      unawaited(ref.read(overwatchProvider.notifier).refresh());
      unawaited(_loadDiffs());
      // The journal read rides the SAME activation tick (POL-05): no second
      // mount-time path, no HTTP before the timer fires.
      unawaited(_loadJournal());
    });
  }

  @override
  void dispose() {
    _feedReadTimer?.cancel();
    _feedReadTimer = null;
    _diffCancel?.cancel();
    _diffCancel = null;
    super.dispose();
  }

  /// One aggregate pending-changes read: the diff bytes the attention feed does
  /// not carry (the feed carries the DECISION, the registry carries the file).
  ///
  /// A failed read is surfaced in the detail pane (`diff unavailable: …` with
  /// a retry) instead of being swallowed and memoized as "no diff bytes yet".
  /// A cancel (dispose/session switch) is not a failure at all.
  Future<void> _loadDiffs() async {
    final sessionId = ref.read(activeSessionProvider)?.id;
    if (sessionId == null || sessionId.isEmpty) return;
    if (_diffsInFlight) return;
    final cancel = CancelToken();
    _diffCancel?.cancel();
    _diffCancel = cancel;
    _diffsInFlight = true;
    List<PendingChange> entries;
    Object? failure;
    try {
      final raw = await ref
          .read(sdkClientProvider)
          .listPendingChanges(sessionId, cancelToken: cancel);
      entries = [for (final m in raw) PendingChange.fromJson(m)];
    } catch (e) {
      failure = e;
      entries = const <PendingChange>[];
    } finally {
      _diffsInFlight = false;
    }
    if (!mounted || cancel.isCancelled) return;
    // A read that outlived its session is dropped: bytes belong to the session
    // that asked for them, and applying them to the new session's rows would
    // show one session's diff under another's paths.
    if (sessionId != _sessionId) return;
    if (failure != null) {
      setState(() {
        _diffError = surfaceErrorLine(failure!);
        // A transient failure must not be memoized: clear the attempted ids so
        // the explicit retry asks the registry again.
        _diffAttempted.clear();
      });
      return;
    }
    setState(() {
      _entries = {
        for (final entry in entries)
          if (entry.id.isNotEmpty) entry.id: entry,
      };
      _entriesSession = sessionId;
      _diffError = null;
    });
  }

  /// Retry the diff-bytes read after a failure.
  void _retryDiffs() {
    setState(() => _diffError = null);
    unawaited(_loadDiffs());
  }

  /// One journal read: `GET /api/v1/changes/journal?session=&limit=`.
  ///
  /// Scoped to the active session when one is selected (same rule the retired
  /// changes panel used), else the global journal. The 503
  /// (`change journal not enabled`, changes_handlers.go:136) is a STATE, not a
  /// failure: it sets [_journalDisabled] and the surface says so once — no
  /// retry, no error line, no snackbar.
  ///
  /// The session the read was issued for is stamped on the result
  /// ([_journalSession]) and re-checked before it is applied: a journal read
  /// that lands after the operator switched sessions is discarded, so the
  /// previous session's accepted entries can never appear under the new one
  /// with a live revert button.
  Future<void> _loadJournal() async {
    if (!mounted) return;
    final sessionId = ref.read(activeSessionProvider)?.id;
    setState(() {
      _journalLoading = true;
      _journalError = null;
      _journalDisabled = false;
    });
    try {
      final raw = await ref
          .read(sdkClientProvider)
          .listChangesJournal(
            sessionId: sessionId,
            limit: _kDrawerJournalLimit,
          );
      if (!mounted || (ref.read(activeSessionProvider)?.id) != sessionId) {
        return;
      }
      setState(() {
        _journal = [for (final m in raw) ChangeJournalEntry.fromJson(m)];
        _journalSession = sessionId;
        _journalLoading = false;
        _journalLoaded = true;
      });
    } on SdkApiException catch (e) {
      if (!mounted || (ref.read(activeSessionProvider)?.id) != sessionId) {
        return;
      }
      // 503 with the registry-off message: the honest disabled state. Any
      // other failure (including a 503 with a different body) is an error
      // line, one line, bounded by [surfaceErrorLine].
      final disabled =
          e.isServiceUnavailable ||
          (e.statusCode == 503 &&
              e.message.toLowerCase().contains('not enabled'));
      setState(() {
        _journalSession = sessionId;
        _journalLoading = false;
        _journalDisabled = disabled;
        _journalError = disabled ? null : surfaceErrorLine(e);
        _journalLoaded = disabled;
      });
    } catch (e) {
      if (!mounted || (ref.read(activeSessionProvider)?.id) != sessionId) {
        return;
      }
      setState(() {
        _journalSession = sessionId;
        _journalLoading = false;
        _journalError = surfaceErrorLine(e);
        _journalLoaded = false;
      });
    }
  }

  /// Everything this surface holds for the PREVIOUS session is dropped here and
  /// re-read for the new one (M7): the journal rows, the diff bytes, the
  /// pending ids already looked up, the confirm/revert gates and the one-line
  /// outcome all describe one session, and the drawer must never leave them on
  /// screen under another session's header.
  ///
  /// The view provider re-creates its own session-scoped half/selection/revert
  /// memory on the same switch (its `build` watches the session id), so this
  /// only has to clear the reads.
  void _onSessionChanged() {
    if (!mounted) return;
    setState(() {
      _journal = const [];
      _journalSession = null;
      _journalLoading = true;
      _journalLoaded = false;
      _journalDisabled = false;
      _journalError = null;
      _entries = const {};
      _entriesSession = null;
      _diffAttempted.clear();
      _diffError = null;
      _confirmRevertId = null;
      _revertingId = null;
      _revertLine = null;
      _revertOk = true;
    });
    // Only after activation: POL-05 forbids an HTTP call before the one-shot
    // timer has fired.
    if (!_activated) return;
    unawaited(_loadJournal());
    unawaited(_loadDiffs());
    // The attention feed is NOT re-read here: `changeCardsProvider` already
    // narrows the feed to the active session at the read, so the pending rows
    // re-scope themselves, and the feed has its own refresh cadence.
  }

  /// Switch halves. Entering the journal re-reads ONLY when the activation
  /// read never landed (a disabled or failed journal would otherwise retry
  /// on every tap); the pending half keeps its selection untouched — both live
  /// in [drawerChangesViewProvider], so they survive the tab unmount.
  void _setMode(DrawerChangesMode mode) {
    if (_view.mode == mode) return;
    _viewNotifier.setMode(mode);
    if (mode == DrawerChangesMode.journal &&
        !_journalLoaded &&
        !_journalDisabled) {
      unawaited(_loadJournal());
    }
  }

  /// Revert one accepted entry — behind the confirm gate ([_confirmRevertId])
  /// and the in-flight guard ([_revertingId]), so the RPC is dispatched
  /// exactly once per confirmation.
  ///
  /// On success the entry is REMEMBERED ([DrawerChangesViewNotifier
  /// .markReverted]) and the row stays on screen reading `reverted` with no
  /// action. The wire keeps the journal row and carries no status for a revert
  /// we just performed, so dropping the row locally (the old behaviour) meant
  /// the next read handed it back looking revertable and the retry failed 409
  /// (`changed since apply`).
  Future<void> _revert(ChangeJournalEntry entry) async {
    if (_revertingId != null || entry.terminal) return;
    setState(() {
      _confirmRevertId = null;
      _revertingId = entry.id;
      _revertLine = null;
    });
    String? failure;
    String restored = entry.filePath;
    try {
      final res = await ref
          .read(sdkClientProvider)
          .revertJournalEntry(entry.id);
      restored = res['restored_path'] as String? ?? restored;
    } catch (e) {
      failure = surfaceErrorLine(e);
    }
    if (!mounted) return;
    if (failure == null) _viewNotifier.markReverted(entry.id);
    setState(() {
      _revertingId = null;
      _revertOk = failure == null;
      _revertLine = failure == null
          ? 'reverted: ${restored.toLowerCase()}'
          : 'revert failed: $failure';
    });
  }

  /// Ask for the diff bytes of any row the surface has not looked up yet.
  ///
  /// Deferred to a post-frame callback (a build never starts I/O) and memoized
  /// per change id through [_diffAttempted], so a feed item the registry will
  /// never list cannot spin a request loop.
  void _ensureDiffs(List<_ChangeRow> rows) {
    // Do not auto-retry a failed read on every rebuild; the detail pane's
    // explicit retry clears [_diffError].
    if (!_activated || _diffsInFlight || _diffError != null) return;
    final wanted = <String>[
      for (final row in rows)
        if (!_entries.containsKey(row.changeId) &&
            !_diffAttempted.contains(row.changeId))
          row.changeId,
    ];
    if (wanted.isEmpty) return;
    _diffAttempted.addAll(wanted);
    WidgetsBinding.instance.addPostFrameCallback((_) {
      if (!mounted) return;
      unawaited(_loadDiffs());
    });
  }

  @override
  Widget build(BuildContext context) {
    final note = CyberpunkTypography.bodySmall.copyWith(
      color: CyberpunkColors.active.textMuted,
      fontSize: 11,
    );
    // The half/selection/revert memory lives in the provider (it outlives this
    // State across tab switches); watching it rebuilds the body on every view
    // change.
    final view = ref.watch(drawerChangesViewProvider);
    // Watched, not read: a session switch must repaint this body in the same
    // frame the rows stop being valid for it. Kept nullable so the "no active
    // session" journal read (a global read, stamped null) is not compared
    // against a '' that can never match.
    final sessionId = ref.watch(
      activeSessionProvider.select((session) => session?.id),
    );
    ref.listen<Session?>(activeSessionProvider, (previous, next) {
      if (previous?.id == next?.id) return;
      _onSessionChanged();
    });

    return Column(
      key: const ValueKey('drawer-changes-body'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        _modeSwitch(view.mode),
        const SizedBox(height: 8),
        if (view.mode == DrawerChangesMode.journal)
          ..._journalView(note, view, sessionId)
        else
          ..._pendingView(note, view, sessionId),
      ],
    );
  }

  // ------------------------------------------------------------------
  // mode switch
  // ------------------------------------------------------------------

  /// The `pending | journal` switch that sits above both halves.
  ///
  /// Two pills, not a TabBar: the drawer body is a single scrolling column,
  /// and a TabBarView would need a bounded height. Keys:
  /// `drawer-changes-mode-pending` / `drawer-changes-mode-journal`; the
  /// selected pill carries `Semantics(selected: true)` so a pin can assert
  /// that `pending` is the default without reading private state.
  Widget _modeSwitch(DrawerChangesMode viewMode) {
    final palette = CyberpunkColors.active;
    return Row(
      key: const ValueKey('drawer-changes-mode'),
      children: [
        for (final mode in DrawerChangesMode.values)
          Padding(
            padding: const EdgeInsets.only(right: 4),
            child: Semantics(
              button: true,
              selected: mode == viewMode,
              label: mode.name,
              child: Material(
                type: MaterialType.transparency,
                child: InkWell(
                  key: _modeKey(mode),
                  onTap: () => _setMode(mode),
                  borderRadius: BorderRadius.circular(10),
                  focusColor: palette.primary.withValues(alpha: 0.12),
                  child: Container(
                    constraints: const BoxConstraints(minHeight: 28),
                    padding: const EdgeInsets.symmetric(
                      horizontal: 8,
                      vertical: 3,
                    ),
                    decoration: BoxDecoration(
                      color: mode == viewMode ? palette.surfaceAlt : null,
                      border: Border.all(
                        color: mode == viewMode
                            ? palette.primary
                            : palette.border,
                      ),
                      borderRadius: BorderRadius.circular(10),
                    ),
                    child: Text(
                      mode.name,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: mode == viewMode
                            ? palette.primary
                            : palette.textMuted,
                        fontSize: 11,
                        fontWeight: mode == viewMode
                            ? FontWeight.w600
                            : FontWeight.w400,
                      ),
                    ),
                  ),
                ),
              ),
            ),
          ),
      ],
    );
  }

  // ------------------------------------------------------------------
  // pending half (unchanged behaviour)
  // ------------------------------------------------------------------

  List<Widget> _pendingView(
    TextStyle note,
    DrawerChangesView view,
    String? sessionId,
  ) {
    final palette = CyberpunkColors.active;
    final cards = ref.watch(changeCardsProvider);
    final feed = ref.watch(overwatchProvider);
    if (cards.isEmpty && feed.isLoading) {
      // ignore: prefer_const_constructors
      return [LoadingNote('loading changes')];
    }
    if (cards.isEmpty && feed.error != null) {
      return [
        Text(
          'changes unavailable: ${surfaceErrorLine(feed.error!)}',
          key: const ValueKey('drawer-changes-error'),
          style: note.copyWith(color: palette.error),
        ),
      ];
    }

    final rows = _rowsOf(cards, sessionId);
    _ensureDiffs(rows);
    final counts = _statusCounts(rows);
    final shown = rows.length > _kDrawerMaxChangeRows
        ? rows.sublist(0, _kDrawerMaxChangeRows)
        : rows;
    final hidden = rows.length - shown.length;
    final selected = _selectedRow(shown, view.selectedId);
    // A failed poll with rows already loaded is marked stale instead of
    // rendering the last rows as current (C-05).
    final staleLine = feed.error != null && cards.isNotEmpty
        ? 'stale - last refresh failed: ${surfaceErrorLine(feed.error!)}'
        : null;

    return [
      if (staleLine != null) ...[
        Text(
          staleLine,
          key: const ValueKey('drawer-changes-stale'),
          style: note.copyWith(color: palette.warning),
        ),
        const SizedBox(height: 6),
      ],
      _summaryHeader(rows.length, counts),
      const SizedBox(height: 8),
      if (rows.isEmpty)
        ..._emptyPendingState(note, sessionId)
      else ...[
        for (final row in shown)
          _ChangeRowTile(
            row: row,
            selected: row.changeId == selected?.changeId,
            onTap: () => _viewNotifier.select(row.changeId),
          ),
        if (hidden > 0)
          Padding(
            padding: const EdgeInsets.only(top: 4),
            child: Text(
              '+$hidden more',
              key: const ValueKey('drawer-changes-more'),
              style: note.copyWith(fontSize: 10),
            ),
          ),
        const SizedBox(height: 8),
        if (selected != null) _detailPane(selected),
        const SizedBox(height: 8),
        _bulkRow(rows),
      ],
    ];
  }

  /// The pending half's empty state: loading until the activation timer has
  /// fired (never "nothing pending" on the mount frame), then a session-scoped
  /// sentence (C-10).
  List<Widget> _emptyPendingState(TextStyle note, String? sessionId) {
    if (!_activated) {
      // ignore: prefer_const_constructors
      return [LoadingNote('loading changes')];
    }
    final noSession = sessionId == null || sessionId.isEmpty;
    return [
      Text(
        noSession
            ? 'no session selected.'
            : 'nothing pending for this session.',
        key: const ValueKey('changes-empty'),
        style: note,
      ),
    ];
  }

  // ------------------------------------------------------------------
  // journal half (accepted entries + per-entry revert)
  // ------------------------------------------------------------------

  /// The accepted-change log: one row per journal entry, each with a
  /// CONFIRM-GATED revert.
  ///
  /// States, in order: loading (also used while the held rows belong to a
  /// DIFFERENT session than the active one — they are never rendered), disabled
  /// (503 `change journal not enabled` — a state, never a retry loop), error
  /// (one bounded line, same [surfaceErrorLine] treatment as the pending half),
  /// empty (`nothing accepted yet`), list.
  List<Widget> _journalView(
    TextStyle note,
    DrawerChangesView view,
    String? sessionId,
  ) {
    final palette = CyberpunkColors.active;
    if (_journalLoading || _journalSession != sessionId) {
      // ignore: prefer_const_constructors
      return [LoadingNote('loading journal')];
    }
    if (_journalDisabled) {
      return [
        Text(
          'change journal not enabled',
          key: const ValueKey('drawer-journal-disabled'),
          style: note,
        ),
      ];
    }
    if (_journalError != null) {
      return [
        Text(
          'journal unavailable: $_journalError',
          key: const ValueKey('drawer-journal-error'),
          style: note.copyWith(color: palette.error),
        ),
      ];
    }
    return [
      if (_revertLine != null) ...[
        Text(
          _revertLine!,
          key: const ValueKey('drawer-journal-result'),
          style: note.copyWith(
            color: _revertOk ? palette.secondary : palette.error,
            fontSize: 10.5,
          ),
        ),
        const SizedBox(height: 6),
      ],
      if (_journal.isEmpty)
        Text(
          'nothing accepted yet',
          key: const ValueKey('drawer-journal-empty'),
          style: note,
        )
      else ...[
        Text(
          _journal.length == 1
              ? '1 accepted change'
              : '${_journal.length} accepted changes',
          key: const ValueKey('drawer-journal-count'),
          style: note.copyWith(fontSize: 10),
        ),
        const SizedBox(height: 6),
        for (final entry in _journal) _journalRow(entry, view),
      ],
    ];
  }

  /// One accepted entry: path, status word, accepted-at, the session when the
  /// wire carries one, and the revert action (gated).
  ///
  /// The action is never rendered for an entry that is CLOSED — either the wire
  /// marks it terminal ([ChangeJournalEntry.terminal]: reverted/expired/
  /// superseded) or this drawer session reverted it ([DrawerChangesView
  /// .revertedIds], which the wire does not report). A closed row shows its
  /// status word instead of a control that cannot work; for a local revert the
  /// word is `reverted`, so re-entering the journal reads as what happened.
  Widget _journalRow(ChangeJournalEntry entry, DrawerChangesView view) {
    final palette = CyberpunkColors.active;
    final path = entry.filePath.toLowerCase();
    final localRevert = !entry.terminal && view.revertedIds.contains(entry.id);
    final closed = entry.terminal || localRevert;
    final word = localRevert ? 'reverted' : entry.statusWord;
    return Container(
      key: ValueKey('drawer-journal-row-${entry.id}'),
      margin: const EdgeInsets.only(bottom: 4),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(4),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          Row(
            children: [
              Text(
                word,
                key: ValueKey('drawer-journal-status-${entry.id}'),
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: closed ? palette.textMuted : palette.secondary,
                  fontSize: 9.5,
                  fontFamily: 'monospace',
                ),
              ),
              const SizedBox(width: 6),
              Expanded(
                child: Text(
                  path,
                  key: ValueKey('drawer-journal-path-${entry.id}'),
                  maxLines: 1,
                  overflow: TextOverflow.ellipsis,
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textPrimary,
                    fontSize: 11,
                    fontFamily: 'SourceCodePro',
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 2),
          Text(
            _journalMeta(entry, localRevert: localRevert),
            key: ValueKey('drawer-journal-meta-${entry.id}'),
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 9.5,
            ),
          ),
          if (!closed) _revertControl(entry),
        ],
      ),
    );
  }

  /// The confirm gate: `revert` only arms the confirm; the RPC fires from
  /// `confirm revert` (exactly once, guarded by [_revertingId]).
  Widget _revertControl(ChangeJournalEntry entry) {
    final palette = CyberpunkColors.active;
    final busy = _revertingId == entry.id;
    final armed = _confirmRevertId == entry.id;
    return Wrap(
      spacing: 4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        if (busy)
          Text(
            'reverting…',
            key: ValueKey('drawer-journal-reverting-${entry.id}'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textMuted,
              fontSize: 9.5,
            ),
          )
        else if (armed) ...[
          TextButton(
            key: ValueKey('drawer-journal-confirm-${entry.id}'),
            onPressed: () => unawaited(_revert(entry)),
            style: _revertLabelStyle(CyberpunkColors.redAlert),
            child: const Text('confirm revert'),
          ),
          TextButton(
            key: ValueKey('drawer-journal-cancel-${entry.id}'),
            onPressed: () => setState(() => _confirmRevertId = null),
            style: _revertLabelStyle(palette.textMuted),
            child: const Text('cancel'),
          ),
        ] else
          TextButton(
            key: ValueKey('drawer-journal-revert-${entry.id}'),
            onPressed: _revertingId == null
                ? () => setState(() => _confirmRevertId = entry.id)
                : null,
            style: _revertLabelStyle(palette.warning),
            child: const Text('revert'),
          ),
      ],
    );
  }

  /// Compact label style for the journal actions (the drawer row is 340px).
  static ButtonStyle _revertLabelStyle(Color color) => TextButton.styleFrom(
    foregroundColor: color,
    padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 2),
    minimumSize: const Size(0, 28),
    tapTargetSize: MaterialTapTargetSize.shrinkWrap,
  );

  /// `accepted 2026-12-30 09:12 · session <id>` — the session only when the
  /// wire carries one. A row this drawer session reverted says so in its meta
  /// line too: the wire keeps reporting the entry as accepted, so the local
  /// revert is the only record of what happened to it.
  static String _journalMeta(
    ChangeJournalEntry entry, {
    bool localRevert = false,
  }) {
    final parts = <String>[
      if (localRevert) 'reverted in this drawer session',
      if (entry.appliedAt != null)
        'accepted ${_journalTime(entry.appliedAt!)}'
      else
        'accepted at unknown',
      if (entry.sessionId.isNotEmpty) 'session ${entry.sessionId}',
      if (entry.preImageSize > 0) '${entry.preImageSize}b pre-image',
    ];
    return parts.join(' · ');
  }

  static String _journalTime(DateTime t) {
    final local = t.toLocal();
    final hh = local.hour.toString().padLeft(2, '0');
    final mm = local.minute.toString().padLeft(2, '0');
    final mo = local.month.toString().padLeft(2, '0');
    final dd = local.day.toString().padLeft(2, '0');
    return '${local.year}-$mo-$dd $hh:$mm';
  }

  // ------------------------------------------------------------------
  // summary
  // ------------------------------------------------------------------

  Widget _summaryHeader(int total, Map<String, int> counts) {
    return Wrap(
      spacing: 4,
      runSpacing: 4,
      crossAxisAlignment: WrapCrossAlignment.center,
      children: [
        _countChip(total),
        for (final status in const ['add', 'modify', 'delete'])
          if ((counts[status] ?? 0) > 0) _statusChip(status, counts[status]!),
      ],
    );
  }

  Widget _countChip(int count) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('drawer-changes-count'),
      padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        count == 1 ? '1 change' : '$count changes',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: count > 0 ? palette.warning : palette.secondary,
          fontSize: 10.5,
        ),
      ),
    );
  }

  Widget _statusChip(String status, int count) {
    final palette = CyberpunkColors.active;
    return Container(
      key: ValueKey('drawer-changes-status-$status'),
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        '$count $status',
        style: CyberpunkTypography.bodySmall.copyWith(
          color: _statusColor(status),
          fontSize: 9.5,
        ),
      ),
    );
  }

  // ------------------------------------------------------------------
  // detail pane
  // ------------------------------------------------------------------

  Widget _detailPane(_ChangeRow row) {
    final palette = CyberpunkColors.active;
    final reject = _rejectState(row);
    final status = '${row.status} · +${row.added}/-${row.removed}';

    final rejectButton = TextButton(
      key: const ValueKey('drawer-change-reject'),
      onPressed: reject.enabled && !_deciding
          ? () => unawaited(_decide(row, accept: false))
          : null,
      style: TextButton.styleFrom(
        foregroundColor: CyberpunkColors.redAlert,
        disabledForegroundColor: palette.textMuted.withValues(alpha: 0.5),
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 4),
      ),
      child: const Text('reject file'),
    );

    return Container(
      key: const ValueKey('drawer-changes-detail'),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: palette.surface,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(6),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            row.path,
            key: const ValueKey('drawer-changes-detail-path'),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontFamily: 'SourceCodePro',
              fontWeight: FontWeight.bold,
              fontSize: 11.5,
            ),
          ),
          const SizedBox(height: 2),
          Text(
            status,
            key: const ValueKey('drawer-changes-detail-status'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: _statusColor(row.status),
              fontSize: 10,
              fontFamily: 'monospace',
            ),
          ),
          const SizedBox(height: 6),
          _diffPane(row),
          const SizedBox(height: 4),
          // Wrap, not Row: at 340px the two labels plus their padding overflow
          // a single line once the detail pane's padding is counted.
          Wrap(
            spacing: 6,
            runSpacing: 2,
            crossAxisAlignment: WrapCrossAlignment.center,
            children: [
              if (reject.enabled)
                Tooltip(
                  message:
                      'discard this staged write; the file stays untouched',
                  child: rejectButton,
                )
              else if (reject.tooltip != null)
                Tooltip(
                  key: const ValueKey('drawer-change-reject-disabled'),
                  message: reject.tooltip!,
                  child: rejectButton,
                )
              else
                rejectButton,
              TextButton(
                key: const ValueKey('drawer-change-accept'),
                onPressed: _deciding
                    ? null
                    : () => unawaited(_decide(row, accept: true)),
                style: TextButton.styleFrom(
                  foregroundColor: CyberpunkColors.greenSuccess,
                  padding: const EdgeInsets.symmetric(
                    horizontal: 10,
                    vertical: 4,
                  ),
                ),
                child: const Text('accept file'),
              ),
            ],
          ),
          if (reject.note != null)
            Text(
              reject.note!,
              key: const ValueKey('drawer-change-reject-note'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textMuted,
                fontSize: 9.5,
              ),
            ),
        ],
      ),
    );
  }

  Widget _diffPane(_ChangeRow row) {
    final palette = CyberpunkColors.active;
    final diffText = row.diff.trim().isEmpty ? null : row.diff;
    // R1-10: a failed re-read must stay visible (with its retry) even when
    // cached diff bytes exist; the error never masks the diff.
    final errorBanner = _diffError == null
        ? null
        : Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              SelectableText(
                'diff unavailable: $_diffError',
                key: const ValueKey('drawer-changes-diff-error'),
                style: CyberpunkTypography.code.copyWith(
                  fontSize: 11,
                  height: 1.4,
                  color: palette.error,
                ),
              ),
              const SizedBox(height: 4),
              Material(
                type: MaterialType.transparency,
                child: InkWell(
                  key: const ValueKey('drawer-changes-diff-retry'),
                  onTap: _retryDiffs,
                  child: Text(
                    'retry',
                    style: CyberpunkTypography.bodySmall.copyWith(
                      fontSize: 11,
                      color: palette.accent,
                    ),
                  ),
                ),
              ),
            ],
          );
    final Widget content;
    if (diffText != null) {
      content = Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          if (errorBanner != null) ...[errorBanner, const SizedBox(height: 8)],
          SelectableText(
            diffText,
            style: CyberpunkTypography.code.copyWith(
              fontSize: 11,
              height: 1.4,
              color: CyberpunkColors.terminalGreen,
            ),
          ),
        ],
      );
    } else if (errorBanner != null) {
      content = errorBanner;
    } else {
      content = SelectableText(
        'no diff bytes for this file yet',
        style: CyberpunkTypography.code.copyWith(
          fontSize: 11,
          height: 1.4,
          color: CyberpunkColors.terminalGreen,
        ),
      );
    }
    return Container(
      key: const ValueKey('drawer-changes-diff'),
      width: double.infinity,
      constraints: const BoxConstraints(maxHeight: 240),
      padding: const EdgeInsets.all(8),
      decoration: BoxDecoration(
        color: palette.background.withValues(alpha: 0.65),
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(4),
      ),
      child: SingleChildScrollView(child: content),
    );
  }

  Widget _bulkRow(List<_ChangeRow> rows) {
    return Wrap(
      spacing: 8,
      runSpacing: 6,
      children: [
        _BulkAction(
          key: const ValueKey('changes-bulk-approve'),
          label: 'accept all',
          color: CyberpunkColors.active.secondary,
          onTap: () => unawaited(_acceptAll(rows)),
        ),
        // 2026-12-30 (duplicate-surface retirement): the `open changes panel`
        // escape hatch is gone with `/tools/changes`. That panel duplicated
        // this body's review surface, and the route now redirects straight
        // back here, so a second button that lands on the tab you are already
        // on would be a self-loop.
      ],
    );
  }

  // ------------------------------------------------------------------
  // rows
  // ------------------------------------------------------------------

  /// Feed cards (+ registry bytes) -> rows, in feed order (oldest first).
  ///
  /// The registry bytes are read for ONE session ([_entriesSession]); when the
  /// active session has moved on, the bytes are ignored rather than projected
  /// onto the new session's rows — a stale diff under a fresh path is worse
  /// than the honest "no diff bytes for this file yet".
  List<_ChangeRow> _rowsOf(List<ChangeCardModel> cards, String? sessionId) {
    final entries = _entriesSession == sessionId ? _entries : const {};
    final rows = <_ChangeRow>[];
    for (final card in cards) {
      final changeId = _changeIdOfCard(card.id);
      if (changeId == null) continue;
      final entry = entries[changeId];
      final diff = entry?.diff ?? '';
      final counts = diff.trim().isEmpty
          ? _countsFromFeed(card.why)
          : _countDiffLines(diff);
      rows.add(
        _ChangeRow(
          changeId: changeId,
          card: card,
          path: _pathOf(card, entry),
          // Without bytes the row is still a staged write; `modify` is the
          // neutral word (never invented as `add`/`delete`, which the diff
          // headers would have proven).
          status: diff.trim().isEmpty ? 'modify' : _statusWord(diff),
          added: counts.$1,
          removed: counts.$2,
          diff: diff,
        ),
      );
    }
    return rows;
  }

  Map<String, int> _statusCounts(List<_ChangeRow> rows) {
    final counts = <String, int>{};
    for (final row in rows) {
      counts[row.status] = (counts[row.status] ?? 0) + 1;
    }
    return counts;
  }

  /// The selected row: [selectedId] from the drawer-session view when it is
  /// still listed, else the first row. Taking the id as a parameter (instead of
  /// reading State) keeps the selection hoisted in the provider as the single
  /// source of truth.
  static _ChangeRow? _selectedRow(List<_ChangeRow> shown, String? selectedId) {
    if (shown.isEmpty) return null;
    for (final row in shown) {
      if (row.changeId == selectedId) return row;
    }
    return shown.first;
  }

  /// Registry entry wins (it names the file directly); the feed's question
  /// embeds the path by construction (`accept the staged change to <path>?`,
  /// internal/rpc/attention.go changesAttentionItems) for the window where the
  /// bytes have not landed yet.
  static String _pathOf(ChangeCardModel card, PendingChange? entry) {
    if (entry != null && entry.filePath.isNotEmpty) {
      return entry.filePath.toLowerCase();
    }
    return (_pathFromQuestion(card.question) ?? card.question).toLowerCase();
  }

  static String? _pathFromQuestion(String question) {
    const prefix = 'accept the staged change to ';
    if (!question.startsWith(prefix)) return null;
    final end = question.lastIndexOf('?');
    if (end <= prefix.length) return null;
    return question.substring(prefix.length, end);
  }

  /// Change id from an OW-C2 changes item id (`att:changes:<session>:<id>`).
  static String? _changeIdOfCard(String itemId) {
    final parts = itemId.split(':');
    if (parts.length < 4 || parts[0] != 'att' || parts[1] != 'changes') {
      return null;
    }
    final id = parts.sublist(3).join(':');
    return id.isEmpty ? null : id;
  }

  /// Added/removed line counts of a unified diff — the same rule the feed uses
  /// (internal/rpc/attention.go countDiffLines): `---`/`+++` headers skipped.
  static (int, int) _countDiffLines(String diff) {
    var added = 0;
    var removed = 0;
    for (final line in diff.split('\n')) {
      if (line.startsWith('+++') || line.startsWith('---')) continue;
      if (line.startsWith('+')) {
        added++;
      } else if (line.startsWith('-')) {
        removed++;
      }
    }
    return (added, removed);
  }

  /// The feed's own facts line carries `(N added, M removed lines)` by
  /// construction; it is the fallback only while the registry bytes are missing.
  static (int, int) _countsFromFeed(String why) {
    final match = RegExp(r'\((\d+) added, (\d+) removed lines\)')
        .firstMatch(why);
    if (match == null) return (0, 0);
    return (
      int.tryParse(match.group(1)!) ?? 0,
      int.tryParse(match.group(2)!) ?? 0,
    );
  }

  /// Status word from the diff's file headers: a creation shows `--- /dev/null`
  /// (or `new file mode`), a deletion `+++ /dev/null` (or `deleted file mode`).
  static String _statusWord(String diff) {
    if (RegExp(r'^new file mode', multiLine: true).hasMatch(diff) ||
        RegExp(r'^--- /dev/null', multiLine: true).hasMatch(diff)) {
      return 'add';
    }
    if (RegExp(r'^deleted file mode', multiLine: true).hasMatch(diff) ||
        RegExp(r'^\+\+\+ /dev/null', multiLine: true).hasMatch(diff)) {
      return 'delete';
    }
    return 'modify';
  }

  static Color _statusColor(String status) {
    return switch (status) {
      'add' => CyberpunkColors.greenSuccess,
      'delete' => CyberpunkColors.redAlert,
      _ => CyberpunkColors.yellowWarning,
    };
  }

  // ------------------------------------------------------------------
  // decisions
  // ------------------------------------------------------------------

  /// The card's option with [key], or null when the card has no such row.
  static ChangeOption? _optionOf(ChangeCardModel? card, String key) {
    if (card == null) return null;
    for (final option in card.options) {
      if (option.key == key) return option;
    }
    return null;
  }

  /// Reject availability for [row] — the leaf-07 rule, applied per file.
  ///
  /// The feed wins: a card whose B option names a resolve rpc is live even when
  /// this build has no reject seam, and a card whose B option names none stays
  /// inert with the documented tooltip. A row the feed did not name (or whose
  /// card carries no B row) falls back to [changesRejectRpcProvider]; a null
  /// verb is the "no reject verb" posture: no live control, one note line.
  ({bool enabled, String? tooltip, String? note}) _rejectState(_ChangeRow row) {
    final verb = ref.watch(changesRejectRpcProvider);
    final card = row.card;
    if (card != null) {
      final option = _optionOf(card, 'B');
      if (option == null) {
        return (
          enabled: false,
          tooltip: 'the feed named no reject option for this change',
          note: verb == null
              ? 'reject is not available: no changes.reject verb'
              : null,
        );
      }
      final live = option.enabled && option.resolve != null;
      if (live) return (enabled: true, tooltip: null, note: null);
      return (
        enabled: false,
        tooltip: 'this option has no registered rpc - the feed named none',
        note: verb == null
            ? 'reject is not available: no changes.reject verb'
            : null,
      );
    }
    if (verb == null) {
      return (
        enabled: false,
        tooltip: null,
        note: 'reject is not available: no changes.reject verb',
      );
    }
    return (enabled: true, tooltip: null, note: null);
  }

  Future<void> _decide(_ChangeRow row, {required bool accept}) async {
    if (_deciding) return;
    final card = row.card;
    final option = _optionOf(card, accept ? 'A' : 'B');
    final viaEnvelope =
        option != null && option.enabled && option.resolve != null;
    final rejectVerb = ref.read(changesRejectRpcProvider);
    // No reject verb anywhere: the surface rendered no live control for this
    // row, so there is nothing to dispatch (never an invented call).
    if (!accept && !viaEnvelope && rejectVerb == null) return;
    final rpc = accept ? _acceptRpc : (option?.resolve?.rpc ?? rejectVerb);

    setState(() => _deciding = true);
    String? failure;
    try {
      if (viaEnvelope) {
        // Envelope path: the feed named this option's rpc (changes.accept keeps
        // its dedicated client call, changes.reject rides the bus bridge).
        failure = await _dispatch(card!, accept ? 'A' : 'B');
      } else if (accept) {
        await ref.read(sdkClientProvider).acceptPendingChange(row.changeId);
      } else {
        await ref.read(sdkClientProvider).rejectPendingChange(row.changeId);
      }
    } catch (e) {
      failure = surfaceErrorLine(e);
    }
    if (!mounted) return;
    setState(() {
      _deciding = false;
      _diffError = null;
    });
    if (!viaEnvelope) {
      // The envelope path re-polls inside _dispatch; the seam path does it here.
      unawaited(ref.read(overwatchProvider.notifier).refresh());
    }
    _diffAttempted.clear();
    unawaited(_loadDiffs());
    _invalidateCounts();
    if (failure == null) {
      _viewNotifier.select(null);
    }
    _report(failure: failure, rpc: rpc ?? 'reject');
  }

  /// Accept every listed file — the bulk pick, same seams as a single row.
  Future<void> _acceptAll(List<_ChangeRow> rows) async {
    if (_deciding) return;
    setState(() => _deciding = true);
    var applied = 0;
    var eligible = 0;
    String? failure;
    for (final row in rows) {
      eligible++;
      final option = _optionOf(row.card, 'A');
      if (option != null && option.enabled && option.resolve != null) {
        final result = await _dispatch(row.card!, 'A');
        if (result == null) {
          applied++;
        } else {
          failure ??= result;
        }
        continue;
      }
      try {
        await ref.read(sdkClientProvider).acceptPendingChange(row.changeId);
        applied++;
      } catch (e) {
        failure ??= surfaceErrorLine(e);
      }
    }
    if (!mounted) return;
    unawaited(ref.read(overwatchProvider.notifier).refresh());
    _diffAttempted.clear();
    _diffError = null;
    unawaited(_loadDiffs());
    _invalidateCounts();
    _viewNotifier.select(null);
    setState(() => _deciding = false);
    _reportBulk(applied: applied, total: eligible, failure: failure);
  }

  void _invalidateCounts() {
    // The counts derive from the registry, not the feed: drop the cached
    // entries so the footer chip and status bar re-read them.
    ref.invalidate(sessionPendingChangeEntriesProvider);
    ref.invalidate(sessionPendingChangesProvider);
    // An accept journals a new entry, so the accepted log is stale: the next
    // switch to the journal view re-reads it (never a continuous poll).
    if (mounted) setState(() => _journalLoaded = false);
  }

  /// Dispatch one card's option through the rpc the feed named.
  ///
  /// Returns null on success (and on the no-op case a disabled row cannot
  /// reach), or a failure message.
  Future<String?> _dispatch(ChangeCardModel card, String optionKey) async {
    final option = _optionOf(card, optionKey);
    final resolve = option?.resolve;
    if (option == null || !option.enabled || resolve == null) return null;
    if (resolve.rpc.isEmpty) return null;

    final client = ref.read(sdkClientProvider);
    final notifier = ref.read(overwatchProvider.notifier);
    final changeId = resolve.params['id'];
    String? failure;
    try {
      if (resolve.rpc == _acceptRpc &&
          changeId is String &&
          changeId.isNotEmpty) {
        await client.acceptPendingChange(changeId);
      } else if (!await notifier.dispatchResolve(resolve)) {
        // dispatchResolve already re-polled the feed, so this is report-only.
        failure = 'resolve failed: ${resolve.rpc}';
        return failure;
      }
    } catch (e) {
      failure = surfaceErrorLine(e);
    }
    // A reply that looked like a failure may still have landed server-side;
    // re-polling either way keeps the card honest (one refresh path).
    unawaited(notifier.refresh());
    return failure;
  }

  /// Outcome word for a single resolve, lowercase (`accepted the change`).
  static String _doneWord(String rpc) {
    switch (rpc.split('.').last) {
      case 'accept':
        return 'accepted the change';
      case 'reject':
        return 'rejected the change';
      default:
        return 'resolved via $rpc';
    }
  }

  void _report({required String? failure, required String rpc}) {
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    final palette = CyberpunkColors.active;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null ? _doneWord(rpc) : 'resolve failed: $failure')
              .toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: failure == null ? palette.textPrimary : palette.error,
          ),
        ),
        backgroundColor: palette.surface,
        duration: const Duration(seconds: 3),
      ),
    );
  }

  void _reportBulk({
    required int applied,
    required int total,
    required String? failure,
  }) {
    final messenger = ScaffoldMessenger.maybeOf(context);
    if (messenger == null) return;
    final palette = CyberpunkColors.active;
    messenger.showSnackBar(
      SnackBar(
        content: Text(
          (failure == null
                  ? 'applied $applied of $total changes'
                  : 'apply failed: $failure')
              .toLowerCase(),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: failure == null ? palette.textPrimary : palette.error,
          ),
        ),
        backgroundColor: palette.surface,
        duration: const Duration(seconds: 3),
      ),
    );
  }
}

/// One file row: status dot, status word, path, `+added/-removed`.
///
/// The whole row is the selection target (variant B's master list); the
/// decision controls live in the detail pane so a 340px row never has to host
/// two buttons beside a long path.
class _ChangeRowTile extends StatelessWidget {
  const _ChangeRowTile({
    required this.row,
    required this.selected,
    required this.onTap,
  });

  final _ChangeRow row;
  final bool selected;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final color = _ChangesBodyState._statusColor(row.status);
    return Semantics(
      button: true,
      selected: selected,
      label: '${row.status} ${row.path}',
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          key: ValueKey('drawer-change-row-${row.changeId}'),
          onTap: onTap,
          focusColor: palette.primary.withValues(alpha: 0.12),
          child: Container(
            constraints: const BoxConstraints(minHeight: 28),
            padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 5),
            decoration: BoxDecoration(
              color: selected ? palette.surfaceAlt : null,
              border: Border(
                left: BorderSide(
                  color: selected ? palette.primary : Colors.transparent,
                  width: 2,
                ),
              ),
            ),
            child: Row(
              children: [
                Container(
                  width: 7,
                  height: 7,
                  decoration: BoxDecoration(
                    color: color,
                    shape: BoxShape.circle,
                  ),
                ),
                const SizedBox(width: 6),
                Text(
                  row.status,
                  key: ValueKey('drawer-change-status-${row.changeId}'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: color,
                    fontSize: 9.5,
                    fontFamily: 'monospace',
                  ),
                ),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    row.path,
                    key: ValueKey('drawer-change-path-${row.changeId}'),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textPrimary,
                      fontSize: 11,
                      fontFamily: 'SourceCodePro',
                    ),
                  ),
                ),
                const SizedBox(width: 6),
                Text(
                  '+${row.added}/-${row.removed}',
                  key: ValueKey('drawer-change-counts-${row.changeId}'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 9.5,
                    fontFamily: 'monospace',
                  ),
                ),
              ],
            ),
          ),
        ),
      ),
    );
  }
}

/// One bulk action pill (the drawer's `accept all`), the same compact shape
/// the card pane's bulk buttons use.
class _BulkAction extends StatelessWidget {
  const _BulkAction({
    super.key,
    required this.label,
    required this.color,
    required this.onTap,
  });

  final String label;
  final Color color;
  final VoidCallback onTap;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Semantics(
      button: true,
      label: label,
      child: Material(
        type: MaterialType.transparency,
        child: InkWell(
          onTap: onTap,
          borderRadius: BorderRadius.circular(4),
          focusColor: palette.primary.withValues(alpha: 0.12),
          child: Container(
            constraints: const BoxConstraints(minHeight: 44),
            padding: const EdgeInsets.symmetric(horizontal: 8, vertical: 4),
            decoration: BoxDecoration(
              border: Border.all(color: palette.border),
              borderRadius: BorderRadius.circular(4),
            ),
            child: Text(
              label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontSize: 11,
              ),
            ),
          ),
        ),
      ),
    );
  }
}
