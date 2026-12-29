import 'package:dio/dio.dart';
import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../theme/colors.dart';
import '../theme/typography.dart';
import '../providers/providers.dart';
import '../providers/status_message_provider.dart';
import '../providers/acp_status_provider.dart';
import '../providers/acp_permission_provider.dart';
import '../widgets/thread_selector.dart' show threadServiceProvider;

/// Daemon-global pending auto-claims count for the status bar (TUI parity:
/// "N claims to review", fed by the same memory.reviewQueue RPC the TUI
/// review modal uses, reached through the daemon's REST bridge
/// GET /api/v1/memory/review-queue). Gated on an active session so the
/// widget tests stay hermetic (no network without a session).
///
/// Cancels its request in `ref.onDispose`: the bar unmounts with its screen,
/// and an un-cancelled dio call leaves its timeout timer armed after the
/// widget tree is gone (issue #285 — the widget-test "a timer is still
/// pending" failure). The cancelled path falls through the same `catch` and
/// resolves 0, so the return type and every caller stay unchanged.
final memoryReviewPendingProvider = FutureProvider.autoDispose<int>((
  ref,
) async {
  final session = ref.watch(activeSessionProvider);
  if (session == null) return 0;
  final client = ref.watch(sdkClientProvider);
  final cancel = CancelToken();
  ref.onDispose(cancel.cancel);
  try {
    final res = await client.dio.get(
      '/api/v1/memory/review-queue',
      cancelToken: cancel,
    );
    final data = res.data;
    if (data is Map) {
      return (data['total'] as num?)?.toInt() ?? 0;
    }
    return 0;
  } catch (e) {
    if (e is DioException && CancelToken.isCancel(e)) {
      debugPrint('[status-bar] review-queue fetch cancelled on dispose');
      return 0;
    }
    debugPrint('[status-bar] review-queue fetch failed: $e');
    return 0;
  }
});

/// Active thread branch label for a session (TUI parity: app.go shows
/// "branch: <name>" when the session has a leaf message and branches are
/// enabled; the GUI equivalent is the active thread's topic label, fetched
/// only when the session actually has messages).
///
/// Same disposal contract as [memoryReviewPendingProvider]: the in-flight
/// thread lookup is cancelled when the provider goes away.
final sessionBranchProvider = FutureProvider.autoDispose
    .family<String?, String>((ref, sessionId) async {
      final session = ref.watch(activeSessionProvider);
      if (session == null || session.leafMessageId == null) return null;
      final service = ref.watch(threadServiceProvider);
      final cancel = CancelToken();
      ref.onDispose(cancel.cancel);
      final thread = await service.getActiveThread(
        sessionId,
        cancelToken: cancel,
      );
      return thread?.topicLabel;
    });

