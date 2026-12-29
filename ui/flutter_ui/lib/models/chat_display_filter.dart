/// C-C2 chat display filter (session-fidelity).
///
/// `session_messages` carries one row per assistant tool-call iteration
/// (`entry_type == 'tool_iteration'`) with its own reasoning and tool calls,
/// plus the final assistant reply (`entry_type == 'message'`). Chat bubble
/// surfaces render only role `user`/`assistant` rows with entry_type
/// `message`; iterations stay in the store for trace/tasks/exports.
///
/// Legacy rows and test fixtures may omit `entry_type`; an absent/empty value
/// is treated as `message`.
const String toolIterationEntryType = 'tool_iteration';

bool isChatDisplayMessage(Map<String, dynamic> message) {
  final entryType = (message['entry_type'] as String?) ?? '';
  if (entryType == toolIterationEntryType) return false;
  if (entryType.isNotEmpty && entryType != 'message') return false;
  final role = (message['role'] as String?) ?? '';
  return role == 'user' || role == 'assistant';
}

/// Filters raw server message rows for chat bubble rendering. Never mutates
/// the input list; order is preserved.
List<Map<String, dynamic>> filterChatDisplayMessages(
  Iterable<Map<String, dynamic>> messages,
) => messages.where(isChatDisplayMessage).toList(growable: false);
