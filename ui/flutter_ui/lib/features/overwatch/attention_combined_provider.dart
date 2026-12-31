/// Combined attention queue — ONE ordered list over three client-side
/// sources: the daemon's OW-C2 attention feed, pending memory claims, and
/// pending reflection proposals.
///
/// WHY (single queue): all three are the same kind of object — a question
/// the operator must answer, each with a real write verb. The feed already
/// owns gate/task approvals, budget, reopen, blocked, changes and
/// budget-cap asks (`overwatch_models.dart`); memory claims and reflection
/// proposals were reachable only from `/tools/memory-review` and the
/// reflection panel, so an operator had to remember to go look. This module
/// folds them into the overwatch attention pane CLIENT-SIDE — the daemon's
/// attention feed schema is untouched (no new item kind is asked of the
/// server).
///
/// ORIGIN IS CARRIED, NOT GUESSED: every [AttentionRow] keeps the surface it
/// came from ([AttentionOrigin]) plus its native id, so resolve routes to
/// the seam that surface really owns:
///   * attention — `OverwatchNotifier.resolveAttention` (frozen leaf-06
///     contract, unchanged);
///   * memory    — `SdkApiClient.promoteClaim` / `rejectClaim`, the exact
///     verbs the retired memory-review panel used (the attention queue is
///     that surface's successor);
///   * reflection— `SdkApiClient.applyReflectionProposal` /
///     `skipReflectionProposal`, the exact verbs `reflection_panel.dart`
///     uses.
/// No origin invents an RPC: each renders only the verbs its feature already
/// calls. (`attention` feed items keep the per-option rule in
/// [resolveForOption] — a paired option with no backend rpc stays disabled.)
///
/// ORDER: one list, newest first, by the timestamp each source carries
/// (`age_secs` for feed items — the feed's own clock — `created_at` for
/// claims and proposals). A row with NO timestamp sorts last, and the card
/// says `no timestamp` where the age would print. Read-only rows (a feed item
/// whose options all lack a live verb, e.g. `blocked`) sink below actionable
/// rows — the leaf-06 rule that a card nobody can press never sits at the top
/// of a decision queue.
///
/// Fetching: the two side sources are NOT pulled from a widget build. A dio
/// request started inside a widget-test fake-async zone never settles and
/// leaves pending timers, so [AttentionSourcesNotifier.load] is kicked from
/// the pane's poll listener (one load per fully-successful board poll, the
/// same cadence the feed rides) and after every side resolve. Two extra
/// requests per 15s poll cycle — 16/min against the daemon's 120/min cap, on
/// top of the poll's existing 2.
library;

import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart' show sdkClientProvider;
import '../../services/sdk_client.dart';
import '../memory/memory_claim.dart';
import '../reflection/reflection_models.dart';
import 'overwatch_models.dart';
import 'overwatch_provider.dart';

/// Which surface a merged row came from. Resolve routes on this — it is the
/// only thing that decides which verb set a card offers.
enum AttentionOrigin {
  attention,
  memory,
  reflection;

  /// Lowercase label printed in the origin chip.
  String get label => name;
}

/// The two halves of a verdict a merged row can offer.
enum AttentionVerdict { accept, reject }

/// One resolve button on a merged row: what it means plus the label the
/// source feature already uses for that verb (`promote`/`reject`,
/// `apply`/`skip`).
class AttentionVerb {
  final AttentionVerdict kind;
  final String label;

  const AttentionVerb(this.kind, this.label);
}

/// One row of the combined queue.
///
/// `id` is the pane's identity key: the raw feed id for [AttentionOrigin
/// .attention] items (unchanged, so existing card/option keys keep working)
/// and a `<origin>:<native id>` namespace for the two side sources, so the
/// journaled set and the per-card spinner can key all three origins with one
/// map.
class AttentionRow {
  final AttentionOrigin origin;

  /// Pane-wide unique id (see the class doc).
  final String id;

