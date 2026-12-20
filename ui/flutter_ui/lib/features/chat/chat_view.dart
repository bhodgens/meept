import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../theme/colors.dart';
import '../../widgets/background_image.dart';
import '../../theme/typography.dart';
import '../../providers/providers.dart';
import '../../widgets/destructive_confirmation_dialog.dart';
import '../../widgets/thread_selector.dart';
import 'chat_message_list.dart';
import 'chat_input.dart';

/// Chat view - main chat pane with surface header bar, message list, and input
class ChatView extends ConsumerStatefulWidget {
  final String sessionId;

  const ChatView({super.key, required this.sessionId});

  @override
  ConsumerState<ChatView> createState() => _ChatViewState();
}

class _ChatViewState extends ConsumerState<ChatView> {
  bool _dialogShown = false;

  @override
  void initState() {
    super.initState();
    debugPrint(
      '[session-debug] ChatView.initState sessionId=${widget.sessionId}',
    );
  }

  @override
  void didUpdateWidget(ChatView oldWidget) {
    super.didUpdateWidget(oldWidget);
    debugPrint(
      '[session-debug] ChatView.didUpdateWidget old=${oldWidget.sessionId} new=${widget.sessionId}',
    );
  }

  /// Git branch of the project bound to the active session, or null.
  ///
  /// Path: session.projectId -> [projectStatusProvider] (the daemon's
  /// project list + `/api/v1/projects/{id}/status`, which probes git for
  /// the live branch). Returns null for an unbound session, a project that
  /// is missing/local-mode, or a git project whose branch is empty, so the
  /// header renders no chip rather than an empty one.
  String? _sessionBranch(WidgetRef ref) {
    final projectId = ref.watch(activeSessionProvider)?.projectId ?? '';
    if (projectId.isEmpty) return null;
    final status = ref.watch(projectStatusProvider(projectId)).valueOrNull;
    if (status == null || !status.isActive || status.mode != 'git') {
      return null;
    }
    final branch = status.branch.trim();
    return branch.isEmpty ? null : branch;
  }

  @override
  Widget build(BuildContext context) {
    debugPrint('[session-debug] ChatView.build sessionId=${widget.sessionId}');
    // Listen for destructive-tool confirmation requests surfaced by the
    // ChatNotifier. When one arrives, show DestructiveConfirmationDialog
    // and forward the user's decision back via resolveConfirmation.
    ref.listen<ChatState?>(chatProvider(widget.sessionId), (previous, next) {
      final pending = next?.pendingConfirmation;
      if (pending == null) return;
      if (!mounted) return;
      if (_dialogShown) return; // Prevent duplicate dialogs

      // Coalesce: if a dialog is already visible, skip duplicate events for
      // the same action until the user resolves it.
      _dialogShown = true;
      showDialog<bool>(
        context: context,
        barrierDismissible: false,
        builder: (_) => DestructiveConfirmationDialog(response: pending),
      ).then((confirmed) {
        _dialogShown = false;
        if (mounted) {
          ref
              .read(chatProvider(widget.sessionId).notifier)
              .resolveConfirmation(confirmed ?? false);
        }
      });
    });

    final session = ref.watch(activeSessionProvider);

    // Branch chip source: the git branch of the project bound to THIS
    // session. A Session record carries no branch of its own (the daemon's
    // session holds `project_id` only), so the branch comes from the bound
    // project through [projectStatusProvider] — the same feed the status
    // bar's project part reads (session.projectId -> GET project status).
    // No session, no bound project, or no git branch means the header
    // renders no chip at all — no placeholder, no empty chip.
    final branch = _sessionBranch(ref);

    // Build header text matching TUI logic:
    // - Both name and description: SessionName │ Description...
    // - Name only (non-default): session-name
    // - Description only: description text...
    // - Nothing: meept
    String headerText;
    final name = session?.title;
    final description = session?.description;

    if (name != null &&
        name.isNotEmpty &&
        name != 'default' &&
        description != null &&
        description.isNotEmpty) {
      final truncated = description.length > 60
          ? '${description.substring(0, 57)}...'
          : description;
      headerText = '$name \u2502 $truncated';
    } else if (name != null && name.isNotEmpty && name != 'default') {
      headerText = name;
    } else if (description != null && description.isNotEmpty) {
      final truncated = description.length > 80
          ? '${description.substring(0, 77)}...'
          : description;
      headerText = truncated;
    } else {
      headerText = 'meept';
    }

    return BackgroundImage(
      child: Column(
        children: [
          // Header band (GUI-C2/R3): 48px surface bar with a 1px bottom
          // border — no saturated accent fill.
          Container(
            key: const ValueKey('chat-header'),
            height: 48,
            padding: const EdgeInsets.symmetric(horizontal: 16),
            decoration: BoxDecoration(
              color: CyberpunkColors.active.surface,
              border: Border(
                bottom: BorderSide(
                  color: CyberpunkColors.active.border,
                  width: 1,
                ),
              ),
            ),
            child: Row(
              children: [
                Expanded(
                  child: Text(
                    headerText.toLowerCase(),
                    key: const ValueKey('chat-header-title'),
                    style: CyberpunkTypography.bodyLarge.copyWith(
                      color: CyberpunkColors.active.textPrimary,
                      fontSize: 14,
                      fontWeight: FontWeight.w600,
                    ),
                    overflow: TextOverflow.ellipsis,
                    maxLines: 1,
                  ),
                ),
                if (branch != null) ...[
                  const SizedBox(width: 8),
                  Tooltip(
                    message: 'branch ${branch.toLowerCase()}',
                    child: Container(
                      key: const ValueKey('chat-header-branch'),
                      padding: const EdgeInsets.symmetric(
                        horizontal: 8,
                        vertical: 4,
                      ),
                      decoration: BoxDecoration(
                        border: Border.all(
                          color: CyberpunkColors.active.border,
                        ),
                        borderRadius: BorderRadius.circular(4),
                      ),
                      child: Row(
                        mainAxisSize: MainAxisSize.min,
                        children: [
                          Icon(
                            Icons.call_split,
                            size: 12,
                            color: CyberpunkColors.active.textMuted,
                          ),
                          const SizedBox(width: 4),
                          ConstrainedBox(
                            constraints: const BoxConstraints(maxWidth: 160),
                            child: Text(
                              branch.toLowerCase(),
                              style: CyberpunkTypography.bodySmall.copyWith(
                                color: CyberpunkColors.active.textMuted,
                                fontSize: 11,
                              ),
                              maxLines: 1,
                              overflow: TextOverflow.ellipsis,
                            ),
                          ),
                        ],
                      ),
                    ),
                  ),
                ],
                const SizedBox(width: 8),
                // Thread selector — context isolation per topic.
                ThreadSelector(sessionId: widget.sessionId),
              ],
            ),
          ),
          // Message list
          Expanded(child: ChatMessageList(sessionId: widget.sessionId)),
          // Input area
          ChatInput(sessionId: widget.sessionId),
        ],
      ),
    );
  }
}
