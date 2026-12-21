import 'package:flutter/material.dart';

import '../../overwatch/overwatch_models.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// GUI-C4: one resolvable option on a change card.
///
/// `key` is the operator's pick (`A` / `B`) and is what
/// [ChangeCard.onResolve] reports; `label` is the verb phrase rendered on the
/// row (`accept change` / `reject change`).
///
/// [resolve] is the envelope the option dispatches, taken verbatim from the
/// attention feed (`options[].resolve` when the option names its own rpc, else
/// the item-level `resolve`). [enabled] mirrors the admission rule: a card
/// built from the feed only marks an option live when a resolve envelope
/// exists for it.
class ChangeOption {
  const ChangeOption({
    required this.key,
    required this.label,
    this.resolve,
    this.enabled = true,
  });

  /// Pick letter (`A`, `B`).
  final String key;

  /// Operator-facing label, lowercase.
  final String label;

  /// The RPC call this option dispatches, or null when the option names no
  /// server action (renders disabled with a tooltip).
  final AttentionResolve? resolve;

  /// Whether the row can be picked. Defaults to true so a card built by hand
  /// (tests, previews) renders its options live; the feed projection sets it
  /// from [resolve] instead of guessing.
  final bool enabled;
}

/// GUI-C4: the frozen change-card field set.
///
/// A card describes ONE decision from the attention feed: for the `changes`
/// kind that is one staged file change (the feed emits one item per staged
/// write), which is what makes the question, the why line and the two options
/// a single decision.
class ChangeCardModel {
  const ChangeCardModel({
    required this.id,
    required this.question,
    required this.why,
    required this.options,
    this.kind = 'file change',
    this.recommendationKey,
    this.recommendationRationale,
    this.ageSecs = 0,
  });

  /// Stable card handle: `chg:<session_id>:<path-hash>`.
  final String id;

  /// One operator-facing line: `approve 3 changes in <dir>/`.
  final String question;

  /// Facts line: `<n> files · +<a>/-<r> · oldest <age>`.
  final String why;

  /// Option rows, in render order.
  final List<ChangeOption> options;

  /// Operator-facing kind label, rendered in the card's chip ("change" for a
  /// feed-derived card).
  final String kind;

  /// Option key to mark as the recommended pick; null when the data does not
  /// support a recommendation (never guessed).
  final String? recommendationKey;

  /// Why [recommendationKey] is recommended; only rendered when both it and
  /// [recommendationKey] are present.
  final String? recommendationRationale;

  /// Age of the oldest change in the set, in seconds.
  final int ageSecs;
}

/// One card resolve: which card was answered and with which option key.
///
/// A pane hosts many cards, so a single positional argument has to carry the
/// card as well as the pick.
class ChangeResolve {
  const ChangeResolve({required this.card, required this.optionKey});

  /// The card the operator answered.
  final ChangeCardModel card;

  /// The option key they picked (`A`, `B`).
  final String optionKey;
}

/// Age as the card's header chip reads it: `now`, `4m`, `3h`, `2d`.
String formatChangeAge(int secs) {
  if (secs <= 0) return 'now';
  if (secs < 60) return '${secs}s';
  if (secs < 3600) return '${secs ~/ 60}m';
  if (secs < 86400) return '${secs ~/ 3600}h';
  return '${secs ~/ 86400}d';
}