  /// The id the source's own verb takes.
  final String sourceId;

  /// When the ask was created, or null when the source carries no timestamp
  /// (such rows sort last and render `no timestamp`).
  final DateTime? at;

  /// Age in seconds at merge time: the feed's own `age_secs` for feed items,
  /// `now - at` for claims/proposals, null when [at] is null.
  final int? ageSecs;

  /// Chip text: the feed kind, `memory claim`, `reflection <type>`.
  final String kindLabel;

  /// The question line (feed) / claim content / proposal target.
  final String title;

  /// The why line (feed `why`) / claim context / proposal justification.
  final String why;

  /// The ref line (`ref <goal · task · step>` style).
  final String ref;

  /// Verbs this row offers. Empty for feed rows — their options carry their
  /// own resolve envelopes (see [resolveForOption]).
  final List<AttentionVerb> verbs;

  /// True when nothing on the row can be pressed (feed item with no live
  /// option). Read-only rows sink below actionable ones.
  final bool readOnly;

  /// The feed item, when [origin] is [AttentionOrigin.attention] — the card
  /// renders its options/recommendation/evidence from it.
  final AttentionItem? feed;

  /// The proposal, when [origin] is [AttentionOrigin.reflection] (the card
  /// notes propose-only targets).
  final ReflectionProposal? proposal;

  const AttentionRow({
    required this.origin,
    required this.id,
    required this.sourceId,
    required this.at,
    required this.ageSecs,
    required this.kindLabel,
    required this.title,
    required this.why,
    required this.ref,
    this.verbs = const [],
    this.readOnly = false,
    this.feed,
    this.proposal,
  });
}

/// The rendered queue plus the state of the two side sources.
class CombinedAttention {
  final List<AttentionRow> rows;

  /// True while a side source's first load is in flight (drives the muted
  /// `loading` note, never a spinner over the feed).
  final bool memoryLoading;
  final bool reflectionLoading;

  /// Last load failure per origin, surfaced in the header area so a source
  /// that cannot be read is named instead of silently reading as empty.
  final String? memoryError;
  final String? reflectionError;

  const CombinedAttention({
    this.rows = const [],
    this.memoryLoading = false,
    this.reflectionLoading = false,
    this.memoryError,
    this.reflectionError,
  });

  int get total => rows.length;

  int countOf(AttentionOrigin origin) =>
      rows.where((r) => r.origin == origin).length;
}

// ===== merge =====

/// Merge the three sources into one ordered list.
///
/// Pure (no clock, no I/O): [now] is passed so the merge/order unit test is
/// deterministic. Feed rows take their age from `age_secs` (the feed's own
/// recomputed clock) and fall back to `created_at` when it is 0/absent —
/// never the other way round, so a poll showing `8m 0s` keeps printing
/// `8m 0s` here too.
List<AttentionRow> mergeAttentionRows({
  required List<AttentionItem> feed,
  required List<MemoryClaim> claims,
  required List<ReflectionProposal> proposals,
  required DateTime now,
}) {
  final rows = <AttentionRow>[
    for (final item in feed) _feedRow(item, now),
    for (final claim in claims) _claimRow(claim, now),
    for (final proposal in proposals)
      if (proposal.isPending) _proposalRow(proposal, now),
  ];
  rows.sort(_compareRows);
  return List<AttentionRow>.unmodifiable(rows);
}

int _compareRows(AttentionRow a, AttentionRow b) {
  // 1. actionable before read-only (leaf-06 "a card nobody can press never
  //    sits at the top").
  if (a.readOnly != b.readOnly) return a.readOnly ? 1 : -1;
  // 2. rows with no timestamp sort last, and the render says so.
  if ((a.at == null) != (b.at == null)) return a.at == null ? 1 : -1;
  if (a.at != null && b.at != null) {
    final byTime = b.at!.compareTo(a.at!); // newest first
    if (byTime != 0) return byTime;
  }
  // 3. stable, explainable tie-break: origin order, then id.
  final byOrigin = a.origin.index.compareTo(b.origin.index);
  if (byOrigin != 0) return byOrigin;
  return a.id.compareTo(b.id);
}

