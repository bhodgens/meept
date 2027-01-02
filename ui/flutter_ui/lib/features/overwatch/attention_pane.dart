/// Overwatch attention queue — the decision-card right pane (leaf 06, F6).
///
/// Mirrors the mockup's right pane (sketches/mission-control/mission-
/// commander/index.html, `renderInbox`): header 'attention' + open/journaled
/// count, one card per ask (kind tag, ref line, age, question, why-line,
/// recommendation/trade-off line, option rows, evidence refs), journaled
/// strips for items resolved this session, and an ALL CLEAR state.
///
/// ONE QUEUE, THREE ORIGINS (combined attention): the cards come from the
/// merged `combinedAttentionProvider` — daemon OW-C2 feed items plus pending
/// memory claims plus pending reflection proposals, ordered newest-first
/// (see attention_combined_provider.dart for the merge contract). Each row
/// carries its origin, and resolve routes on it: feed rows call the frozen
/// `resolveAttention` seam whose rpc the item/option named; memory rows call
/// the review panel's own `promoteClaim`/`rejectClaim`; reflection rows call
/// the reflection panel's own `applyReflectionProposal`/
/// `skipReflectionProposal`. A source that offers only an accept path renders
/// only accept — no card ever invents a verb its feature does not call.
///
/// Resolve contract (leaf doc F6 / master OW-C2): for feed items the option
/// whose label names the item's `resolve.rpc` verb is the live button —
/// tapping it calls the frozen `resolveAttention` seam (03), which POSTs that
/// exact rpc with the item's params and re-polls. The paired option (e.g.
/// task_approval's "reject" while resolve.rpc is task.approve) has NO client
/// seam to carry a different rpc (resolveAttention is frozen to
/// item.resolve.rpc), so it renders DISABLED with a tooltip — never an
/// invented RPC, never a destructive call the item did not name (review
/// checklist pin). [resolveForOption] supplies an option-level envelope when
/// the feed names one.
///
/// Drift rule: exactly ONE `ref.watch(combinedAttentionProvider)` site in this
/// file — that provider is itself the single `attentionProvider` watch site
/// for the pane (the same project-filtered list leaf 04's asks badges count).
/// The pane never watches `attentionProvider` or the side sources directly:
/// one watch, one count path. Stale / loading treatments mirror
/// board_view.dart (banner keeps last data; spinner, not shimmer). Theme
/// getters only — the no-hex gate test scans this file. All UI text lowercase
/// per repo convention.
library;

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart' as intl;

import '../../providers/providers.dart' show sdkClientProvider;
import '../../theme/typography.dart';
import '../memory/memory_claim.dart';
import 'attention_combined_provider.dart';
import 'overwatch_models.dart';
import 'overwatch_provider.dart';
import 'overwatch_theme.dart';

/// One row resolved this session (journaled strip data; local only — the
/// daemon's re-poll (feed) or the side-source reload is what actually drops
/// it from the queue).
class _JournalEntry {
  final String rowId;
  final String title;
  final String optionKey;
  final DateTime at;

  const _JournalEntry(this.rowId, this.title, this.optionKey, this.at);
}

/// Attention queue pane. FROZEN class name — leaf 07 composes it into the
/// shell's `overwatch-attention-pane-slot` via the same slot pattern
/// BoardView uses.
class AttentionPane extends ConsumerStatefulWidget {
  const AttentionPane({super.key});

  @override
  ConsumerState<AttentionPane> createState() => _AttentionPaneState();
}

class _AttentionPaneState extends ConsumerState<AttentionPane> {
  /// rowId -> journaled strip (resolved-this-session list, mockup 'M
  /// journaled'). Keys all three origins through [AttentionRow.id].
  final Map<String, _JournalEntry> _journaled = {};

  /// Rows with a resolve POST in flight (per-card spinner, T2).
  final Set<String> _resolving = {};

  /// rowId -> inline resolve failure message (T3: card stays, error shows).
  final Map<String, String> _resolveErrors = {};

  /// Last evidence-jump status line (#289): null hides the line; an
  /// unknown id sets "not on this board" (inert-with-message rule).
  String? _jumpStatus;

  /// Wall clock of the last fully-successful poll (via ref.listen — same
  /// board_view.dart idiom; stamps the ALL CLEAR sub-line without touching
  /// the frozen provider state shape).
  DateTime? _lastGoodAt;

  static final intl.DateFormat _clock = intl.DateFormat('HH:mm');