/// Attention feed -> change cards (issue #286): the ONE source the changes
/// tab reads.
///
/// Only `kind == "changes"` items become cards; every other kind belongs to
/// the attention pane, not here. Each item maps field for field:
///
/// | card field | feed field |
/// | --- | --- |
/// | `id` | `id` (`att:changes:<session>:<change>`) |
/// | `kind` | `kind` (`"changes"`) |
/// | `question` | `question` (lower-cased: server text is sentence-cased) |
/// | `options[].key` / `.label` | `options[].key` / `.label` |
/// | `options[].resolve` | `options[].resolve` (option rpc wins) else the item-level `resolve` for the option the item names |
/// | `options[].enabled` | true iff a resolve envelope exists (leaf-07 rule) |
/// | `recommendationKey` / `Rationale` | `recommendation.key` / `.rationale`, null when absent (never invented) |
/// | `ageSecs` | `age_secs` |
///
/// Pure (no provider, no clock, no I/O) and order-preserving: the feed already
/// sorts oldest-first, and re-sorting here would be a second ordering rule.
/// Session that staged the change, read from the deterministic item id
/// `att:changes:<session_id>:<change_id>` (OW-C2 id shape, pinned go-side).
///
/// Returns null for any id that does not carry a session segment, so a caller
/// can decide what to do rather than being handed a wrong session.
String? changeCardSessionId(String id) {
  final parts = id.split(':');
  if (parts.length < 4 || parts[0] != 'att' || parts[1] != 'changes')
    return null;
  final session = parts[2];
  return session.isEmpty ? null : session;
}

/// Cards for ONE session (owner decision 2026-12-20: the drawer's queue is
/// session-scoped for now).
///
/// A card whose id carries no session is dropped rather than shown in every
/// session's queue: an unattributable change is not "this session's work".
List<ChangeCardModel> cardsForSession(
  List<ChangeCardModel> cards,
  String? sessionId,
) {
  if (sessionId == null || sessionId.isEmpty) return const [];
  return cards
      .where((c) => changeCardSessionId(c.id) == sessionId)
      .toList(growable: false);
}

List<ChangeCardModel> changeCardsFromAttention(List<AttentionItem> items) {
  final cards = <ChangeCardModel>[];
  for (final item in items) {
    if (item.kind != attentionKindChanges) continue;
    final options = <ChangeOption>[];
    for (final opt in item.options) {
      final resolve = resolveForOption(item, opt);
      options.add(
        ChangeOption(
          key: opt.key,
          label: opt.label.toLowerCase(),
          resolve: resolve,
          // The disabled-option rule: a row is live only when the feed named
          // an rpc for it. No rpc, no button — never a silent no-op tap.
          enabled: resolve != null,
        ),
      );
    }
    final rec = item.recommendation;
    final recKey = rec == null || rec.key.isEmpty ? null : rec.key;
    final recRationale = rec == null || rec.rationale.isEmpty
        ? null
        : rec.rationale;
    cards.add(
      ChangeCardModel(
        id: item.id,
        kind: item.kind,
        // Server-side question text is sentence-cased ("Accept the staged
        // change to ...?"); every UI string is lowercase here.
        question: item.question.toLowerCase(),
        why: item.why.toLowerCase(),
        options: options,
        recommendationKey: recKey,
        recommendationRationale: recRationale?.toLowerCase(),
        ageSecs: item.ageSecs,
      ),
    );
  }
  return cards;
}

/// GUI-C5 projection: pending file paths in, `ChangeCardModel`s out.
///
/// LEGACY: no longer a data source — the drawer's changes tab reads the
/// attention feed through [changeCardsFromAttention] (issue #286), and the
/// footer/status counts still read the pending-changes registry. Kept because
/// the pinned GUI-C5 gate tests exercise it as the pure projection seam; do
/// not wire it back into a provider.
///
/// Pure (no provider, no clock, no I/O), which is what makes it the tested
/// seam. Zero paths project to zero cards — a `0` card would be a fake
/// decision the operator can only dismiss.
///
/// [ageSecs], [addedLines] and [removedLines] are optional because they are
/// not derivable from a path list: [changeCardsProvider] supplies them from
/// the pending entries (their `created_at` and their diff bodies). When they
/// are absent the why line omits those segments rather than printing zeros,
/// so an unknown count never reads as a real one.
List<ChangeCardModel> projectPendingChanges({
  required String sessionId,
  required List<String> paths,
  int? ageSecs,
  int? addedLines,
  int? removedLines,
}) {
  final files = <String>[
    for (final path in paths)
      if (path.trim().isNotEmpty) path.trim(),
  ];
  if (files.isEmpty) return const <ChangeCardModel>[];

  final dir = deepestCommonDir(files);
  final whyParts = <String>['${files.length} files'];
  if (addedLines != null && removedLines != null) {
    whyParts.add('+$addedLines/-$removedLines');
  }
  if (ageSecs != null && ageSecs > 0) {
    whyParts.add('oldest ${formatChangeAge(ageSecs)}');
  }

  return [
    ChangeCardModel(
      id: 'chg:$sessionId:${pathSetHash(files)}',
      question: 'approve ${files.length} changes in $dir/',
      why: whyParts.join(' · '),
      // No recommendation here by design: gate evidence is not part of a
      // pending path, and a fabricated rationale is worse than none.
      options: const [
        ChangeOption(key: 'A', label: 'approve all'),
        ChangeOption(key: 'B', label: 'review one by one'),
      ],
      ageSecs: ageSecs ?? 0,
    ),
  ];
}

