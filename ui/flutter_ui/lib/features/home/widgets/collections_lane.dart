// Collections lane for the session column (plan 20261228-collections, leaf
// 02-flutter-sessions-collections; master C5).
//
// Renders the collections list (name, member count, derived hot state), the
// read-only aging policy row (chips + settings link routing to /settings).
// Picking a row filters the session feed to its members; picking the active
// collection again clears the filter.
// No per-collection retention controls (C5): only the read-only policy row.
// Owner correction 2026-12-29: the lane's own `+` was removed — the column
// header `+` (key `session-new`) is lane-aware and opens the new-collection
// dialog while the collections lane is active. [searchQuery] filters the
// rendered collection rows client-side by case-insensitive substring over
// name + description (the semantic endpoint has no collections scope).
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../core/router.dart';
import '../../../models/collection.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';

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
    final policy =
        ref.watch(sessionAgingPolicyProvider).valueOrNull ??
        const SessionAgingPolicy();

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
          _policyRow(context, palette, policy),
          const SizedBox(height: 6),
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

  /// Read-only aging policy row (C5): effective values as chips plus the
  /// settings link. No toggles — the settings page owns editing.
  Widget _policyRow(
    BuildContext context,
    AppPalette palette,
    SessionAgingPolicy policy,
  ) {
    return Container(
      key: const ValueKey('collection-policy-row'),
      child: Wrap(
        spacing: 6,
        runSpacing: 4,
        crossAxisAlignment: WrapCrossAlignment.center,
        children: [
          _PolicyChip(
            palette: palette,
            label: 'keep hot ${policy.keepHotDays}d',
          ),
          _PolicyChip(
            palette: palette,
            label: policy.neverArchiveHot ? 'never archive' : 'age out cold',
          ),
          _PolicyChip(
            palette: palette,
            label: policy.rollTogether ? 'rolls together' : 'stay separate',
          ),
          Semantics(
            button: true,
            label: 'session aging settings',
            child: GestureDetector(
              key: const ValueKey('collection-policy-settings'),
              behavior: HitTestBehavior.opaque,
              onTap: () => context.goSettings(),
              child: Padding(
                padding: const EdgeInsets.symmetric(vertical: 2),
                child: Text(
                  'settings',
                  style: TextStyle(fontSize: 11, color: palette.primary),
                ),
              ),
            ),
          ),
        ],
      ),
    );
  }
}

class _PolicyChip extends StatelessWidget {
  const _PolicyChip({required this.palette, required this.label});

  final AppPalette palette;
  final String label;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.symmetric(horizontal: 5, vertical: 1),
      decoration: BoxDecoration(
        border: Border.all(color: palette.border),
        borderRadius: BorderRadius.circular(3),
      ),
      child: Text(
        label,
        style: TextStyle(fontSize: 11, color: palette.textMuted),
      ),
    );
  }
}

class _CollectionRow extends StatelessWidget {
  const _CollectionRow({
    required this.palette,
    required this.collection,
    required this.active,
    required this.derivedState,
    required this.onTap,
  });

  final AppPalette palette;
  final Collection collection;
  final bool active;
  final String derivedState;
  final VoidCallback onTap;

  String _countLabel(Collection collection) {
    final sessions = collection.memberIds.length;
    final sessionLabel = sessions == 1 ? '1 session' : '$sessions sessions';
    final automations = collection.automationIds.length;
    if (automations == 0) return sessionLabel;
    final automationLabel = automations == 1
        ? '1 automation'
        : '$automations automations';
    return '$sessionLabel · $automationLabel';
  }

  @override
  Widget build(BuildContext context) {
    return InkWell(
      key: ValueKey('collection-row-${collection.id}'),
      onTap: onTap,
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
    );
  }
}