/// Single-line status bar pinned at the bottom of the HomeScreen.
/// Mirrors TUI renderStatusBar (internal/tui/app.go:2236-2289).
///
/// Styling:
/// - Connection status: green (connected), red (disconnected), orange (connecting)
///   Clickable — toggles connect/disconnect.
/// - Session: orange
/// - Keybind hints: very light gray (almost white)
/// - Project path: orange
/// - Verbosity: very light gray
/// - Branch: very light gray (active thread topic label, TUI parity)
/// - Pending changes / claims to review: warning yellow, only while > 0
class StatusBar extends ConsumerWidget {
  final int selectedTabIndex;
  const StatusBar({super.key, required this.selectedTabIndex});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    // Transient status messages (e.g. "session archived") take precedence
    // over the multi-part bar, but the invariant `verbosity:` element stays
    // visible during the ~2.5 s window (L15, TUI parity).
    final transient = ref.watch(statusMessageProvider);
    if (transient != null) {
      // L15 / TUI parity (internal/tui/app.go:3474-3532): `verbosity:` is an
      // invariant status element rendered OUTSIDE the transient-message
      // branch in the TUI. Keep it visible during the ~2.5 s message window
      // instead of hiding the whole bar behind the message.
      return _bar(
        child: Row(
          mainAxisSize: MainAxisSize.min,
          children: [
            Text(transient, style: _baseStyle),
            RichText(
              text: TextSpan(children: [_separator(), _verbositySpan(ref)]),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ],
        ),
      );
    }

    // Build rich text with contextual colors for each part
    final spans = <InlineSpan>[];

    // Session part (orange)
    final sessionPart = _sessionPart(ref);
    if (sessionPart.isNotEmpty) {
      spans.add(TextSpan(text: sessionPart, style: _orangeStyle));
    }

    // Keybind hint (very light gray)
    spans.add(_separator());
    spans.add(
      TextSpan(text: _keybindHint(selectedTabIndex), style: _lightStyle),
    );

    // Project part (orange)
    final projectPart = _projectPart(ref);
    if (projectPart != null) {
      spans.add(_separator());
      spans.add(TextSpan(text: projectPart, style: _orangeStyle));
    }

    // Verbosity (very light gray) — invariant element, present in both
    // the normal and transient-message branches (TUI parity).
    spans.add(_separator());
    spans.add(_verbositySpan(ref));

    final acp = ref.watch(acpStatusProvider).valueOrNull;
    if (acp != null && acp.enabled && acp.liveCount > 0) {
      spans.add(_separator());
      spans.add(TextSpan(text: 'acp:${acp.liveCount}', style: _lightStyle));
    }

    // Thread branch indicator (TUI parity: app.go "branch: <name>" when the
    // session has a leaf message). Muted/secondary styling.
    final sid = ref.watch(activeSessionProvider)?.id;
    if (sid != null && sid.isNotEmpty) {
      final branch = ref.watch(sessionBranchProvider(sid)).valueOrNull;
      if (branch != null && branch.isNotEmpty) {
        spans.add(_separator());
        spans.add(
          TextSpan(text: 'branch: ${branch.toLowerCase()}', style: _lightStyle),
        );
      }

      // Pending changes indicator (TUI parity): warning color, only shown
      // while changes await review.
      final pendingChanges = ref
          .watch(sessionPendingChangesProvider(sid))
          .valueOrNull;
      if (pendingChanges != null && pendingChanges > 0) {
        spans.add(_separator());
        spans.add(
          TextSpan(
            text: '$pendingChanges pending changes',
            style: _warningStyle,
          ),
        );
      }

      // Pending auto-claims indicator (TUI parity): warning color, only
      // shown while claims await review.
      final pendingClaims = ref.watch(memoryReviewPendingProvider).valueOrNull;
      if (pendingClaims != null && pendingClaims > 0) {
        spans.add(_separator());
        spans.add(
          TextSpan(
            text: '$pendingClaims claims to review',
            style: _warningStyle,
          ),
        );
      }
    }

    // ACP human-relay pending permissions (leaf 05 Contract E; TUI parity:
    // the relay status line). Relay-global — NOT session-gated: a pending
    // request can outlive/precede any one session view. Warning color,
    // only shown while requests await an answer.
    final acpPending = ref.watch(acpPermissionProvider).count;
    if (acpPending > 0) {
      spans.add(_separator());
      spans.add(
        TextSpan(
          text: '$acpPending acp permissions pending',
          style: _warningStyle,
        ),
      );
    }

    return _bar(
      child: Row(
        children: [
          // Clickable connection indicator
          _ConnectionToggle(),
          const SizedBox(width: 4),
          // Remaining status parts
          Expanded(
            child: RichText(
              text: TextSpan(children: spans),
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
            ),
          ),
        ],
      ),
    );
  }

  Widget _bar({required Widget child}) => Container(
    height: 28, // Increased from 22 for better readability
    padding: const EdgeInsets.symmetric(horizontal: 12),
    decoration: BoxDecoration(
      color: CyberpunkColors.blackTransparent(0.7),
      border: Border(top: BorderSide(color: CyberpunkColors.midGray, width: 1)),
    ),
    alignment: Alignment.centerLeft,
    child: child,
  );

  // Base style - increased font size from 10 to 12
  TextStyle get _baseStyle => CyberpunkTypography.bodySmall.copyWith(
    color: CyberpunkColors.veryLightGray,
    fontFamily: 'SourceCodePro',
    fontSize: 12,
  );

  // Orange style for session and project
  TextStyle get _orangeStyle =>
      _baseStyle.copyWith(color: CyberpunkColors.orangePrimary);

  // Very light gray for keybind hints and verbosity
  TextStyle get _lightStyle =>
      _baseStyle.copyWith(color: CyberpunkColors.veryLightGray);

  // Warning color for pending counts (matches TUI styles.Warning spans)
  TextStyle get _warningStyle =>
      _baseStyle.copyWith(color: CyberpunkColors.yellowWarning);

  InlineSpan _separator() => TextSpan(
    text: ' · ',
    style: TextStyle(color: CyberpunkColors.midGray),
  );