/// Deepest directory every path in [paths] lives under, POSIX-joined with no
/// trailing slash. `.` when the paths share no leading directory.
String deepestCommonDir(List<String> paths) {
  List<String>? common;
  for (final raw in paths) {
    final segments = raw
        .replaceAll('\\', '/')
        .split('/')
        .where((s) => s.isNotEmpty && s != '.')
        .toList();
    final dirSegments = segments.length > 1
        ? segments.sublist(0, segments.length - 1)
        : <String>[];
    if (common == null) {
      common = dirSegments;
      continue;
    }
    var i = 0;
    while (i < common.length &&
        i < dirSegments.length &&
        common[i] == dirSegments[i]) {
      i++;
    }
    common = common.sublist(0, i);
  }
  final dir = (common ?? const <String>[]).join('/');
  return dir.isEmpty ? '.' : dir;
}

/// FNV-1a 32-bit constants, written in decimal because the shell accent gate
/// forbids hex literals in these files (it hunts color literals; these are
/// hash constants).
const int _fnvOffsetBasis = 2166136261;
const int _fnvPrime = 16777619;
const int _fnvMask = 4294967295;

/// Stable, platform-independent 32-bit FNV-1a over the sorted path set.
///
/// `String.hashCode` is not stable across runs, and the card id is a handle
/// the operator sees (and a future backend source will key on), so it is
/// computed here rather than borrowed.
String pathSetHash(List<String> paths) {
  final sorted = [...paths]..sort();
  var hash = _fnvOffsetBasis;
  for (final unit in sorted.join('\n').codeUnits) {
    hash ^= unit;
    hash = (hash * _fnvPrime) & _fnvMask;
  }
  return hash.toRadixString(16).padLeft(8, '0');
}

/// GUI-C4 decision card: kind tag + age, question, why line, optional
/// recommendation, then one row per option.
class ChangeCard extends StatelessWidget {
  const ChangeCard({super.key, required this.card, required this.onResolve});

  /// The decision this card renders.
  final ChangeCardModel card;

  /// Called with the chosen option key exactly once per pick.
  final ValueChanged<String> onResolve;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final key = ValueKey('change-card-${card.id}');

