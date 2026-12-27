import 'package:flutter_riverpod/flutter_riverpod.dart';

/// Per-session pending message ID to scroll to.
///
/// Set by callers (e.g. SearchPanel message-result navigation) before
/// navigating to the chat view. ChatMessageList consumes and clears it
/// once messages have loaded and the scroll has been performed.
///
/// Value is the backend message ID as a string (matches `ChatMessage.id`).
/// Empty string means "no pending scroll".
final pendingScrollMessageProvider = StateProvider.family<String, String>(
  (ref, sessionId) => '',
);

/// Per-session remembered scroll offset, measured from the bottom of the
/// transcript (0 = pinned to the newest message, because the list is
/// rendered in reverse). Null means the session has not been scrolled in
/// this process yet, so [StorageService.getChatScrollOffset] can seed it.
final chatScrollOffsetProvider = StateProvider.family<double?, String>(
  (ref, sessionId) => null,
);
