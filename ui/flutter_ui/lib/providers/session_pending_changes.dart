import 'package:dio/dio.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../features/changes/changes_models.dart';
import '../features/home/widgets/change_card.dart';
import 'providers.dart';

/// The pure projection seam lives beside the model it builds
/// (`features/home/widgets/change_card.dart`, where the gate imports it from);
/// re-exported here so provider-side consumers need one import.
export '../features/home/widgets/change_card.dart'
    show
        ChangeCardModel,
        ChangeOption,
        deepestCommonDir,
        formatChangeAge,
        pathSetHash,
        projectPendingChanges;

/// Raw pending-change entries for a session — the data every pending-changes
/// surface derives from.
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
/// projection read one fetch; `status_bar.dart` re-exports the name until
/// leaf 01-04 drops that shim.
final sessionPendingChangesProvider = FutureProvider.autoDispose
    .family<int, String>((ref, sessionId) async {
      final entries = await ref.watch(
        sessionPendingChangeEntriesProvider(sessionId).future,
      );
      return entries.length;
    });

/// GUI-C5: the drawer's change cards, one per pending set.
///
/// Frontend-only projection: paths, oldest age and diff line counts all come
/// from [sessionPendingChangeEntriesProvider], so a later backend `changes`
/// source replaces this body and leaves [ChangeCard] untouched. Zero pending
/// entries yield an empty list (never a card).
final changeCardsProvider = Provider.autoDispose
    .family<List<ChangeCardModel>, String>((ref, sessionId) {
      final entries = ref
          .watch(sessionPendingChangeEntriesProvider(sessionId))
          .valueOrNull;
      if (entries == null || entries.isEmpty) {
        return const <ChangeCardModel>[];
      }
      return projectPendingChanges(
        sessionId: sessionId,
        paths: [for (final entry in entries) entry.filePath],
        ageSecs: _oldestAgeSecs(entries),
        addedLines: _diffLineCount(entries, added: true),
        removedLines: _diffLineCount(entries, added: false),
      );
    });

/// Age of the oldest entry that carries a usable stamp; null when none does,
/// so the projection omits the segment instead of printing `oldest 0s`.
int? _oldestAgeSecs(List<PendingChange> entries) {
  final now = DateTime.now();
  int? oldest;
  for (final entry in entries) {
    final createdAt = entry.createdAt;
    if (createdAt == null) continue;
    final secs = now.difference(createdAt).inSeconds;
    if (secs < 0) continue;
    if (oldest == null || secs > oldest) oldest = secs;
  }
  return oldest;
}

/// Added/removed line counts read straight from the pending diffs — the only
/// count evidence the wire carries. `+++`/`---` headers are not content lines.
int _diffLineCount(List<PendingChange> entries, {required bool added}) {
  final marker = added ? '+' : '-';
  var total = 0;
  for (final entry in entries) {
    for (final line in entry.diff.split('\n')) {
      if (!line.startsWith(marker)) continue;
      if (line.startsWith('$marker$marker$marker')) continue;
      total++;
    }
  }
  return total;
}