    return Semantics(
      button: true,
      label: card.question,
      child: Container(
        key: key,
        margin: const EdgeInsets.only(bottom: 8),
        // GUI-C4: never shorter than one comfortable touch/click row.
        constraints: const BoxConstraints(minHeight: 44),
        padding: const EdgeInsets.all(12),
        decoration: BoxDecoration(
          color: palette.surface,
          border: Border.all(color: palette.border),
          borderRadius: BorderRadius.circular(6),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          mainAxisSize: MainAxisSize.min,
          children: [
            Row(
              children: [
                _KindTag(text: card.kind.toLowerCase()),
                const Spacer(),
                Text(
                  formatChangeAge(card.ageSecs),
                  key: const ValueKey('card-age'),
                  style: CyberpunkTypography.bodySmall.copyWith(
                    color: palette.textMuted,
                    fontSize: 10,
                    fontFamily: 'monospace',
                  ),
                ),
              ],
            ),
            const SizedBox(height: 6),
            Text(
              card.question,
              key: const ValueKey('card-question'),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: CyberpunkTypography.bodySmall.copyWith(
                color: palette.textPrimary,
                fontSize: 13.5,
                height: 1.25,
              ),
            ),
            const SizedBox(height: 6),
            Row(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                // GUI-C4: the facts line hangs off a 2px left rule.
                Container(width: 2, height: 16, color: palette.border),
                const SizedBox(width: 6),
                Expanded(
                  child: Text(
                    'why: ${card.why}',
                    key: const ValueKey('card-why'),
                    maxLines: 2,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall.copyWith(
                      color: palette.textMuted,
                      fontSize: 11.5,
                      fontFamily: 'monospace',
                      height: 1.3,
                    ),
                  ),
                ),
              ],
            ),
            if (card.recommendationKey != null &&
                card.recommendationRationale != null) ...[
              const SizedBox(height: 6),
              _RecommendationRow(
                key: const ValueKey('card-recommendation'),
                optionKey: card.recommendationKey!,
                rationale: card.recommendationRationale!,
              ),
            ],
            const SizedBox(height: 8),
            for (final option in card.options)
              _OptionRow(
                option: option,
                recommended: option.key == card.recommendationKey,
                onPick: () => onResolve(option.key),
              ),
          ],
        ),
      ),
    );
  }
}

/// `[file change]` — the card's kind tag.
class _KindTag extends StatelessWidget {
  const _KindTag({required this.text});

  final String text;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      key: const ValueKey('card-kind-tag'),
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        color: palette.surfaceAlt,
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        text,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: palette.secondary,
          fontSize: 9.5,
          height: 1.3,
        ),
      ),
    );
  }
}

/// `A · three edits in one directory` — only rendered when the model carries
/// both a key and a rationale.
class _RecommendationRow extends StatelessWidget {
  const _RecommendationRow({
    super.key,
    required this.optionKey,
    required this.rationale,
  });

  final String optionKey;
  final String rationale;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Row(
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        _KeyChip(label: optionKey, color: palette.primary, emphasised: true),
        const SizedBox(width: 6),
        Expanded(
          child: Text(
            rationale,
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(
              color: palette.textPrimary,
              fontSize: 11,
            ),
          ),
        ),
      ],
    );
  }
}

/// `A | approve all | apply` — key chip, label, and the marker on the
/// recommended key.
class _OptionRow extends StatefulWidget {
  const _OptionRow({
    required this.option,
    required this.recommended,
    required this.onPick,
  });

  final ChangeOption option;
  final bool recommended;
  final VoidCallback onPick;

  @override
  State<_OptionRow> createState() => _OptionRowState();
}

class _OptionRowState extends State<_OptionRow> {
  bool _focused = false;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    // Leaf-07 disabled-option rule, applied at the card: an option with no
    // registered resolve rpc is inert and says so in a tooltip, instead of a
    // tap that silently does nothing.
    final live = widget.option.enabled;
    final row = Padding(
      padding: const EdgeInsets.only(bottom: 4),
      child: Semantics(
        button: true,
        enabled: live,
        label: widget.option.label,
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            key: ValueKey('card-option-${widget.option.key}'),
            onTap: live ? widget.onPick : null,
            onFocusChange: live
                ? (value) => setState(() => _focused = value)
                : null,
            focusColor: palette.primary.withValues(alpha: 0.12),
            hoverColor: palette.surfaceAlt.withValues(alpha: 0.6),
            borderRadius: BorderRadius.circular(4),
            child: Container(
              constraints: const BoxConstraints(minHeight: 30),
              padding: const EdgeInsets.symmetric(horizontal: 6, vertical: 4),
              decoration: BoxDecoration(
                color: live ? palette.surfaceAlt : palette.surface,
                border: Border.all(
                  // Focus ring: the row's own border lights up, which reads on
                  // keyboard navigation without a second widget layer.
                  color: _focused && live ? palette.primary : palette.border,
                ),
                borderRadius: BorderRadius.circular(4),
              ),
              child: Row(
                children: [
                  _KeyChip(
                    label: widget.option.key,
                    color: widget.recommended
                        ? palette.primary
                        : palette.textMuted,
                  ),
                  const SizedBox(width: 8),
                  Expanded(
                    child: Text(
                      widget.option.label,
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: live ? palette.textPrimary : palette.textMuted,
                        fontSize: 11.5,
                      ),
                    ),
                  ),
                  if (widget.recommended) ...[
                    const SizedBox(width: 6),
                    Text(
                      'apply',
                      key: const ValueKey('card-option-apply'),
                      style: CyberpunkTypography.bodySmall.copyWith(
                        color: palette.secondary,
                        fontSize: 9.5,
                      ),
                    ),
                  ],
                ],
              ),
            ),
          ),
        ),
      ),
    );
    if (live) return row;
    return Tooltip(
      key: ValueKey('card-option-disabled-${widget.option.key}'),
      message: 'this option has no registered rpc — the feed named none',
      child: row,
    );
  }
}

