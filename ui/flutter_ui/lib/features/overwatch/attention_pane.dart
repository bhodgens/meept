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

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:intl/intl.dart' as intl;

import '../../providers/providers.dart' show sdkClientProvider;
import '../../theme/typography.dart';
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
      ref.read(attentionSourcesProvider.notifier).load();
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
          _sourceNotes(combined),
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
          const Spacer(),
          Text(
            open.isEmpty ? 'queue drained' : counts.join(' · '),
            key: const ValueKey('overwatch-attention-count'),
            style: CyberpunkTypography.bodySmall.copyWith(
              color: OverwatchColors.textMuted,
            ),
          ),
        ],
      ),
    );
  }

  /// Names a side source that could not be read (or one still loading) —
  /// a broken memory/reflection leg must never read as "nothing pending".
  Widget _sourceNotes(CombinedAttention combined) {
    final notes = <String>[
      if (combined.memoryError != null)
        'memory unavailable: ${combined.memoryError}'.toLowerCase(),
      if (combined.reflectionError != null)
        'reflection unavailable: ${combined.reflectionError}'.toLowerCase(),
      if (combined.memoryError == null && combined.memoryLoading)
        'memory queue loading',
      if (combined.reflectionError == null && combined.reflectionLoading)
        'reflection queue loading',
    ];
    if (notes.isEmpty) return const SizedBox.shrink();
    return Container(
      key: const ValueKey('overwatch-attention-source-notes'),
      padding: const EdgeInsets.fromLTRB(14, 0, 14, 6),
      child: Text(
        notes.join(' · '),
        style: CyberpunkTypography.bodySmall.copyWith(
          fontSize: 10,
          color: OverwatchColors.textMuted,
        ),
      ),
    );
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
    return Center(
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
    await ref.read(attentionSourcesProvider.notifier).load();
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
    final read = ref.read(selectedProjectProvider.notifier);
    final readMission = ref.read(selectedMissionProvider.notifier);
    if (jump == null) {
      // Unknown id: inert with a status message (never a wrong jump).
      setState(
        () => _jumpStatus = 'evidence ${ev.kind} ${ev.ref}: not on this board',
      );
      return;
    }
    // Drill + app-wide project context stay in sync: the jumped project is
    // also adopted as the active project (top bar, plans, tasks, sessions).
    final result = ref.read(overwatchProvider).resultsByProject[jump.projectId];
    adoptOverwatchActiveProject(
      ref,
      id: jump.projectId,
      name: result?.project.name,
      mode: result?.project.mode ?? '',
      status: result?.project.status ?? 'active',
    );
    read.state = jump.projectId;
    readMission.state = jump.mission;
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
