import 'package:material_ui/material_ui.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';

import 'chat_view.dart';

/// Chat tab - full-width layout with main chat area only.
/// Tools open as full-screen routes (see tools_dropdown.dart).
///
/// [sessionId] MUST be a real server-side session ID — never a fabricated
/// fallback like `'default'`.  Callers without an active session should
/// render a placeholder instead (see [TabContent]).
class ChatTab extends ConsumerWidget {
  final String sessionId;

  const ChatTab({super.key, required this.sessionId});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    return ChatView(sessionId: sessionId);
  }
}
