// The session column's `+ new` menu (owner decision 2026-12-26).
//
// The button used to arm [createSessionRequestProvider], whose only listener
// lived on the /sessions tab — on the chat pane nothing answered the request,
// so the press was a silent no-op. The menu replaces the indirection: it
// fetches the user's projects, lists them with a `no project` entry on top,
// and creates the picked session directly through
// `SessionNotifier.createSession(title, projectId: ...)`, then activates it.
//
// The column never navigates (its select semantics — see session_column.dart's
// header): the chat pane follows [activeSessionProvider], so creation lands
// the user in the new session while staying on chat.
//
// Accessibility: showMenu provides the keyboard contract (arrows + enter to
// pick, Escape closes) and the Semantics for free. A project-fetch failure is
// not a dead press — the menu still opens with a disabled error line in it;
// a create failure surfaces through the repo's status-line convention
// ([statusMessageProvider]), which the column renders via TransientStatusLine.
import 'dart:async';

import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../../providers/providers.dart';
import '../../../providers/status_message_provider.dart';
import '../../../theme/colors.dart';
import '../../../theme/typography.dart';

/// PopupMenuItem value for the `no project` entry (null projectId).
const String kNewSessionNoProject = '__no-project__';

/// Open the new-session menu anchored to the `+ new` button. Resolves after
/// a project is picked and the create finished.
Future<void> showNewSessionMenu(
  BuildContext buttonContext,
  WidgetRef ref,
) async {
  // Capture everything context-derived BEFORE the fetch's async gap, so no
  // BuildContext use sits across an await (use_build_context_synchronously).
  final overlayState = Overlay.of(buttonContext);
  final buttonBox = buttonContext.findRenderObject()! as RenderBox;
  final overlayRender = overlayState.context.findRenderObject()! as RenderBox;

  // Fetch before showing: showMenu builds its items synchronously. The
  // current active project is read for the `active` check mark.
  List<Map<String, dynamic>>? projects;
  String? fetchError;
  try {
    projects = await ref.read(sdkClientProvider).listProjects();
  } catch (e) {
    fetchError = _shortError(e.toString());
  }
  if (!buttonContext.mounted) return;

  final activeProject = ref.read(activeProjectProvider);
  final palette = CyberpunkColors.active;

  final overlay = overlayRender;
  final button = buttonBox;
  final position = RelativeRect.fromRect(
    Rect.fromPoints(
      button.localToGlobal(
        button.size.bottomLeft(Offset.zero),
        ancestor: overlay,
      ),
      button.localToGlobal(
        button.size.bottomRight(Offset.zero),
        ancestor: overlay,
      ),
    ),
    Offset.zero & overlay.size,
  );

  final picked = await showMenu<String>(
    context: buttonContext,
    position: position,
    color: CyberpunkColors.darkGray,
    elevation: 8,
    constraints: const BoxConstraints(minWidth: 160, maxWidth: 260),
    items: [
      // `no project` always first — creating unbound stays one keystroke
      // away even with a full project list (and is the whole menu when the
      // list is empty).
      const PopupMenuItem<String>(
        value: kNewSessionNoProject,
        child: Text('no project', style: CyberpunkTypography.bodySmall),
      ),
      if (projects != null)
        for (final p in projects)
          PopupMenuItem<String>(
            value: p['id'] as String? ?? '',
            child: Row(
              children: [
                if (activeProject != null && p['id'] == activeProject.id)
                  Padding(
                    padding: const EdgeInsets.only(right: 6),
                    child: Icon(Icons.check, size: 14, color: palette.primary),
                  ),
                Expanded(
                  child: Text(
                    (p['name'] as String?) ?? (p['id'] as String? ?? ''),
                    maxLines: 1,
                    overflow: TextOverflow.ellipsis,
                    style: CyberpunkTypography.bodySmall,
                  ),
                ),
              ],
            ),
          ),
      if (fetchError != null)
        PopupMenuItem<String>(
          enabled: false,
          child: Text(
            'projects unavailable: $fetchError',
            maxLines: 2,
            overflow: TextOverflow.ellipsis,
            style: CyberpunkTypography.bodySmall.copyWith(color: palette.error),
          ),
        ),
    ],
  );
  if (picked == null || !buttonContext.mounted) return;

  final projectId = picked == kNewSessionNoProject ? null : picked;
  if (projectId != null && projectId.isEmpty) {
    // A malformed project entry (no id in the list payload) — never POST an
    // empty binding that the daemon would resolve as "no project" silently.
    showStatusMessage(ref, 'create failed: project has no id');
    return;
  }

  final session = await ref
      .read(sessionProvider.notifier)
      .createSession('new session', projectId: projectId);
  if (session == null) {
    // The notifier carries the failure (including an HTTP 429 from the
    // daemon limiter) in state.error — surface it, never a bare no-op.
    final error = ref.read(sessionProvider).error ?? 'failed to create session';
    showStatusMessage(ref, 'create failed: ${_shortError(error)}');
    return;
  }
  ref.read(activeSessionProvider.notifier).state = session;
  // NO navigation and NO success status: activation IS the feedback — the
  // chat pane follows [activeSessionProvider] (the same contract the
  // sessions tab's quick-create uses on success).
}

/// Trim a failure to one status-line-sized sentence (a Dio 429 carries a
/// multi-line validateStatus essay under the useful part). Same shape as
/// SessionsList._shortCreateError.
String _shortError(String raw) {
  var s = raw.replaceFirst('Exception: ', '').trim();
  final newline = s.indexOf('\n');
  if (newline > 0) s = s.substring(0, newline).trim();
  if (s.length > 120) s = '${s.substring(0, 117)}…';
  return s;
}
