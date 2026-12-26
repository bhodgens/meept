import 'package:dio/dio.dart';
import 'package:flutter/foundation.dart';

import 'sdk_client.dart';

/// Thread model matching the backend session.Thread struct.
class Thread {
  final String id;
  final String sessionId;
  final String topicLabel;
  final String conversationId;
  final DateTime createdAt;
  final DateTime lastActivityAt;
  final String? summary;
  final bool isActive;

  Thread({
    required this.id,
    required this.sessionId,
    required this.topicLabel,
    required this.conversationId,
    required this.createdAt,
    required this.lastActivityAt,
    this.summary,
    required this.isActive,
  });

  factory Thread.fromJson(Map<String, dynamic> json) {
    return Thread(
      id: json['id'] as String? ?? '',
      sessionId: json['session_id'] as String? ?? '',
      topicLabel: json['topic_label'] as String? ?? 'general',
      conversationId: json['conversation_id'] as String? ?? '',
      createdAt: json['created_at'] != null
          ? DateTime.tryParse(json['created_at'] as String) ?? DateTime.now()
          : DateTime.now(),
      lastActivityAt: json['last_activity'] != null
          ? DateTime.tryParse(json['last_activity'] as String) ?? DateTime.now()
          : DateTime.now(),
      summary: json['summary'] as String?,
      isActive: json['is_active'] == true || json['is_active'] == 1,
    );
  }
}

/// Result of a [ThreadService.listThreads] call (ERR-08, 2026-12-25).
///
/// A bare `[]` return conflates "session genuinely has no threads" with
/// "the fetch failed", which led the selector to render its create
/// affordance for a dead daemon. [failed] separates the two.
class ThreadLoadResult {
  final List<Thread> threads;

  /// True when the underlying request failed (transport error, non-2xx,
  /// or a cancelled request — the doc'd `[]` failure shape).
  final bool failed;

  const ThreadLoadResult({required this.threads, required this.failed});
}

/// ThreadService manages conversation threads via the HTTP API.
///
/// Wraps [SdkApiClient] calls to the thread endpoints under
/// `/api/v1/sessions/{id}/threads`.
///
/// Every method takes an optional [CancelToken] so a caller that can be
/// disposed while a request is in flight (the thread selector providers, the
/// status-bar branch label) aborts the request instead of leaving dio's
/// timeout timers armed. A cancelled request surfaces as the method's normal
/// failure return (`[]` / `null` / `false`) — callers never see a new type.
///
/// [listThreads] additionally reports failures through [ThreadLoadResult]
/// (ERR-08, 2026-12-25): returning a bare `[]` made a dead daemon
/// indistinguishable from a session with no threads, and the selector then
/// rendered its create affordance for a failed load.
class ThreadService {
  final SdkApiClient _client;

  ThreadService(this._client);

  /// List all threads for a session, with an explicit load-failure signal.
  ///
  /// Success (even an empty list) sets [ThreadLoadResult.failed] false;
  /// any transport/parse failure sets it true and still returns whatever
  /// could be read (always `[]` today) so existing call shapes keep working.
  Future<ThreadLoadResult> listThreads(
    String sessionId, {
    CancelToken? cancelToken,
  }) async {
    try {
      final raw = await _client.dio.get(
        '/api/v1/sessions/$sessionId/threads',
        cancelToken: cancelToken,
      );
      final data = raw.data as Map<String, dynamic>?;
      final threadsRaw = data?['threads'] as List?;
      if (threadsRaw == null) {
        return const ThreadLoadResult(threads: [], failed: false);
      }
      return ThreadLoadResult(
        threads: threadsRaw
            .whereType<Map>()
            .map((t) => Thread.fromJson(Map<String, dynamic>.from(t)))
            .toList(growable: false),
        failed: false,
      );
    } catch (e) {
      debugPrint('[thread-service] listThreads failed: $e');
      return const ThreadLoadResult(threads: [], failed: true);
    }
  }

  /// Create a new thread for a session.
  Future<Thread?> createThread(
    String sessionId, {
    String topicLabel = 'general',
    String? conversationId,
    CancelToken? cancelToken,
  }) async {
    try {
      final body = <String, dynamic>{
        'topic_label': topicLabel,
        if (conversationId != null) 'conversation_id': conversationId,
      };
      final raw = await _client.dio.post(
        '/api/v1/sessions/$sessionId/threads',
        data: body,
        cancelToken: cancelToken,
      );
      final data = raw.data as Map<String, dynamic>?;
      if (data == null) return null;
      return Thread.fromJson(data);
    } catch (e) {
      debugPrint('[thread-service] createThread failed: $e');
      return null;
    }
  }

  /// Get the active thread for a session.
  Future<Thread?> getActiveThread(
    String sessionId, {
    CancelToken? cancelToken,
  }) async {
    try {
      final raw = await _client.dio.get(
        '/api/v1/sessions/$sessionId/threads/active',
        cancelToken: cancelToken,
      );
      final data = raw.data as Map<String, dynamic>?;
      if (data == null) return null;
      return Thread.fromJson(data);
    } catch (e) {
      debugPrint('[thread-service] getActiveThread failed: $e');
      return null;
    }
  }

  /// Set the active thread for a session.
  Future<Thread?> setActiveThread(
    String sessionId,
    String threadId, {
    CancelToken? cancelToken,
  }) async {
    try {
      final raw = await _client.dio.put(
        '/api/v1/sessions/$sessionId/threads/active',
        data: {'thread_id': threadId},
        cancelToken: cancelToken,
      );
      final data = raw.data as Map<String, dynamic>?;
      if (data == null) return null;
      return Thread.fromJson(data);
    } catch (e) {
      debugPrint('[thread-service] setActiveThread failed: $e');
      return null;
    }
  }

  /// Delete a thread by its ID.
  Future<bool> deleteThread(
    String sessionId,
    String threadId, {
    CancelToken? cancelToken,
  }) async {
    try {
      await _client.dio.delete(
        '/api/v1/sessions/$sessionId/threads/$threadId',
        cancelToken: cancelToken,
      );
      return true;
    } catch (e) {
      debugPrint('[thread-service] deleteThread failed: $e');
      return false;
    }
  }
}
