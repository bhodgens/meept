// Project info dialog for the session column's group headers (owner spec,
// 2026-12-26): the `i` button on a header opens this dialog with the
// project's path (mono), id, session count and most-recent activity.
//
// CHANGE DIRECTORY (rebind): the daemon's project.rebind endpoint
// (POST /api/v1/projects/{id}/rebind) repoints the project's directory
// binding, so the `change directory...` action opens the directory
// browser (DirectoryBrowserPane — the same widget new_session_modal's
// `+ new project…` browse mode uses) and calls
// [SdkApiClient.rebindProject] with the selection. The daemon REFUSES the
// rebind while any session with live work is bound to the project; the
// failure surfaces inline. On success the path row updates and the
// project state refreshes (resolveActiveProjectProvider invalidated so
// the column re-reads).
//
// Synthetic path-only groups and the no-project bucket have no Project
// row (no id) — no rebind is offered there.
//
// Theme: AppPalette roles only; every string lowercase.
import 'dart:async';

import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../models/api_models.dart';
import '../../../providers/providers.dart';
import '../../../theme/app_palette.dart';
import '../../../theme/palette_provider.dart';
import 'directory_browser_pane.dart';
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

class _ProjectInfoDialog extends ConsumerStatefulWidget {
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
  ConsumerState<_ProjectInfoDialog> createState() => _ProjectInfoDialogState();
}

class _ProjectInfoDialogState extends ConsumerState<_ProjectInfoDialog> {
  bool _rebinding = false;
  String? _rebindError;

  /// Most-recent activity across the group's sessions.
  DateTime? get mostRecent {
    DateTime? latest;
    for (final s in widget.sessions) {
      final t = s.lastActivity ?? s.createdAt;
      if (latest == null || t.isAfter(latest)) latest = t;
    }
    return latest;
  }

  @override
  Widget build(BuildContext context) {
    final palette = ref.watch(paletteProvider);
    final project = widget.project;

    String? path;
    String? id;
    if (project != null) {
      path = project.localPath;
      id = project.id;
    } else if (widget.projectKey.startsWith('path:')) {
      path = widget.projectKey.substring(5);
    }

    return Dialog(
      backgroundColor: palette.surface,
      shape: RoundedRectangleBorder(
        borderRadius: BorderRadius.circular(8),
        side: BorderSide(color: palette.border),
      ),
      child: ConstrainedBox(
        constraints: const BoxConstraints(maxWidth: 420, maxHeight: 600),
        child: _infoBody(palette, path: path, id: id),
      ),
    );
  }

  Widget _infoBody(AppPalette palette, {String? path, String? id}) {
    return Padding(
      padding: const EdgeInsets.fromLTRB(16, 14, 16, 14),
      child: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              Expanded(
                child: Text(
                  'project: ${widget.groupName}',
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
            id ?? widget.projectKey,
            mono: true,
            keyName: 'project-info-id',
          ),
          _kv(
            palette,
            'sessions',
            '${widget.sessions.length}',
            keyName: 'project-info-count',
          ),
          _kv(
            palette,
            'last activity',
            mostRecent == null
                ? 'never'
                : relativeSessionTime(mostRecent!) == 'just now'
                ? 'just now'
                : '${relativeSessionTime(mostRecent!)} ago',
            keyName: 'project-info-activity',
          ),
          if (_rebindError != null) ...[
            const SizedBox(height: 8),
            Text(
              'change directory failed: $_rebindError',
              key: const ValueKey('project-info-rebind-error'),
              style: TextStyle(fontSize: 11, color: palette.error),
            ),
          ],
          const SizedBox(height: 12),
          if (id != null && id.isNotEmpty)
            _changeDirectoryButton(palette)
          else
            Container(
              padding: const EdgeInsets.all(10),
              decoration: BoxDecoration(
                border: Border.all(color: palette.border),
                borderRadius: BorderRadius.circular(6),
              ),
              child: Text(
                // No Project row (synthetic path-only group / no-project
                // bucket): there is no id to rebind, so no change-directory
                // action — stated, not hidden.
                'this group has no registered project (path-only), so the '
                'directory cannot be changed from here.',
                key: const ValueKey('project-info-norebind-note'),
                style: TextStyle(fontSize: 11, color: palette.textMuted),
              ),
            ),
        ],
      ),
    );
  }

  Widget _changeDirectoryButton(AppPalette palette) {
    return Semantics(
      button: true,
      label: 'change project directory',
      child: InkWell(
        key: const ValueKey('project-info-change-directory'),
        onTap: _rebinding ? null : _openBrowser,
        child: Container(
          padding: const EdgeInsets.symmetric(vertical: 8),
          decoration: BoxDecoration(
            color: palette.primary.withValues(alpha: 0.14),
            border: Border.all(color: palette.primary),
            borderRadius: BorderRadius.circular(6),
          ),
          child: Center(
            child: _rebinding
                ? const SizedBox(
                    width: 14,
                    height: 14,
                    child: CircularProgressIndicator(strokeWidth: 2),
                  )
                : Text(
                    'change directory...',
                    style: TextStyle(
                      fontSize: 12,
                      fontWeight: FontWeight.w700,
                      color: palette.primary,
                    ),
                  ),
          ),
        ),
      ),
    );
  }

  Future<void> _openBrowser() async {
    setState(() {
      _rebindError = null;
    });
    final selected = await showDialog<String>(
      context: context,
      builder: (_) => Dialog(
        backgroundColor: ref.read(paletteProvider).surface,
        shape: RoundedRectangleBorder(
          borderRadius: BorderRadius.circular(8),
          side: BorderSide(color: ref.read(paletteProvider).border),
        ),
        child: ConstrainedBox(
          constraints: const BoxConstraints(maxWidth: 480, maxHeight: 600),
          child: DirectoryBrowserPane(
            key: const ValueKey('project-info-browser'),
            initialPath: widget.project?.localPath,
            allowCreateFolder: true,
          ),
        ),
      ),
    );
    if (selected == null || selected.isEmpty) return;
    await _rebind(selected);
  }

  Future<void> _rebind(String newPath) async {
    setState(() {
      _rebinding = true;
      _rebindError = null;
    });
    try {
      await ref
          .read(sdkClientProvider)
          .rebindProject(projectId: widget.project!.id, path: newPath);
      if (!mounted) return;
      // Refresh the project state so the column re-reads (same shape the
      // resolveActiveProjectProvider uses; invalidate + refetch).
      ref.invalidate(resolveActiveProjectProvider);
      setState(() {
        _rebinding = false;
      });
      if (!mounted) return;
      Navigator.of(context).pop();
    } catch (e) {
      if (!mounted) return;
      setState(() {
        _rebinding = false;
        _rebindError = _shortError(e.toString());
      });
    }
  }

  static String _shortError(String raw) {
    var s = raw.replaceFirst('Exception: ', '').trim();
    final newline = s.indexOf('\n');
    if (newline > 0) s = s.substring(0, newline).trim();
    if (s.length > 160) s = '${s.substring(0, 157)}…';
    return s;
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
