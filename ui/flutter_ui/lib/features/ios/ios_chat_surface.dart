import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import '../../providers/providers.dart';
import '../../theme/colors.dart';
import '../../theme/typography.dart';
import '../chat/chat_message_list.dart';
import 'ios_composer.dart';
import 'ios_shell_state.dart';

/// iOS chat surface: compact single-line header (title + branch chip, optional
/// back control), the shared [ChatMessageList] transcript, and [IosComposer]
/// in place of the desktop ChatInput.
///
/// Bubbles (including the plan notification bubble) are rendered by the
/// shared message list, so they stay unchanged on iOS.
class IosChatSurface extends ConsumerWidget {
  const IosChatSurface({
    super.key,
    required this.sessionId,
    this.showBack = false,
    this.onBack,
  });

  final String sessionId;

  /// Show a back chevron in the header (portrait push on iOS).
  final bool showBack;

  /// Back-navigation callback injected by the shell; never navigates on its
  /// own so the desktop ChatView owns navigation.
  final VoidCallback? onBack;

  /// Git branch of the project bound to the active session, or null.
  ///
  /// Same feed ChatView uses: session.projectId -> [projectStatusProvider].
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

  /// Single-line header text, same source as the desktop ChatView.
  String _headerText(WidgetRef ref) {
    final session = ref.watch(activeSessionProvider);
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
      return '$name \u2502 $truncated';
    } else if (name != null && name.isNotEmpty && name != 'default') {
      return name;
    } else if (description != null && description.isNotEmpty) {
      final truncated = description.length > 80
          ? '${description.substring(0, 77)}...'
          : description;
      return truncated;
    }
    return 'meept';
  }

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final palette = CyberpunkColors.active;
    final branch = _sessionBranch(ref);
    final headerText = _headerText(ref);

    return Column(
      children: [
        // Compact iOS header (44pt) with a 1px bottom border. SizedBox +
        // DecoratedBox (not Container) so the border never insets the touch
        // targets below the header height.
        SizedBox(
          key: const ValueKey('chat-header'),
          height: kIosTouchTarget,
          child: DecoratedBox(
            decoration: BoxDecoration(
              color: palette.surface,
              border: Border(
                bottom: BorderSide(color: palette.border, width: 1),
              ),
            ),
            child: Padding(
              padding: EdgeInsets.only(left: showBack ? 0 : 12, right: 12),
              child: Row(
                children: [
                  if (showBack)
                    Semantics(
                      button: true,
                      label: 'back',
                      child: Tooltip(
                        message: 'back',
                        excludeFromSemantics: true,
                        child: Material(
                          type: MaterialType.transparency,
                          child: InkWell(
                            key: const ValueKey('ios-chat-back'),
                            onTap: onBack,
                            borderRadius: BorderRadius.circular(4),
                            child: SizedBox(
                              width: kIosTouchTarget,
                              height: kIosTouchTarget,
                              child: Icon(
                                Icons.chevron_left,
                                size: 20,
                                color: palette.textPrimary,
                              ),
                            ),
                          ),
                        ),
                      ),
                    ),
                  Expanded(
                    child: Text(
                      headerText.toLowerCase(),
                      key: const ValueKey('chat-header-title'),
                      style: CyberpunkTypography.bodyLarge.copyWith(
                        color: palette.textPrimary,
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
                          border: Border.all(color: palette.border),
                          borderRadius: BorderRadius.circular(4),
                        ),
                        child: Row(
                          mainAxisSize: MainAxisSize.min,
                          children: [
                            Icon(
                              Icons.call_split,
                              size: 12,
                              color: palette.textMuted,
                            ),
                            const SizedBox(width: 4),
                            ConstrainedBox(
                              constraints: const BoxConstraints(maxWidth: 160),
                              child: Text(
                                branch.toLowerCase(),
                                style: CyberpunkTypography.bodySmall.copyWith(
                                  color: palette.textMuted,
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
                ],
              ),
            ),
          ),
        ),
        // Shared transcript: bubbles and the plan notification path unchanged.
        Expanded(child: ChatMessageList(sessionId: sessionId)),
        // C6 iOS composer replaces the desktop ChatInput.
        IosComposer(sessionId: sessionId),
      ],
    );
  }
}