  @override
  Widget build(BuildContext context) {
    // SINGLE watch site (drift rule): the merged three-origin queue. The
    // combined provider owns the one attentionProvider watch for this pane.
    final combined = ref.watch(combinedAttentionProvider);
    // overwatchProvider feeds the stale banner + first-load spinner, same
    // treatment as board_view.dart.
    final state = ref.watch(overwatchProvider);
    ref.listen(overwatchProvider, (_, next) {
      if (next.isLoading || next.stale || next.error != null) return;
      // A poll can land after the pane went away (tab closed, test teardown):
      // touching ref then would throw out of a disposed element.
      if (!mounted) return;
      if (_lastGoodAt == null) setState(() => _lastGoodAt = DateTime.now());
      // Side sources ride the board cadence: one load per fully-successful
      // poll (two extra requests per 15s tick; see the provider doc). Kicked
      // here, not from build — a request started in a build would spin a
      // fake-async widget test's clock forever.
      //
      // R1-13 (bughunt 2026-12-31 iter-2): memory claims and reflection
      // proposals are daemon-wide and withheld in project scope (B-07), so
      // fetching them there wasted two HTTP legs per tick on data the queue
      // discards. Skip the load whenever a project is scoped.
      _loadSideSources();
    });

    final open = _open(combined.rows);

    return Container(
      key: const ValueKey('overwatch-attention-pane'),
      color: OverwatchColors.background,
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        children: [
          if (state.stale && state.error != null) _staleBanner(state),
          _header(open),
          _sourceNotes(combined, open),
          Expanded(
            child: state.isLoading && open.isEmpty && _journaled.isEmpty
                ? _loading()
                : open.isEmpty && _journaled.isEmpty
                ? _allClear()
                : _inbox(open),
          ),
        ],
      ),
    );
  }

  // ---------- the open list ----------

  /// Journaled rows are hidden (they live in the strip list instead); order
  /// already came from the merge (attention_combined_provider.dart).
  List<AttentionRow> _open(List<AttentionRow> rows) =>
      rows.where((r) => !_journaled.containsKey(r.id)).toList(growable: false);

  // ---------- header / states (mirror board_view.dart treatments) ----------

  Widget _staleBanner(OverwatchState state) {
    final from = _lastGoodAt == null
        ? ''
        : ' - showing data from ${_clock.format(_lastGoodAt!)}';
    return Container(
      key: const ValueKey('overwatch-attention-stale'),
      color: OverwatchColors.staleBanner,
      padding: const EdgeInsets.symmetric(horizontal: 16, vertical: 4),
      child: Text(
        'stale: ${state.error}$from'.toLowerCase(),
        style: CyberpunkTypography.bodySmall.copyWith(
          color: OverwatchColors.background,
        ),
      ),
    );
  }

  Widget _header(List<AttentionRow> open) {
    final memory = open.where((r) => r.origin == AttentionOrigin.memory).length;
    final reflection = open
        .where((r) => r.origin == AttentionOrigin.reflection)
        .length;
    // Mockup: '<b>N</b> open · M journaled' / 'queue drained', extended with
    // the origin split (only the origins that actually hold open asks, so an
    // all-feed queue reads exactly as before).
    final counts = <String>[
      if (open.isNotEmpty) '${open.length} open',
      if (open.isNotEmpty) '${_journaled.length} journaled',
      if (memory > 0) '$memory memory',
      if (reflection > 0) '$reflection reflection',
    ];
    return Container(
      key: const ValueKey('overwatch-attention-header'),
      padding: const EdgeInsets.fromLTRB(14, 12, 14, 8),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: OverwatchColors.border)),
      ),
      child: Row(
        children: [
          Text(
            'attention',
            style: CyberpunkTypography.label.copyWith(
              color: OverwatchColors.attention,
              letterSpacing: 3,
            ),
          ),
          const SizedBox(width: 8),
          // C2: the count label yields to the pane width (the 1/3 split at
          // 794pt and the stacked phone body both fit without overflow).
          Expanded(
            child: Text(
              open.isEmpty ? 'queue drained' : counts.join(' · '),
              key: const ValueKey('overwatch-attention-count'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              textAlign: TextAlign.right,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
        ],
      ),
    );
  }

  /// Names a side source that could not be read (or one still loading) — a
  /// broken memory/reflection leg must never read as "nothing pending" — and
  /// discloses a TRUNCATED source with a way to reach the rest.
  ///
  /// Three defects closed here:
  ///  * M5: the memory queue renders one page; the daemon's `total` is now
  ///    shown (`showing 50 of 60`) with a `show all` that opens the full
  ///    backlog list, so rows are never silently dropped.
  ///  * LOW (malformed response): a memory payload without `auto_claims` used
  ///    to blank the origin with no word; it is now a named failure line.
  /// Each origin gets its OWN line (keyed) so a small failure stays readable
  /// in the header instead of being concatenated into one run-on sentence.
  Widget _sourceNotes(CombinedAttention combined, List<AttentionRow> open) {
    final shown = open.where((r) => r.origin == AttentionOrigin.memory).length;
    final total = combined.memoryTotal;
    final truncation = <String>[
      if (total != null && total > shown)
        'showing $shown of $total memory claims',
    ];
    final remaining = (total ?? 0) - shown;
    final notes = <Widget>[
      if (combined.daemonWideScopedOut)
        KeyedSubtree(
          key: const ValueKey('overwatch-attention-daemon-wide-note'),
          child: _note(
            'memory & reflection are daemon-wide (shown in all projects)',
          ),
        ),
      if (combined.memoryError != null)
        _originError(
          'memory',
          'memory unavailable: ${combined.memoryError}'.toLowerCase(),
        ),
      if (combined.reflectionError != null)
        _originError(
          'reflection',
          'reflection unavailable: ${combined.reflectionError}'.toLowerCase(),
        ),
      if (combined.memoryError == null && combined.memoryLoading)
        _note('memory queue loading'),
      if (combined.reflectionError == null && combined.reflectionLoading)
        _note('reflection queue loading'),
      if (truncation.isNotEmpty)
        Row(
          key: const ValueKey('overwatch-attention-memory-truncation'),
          mainAxisSize: MainAxisSize.min,
          children: [
            Flexible(child: _note(truncation.first)),
            TextButton(
              key: const ValueKey('overwatch-memory-show-all'),
              onPressed: _showClaimBacklog,
              style: TextButton.styleFrom(
                padding: const EdgeInsets.symmetric(horizontal: 6),
                minimumSize: Size.zero,
                tapTargetSize: MaterialTapTargetSize.shrinkWrap,
                foregroundColor: OverwatchColors.info,
              ),
              child: Text(
                'show all ($remaining more)',
                style: CyberpunkTypography.bodySmall.copyWith(
                  fontSize: 10,
                  color: OverwatchColors.info,
                ),
              ),
            ),
          ],
        ),
    ];
    if (notes.isEmpty) return const SizedBox.shrink();
    return Container(
      key: const ValueKey('overwatch-attention-source-notes'),
      padding: const EdgeInsets.fromLTRB(14, 0, 14, 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: notes,
      ),
    );
  }

  /// One muted source note (loading / truncation text).
  Widget _note(String text) => Text(
    text,
    style: CyberpunkTypography.bodySmall.copyWith(
      fontSize: 10,
      color: OverwatchColors.textMuted,
    ),
  );

  /// One per-origin failure line — named, keyed, and visible in the header
  /// area, so a source that cannot be read never reads as empty.
  Widget _originError(String origin, String text) => Text(
    text,
    key: ValueKey('overwatch-attention-error-$origin'),
    style: CyberpunkTypography.bodySmall.copyWith(
      fontSize: 10,
      color: OverwatchColors.error,
    ),
  );

  /// Loads the daemon-wide side sources (memory claims + reflection
  /// proposals) only in the ALL view — in project scope they are withheld
  /// (B-07) and fetching them would burn two HTTP legs on discarded data
  /// (R1-13). Returns immediately in project scope.
  Future<void> _loadSideSources({bool force = false}) {
    final scope = ref.read(overwatchScopeProjectIdProvider) ?? '';
    if (scope.isNotEmpty) return Future<void>.value();
    return ref.read(attentionSourcesProvider.notifier).load(force: force);
  }

  /// Opens the full pending-claim list behind the truncation note (the
  /// surface the retired memory-review panel used to be), then forces a
  /// side-source refresh so verdicts taken there land in the queue.
  Future<void> _showClaimBacklog() async {
    await showDialog<void>(
      context: context,
      builder: (_) => const _ClaimBacklogDialog(),
    );
    if (!mounted) return;
    await _loadSideSources(force: true);
  }

  Widget _loading() {
    return Center(
      key: const ValueKey('overwatch-attention-loading'),
      child: SizedBox(
        width: 22,
        height: 22,
        child: CircularProgressIndicator(
          strokeWidth: 2,
          color: OverwatchColors.accent,
        ),
      ),
    );
  }

  Widget _allClear() {
    final stamp = _lastGoodAt == null
        ? ''
        : ' · last refresh ${_clock.format(_lastGoodAt!)}';
    // C2: on a short pane (landscape split, stacked drill) the empty-state
    // card scrolls instead of overflowing its Column.
    return Center(
      child: SingleChildScrollView(
        child: Container(
          key: const ValueKey('overwatch-attention-allclear'),
          constraints: const BoxConstraints(maxWidth: 360),
          margin: const EdgeInsets.all(24),
          padding: const EdgeInsets.symmetric(horizontal: 20, vertical: 40),
          decoration: BoxDecoration(
            border: Border.all(color: OverwatchColors.border),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                'all clear',
                style: CyberpunkTypography.headlineSmall.copyWith(
                  color: OverwatchColors.info,
                  letterSpacing: 6,
                ),
              ),
              const SizedBox(height: 10),
              Text(
                'every attention item journaled$stamp'.toLowerCase(),
                textAlign: TextAlign.center,
                style: CyberpunkTypography.bodySmall.copyWith(
                  color: OverwatchColors.textMuted,
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _inbox(List<AttentionRow> open) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(14, 12, 14, 24),
      children: [
        for (final row in open) _card(row),
        for (final entry in _journaled.values) _journaledStrip(entry),
      ],
    );
  }

  // ---------- decision card (mockup .acard anatomy) ----------

  Widget _card(AttentionRow row) {
    final feed = row.feed;
    return Container(
      key: ValueKey('overwatch-attention-card-${row.id}'),
      margin: const EdgeInsets.only(bottom: 14),
      padding: const EdgeInsets.symmetric(horizontal: 14, vertical: 12),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border.all(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          _cardTopRow(row),
          const SizedBox(height: 8),
          // question (bold-ish, primary)
          Text(
            row.title,
            style: CyberpunkTypography.bodyMedium.copyWith(
              color: OverwatchColors.textPrimary,
            ),
          ),
          const SizedBox(height: 8),
          // why-now block (mockup .awhy: left rule + dim text)
          Container(
            key: ValueKey('overwatch-attention-why-${row.id}'),
            padding: const EdgeInsets.only(left: 10),
            decoration: BoxDecoration(
              border: Border(
                left: BorderSide(color: OverwatchColors.border, width: 2),
              ),
            ),
            child: Text(
              'why: ${row.why}',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
          const SizedBox(height: 10),
          // trade-off / recommendation line (OW-C2 carries the rationale
          // here; per-option pro/con text is mockup-only — see report).
          if (feed?.recommendation != null) _recLine(feed!),
          const SizedBox(height: 10),
          if (_resolving.contains(row.id))
            _pendingRow(row.id)
          else if (feed != null)
            // feed rows: the frozen option rule decides each button.
            for (final opt in feed.options) _optionRow(row, opt)
          else
            // side-source rows: exactly the verbs that feature already calls.
            for (final verb in row.verbs) _verbRow(row, verb),
          // propose-only targets: applying writes nothing, so say it before
          // the operator presses anything.
          if (row.proposal?.isProposeOnly == true) ...[
            const SizedBox(height: 6),
            Text(
              'propose-only target - apply queues the proposal but the file '
                      'is written by hand'
                  .toLowerCase(),
              key: ValueKey('overwatch-propose-only-${row.id}'),
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: OverwatchColors.textMuted,
              ),
            ),
          ],
          // inline resolve error (T3: card stays, failure named).
          if (_resolveErrors.containsKey(row.id)) ...[
            const SizedBox(height: 8),
            Text(
              _resolveErrors[row.id]!,
              key: ValueKey('overwatch-resolve-error-${row.id}'),
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.error,
              ),
            ),
          ],
          if (feed != null && feed.evidence.isNotEmpty) ...[
            const SizedBox(height: 10),
            _evidenceRow(feed),
          ],
        ],
      ),
    );
  }

  Widget _cardTopRow(AttentionRow row) {
    return Row(
      children: [
        // origin tag: which surface this ask came from (resolve routes on it)
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
          decoration: BoxDecoration(
            border: Border.all(color: OverwatchColors.border),
            borderRadius: BorderRadius.circular(2),
          ),
          child: Text(
            row.origin.label,
            key: ValueKey('overwatch-attention-origin-${row.id}'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
              letterSpacing: 1,
            ),
          ),
        ),
        const SizedBox(width: 6),
        // kind tag (mockup .akind: amber outline chip)
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 1),
          decoration: BoxDecoration(
            border: Border.all(color: OverwatchColors.attention),
            borderRadius: BorderRadius.circular(2),
          ),
          child: Text(
            row.kindLabel,
            key: ValueKey('overwatch-attention-kind-${row.id}'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.attention,
              letterSpacing: 1,
            ),
          ),
        ),
        const SizedBox(width: 10),
        Expanded(
          child: Text(
            row.ref,
            key: ValueKey('overwatch-attention-ref-${row.id}'),
            maxLines: 1,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
        ),
        const SizedBox(width: 8),
        Text(
          // age recomputed from the feed each poll (leaf doc item 2); rows
          // whose source carries no timestamp say so instead of inventing one.
          row.ageSecs == null ? 'no timestamp' : _formatAge(row.ageSecs!),
          key: ValueKey('overwatch-attention-age-${row.id}'),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: OverwatchColors.attention,
          ),
        ),
      ],
    );
  }

  /// '8m 15s' style per leaf doc; sub-minute reads plain seconds, over an
  /// hour collapses to h/m.
  static String _formatAge(int secs) {
    if (secs < 60) return '${secs}s';
    if (secs < 3600) return '${secs ~/ 60}m ${secs % 60}s';
    return '${secs ~/ 3600}h ${(secs % 3600) ~/ 60}m';
  }

  Widget _recLine(AttentionItem item) {
    final rec = item.recommendation!;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Container(
          padding: const EdgeInsets.symmetric(horizontal: 4, vertical: 1),
          decoration: BoxDecoration(
            border: Border.all(color: OverwatchColors.info),
            borderRadius: BorderRadius.circular(2),
          ),
          child: Text(
            'rec ${rec.key}'.toLowerCase(),
            key: ValueKey('overwatch-attention-rec-${item.id}'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.info,
              letterSpacing: 1,
            ),
          ),
        ),
        const SizedBox(width: 8),
        Expanded(
          child: Text(
            rec.rationale,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
        ),
      ],
    );
  }

  // ---------- option rows / resolve seams ----------

  /// Resolve seam for a feed option — the shared [resolveForOption] rule
  /// (leaf-07 option-level wiring: an option carrying its OWN resolve
  /// envelope, e.g. task_approval B -> task.reject, is live and dispatches
  /// THAT rpc). A null answer means the option names no server action and
  /// renders disabled with the tooltip below.
  static AttentionResolve? _optionResolve(
    AttentionItem item,
    AttentionOption opt,
  ) => resolveForOption(item, opt);

  Widget _optionRow(AttentionRow row, AttentionOption opt) {
    final item = row.feed!;
    // Leaf-07 option-level wiring: an option with its own resolve envelope
    // is live and dispatches THAT rpc; otherwise the frozen leaf-06
    // item-level rule decides (option B of task_approval used to render
    // disabled here purely because no seam could carry the paired rpc).
    final resolve = _optionResolve(item, opt);
    final live = resolve != null;
    final isRec = item.recommendation?.key == opt.key;
    final tooltip = live
        ? 'resolve via ${resolve.rpc}'
        : item.resolve.rpc.isEmpty
        ? 'read-only item - the feed named no resolve rpc'
        : 'paired action has no backend rpc (item resolve is frozen to '
              '${item.resolve.rpc})';
    return Tooltip(
      message: tooltip.toLowerCase(),
      child: OutlinedButton(
        key: ValueKey('overwatch-option-${row.id}-${opt.key}'),
        onPressed: live ? () => _resolveFeed(row, opt, resolve) : null,
        style: OutlinedButton.styleFrom(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          alignment: Alignment.centerLeft,
          side: BorderSide(
            color: live ? OverwatchColors.border : OverwatchColors.surfaceAlt,
          ),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(2)),
        ),
        child: Row(
          children: [
            Container(
              width: 22,
              alignment: Alignment.center,
              child: Text(
                opt.key.toLowerCase(),
                style: CyberpunkTypography.label.copyWith(
                  color: isRec
                      ? OverwatchColors.info
                      : (live
                            ? OverwatchColors.textPrimary
                            : OverwatchColors.textMuted),
                ),
              ),
            ),
            const SizedBox(width: 10),
            Expanded(
              child: Column(
                crossAxisAlignment: CrossAxisAlignment.start,
                mainAxisSize: MainAxisSize.min,
                children: [
                  Text(
                    opt.label,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: live
                          ? OverwatchColors.textPrimary
                          : OverwatchColors.textMuted,
                    ),
                  ),
                  // #288 pro/con line: the option's server rationale, muted
                  // second row. Rendered only when present (older daemons /
                  // unannotated options keep the label-only row).
                  if (opt.rationale.isNotEmpty) ...[
                    const SizedBox(height: 2),
                    Text(
                      opt.rationale,
                      key: ValueKey(
                        'overwatch-option-rationale-${row.id}-${opt.key}',
                      ),
                      maxLines: 2,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        fontSize: 10,
                        height: 1.35,
                        color: OverwatchColors.textMuted.withValues(
                          alpha: live ? 0.9 : 0.65,
                        ),
                      ),
                    ),
                  ],
                ],
              ),
            ),
            if (isRec)
              Container(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                decoration: BoxDecoration(
                  border: Border.all(color: OverwatchColors.info),
                  borderRadius: BorderRadius.circular(2),
                ),
                child: Text(
                  'rec',
                  key: ValueKey(
                    'overwatch-option-rec-tag-${row.id}-${opt.key}',
                  ),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: OverwatchColors.info,
                    letterSpacing: 1,
                  ),
                ),
              ),
          ],
        ),
      ),
    );
  }

  /// One action button on a memory/reflection row. Always live: the verb is
  /// the one that feature's own panel already dispatches.
  Widget _verbRow(AttentionRow row, AttentionVerb verb) {
    final destructive = verb.kind == AttentionVerdict.reject;
    return Tooltip(
      message: '${verb.label} via ${row.origin.label}',
      child: OutlinedButton(
        key: ValueKey('overwatch-option-${row.id}-${verb.label}'),
        onPressed: () => _resolveVerdict(row, verb),
        style: OutlinedButton.styleFrom(
          padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
          alignment: Alignment.centerLeft,
          side: BorderSide(color: OverwatchColors.border),
          shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(2)),
        ),
        child: Row(
          children: [
            const SizedBox(width: 22, child: Icon(Icons.bolt, size: 12)),
            const SizedBox(width: 10),
            Text(
              verb.label,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: destructive
                    ? OverwatchColors.error
                    : OverwatchColors.textPrimary,
              ),
            ),
          ],
        ),
      ),
    );
  }

  Widget _pendingRow(String rowId) {
    return Padding(
      padding: const EdgeInsets.symmetric(vertical: 6),
      child: Row(
        key: ValueKey('overwatch-resolve-pending-$rowId'),
        children: [
          SizedBox(
            width: 14,
            height: 14,
            child: CircularProgressIndicator(
              strokeWidth: 2,
              color: OverwatchColors.accent,
            ),
          ),
          const SizedBox(width: 10),
          Text(
            'resolving…'.toLowerCase(),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
        ],
      ),
    );
  }

  /// Feed resolve: unchanged leaf-06 seam (`resolveAttention`), keyed by the
  /// merged row id so the journal/spinner maps stay single-keyed.
  Future<void> _resolveFeed(
    AttentionRow row,
    AttentionOption opt,
    AttentionResolve? via,
  ) async {
    if (_resolving.contains(row.id)) return;
    setState(() {
      _resolving.add(row.id);
      _resolveErrors.remove(row.id);
    });
    final ok = await ref
        .read(overwatchProvider.notifier)
        .resolveAttention(row.feed!, via: via);
    if (!mounted) return;
    setState(() {
      _resolving.remove(row.id);
      if (ok) {
        _resolveErrors.remove(row.id);
        _journaled[row.id] = _JournalEntry(
          row.id,
          row.title,
          opt.key.toLowerCase(),
          DateTime.now(),
        );
      } else {
        final err = ref.read(overwatchProvider).error;
        _resolveErrors[row.id] = 'resolve failed: ${err ?? 'rpc error'}'
            .toLowerCase();
      }
    });
  }

  /// Memory / reflection resolve: the verb that origin's feature owns —
  /// `promoteClaim`/`rejectClaim` (the retired memory-review panel's verbs) or
  /// `applyReflectionProposal`/`skipReflectionProposal`
  /// (reflection_panel.dart). Nothing here invents an RPC, and nothing here
  /// routes a side-source row through resolveAttention. The side source is
  /// reloaded after a verdict so the row drops from the same source that
  /// rendered it.
  Future<void> _resolveVerdict(AttentionRow row, AttentionVerb verb) async {
    if (_resolving.contains(row.id) ||
        row.origin == AttentionOrigin.attention) {
      return;
    }
    setState(() {
      _resolving.add(row.id);
      _resolveErrors.remove(row.id);
    });
    final client = ref.read(sdkClientProvider);
    try {
      switch (row.origin) {
        case AttentionOrigin.memory:
          if (verb.kind == AttentionVerdict.accept) {
            await client.promoteClaim(id: row.sourceId, confirmed: true);
          } else {
            await client.rejectClaim(id: row.sourceId, confirmed: true);
          }
        case AttentionOrigin.reflection:
          if (verb.kind == AttentionVerdict.accept) {
            await client.applyReflectionProposal(row.sourceId);
          } else {
            await client.skipReflectionProposal(row.sourceId);
          }
        case AttentionOrigin.attention:
          return;
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _resolving.remove(row.id);
        _resolveErrors[row.id] = 'resolve failed: $e'.toLowerCase();
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      _resolving.remove(row.id);
      _journaled[row.id] = _JournalEntry(
        row.id,
        row.title,
        verb.label,
        DateTime.now(),
      );
    });
    await _loadSideSources(force: true);
  }

  Widget _journaledStrip(_JournalEntry entry) {
    // Mockup .aresolved: green-rule strip, question + 'journaled: option X'
    // + age.
    return Container(
      key: ValueKey('overwatch-journaled-${entry.rowId}'),
      margin: const EdgeInsets.only(bottom: 10),
      padding: const EdgeInsets.symmetric(horizontal: 12, vertical: 8),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border.all(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Row(
        children: [
          Icon(Icons.check, size: 13, color: OverwatchColors.success),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              entry.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
          const SizedBox(width: 10),
          Text(
            'journaled: option ${entry.optionKey}'.toLowerCase(),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.success,
              letterSpacing: 1,
            ),
          ),
          const SizedBox(width: 8),
          Text(
            _clock.format(entry.at),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
        ],
      ),
    );
  }

  // ---------- evidence row ----------

  /// Evidence-jump resolver (issue #289): maps one evidence ref onto a
  /// drill-pane selection. Goal refs select the goal's mission; task/step
  /// refs select the owning task AND drill into its goal so the task is
  /// visible in the detail pane. Returns null when the ref matches no
  /// loaded mission/task (unknown ids stay inert with a status message —
  /// the acceptance rule).
  _EvidenceJump? _jumpFor(AttentionItem item, AttentionEvidence ev) {
    final results = ref.read(overwatchProvider).resultsByProject.values;
    switch (ev.kind) {
      case 'gate':
      case 'goal':
        final goalId = ev.ref;
        for (final r in results) {
          for (final m in r.missions) {
            if (m.goal.id == goalId) {
              return _EvidenceJump(projectId: r.project.id, mission: m);
            }
          }
        }
        return null;
      case 'verdict':
      case 'journal':
      case 'change':
      case 'bench':
        // A verdict/journal ref names a task or step id. Tasks first.
        for (final r in results) {
          for (final m in r.missions) {
            for (final t in m.tasks) {
              if (t.id == ev.ref) {
                return _EvidenceJump(
                  projectId: r.project.id,
                  mission: m,
                  task: t,
                );
              }
              for (final s in t.steps) {
                if (s.id == ev.ref) {
                  return _EvidenceJump(
                    projectId: r.project.id,
                    mission: m,
                    task: t,
                  );
                }
              }
            }
          }
        }
        return null;
      default:
        return null;
    }
  }

  void _jumpToEvidence(AttentionItem item, AttentionEvidence ev) {
    final jump = _jumpFor(item, ev);
    if (jump == null) {
      // Unknown id: inert with a status message (never a wrong jump).
      setState(
        () => _jumpStatus = 'evidence ${ev.kind} ${ev.ref}: not on this board',
      );
      return;
    }
    // Drill + app-wide project context stay in sync: the jumped project is
    // also adopted as the active project (top bar, plans, tasks, sessions),
    // and a jump from the ALL view leaves global scope so the drill opens
    // (R1-01).
    final result = ref.read(overwatchProvider).resultsByProject[jump.projectId];
    enterOverwatchDrill(
      ref,
      projectId: jump.projectId,
      name: result?.project.name,
      mode: result?.project.mode ?? '',
      status: result?.project.status ?? 'active',
      mission: jump.mission,
    );
    setState(() {
      _jumpStatus = jump.task == null
          ? 'jumped to goal ${jump.mission.goal.id}'
          : 'jumped to task ${jump.task!.id}';
    });
  }

  Widget _evidenceRow(AttentionItem item) {
    // Issue #289: refs resolve through the loaded board payload; a
    // tappable ref selects the referenced goal/task in the drill pane
    // (selectedProject/selectedMission providers). Unknown ids render
    // inert and surface a status line (the acceptance rule).
    return Column(
      crossAxisAlignment: CrossAxisAlignment.start,
      mainAxisSize: MainAxisSize.min,
      children: [
        Text.rich(
          TextSpan(
            style: CyberpunkTypography.code.copyWith(
              color: OverwatchColors.textMuted,
            ),
            children: [
              const TextSpan(text: 'evidence: '),
              for (var i = 0; i < item.evidence.length; i++) ...[
                if (i > 0) const TextSpan(text: ' · '),
                WidgetSpan(
                  alignment: PlaceholderAlignment.middle,
                  child: Semantics(
                    button: true,
                    label: '${item.evidence[i].kind} ${item.evidence[i].ref}',
                    onTap: () => _jumpToEvidence(item, item.evidence[i]),
                    child: ExcludeSemantics(
                      child: Material(
                        type: MaterialType.transparency,
                        child: InkWell(
                          key: ValueKey('overwatch-evidence-${item.id}-$i'),
                          onTap: () => _jumpToEvidence(item, item.evidence[i]),
                          excludeFromSemantics: true,
                          child: Text(
                            '${item.evidence[i].kind} ${item.evidence[i].ref}',
                            style: TextStyle(color: OverwatchColors.info),
                          ),
                        ),
                      ),
                    ),
                  ),
                ),
              ],
            ],
          ),
          key: ValueKey('overwatch-attention-evidence-${item.id}'),
        ),
        if (_jumpStatus != null)
          Text(
            _jumpStatus!,
            key: const ValueKey('overwatch-evidence-jump-status'),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              color: OverwatchColors.textMuted,
            ),
          ),
      ],
    );
  }
}

