// Collections lane for the session column (plan 20261228-collections, leaf
// 02-flutter-sessions-collections; master C5).
//
// Renders the collections list (name, member count, derived hot state).
// Picking a row filters the session feed to its members; picking the active
// collection again clears the filter.
// No per-collection retention controls (C5).
// Owner correction 2026-12-29: the lane's own `+` was removed — the column
// header `+` (key `session-new`) is lane-aware and opens the new-collection
// dialog while the collections lane is active. [searchQuery] filters the
// rendered collection rows client-side by case-insensitive substring over
// name + description (the semantic endpoint has no collections scope).
import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/platform/platform_target.dart' show isIosPlatform;
import '../../../models/collection.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import '../../ios/ios_shell_state.dart' show kIosTouchTarget;

class CollectionsLane extends ConsumerWidget {
  const CollectionsLane({super.key, this.searchQuery = ''});

  /// Client-side substring filter from the inline header search box.
  final String searchQuery;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);
    final state = ref.watch(sessionProvider);
    final allCollections = state.collections;
    final query = searchQuery.trim().toLowerCase();
    final collections = query.isEmpty
        ? allCollections
        : allCollections
              .where(
                (c) =>
                    c.name.toLowerCase().contains(query) ||
                    c.description.toLowerCase().contains(query),
              )
              .toList(growable: false);
    final activeId = state.activeCollectionId;
    final policyAsync = ref.watch(sessionAgingPolicyProvider);
    final policy = policyAsync.valueOrNull ?? const SessionAgingPolicy();
    final policyDefaultsAssumed = policyAsync.hasError;

    final memberActivity = <String, DateTime>{
      for (final s in state.sessions) s.id: s.lastActivity ?? s.createdAt,
    };

    return Container(
      key: const ValueKey('collections-lane'),
      decoration: BoxDecoration(
        border: Border(bottom: BorderSide(color: palette.border, width: 1)),
      ),
      padding: const EdgeInsets.fromLTRB(10, 6, 8, 6),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.stretch,
        mainAxisSize: MainAxisSize.min,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'collections',
                  style: TextStyle(
                    fontSize: 11,
                    letterSpacing: 0.6,
                    color: palette.textMuted,
                  ),
                ),
              ),
            ],
          ),
          const SizedBox(height: 4),
          if (policyDefaultsAssumed)
            Padding(
              padding: const EdgeInsets.only(bottom: 4),
              child: Text(
                'aging policy unavailable - defaults shown',
                key: const ValueKey('collections-policy-defaults-note'),
                style: TextStyle(fontSize: 10.5, color: palette.textMuted),
              ),
            ),
          if (collections.isEmpty)
            Padding(
              padding: const EdgeInsets.symmetric(vertical: 8),
              child: Text(
                allCollections.isEmpty
                    ? 'no collections yet'
                    : 'no matching collections',
                style: TextStyle(fontSize: 11, color: palette.textMuted),
              ),
            )
          else
            ConstrainedBox(
              constraints: const BoxConstraints(maxHeight: 240),
              child: ListView(
                primary: false,
                shrinkWrap: true,
                padding: EdgeInsets.zero,
                children: [
                  for (final collection in collections)
                    _CollectionRow(
                      palette: palette,
                      collection: collection,
                      active: collection.id == activeId,
                      // B-11 (2026-12-31): the lane can only show members that
                      // are on the fetched (hot, capped) session page; disclose
                      // a partial membership count instead of claiming all of
                      // them are shown.
                      shownSessions: collection.memberIds
                          .where(memberActivity.containsKey)
                          .length,
                      derivedState: collectionDerivedState(
                        collection: collection,
                        policy: policy,
                        memberActivity: memberActivity,
                      ),
                      onTap: () => ref
                          .read(sessionProvider.notifier)
                          .toggleActiveCollection(collection.id),
                    ),
                ],
              ),
            ),
        ],
      ),
    );
  }
}

/// The count label for a collection row: members + automations, disclosing a
/// partial member count (only the fetched session page is visible) as
/// `showing N of M sessions`.
///
/// R1-11 (bughunt 2026-12-31 iter-2): the disclosure applies to the singular
/// case too — a 1-member collection whose member is not on the hot session
/// page reads `showing 0 of 1 session`, never a bare `1 session`.
String collectionCountLabel(Collection collection, int shownSessions) {
  final sessions = collection.memberIds.length;
  final unit = sessions == 1 ? 'session' : 'sessions';
  final sessionLabel = shownSessions < sessions
      ? 'showing $shownSessions of $sessions $unit'
      : (sessions == 1 ? '1 session' : '$sessions sessions');
  final automations = collection.automationIds.length;
  if (automations == 0) return sessionLabel;
  final automationLabel = automations == 1
      ? '1 automation'
      : '$automations automations';
  return '$sessionLabel · $automationLabel';
}

class _CollectionRow extends StatelessWidget {
  const _CollectionRow({
    required this.palette,
    required this.collection,
    required this.active,
    required this.derivedState,
    required this.onTap,
    this.shownSessions = 0,
  });

  final AppPalette palette;
  final Collection collection;
  final bool active;
  final String derivedState;
  final VoidCallback onTap;
  final int shownSessions;

  String _countLabel(Collection collection) =>
      collectionCountLabel(collection, shownSessions);

  @override
  Widget build(BuildContext context) {
    return InkWell(
      key: ValueKey('collection-row-${collection.id}'),
      onTap: onTap,
      // iOS touch parity (C7): the row grows to a 44pt tall hit target; the
      // desktop row keeps its content-sized height.
      child: ConstrainedBox(
        constraints: BoxConstraints(
          minHeight: isIosPlatform ? kIosTouchTarget : 0,
        ),
        child: Container(
          padding: const EdgeInsets.fromLTRB(6, 5, 4, 5),
          decoration: BoxDecoration(
            color: active ? palette.surfaceAlt : null,
            border: Border(
              left: BorderSide(
                color: active ? palette.primary : Colors.transparent,
                width: 2,
              ),
            ),
          ),
          child: Column(
            mainAxisAlignment: MainAxisAlignment.center,
            crossAxisAlignment: CrossAxisAlignment.start,
            mainAxisSize: MainAxisSize.min,
            children: [
              Text(
                collection.name.toLowerCase(),
                maxLines: 1,
                overflow: TextOverflow.ellipsis,
                style: TextStyle(
                  fontSize: 11.5,
                  fontWeight: active ? FontWeight.w600 : FontWeight.w400,
                  color: active ? palette.primary : palette.textPrimary,
                ),
              ),
              const SizedBox(height: 2),
              Wrap(
                spacing: 6,
                runSpacing: 2,
                crossAxisAlignment: WrapCrossAlignment.center,
                children: [
                  Text(
                    derivedState,
                    style: TextStyle(fontSize: 11, color: palette.textMuted),
                  ),
                  Text(
                    _countLabel(collection),
                    style: TextStyle(fontSize: 11, color: palette.textMuted),
                  ),
                ],
              ),
            ],
          ),
        ),
      ),
    );
  }
}
