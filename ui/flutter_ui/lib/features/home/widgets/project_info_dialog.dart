// Project info dialog for the session column's group headers (owner spec,
// 2026-12-26): the `i` button on a header opens this dialog with the
// project's path (mono), id, session count and most-recent activity.
//
// GAP (recorded, not faked): the daemon exposes NO project update/rebind
// endpoint — the HTTP surface is list/get/register/delete/sync/status/
// branches/checkout/rename/missions/detect (internal/comm/http/server.go
// routes) and the RPC surface is project.list/get/register/unregister/set/
// rename/readdir — none of them repoints a project's directory. `project.set`
// BINDS a project to a session; it does not move the project. So the
// `change directory` action renders READ-ONLY with an explanatory note
// instead of opening the directory browser.
//
// Theme: AppPalette roles only; every string lowercase.
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import 'session_column.dart' show relativeSessionTime;

/// Open the project info dialog for [groupName] with its [project] (nullable:
/// synthetic path-only groups and the no-project bucket have no Project row)
/// and the [sessions] inside the group.
Future<void> showProjectInfoDialog(
  BuildContext context, {
  required String groupName,
  required String projectKey,
  Project? project,
  required List<Session> sessions,
}) {
  return showDialog<void>(
    context: context,
    builder: (_) => _ProjectInfoDialog(
      groupName: groupName,
      projectKey: projectKey,
      project: project,
      sessions: sessions,
    ),
  );
}

class _ProjectInfoDialog extends ConsumerWidget {
  const _ProjectInfoDialog({
    required this.groupName,
    required this.projectKey,
    required this.project,
    required this.sessions,
  });

  final String groupName;
  final String projectKey;
  final Project? project;
  final List<Session> sessions;

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = ref.watch(paletteProvider);

    String? path;
    String? id;
    if (project != null) {
      path = project!.localPath;
      id = project!.id;
    } else if (projectKey.startsWith('path:')) {
      path = projectKey.substring(5);
    }

    DateTime? mostRecent;
    for (final s in sessions) {
      final t = s.lastActivity ?? s.createdAt;
      if (mostRecent == null || t.isAfter(mostRecent)) mostRecent = t;
    }

    return Dialog(
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: palette.border),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 420),
        child: Padding(
          padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
          child: Column(
            mainAxisSize: MainAxisSize.min,
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              Row(
                children: [
                  Expanded(
                    child: Text(
                      'project: $groupName',
                      key: const ValueKey('project-info-title'),
                      maxLines: 1,
                      overflow: TextOverflow.ellipsis,
                      style: TextStyle(
                        fontSize: 13,
                        fontWeight: FontWeight.w700,
                        color: palette.textPrimary,
                      ),
                    ),
                  ),
                  Semantics(
                    button: true,
                    label: 'close project info',
                    child: InkWell(
                      key: const ValueKey('project-info-close'),
                      onTap: () => Navigator.of(context).pop(),
                      child: Padding(
                        padding: const EdgeInsets.all(4),
                        child: Icon(
                          Icons.close,
                          size: 16,
                          color: palette.textMuted,
                        ),
                      ),
                    ),
                  ),
                ],
              ),
              const SizedBox(height: 12),
              _kv(
                palette,
                'path',
                path ?? 'unknown',
                mono: true,
                keyName: 'project-info-path',
              ),
              _kv(
                palette,
                'id',
                id ?? projectKey,
                mono: true,
                keyName: 'project-info-id',
              ),
              _kv(
                palette,
                'sessions',
                '${sessions.length}',
                keyName: 'project-info-count',
              ),
              _kv(
                palette,
                'last activity',
                mostRecent == null
                    ? 'never'
                    : '${relativeSessionTime(mostRecent)} ago',
                keyName: 'project-info-activity',
              ),
              const SizedBox(height: 12),
              Container(
                padding: const EdgeInsets.all(10),
                decoration: BoxDecoration(
                  border: Border.all(color: palette.border),
                  borderRadius: BorderRadius.circular(6),
                ),
                child: Text(
                  // The gap, stated plainly: no daemon endpoint repoints a
                  // project's directory, so this dialog is read-only. Listed
                  // in the leaf report as a daemon-API gap, not faked with
                  // register/delete round-trips.
                  'read-only: the daemon exposes no project update/rebind '
                  'endpoint (projects API is list/get/register/delete/sync/'
                  'status/rename only), so the directory cannot be changed '
                  'from here.',
                  key: const ValueKey('project-info-readonly-note'),
                  style: TextStyle(fontSize: 11, color: palette.textMuted),
                ),
              ),
            ],
          ),
        ),
      ),
    );
  }

  Widget _kv(
    AppPalette palette,
    String k,
    String v, {
    bool mono = false,
    String? keyName,
  }) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 6),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          SizedBox(
            width: 92,
            child: Text(
              k,
              style: TextStyle(fontSize: 11, color: palette.textMuted),
            ),
          ),
          Expanded(
            child: Text(
              v,
              key: keyName == null ? null : ValueKey(keyName),
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: TextStyle(
                fontSize: 11.5,
                fontFamily: mono ? 'SourceCodePro' : null,
                color: palette.textPrimary,
              ),
            ),
          ),
        ],
      ),
    );
  }
}