/// The resolved jump target for one evidence ref (#289).
class _EvidenceJump {
  final String projectId;
  final ProjectMission mission;

  /// Set when the ref names a task/step — the drill should focus this
  /// task inside the mission detail (task detail opening).
  final MissionTask? task;

  const _EvidenceJump({
    required this.projectId,
    required this.mission,
    this.task,
  });
}

/// The FULL pending-claim list — the surface the retired memory-review panel
/// used to be, re-created as a dialog behind the queue's
/// `showing 50 of 60 memory claims · show all` note (M5).
///
/// Why it exists: the attention queue deliberately renders one scannable page
/// ([AttentionSourcesNotifier.claimLimit]) and the memory review panel that
/// used to carry the tail was retired, so a user with 60 pending claims could
/// not reach the last 10. This lists every pending claim, paging through the
/// daemon ([AttentionSourcesNotifier.loadClaimBacklog]), and resolves each
/// through the same verbs the queue uses (promoteClaim / rejectClaim — no
/// invented RPC). Closing it forces a queue refresh, so verdicts taken here
/// land in the attention list.
class _ClaimBacklogDialog extends ConsumerStatefulWidget {
  const _ClaimBacklogDialog();

  @override
  ConsumerState<_ClaimBacklogDialog> createState() =>
      _ClaimBacklogDialogState();
}