  /// The invariant `verbosity: <level>` span, shared by both the normal bar
  /// and the transient-message bar (L15 parity with TUI renderStatusBar).
  InlineSpan _verbositySpan(WidgetRef ref) => TextSpan(
    text: 'verbosity: ${VerbosityLevel.name(ref.watch(verbosityProvider))}',
    style: _lightStyle,
  );

  String _sessionPart(WidgetRef ref) {
    final session = ref.watch(activeSessionProvider);
    final name = session?.title;
    if (name == null || name.isEmpty || name == 'default') return '';
    return 'session: ${name.toLowerCase()}';
  }

  String _keybindHint(int tabIndex) {
    switch (tabIndex) {
      case 0:
        // Chat tab — focus hint, slash command, find, verbosity cycle.
        return '^k focus · / cmd · ^f find · ^v verbosity';
      case 1:
        // Sessions tab — double-click to open, archive icon to archive.
        return 'dbl-click open · tap archive icon';
      default:
        return 'j/k navigate · enter select';
    }
  }

  String? _projectPart(WidgetRef ref) {
    // Read from the active session first (per-session project binding),
    // falling back to the global provider for legacy sessions.
    final session = ref.watch(activeSessionProvider);

    // 1. Session-scoped project (has projectId): use projectStatusProvider
    //    so we get the same git branch/dirty rendering as currentProjectProvider.
    if (session != null &&
        session.projectId != null &&
        session.projectId!.isNotEmpty) {
      final status = ref.watch(projectStatusProvider(session.projectId!));
      final cp = status.maybeWhen(data: (v) => v, orElse: () => null);
      if (cp != null && cp.isActive) {
        final pathToShow = cp.localPath.isNotEmpty ? cp.localPath : cp.name;
        final chars = pathToShow.characters;
        final displayPath = chars.length > 30
            ? '...${chars.takeLast(27).toString()}'
            : pathToShow;
        if (cp.mode == 'git') {
          final branch = cp.branch.isNotEmpty ? ' ${cp.branch}' : '';
          final dirty = cp.dirty ? '*' : '';
          return '[$displayPath$branch$dirty]';
        }
        return '[local:$displayPath]';
      }
      // Loading or error: show a brief placeholder.
      if (status.isLoading) return ' […]';
      // Fall through to other branches on error.
    }

    // 2. Session has worktree: show [wt:branch] indicator.
    if (session?.worktreePath != null && session!.worktreePath!.isNotEmpty) {
      final path = session.worktreePath!;
      final branch = path.split('/').last;
      return '[wt:$branch]';
    }

    // 3. Session has projectPath but no projectId: show basename only.
    //    We can't determine git vs local from path alone.
    if (session?.projectPath != null && session!.projectPath!.isNotEmpty) {
      final path = session.projectPath!;
      final name = path.split('/').last;
      return '[$name]';
    }

    // 3. Fall back to global provider (covers legacy sessions and /project-set)
    final p = ref.watch(currentProjectProvider);
    if (!p.isActive) return '[no project]';
    // Show localPath if available, otherwise fall back to name
    final pathToShow = p.localPath.isNotEmpty ? p.localPath : p.name;
    // Use grapheme-cluster-aware truncation for long paths
    final chars = pathToShow.characters;
    final displayPath = chars.length > 30
        ? '...${chars.takeLast(27).toString()}'
        : pathToShow;
    if (p.mode == 'git') {
      final branch = p.branch.isNotEmpty ? ' ${p.branch}' : '';
      final dirty = p.dirty ? '*' : '';
      return '[$displayPath$branch$dirty]';
    }
    return '[local:$displayPath]';
  }
}

/// Clickable connection indicator in the status bar.
/// Tap to open a dialog for managing the daemon connection.
class _ConnectionToggle extends ConsumerWidget {
  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final connected = ref.watch(connectionStateProvider);
    final isConnecting = ref.watch(isConnectingProvider);
    final statusText = ref.watch(connectionStatusProvider);

    final color = isConnecting
        ? CyberpunkColors.orangePrimary
        : connected
        ? CyberpunkColors.greenSuccess
        : CyberpunkColors.redAlert;

    final dot = connected ? '●' : '○';