AttentionRow _feedRow(AttentionItem item, DateTime now) {
  final DateTime? at = item.ageSecs > 0
      ? now.subtract(Duration(seconds: item.ageSecs))
      : _parseStamp(item.createdAt);
  // One live-verb rule for feed items: the same [resolveForOption] the card
  // buttons use, so "read-only" can never disagree with the buttons.
  final live = item.options.any((o) => resolveForOption(item, o) != null);
  final parts = <String>[
    if (item.goalId.isNotEmpty) item.goalId,
    if (item.taskId.isNotEmpty) item.taskId,
    if (item.stepId.isNotEmpty) item.stepId,
  ];
  return AttentionRow(
    origin: AttentionOrigin.attention,
    id: item.id,
    sourceId: item.id,
    at: at,
    ageSecs: item.ageSecs > 0
        ? item.ageSecs
        : (at == null ? null : now.difference(at).inSeconds),
    kindLabel: item.kind.replaceAll('_', ' ').toLowerCase(),
    title: item.question,
    why: item.why,
    ref: 'ref ${parts.isEmpty ? item.projectId : parts.join(' · ')}',
    readOnly: !live,
    feed: item,
  );
}

AttentionRow _claimRow(MemoryClaim claim, DateTime now) {
  return AttentionRow(
    origin: AttentionOrigin.memory,
    id: 'memory:${claim.id}',
    sourceId: claim.id,
    at: claim.createdAt,
    ageSecs: claim.createdAt == null
        ? null
        : now.difference(claim.createdAt!).inSeconds,
    kindLabel: 'memory claim',
    title: claim.content,
    why: claim.detail,
    ref: 'ref claim ${claim.id}',
    verbs: const [
      AttentionVerb(AttentionVerdict.accept, 'promote'),
      AttentionVerb(AttentionVerdict.reject, 'reject'),
    ],
  );
}

AttentionRow _proposalRow(ReflectionProposal proposal, DateTime now) {
  final type = proposal.type.replaceAll('_', ' ');
  return AttentionRow(
    origin: AttentionOrigin.reflection,
    id: 'reflection:${proposal.id}',
    sourceId: proposal.id,
    at: proposal.createdAt,
    ageSecs: proposal.createdAt == null
        ? null
        : now.difference(proposal.createdAt!).inSeconds,
    kindLabel: type.isEmpty ? 'reflection' : 'reflection $type',
    title: proposal.target,
    why: proposal.justification.isEmpty
        ? 'proposal awaiting apply or skip'
        : proposal.justification,
    ref: 'ref proposal ${proposal.id}',
    verbs: const [
      AttentionVerb(AttentionVerdict.accept, 'apply'),
      AttentionVerb(AttentionVerdict.reject, 'skip'),
    ],
    proposal: proposal,
  );
}

DateTime? _parseStamp(String raw) =>
    raw.isEmpty ? null : DateTime.tryParse(raw)?.toLocal();

// ===== the two side sources =====

/// Snapshot of the two non-feed sources.
class AttentionSources {
  final List<MemoryClaim> claims;
  final List<ReflectionProposal> proposals;
  final bool memoryLoading;
  final bool reflectionLoading;
  final String? memoryError;
  final String? reflectionError;

  const AttentionSources({
    this.claims = const [],
    this.proposals = const [],
    this.memoryLoading = false,
    this.reflectionLoading = false,
    this.memoryError,
    this.reflectionError,
  });
}