class _ClaimBacklogDialogState extends ConsumerState<_ClaimBacklogDialog> {
  bool _loading = true;
  String? _error;
  bool _truncated = false;
  int _total = 0;
  List<MemoryClaim> _claims = const [];
  final Set<String> _resolving = {};
  final Map<String, String> _rowErrors = {};

  static final intl.DateFormat _stamp = intl.DateFormat('MM-dd HH:mm');

  @override
  void initState() {
    super.initState();
    _load();
  }

  Future<void> _load() async {
    setState(() {
      _loading = true;
      _error = null;
    });
    try {
      final backlog = await ref
          .read(attentionSourcesProvider.notifier)
          .loadClaimBacklog();
      if (!mounted) return;
      setState(() {
        _claims = backlog.claims;
        _total = backlog.total;
        _truncated = backlog.truncated;
        _loading = false;
      });
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _loading = false;
        _error = e.toString();
      });
    }
  }

  Future<void> _verdict(MemoryClaim claim, AttentionVerdict kind) async {
    if (_resolving.contains(claim.id)) return;
    setState(() {
      _resolving.add(claim.id);
      _rowErrors.remove(claim.id);
    });
    final client = ref.read(sdkClientProvider);
    try {
      if (kind == AttentionVerdict.accept) {
        await client.promoteClaim(id: claim.id, confirmed: true);
      } else {
        await client.rejectClaim(id: claim.id, confirmed: true);
      }
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _resolving.remove(claim.id);
        _rowErrors[claim.id] = 'resolve failed: $e'.toLowerCase();
      });
      return;
    }
    if (!mounted) return;
    setState(() {
      _resolving.remove(claim.id);
      _claims = _claims.where((c) => c.id != claim.id).toList(growable: false);
      if (_total > 0) _total -= 1;
    });
  }

  @override
  Widget build(BuildContext context) {
    return Dialog(
      key: const ValueKey('overwatch-memory-backlog'),
      backgroundColor: OverwatchColors.background,
      shape: RoundedRectangleBorder(
        side: BorderSide(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(4),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 640, maxHeight: 560),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.stretch,
          mainAxisSize: MainAxisSize.min,
          children: [
            _header(),
            if (_error != null) _errorLine(),
            Divider(height: 1, color: OverwatchColors.border),
            Flexible(child: _body()),
          ],
        ),
      ),
    );
  }

  Widget _header() {
    final count = _error != null
        ? 'unreadable'
        : '$_total pending · showing ${_claims.length}';
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 12, 8, 10),
      child: Row(
        children: [
          Text(
            'memory claims',
            style: CyberpunkTypography.label.copyWith(
              color: OverwatchColors.attention,
              letterSpacing: 2,
            ),
          ),
          const SizedBox(width: 10),
          Expanded(
            child: Text(
              count.toLowerCase(),
              key: const ValueKey('overwatch-memory-backlog-count'),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: OverwatchColors.textMuted,
              ),
            ),
          ),
          IconButton(
            key: const ValueKey('overwatch-memory-backlog-close'),
            tooltip: 'close',
            icon: const Icon(Icons.close, size: 16),
            color: OverwatchColors.textMuted,
            onPressed: () => Navigator.of(context).maybePop(),
          ),
        ],
      ),
    );
  }

  Widget _errorLine() => Padding(
    padding: const EdgeInsets.fromLTRB(16, 0, 16, 8),
    child: Text(
      'memory backlog unavailable: $_error'.toLowerCase(),
      key: const ValueKey('overwatch-memory-backlog-error'),
      style: CyberpunkTypography.bodySmall.copyWith(
        color: OverwatchColors.error,
      ),
    ),
  );

  Widget _body() {
    if (_loading) {
      return const Center(
        child: Padding(
          padding: EdgeInsets.all(24),
          child: SizedBox(
            width: 20,
            height: 20,
            child: CircularProgressIndicator(strokeWidth: 2),
          ),
        ),
      );
    }
    if (_error != null) {
      return Padding(
        padding: const EdgeInsets.all(16),
        child: Align(
          alignment: Alignment.topLeft,
          child: TextButton(
            key: const ValueKey('overwatch-memory-backlog-retry'),
            onPressed: _load,
            child: const Text('retry'),
          ),
        ),
      );
    }
    if (_claims.isEmpty) {
      return Padding(
        padding: const EdgeInsets.all(24),
        child: Text(
          'no pending claims',
          key: const ValueKey('overwatch-memory-backlog-empty'),
          style: CyberpunkTypography.bodySmall.copyWith(
            color: OverwatchColors.textMuted,
          ),
        ),
      );
    }
    return ListView.builder(
      padding: const EdgeInsets.fromLTRB(12, 8, 12, 16),
      itemCount: _claims.length + (_truncated ? 1 : 0),
      itemBuilder: (context, index) {
        if (index == _claims.length) {
          return Text(
            'showing the first ${_claims.length} of $_total claims',
            key: const ValueKey('overwatch-memory-backlog-truncation'),
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              color: OverwatchColors.textMuted,
            ),
          );
        }
        return _row(_claims[index]);
      },
    );
  }

  Widget _row(MemoryClaim claim) {
    final pending = _resolving.contains(claim.id);
    return Container(
      key: ValueKey('overwatch-memory-backlog-row-${claim.id}'),
      margin: const EdgeInsets.only(bottom: 8),
      padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 8),
      decoration: BoxDecoration(
        color: OverwatchColors.surface,
        border: Border.all(color: OverwatchColors.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        mainAxisSize: MainAxisSize.min,
        children: [
          Text(
            claim.content,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textPrimary,
            ),
          ),
          const SizedBox(height: 4),
          Text(
            claim.createdAt == null
                ? '${claim.detail} · no timestamp'
                : '${claim.detail} · ${_stamp.format(claim.createdAt!)}',
            style: CyberpunkTypography.bodySmall.copyWith(
              fontSize: 10,
              color: OverwatchColors.textMuted,
            ),
          ),
          const SizedBox(height: 6),
          if (pending)
            Text(
              'resolving…'.toLowerCase(),
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: OverwatchColors.textMuted,
              ),
            )
          else
            Row(
              children: [
                _verdictButton(claim, AttentionVerdict.accept, 'promote'),
                const SizedBox(width: 8),
                _verdictButton(claim, AttentionVerdict.reject, 'reject'),
              ],
            ),
          if (_rowErrors.containsKey(claim.id)) ...[
            const SizedBox(height: 6),
            Text(
              _rowErrors[claim.id]!,
              key: ValueKey('overwatch-memory-backlog-error-${claim.id}'),
              style: CyberpunkTypography.bodySmall.copyWith(
                fontSize: 10,
                color: OverwatchColors.error,
              ),
            ),
          ],
        ],
      ),
    );
  }

  Widget _verdictButton(
    MemoryClaim claim,
    AttentionVerdict kind,
    String label,
  ) {
    final destructive = kind == AttentionVerdict.reject;
    return OutlinedButton(
      key: ValueKey('overwatch-memory-backlog-${claim.id}-$label'),
      onPressed: () => _verdict(claim, kind),
      style: OutlinedButton.styleFrom(
        padding: const EdgeInsets.symmetric(horizontal: 10, vertical: 6),
        side: BorderSide(color: OverwatchColors.border),
        shape: RoundedRectangleBorder(borderRadius: BorderRadius.circular(2)),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: destructive
              ? OverwatchColors.error
              : OverwatchColors.textPrimary,
        ),
      ),
    );
  }
}