/// Square key chip carrying the option letter.
class _KeyChip extends StatelessWidget {
  const _KeyChip({
    required this.label,
    required this.color,
    this.emphasised = false,
  });

  final String label;
  final Color color;
  final bool emphasised;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Container(
      width: 16,
      height: 16,
      alignment: Alignment.center,
      decoration: BoxDecoration(
        color: emphasised
            ? palette.primary.withValues(alpha: 0.16)
            : palette.background,
        border: Border.all(color: color),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        label,
        style: CyberpunkTypography.bodySmall.copyWith(
          color: color,
          fontSize: 9.5,
          height: 1.1,
          fontFamily: 'monospace',
        ),
      ),
    );
  }
}

/// The card list the drawer's changes tab renders.
///
/// Owns the zero-count state so "never a card" is testable without a provider
/// graph (GUI-C5): no cards means the empty line, never a `0` card.
class ChangeCardsPane extends StatelessWidget {
  const ChangeCardsPane({
    super.key,
    required this.cards,
    required this.onResolve,
    this.onBulkResolve,
    this.emptyMessage = 'nothing pending. every change is reviewed.',
  });

  /// Cards to render, one per pending set.
  final List<ChangeCardModel> cards;

  /// Per-card pick. Reports the card and the option key.
  final ValueChanged<ChangeResolve> onResolve;

  /// Bulk picks (`A` approve all / `B` review one by one). Null hides the
  /// bulk row — a bare pane has no action to take.
  final ValueChanged<String>? onBulkResolve;

  /// Shown instead of cards when [cards] is empty.
  final String emptyMessage;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;

    if (cards.isEmpty) {
      return Container(
        key: const ValueKey('changes-empty'),
        padding: const EdgeInsets.symmetric(vertical: 10),
        child: Text(
          emptyMessage,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textMuted,
            fontSize: 11,
          ),
        ),
      );
    }

    return Column(
      key: const ValueKey('drawer-changes-column'),
      crossAxisAlignment: CrossAxisAlignment.stretch,
      children: [
        for (final card in cards)
          ChangeCard(
            card: card,
            onResolve: (optionKey) =>
                onResolve(ChangeResolve(card: card, optionKey: optionKey)),
          ),
        if (onBulkResolve != null) _BulkActions(onResolve: onBulkResolve!),
      ],
    );
  }
}

/// `approve all | review one by one` under the card list.
class _BulkActions extends StatelessWidget {
  const _BulkActions({required this.onResolve});

  final ValueChanged<String> onResolve;

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    return Row(
      children: [
        _BulkButton(
          key: const ValueKey('changes-bulk-approve'),
          label: 'approve all',
          color: palette.secondary,
          onTap: () => onResolve('A'),
        ),
        const SizedBox(width: 8),
        _BulkButton(
          key: const ValueKey('changes-bulk-review'),
          label: 'review one by one',
          color: palette.textMuted,
          onTap: () => onResolve('B'),
        ),
      ],
    );
  }
}

class _BulkButton extends StatelessWidget {
  const _BulkButton({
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
            constraints: const BoxConstraints(minHeight: 28),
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