/// Loads pending memory claims and reflection proposals on demand.
///
/// Deliberately NOT a FutureProvider: watching one from a widget build starts
/// its request inside the build, and a dio request begun in a widget-test
/// fake-async zone never settles (pending-timer teardown failure). The pane
/// kicks [load] from its poll listener and after each side resolve instead,
/// which is also the freshness contract: the side sources ride the board's
/// 15s cadence.
///
/// Every leg is best-effort and independent: a failing memory leg keeps the
/// previous claims and records [AttentionSources.memoryError] rather than
/// blanking the queue or throwing into the widget tree.
class AttentionSourcesNotifier extends StateNotifier<AttentionSources> {
  AttentionSourcesNotifier(this._client) : super(const AttentionSources());

  final SdkApiClient _client;

  Future<void>? _inFlight;

  /// Page size for the review queue; the daemon accepts up to 200 and the
  /// attention queue only needs a scannable head (the review panel is the
  /// place to work through a long backlog).
  static const int claimLimit = 50;

  /// Reload both side sources. Concurrent calls join the in-flight load
  /// (so the poll kick and an explicit test/refresh await the same future).
  Future<void> load() {
    final running = _inFlight;
    if (running != null) return running;
    final future = _load();
    _inFlight = future;
    return future.whenComplete(() => _inFlight = null);
  }

  Future<void> _load() async {
    // Snapshot the previous loads BEFORE the first await: `state` throws
    // once the notifier is disposed, and a poll landing after the tab closed
    // would otherwise raise out of a dead notifier.
    var claims = state.claims;
    var proposals = state.proposals;
    state = AttentionSources(
      claims: claims,
      proposals: proposals,
      memoryLoading: true,
      reflectionLoading: true,
      memoryError: state.memoryError,
      reflectionError: state.reflectionError,
    );

    String? memoryError;
    try {
      final result = await _client.listMemoryReviewQueue(limit: claimLimit);
      final raw = result['auto_claims'];
      if (raw is List) {
        claims = raw
            .whereType<Map>()
            .map((m) => MemoryClaim.fromJson(Map<String, dynamic>.from(m)))
            .where((c) => c.id.isNotEmpty)
            .toList(growable: false);
      } else {
        claims = const [];
      }
    } catch (e) {
      memoryError = _short(e);
    }

    if (!mounted) return;
    String? reflectionError;
    try {
      final raw = await _client.getReflectionProposalsRaw();
      proposals = raw
          .map(ReflectionProposal.fromJson)
          .where((p) => p.id.isNotEmpty)
          .toList(growable: false);
    } catch (e) {
      reflectionError = _short(e);
    }

    if (!mounted) return;
    state = AttentionSources(
      claims: claims,
      proposals: proposals,
      memoryLoading: false,
      reflectionLoading: false,
      memoryError: memoryError,
      reflectionError: reflectionError,
    );
  }

  static String _short(Object e) {
    final text = e.toString();
    return text.length > 120 ? '${text.substring(0, 120)}…' : text;
  }
}

/// The two side sources (claims + proposals). See
/// [AttentionSourcesNotifier] for why loading is on demand.
final attentionSourcesProvider =
    StateNotifierProvider<AttentionSourcesNotifier, AttentionSources>((ref) {
      return AttentionSourcesNotifier(ref.watch(sdkClientProvider));
    });

/// THE combined queue: feed + claims + proposals, merged and ordered.
///
/// This is the single watch site the attention pane holds (drift rule,
/// inherited from leaf 06: one watch, one count path).
final combinedAttentionProvider = Provider<CombinedAttention>((ref) {
  final feed = ref.watch(attentionProvider);
  final sources = ref.watch(attentionSourcesProvider);
  return CombinedAttention(
    rows: mergeAttentionRows(
      feed: feed,
      claims: sources.claims,
      proposals: sources.proposals,
      now: DateTime.now(),
    ),
    memoryLoading: sources.memoryLoading,
    reflectionLoading: sources.reflectionLoading,
    memoryError: sources.memoryError,
    reflectionError: sources.reflectionError,
  );
});
