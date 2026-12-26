import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import '../../widgets/background_image.dart';
import 'chat_view.dart';

/// Chat tab - full-width layout with main chat area only.
/// Tools open as full-screen routes (see tools_dropdown.dart).
///
/// [sessionId] MUST be a real server-side session ID — never a fabricated
/// fallback like `'default'`.  Callers without an active session should
/// render a placeholder instead (see [TabContent]).
class ChatTab extends ConsumerStatefulWidget {
  final String sessionId;

  const ChatTab({super.key, required this.sessionId});

  @override
  ConsumerState<ChatTab> createState() => _ChatTabState();
}

class _ChatTabState extends ConsumerState<ChatTab> {
  @override
  void initState() {
    super.initState();
    debugPrint(
      '[session-debug] ChatTab.initState sessionId=${widget.sessionId}',
    );
  }

  @override
  void didUpdateWidget(ChatTab oldWidget) {
    super.didUpdateWidget(oldWidget);
    debugPrint(
      '[session-debug] ChatTab.didUpdateWidget old=${oldWidget.sessionId} new=${widget.sessionId}',
    );
  }

  @override
  Widget build(BuildContext context) {
    debugPrint('[session-debug] ChatTab.build sessionId=${widget.sessionId}');

    return BackgroundImage(child: ChatView(sessionId: widget.sessionId));
  }
}
