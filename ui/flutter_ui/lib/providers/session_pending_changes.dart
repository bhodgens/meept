import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../features/changes/changes_models.dart';
import '../features/overwatch/overwatch_provider.dart';
import 'providers.dart';

// The change-card symbols come through providers.dart (which re-exports this
// file) — a direct import here is redundant and the analyzer says so.

/// The pure projections live beside the model they build
/// (`features/home/widgets/change_card.dart`, where the gate imports it from);
/// re-exported here so provider-side consumers need one import.
export '../features/home/widgets/change_card.dart'
    show
        ChangeCardModel,
        ChangeOption,
        cardsForSession,
        changeCardSessionId,
        changeCardsFromAttention,
        deepestCommonDir,
        formatChangeAge,
        pathSetHash,
        projectPendingChanges;

/// Raw pending-change entries for a session — the registry read behind every
/// pending-changes COUNT surface (footer chip, status bar, session column's
/// review pill).
///
/// This is a count/registry read, not the decision surface: the drawer's
/// change CARDS read the attention feed's `changes` kind (issue #286), which
/// is the same staged rows after the daemon's session->project bridge.
///
/// Reuses the client method the changes panel fetches with
/// (`SdkApiClient.listPendingChanges`); no new RPC, no new endpoint. Empty
/// session id resolves to an empty set so a caller without a session never
/// issues a request.
///
/// Cancels the request in `ref.onDispose` (issue #285): this is an
/// `autoDispose` family, so the entry dies with the last widget watching it,
/// and a request still in flight would otherwise keep dio's timeout timer
/// armed after the widget tree is disposed. A cancelled fetch resolves the
/// documented empty set rather than an error, so consumers never see a new
/// failure mode.
final sessionPendingChangeEntriesProvider = FutureProvider.autoDispose
    .family<List<PendingChange>, String>((ref, sessionId) async {
      if (sessionId.isEmpty) return const <PendingChange>[];
      final client = ref.watch(sdkClientProvider);
      final cancel = CancelToken();
      ref.onDispose(cancel.cancel);
      try {
        final raw = await client.listPendingChanges(
          sessionId,
          cancelToken: cancel,
        );
        return [for (final entry in raw) PendingChange.fromJson(entry)];
      } catch (e) {
        if (e is DioException && CancelToken.isCancel(e)) {
          return const <PendingChange>[];
        }
        rethrow;
      }
    });

/// Pending-changes count for a session (status-bar span, TUI parity with
/// internal/tui/app.go renderStatusBar "N pending changes") and the footer
/// chip's feed.
///
/// Moved here from `widgets/status_bar.dart` so the count and the card
/// projection lived on one fetch; the card list has since moved to the
/// attention feed, so this count is now the registry's own number.
/// `status_bar.dart` re-exports the name.
final sessionPendingChangesProvider = FutureProvider.autoDispose
    .family<int, String>((ref, sessionId) async {
      final entries = await ref.watch(
        sessionPendingChangeEntriesProvider(sessionId).future,
      );
      return entries.length;
    });

/// The drawer's change cards: the attention feed is the ONLY data source
/// (issue #286).
///
/// `attention.list` returns a sixth kind, `changes`, one item per staged
/// file change, carrying the question, the why line, both options, their
/// option-level resolve envelopes and the age. [changeCardsFromAttention]
/// projects those items onto the frozen GUI-C4 card model, so the card list,
/// the count chip and the resolve buttons all read one feed — the pending
/// changes registry no longer feeds a card anywhere.
/// Scoped to the ACTIVE SESSION (owner decision, 2026-12-20): the drawer shows
/// this session's staged writes, not every session's. The feed stays unscoped so
/// the overwatch pane can show the whole queue; the narrowing happens here, at
/// the read, so there is still exactly one data source.
final changeCardsProvider = Provider<List<ChangeCardModel>>((ref) {
  final sessionId = ref.watch(activeSessionProvider)?.id;
  final cards = changeCardsFromAttention(
    ref.watch(overwatchProvider).attention,
  );
  return cardsForSession(cards, sessionId);
});