    return Semantics(
      button: true,
      label: '$statusText connection status',
      onTap: () => _showConnectionDialog(context, ref),
      child: ExcludeSemantics(
        child: Material(
          type: MaterialType.transparency,
          child: InkWell(
            key: const ValueKey('status-bar-connection'),
            onTap: () => _showConnectionDialog(context, ref),
            excludeFromSemantics: true,
            borderRadius: BorderRadius.circular(4),
            focusColor: CyberpunkColors.orangePrimary.withValues(alpha: 0.18),
            child: Text(
              '$dot $statusText',
              style: CyberpunkTypography.bodySmall.copyWith(
                color: color,
                fontFamily: 'SourceCodePro',
                fontSize: 12,
              ),
            ),
          ),
        ),
      ),
    );
  }

  void _showConnectionDialog(BuildContext context, WidgetRef ref) {
    showDialog(
      context: context,
      barrierDismissible: true,
      builder: (_) => const _ConnectionDialog(),
    );
  }
}

/// Dialog for checking and toggling the daemon connection.
/// The action button blocks (shows spinner) until the operation completes.
class _ConnectionDialog extends ConsumerStatefulWidget {
  const _ConnectionDialog();

  @override
  ConsumerState<_ConnectionDialog> createState() => _ConnectionDialogState();
}

class _ConnectionDialogState extends ConsumerState<_ConnectionDialog> {
  bool _operationInProgress = false;

  @override
  Widget build(BuildContext context) {
    final connected = ref.watch(connectionStateProvider);
    final isConnecting = ref.watch(isConnectingProvider);
    final statusText = ref.watch(connectionStatusProvider);

    final statusColor = isConnecting
        ? CyberpunkColors.orangePrimary
        : connected
        ? CyberpunkColors.greenSuccess
        : CyberpunkColors.redAlert;

    final dot = connected ? '●' : '○';
    final busy = _operationInProgress || isConnecting;

    return AlertDialog(
      backgroundColor: CyberpunkColors.darkGray,
      title: Text(
        'connection',
        style: CyberpunkTypography.bodyMedium.copyWith(
          color: CyberpunkColors.orangePrimary,
        ),
      ),
      content: Column(
        mainAxisSize: MainAxisSize.min,
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          // Live status line
          Row(
            children: [
              Text(
                '$dot $statusText',
                style: CyberpunkTypography.bodyMedium.copyWith(
                  color: statusColor,
                  fontFamily: 'SourceCodePro',
                ),
              ),
              if (busy) ...[
                const SizedBox(width: 12),
                SizedBox(
                  width: 14,
                  height: 14,
                  child: CircularProgressIndicator(
                    strokeWidth: 2,
                    color: CyberpunkColors.orangePrimary,
                  ),
                ),
              ],
            ],
          ),
        ],
      ),
      actions: [
        TextButton(
          onPressed: () => Navigator.of(context).pop(),
          child: Text(
            'close',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: CyberpunkColors.midGray,
            ),
          ),
        ),
        TextButton(
          onPressed: busy ? null : () => connected ? _disconnect() : _connect(),
          child: Text(
            connected ? 'disconnect' : 'connect',
            style: CyberpunkTypography.bodySmall.copyWith(
              color: busy
                  ? CyberpunkColors.midGray
                  : connected
                  ? CyberpunkColors.redAlert
                  : CyberpunkColors.greenSuccess,
            ),
          ),
        ),
      ],
    );
  }

  Future<void> _connect() async {
    setState(() => _operationInProgress = true);
    final ws = ref.read(websocketProvider);
    ws.connect();

    // Block until connected or timeout (30s).
    final deadline = DateTime.now().add(const Duration(seconds: 30));
    while (mounted && DateTime.now().isBefore(deadline)) {
      await Future<void>.delayed(const Duration(milliseconds: 200));
      if (!mounted) return;
      final connected = ref.read(connectionStateProvider);
      if (connected) break;
    }
    if (mounted) setState(() => _operationInProgress = false);
  }

  Future<void> _disconnect() async {
    setState(() => _operationInProgress = true);
    final ws = ref.read(websocketProvider);
    ws.disconnect();
    // Invalidate to get a fresh (non-disposed) instance on next connect.
    ref.invalidate(websocketProvider);

    // Block until state confirms disconnected (should be near-instant).
    final deadline = DateTime.now().add(const Duration(seconds: 5));
    while (mounted && DateTime.now().isBefore(deadline)) {
      await Future<void>.delayed(const Duration(milliseconds: 100));
      if (!mounted) return;
      final connected = ref.read(connectionStateProvider);
      if (!connected) break;
    }
    if (mounted) setState(() => _operationInProgress = false);
  }
}
