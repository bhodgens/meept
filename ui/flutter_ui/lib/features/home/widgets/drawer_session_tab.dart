import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart' show Session;
import '../../../providers/providers.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// Wave B (2026-12-26): cached daemon default model for the drawer's session
/// tab. NOT fetched at mount — the provider starts empty and the tab arms the
/// same one-shot 1s activation timer the changes tab uses (POL-05: a
/// mount-time HTTP call leaves a Dio timeout timer pending at teardown). A
/// later tab open renders the cached value instantly; a failed fetch leaves
/// the row at `-` and is retried on the next tab open.
final drawerDefaultModelProvider = StateProvider<String>((ref) => '');

/// Wave B (2026-12-26, session-consolidation ruling): the drawer's session
/// tab — the persistent, always-available overview of the ACTIVE session.
///
/// Deliberately NOT a duplicate of the per-session 'i' dialog (mockup 101
/// idiom, owned by the parallel wave): the dialog is the quick drill-down,
/// this tab is ambient context. It renders read-only metadata and ends with a
/// pointer note to the richer surfaces (the column row and the dialog); no
/// writes, no second project browser.
class DrawerSessionTabBody extends ConsumerStatefulWidget {
  const DrawerSessionTabBody({super.key});

  @override
  ConsumerState<DrawerSessionTabBody> createState() =>
      _DrawerSessionTabBodyState();
}

class _DrawerSessionTabBodyState extends ConsumerState<DrawerSessionTabBody> {
  /// One-shot 1s activation timer for the lazily-fetched default model
  /// (POL-05, same documented shape as [_ChangesBody]'s feed-read timer:
  /// armed on mount, cancelled in dispose, never fired at mount time).
  Timer? _modelFetchTimer;

  @override
  void initState() {
    super.initState();
    _modelFetchTimer = Timer(const Duration(seconds: 1), () {
      _modelFetchTimer = null;
      if (!mounted) return;
      if (ref.read(drawerDefaultModelProvider).isNotEmpty) return;
      unawaited(_loadDefaultModel());
    });
  }

  @override
  void dispose() {
    _modelFetchTimer?.cancel();
    _modelFetchTimer = null;
    super.dispose();
  }

  /// Best-effort: the daemon's default model is the only model metadata the
  /// wire carries for a session (Session has no per-session model field), so
  /// the tab shows that or `-`. Failures stay silent — the tab is ambient
  /// context, not a surface that reports errors for a cosmetic row.
  Future<void> _loadDefaultModel() async {
    final client = ref.read(sdkClientProvider);
    try {
      final raw = await client.getDefaultModel();
      final name = raw['model'] as String? ?? '';
      if (!mounted || name.isEmpty) return;
      ref.read(drawerDefaultModelProvider.notifier).state = name;
    } catch (_) {
      // Cached-empty stays `-`; the next tab open retries.
    }
  }

  @override
  Widget build(BuildContext context) {
    final palette = CyberpunkColors.active;
    final session = ref.watch(activeSessionProvider);
    if (session == null) {
      return Text('no active session', style: _note(palette.textMuted));
    }

    final model = ref.watch(drawerDefaultModelProvider);
    final project = _projectLabel(session);

    return Column(
      key: const ValueKey('drawer-session-overview'),
      crossAxisAlignment: CrossAxisAlignment.start,
      children: [
        Text(
          _titleOf(session),
          maxLines: 2,
          overflow: TextOverflow.ellipsis,
          style: CyberpunkTypography.bodySmall.copyWith(
            color: palette.textPrimary,
            fontSize: 12.5,
            fontWeight: FontWeight.w600,
          ),
        ),
        const SizedBox(height: 8),
        _KeyValueGrid(
          rows: [
            ('id', session.id),
            ('created', _dateOf(session.createdAt)),
            (
              'last activity',
              session.lastActivity == null
                  ? '-'
                  : _dateOf(session.lastActivity!),
            ),
            ('origin', session.origin.isEmpty ? '-' : session.origin),
            ('model', model.isEmpty ? '-' : model),
            (
              'messages',
              session.messageCount == null ? '-' : '${session.messageCount}',
            ),
            ('project', project),
          ],
        ),
        const SizedBox(height: 14),
        // Pointer note, not a duplicate surface: the 'i' dialog (mockup 101
        // idiom) is the quick drill-down; the column row is the selection
        // surface. This tab only mirrors the metadata.
        Text(
          'full detail: pick the row in the sessions column · the row\'s '
          "'i' opens session details",
          style: _note(palette.textMuted),
        ),
      ],
    );
  }

  static String _titleOf(Session session) =>
      session.title.isEmpty ? 'unnamed' : session.title.toLowerCase();

  static String _projectLabel(Session session) {
    final id = session.projectId;
    if (id != null && id.isNotEmpty) return id;
    final path = session.projectPath;
    if (path != null && path.isNotEmpty) return path;
    return '-';
  }

  static String _dateOf(DateTime when) {
    final local = when.toLocal();
    return '${local.year}-${local.month.toString().padLeft(2, '0')}-'
        '${local.day.toString().padLeft(2, '0')}';
  }

  static TextStyle _note(Color color) =>
      CyberpunkTypography.bodySmall.copyWith(color: color, fontSize: 11);
}

/// label / value grid: a 52px label column, value ellipsised over two lines.
/// Local copy of the drawer's private grid so the tab bodies stay
/// self-contained files (the drawer keeps its own for the plans tab).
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
