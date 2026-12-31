// Combined attention queue — merge/order + source-loading pins.
//
// Two groups:
//  * `mergeAttentionRows` (pure): one ordered list over feed items, memory
//    claims and reflection proposals — newest first by the timestamp each
//    source carries, timestamp-less rows last, read-only feed rows below
//    actionable ones.
//  * `combinedAttentionProvider` / `attentionSourcesProvider`: the merged
//    provider still answers when a side source is empty/failing, and the
//    loader parses both queues through the verbs their features own.
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:flutter_test/flutter_test.dart';

import 'package:meept_ui/features/memory/memory_claim.dart';
import 'package:meept_ui/features/overwatch/attention_combined_provider.dart';
import 'package:meept_ui/features/overwatch/overwatch_models.dart';
import 'package:meept_ui/features/overwatch/overwatch_provider.dart';
import 'package:meept_ui/features/reflection/reflection_models.dart';
import 'package:meept_ui/models/api_models.dart' show Project;
import 'package:meept_ui/providers/providers.dart'
    show activeProjectProvider, sdkClientProvider;

import '../../support/hermetic_sdk_client.dart';

final DateTime _now = DateTime.utc(2026, 12, 30, 12);

AttentionItem _feed(
  String id, {
  String kind = 'task_approval',
  int ageSecs = 600,
  bool live = true,
}) {
  return AttentionItem(
    id: id,
    kind: kind,
    projectId: 'alpha',
    goalId: 'g-$id',
    planId: 'p-$id',
    taskId: 't-$id',
    stepId: '',
    question: 'question for $id?',
    why: 'why line for $id',
    options: live
        ? const [
            AttentionOption(key: 'A', label: 'approve'),
            AttentionOption(key: 'B', label: 'reject'),
          ]
        : const [AttentionOption(key: 'A', label: 'acknowledge')],
    recommendation: null,
    evidence: const [],
    createdAt: '',
    ageSecs: ageSecs,
    resolve: live
        ? const AttentionResolve(rpc: 'task.approve', params: {})
        : const AttentionResolve(rpc: '', params: {}),
  );
}

MemoryClaim _claim(String id, {DateTime? at}) => MemoryClaim(
  id: id,
  content: 'claim $id content',
  category: 'testing',
  confidence: 0.8,
  status: 'auto',
  createdAt: at,
);

ReflectionProposal _proposal(
  String id, {
  DateTime? at,
  String status = 'pending',
}) => ReflectionProposal(
  id: id,
  type: 'skill_create',
  target: '.meept/skills/$id/SKILL.md',
  change: '# $id',
  justification: 'why $id',
  confidence: 0.7,
  source: 'turn:s1',
  status: status,
  createdAt: at,
);

void main() {
  group('mergeAttentionRows (order + origin)', () {
    test('one list, newest first, across all three origins', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', ageSecs: 600)], // 10m old
        claims: [_claim('c1', at: _now.subtract(const Duration(minutes: 1)))],
        proposals: [
          _proposal('r1', at: _now.subtract(const Duration(minutes: 4))),
        ],
        now: _now,
      );
      expect(rows.map((r) => r.id).toList(), [
        'memory:c1', // 1m — newest
        'reflection:r1', // 4m
        'a', // 10m
      ]);
      expect(rows.map((r) => r.origin).toList(), [
        AttentionOrigin.memory,
        AttentionOrigin.reflection,
        AttentionOrigin.attention,
      ]);
    });

    test('a source without a timestamp sorts last and reports none', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', ageSecs: 60)],
        claims: [
          _claim('c1'),
          _claim('c2', at: DateTime.utc(2026)),
        ],
        proposals: const [],
        now: _now,
      );
      expect(rows.last.id, 'memory:c1');
      expect(rows.last.at, isNull);
      expect(rows.last.ageSecs, isNull, reason: 'no invented age');
      // The timestamped claim keeps its age computed from `now`.
      final timed = rows.firstWhere((r) => r.id == 'memory:c2');
      expect(timed.ageSecs, isNotNull);
    });

    test('read-only feed rows sink below actionable rows', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a', kind: 'blocked', ageSecs: 5, live: false)],
        claims: [_claim('c1', at: _now.subtract(const Duration(hours: 3)))],
        proposals: const [],
        now: _now,
      );
      // Freshest row overall, but nothing on it can be pressed.
      expect(rows.first.id, 'memory:c1');
      expect(rows.last.id, 'a');
      expect(rows.last.readOnly, isTrue);
    });

    test('each origin keeps its own id space and verb pair', () {
      final rows = mergeAttentionRows(
        feed: [_feed('att:task_approval:a')],
        claims: [_claim('c1', at: _now)],
        proposals: [_proposal('r1', at: _now)],
        now: _now,
      );
      final byId = {for (final r in rows) r.id: r};
      expect(
        byId.keys,
        containsAll(['att:task_approval:a', 'memory:c1', 'reflection:r1']),
      );
      expect(byId['memory:c1']!.verbs.map((v) => v.label), [
        'promote',
        'reject',
      ]);
      expect(byId['memory:c1']!.verbs.first.kind, AttentionVerdict.accept);
      expect(byId['reflection:r1']!.verbs.map((v) => v.label), [
        'apply',
        'skip',
      ]);
      expect(byId['reflection:r1']!.verbs.last.kind, AttentionVerdict.reject);
      // Feed rows carry no verb pair: their options carry resolve envelopes.
      expect(byId['att:task_approval:a']!.verbs, isEmpty);
      expect(byId['att:task_approval:a']!.sourceId, 'att:task_approval:a');
      expect(byId['memory:c1']!.sourceId, 'c1');
      expect(byId['reflection:r1']!.sourceId, 'r1');
    });

    test(
      'applied/skipped proposals and the legacy kinds stay out of scope',
      () {
        final rows = mergeAttentionRows(
          feed: const [],
          claims: const [],
          proposals: [_proposal('r1', at: _now, status: 'applied')],
          now: _now,
        );
        expect(rows, isEmpty, reason: 'only pending proposals are asks');
      },
    );

    test('feed kind + ref line mirror the feed payload', () {
      final rows = mergeAttentionRows(
        feed: [_feed('a')],
        claims: const [],
        proposals: const [],
        now: _now,
      );
      expect(rows.single.kindLabel, 'task approval');
      expect(rows.single.ref, 'ref g-a · t-a');
      expect(rows.single.ageSecs, 600, reason: "feed keeps the server's age");
    });
  });

  group('combinedAttentionProvider / attentionSourcesProvider', () {
    test('merges feed + loaded claims + loaded proposals', () async {
      final client = _SourceStub(
        claims: [
          {
            'id': 'c1',
            'content': 'claim one',
            'category': 'testing',
            'metadata': {'status': 'auto', 'confidence': 0.9},
            'created_at': _now.toIso8601String(),
          },
        ],
        proposals: [
          {
            'id': 'r1',
            'type': 'skill_create',
            'target': '.meept/skills/x/SKILL.md',
            'justification': 'recurring',
            'status': 'pending',
            'created_at': _now.toIso8601String(),
          },
          // Already verdict-ed: not an ask.
          {
            'id': 'r2',
            'type': 'skill_create',
            'target': '.meept/skills/y/SKILL.md',
            'justification': '',
            'status': 'applied',
            'created_at': _now.toIso8601String(),
          },
        ],
      );
      final container = ProviderContainer(
        overrides: [
          sdkClientProvider.overrideWith((_) => client),
          attentionProvider.overrideWithValue([_feed('a')]),
        ],
      );
      addTearDown(container.dispose);

      await container.read(attentionSourcesProvider.notifier).load();
      final combined = container.read(combinedAttentionProvider);

      expect(combined.total, 3);
      expect(combined.countOf(AttentionOrigin.attention), 1);
      expect(combined.countOf(AttentionOrigin.memory), 1);
      expect(combined.countOf(AttentionOrigin.reflection), 1);
      expect(combined.memoryError, isNull);
      expect(combined.reflectionError, isNull);
      final memory = combined.rows.firstWhere(
        (r) => r.origin == AttentionOrigin.memory,
      );
      expect(memory.title, 'claim one');
      expect(memory.why, contains('confidence 0.90'));
      expect(client.queueCalls, 1);
    });

    test(
      'a failing side source is named, never thrown, and keeps the feed',
      () async {
        final client = _SourceStub(failQueue: true, failProposals: true);
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWith((_) => client),
            attentionProvider.overrideWithValue([_feed('a')]),
          ],
        );
        addTearDown(container.dispose);

        await container.read(attentionSourcesProvider.notifier).load();
        final combined = container.read(combinedAttentionProvider);

        expect(combined.memoryError, isNotNull);
        expect(combined.reflectionError, isNotNull);
        expect(combined.total, 1, reason: 'the feed still renders');
        expect(combined.rows.single.origin, AttentionOrigin.attention);
      },
    );

    test('concurrent loads join one in-flight request', () async {
      final client = _SourceStub();
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
      );
      addTearDown(container.dispose);

      final notifier = container.read(attentionSourcesProvider.notifier);
      await Future.wait([notifier.load(), notifier.load(), notifier.load()]);
      expect(client.queueCalls, 1);
      expect(client.proposalCalls, 1);
    });
  });

  // M5 + the LOW origin-failure defect. Pre-change this group cannot compile
  // (AttentionSources.claimsTotal / CombinedAttention.memoryTotal did not
  // exist); the behavioural RED for the malformed case is that the old loader
  // answered `claims = const []` with `memoryError == null`, i.e. a broken
  // origin read as an empty queue.
  group('memory disclosure (M5) + malformed origin (LOW)', () {
    test(
      'a truncated page reports the daemon total instead of hiding it',
      () async {
        final client = _SourceStub(
          claims: [for (var i = 0; i < 50; i++) _claimJson('c$i')],
          total: 60,
        );
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        await container.read(attentionSourcesProvider.notifier).load();
        final combined = container.read(combinedAttentionProvider);

        expect(combined.memoryShown, 50);
        expect(combined.memoryTotal, 60);
        expect(combined.memoryTruncated, isTrue);
        expect(
          container.read(attentionSourcesProvider).claimsTruncated,
          isTrue,
          reason: '60 pending, 50 loaded',
        );
        // One scannable page, not the whole backlog, on the poll path.
        expect(
          client.queueRequests.single.limit,
          AttentionSourcesNotifier.claimLimit,
        );
        expect(client.queueRequests.single.offset, 0);
      },
    );

    test('a complete page reports no truncation', () async {
      final client = _SourceStub(
        claims: [for (var i = 0; i < 3; i++) _claimJson('c$i')],
      );
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
      );
      addTearDown(container.dispose);

      await container.read(attentionSourcesProvider.notifier).load();
      final combined = container.read(combinedAttentionProvider);
      expect(combined.memoryShown, 3);
      expect(combined.memoryTotal, 3);
      expect(combined.memoryTruncated, isFalse);
    });

    test(
      'the whole backlog is reachable, paged (the show-all target)',
      () async {
        final client = _SourceStub(
          claims: [for (var i = 0; i < 260; i++) _claimJson('c$i')],
        );
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        final backlog = await container
            .read(attentionSourcesProvider.notifier)
            .loadClaimBacklog();

        expect(backlog.total, 260);
        expect(backlog.claims.length, 260, reason: 'every pending claim');
        expect(backlog.truncated, isFalse);
        expect(backlog.claims.last.id, 'c259', reason: 'the tail is reachable');
        // 200 + 60: the daemon clamps one page at 200.
        expect(client.queueRequests.length, 2);
        expect(
          client.queueRequests.first.limit,
          AttentionSourcesNotifier.backlogPageSize,
        );
        expect(client.queueRequests.last.offset, 200);
      },
    );

    test(
      'a malformed memory response is named and keeps the rows it had',
      () async {
        final client = _SourceStub(claims: [_claimJson('c1')]);
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        await container.read(attentionSourcesProvider.notifier).load();
        expect(container.read(combinedAttentionProvider).memoryShown, 1);

        // The daemon now answers a payload with no auto_claims list: the origin
        // is UNREADABLE, not empty.
        client.malformedQueue = true;
        await container
            .read(attentionSourcesProvider.notifier)
            .load(force: true);
        final combined = container.read(combinedAttentionProvider);

        expect(combined.memoryError, isNotNull);
        expect(combined.memoryError, contains('malformed'));
        expect(
          combined.memoryShown,
          1,
          reason: 'a broken origin keeps the rows it had instead of blanking',
        );
      },
    );

    test(
      'a malformed answer on the backlog read throws (surface names it)',
      () async {
        final client = _SourceStub(malformedQueue: true);
        final container = ProviderContainer(
          overrides: [sdkClientProvider.overrideWith((_) => client)],
        );
        addTearDown(container.dispose);

        await expectLater(
          container.read(attentionSourcesProvider.notifier).loadClaimBacklog(),
          throwsA(isA<StateError>()),
        );
      },
    );

    test('tab re-entry inside the poll window costs no requests', () async {
      final client = _SourceStub(claims: [_claimJson('c1')]);
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
      );
      addTearDown(container.dispose);

      final notifier = container.read(attentionSourcesProvider.notifier);
      await notifier.load();
      expect(client.queueCalls, 1);
      expect(client.proposalCalls, 1);

      // Re-entering the tab kicks load again immediately: cached.
      await notifier.load();
      expect(client.queueCalls, 1, reason: 'fresh load reused');
      expect(client.proposalCalls, 1);

      // A resolve FORCES: the row it cleared must leave.
      await notifier.load(force: true);
      expect(client.queueCalls, 2);
      expect(client.proposalCalls, 2);
    });

    test('a failed load is never cached', () async {
      final client = _SourceStub(failQueue: true);
      final container = ProviderContainer(
        overrides: [sdkClientProvider.overrideWith((_) => client)],
      );
      addTearDown(container.dispose);

      final notifier = container.read(attentionSourcesProvider.notifier);
      await notifier.load();
      expect(client.queueCalls, 1);
      await notifier.load();
      expect(client.queueCalls, 2, reason: 'retry, never serve a failure');
    });

    test(
      'B-07: project-scoped queue withholds daemon-wide side sources',
      () async {
        final client = _SourceStub(
          claims: [_claimJson('c1')],
          proposals: [
            {
              'id': 'r1',
              'type': 'skill_create',
              'target': '.meept/skills/x/SKILL.md',
              'justification': 'recurring',
              'status': 'pending',
              'created_at': _now.toIso8601String(),
            },
          ],
        );
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWith((_) => client),
            attentionProvider.overrideWithValue([_feed('a')]),
          ],
        );
        addTearDown(container.dispose);
        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'alpha',
          name: 'alpha',
        );
        await container.read(attentionSourcesProvider.notifier).load();

        final combined = container.read(combinedAttentionProvider);
        expect(combined.rows.map((r) => r.id).toList(), ['a']);
        expect(combined.total, 1);
        expect(combined.memoryShown, 0);
        expect(combined.daemonWideScopedOut, isTrue);
      },
    );

    test(
      'R1-13: project-scoped load() skips the memory/reflection fetches',
      () async {
        final client = _SourceStub(
          claims: [_claimJson('c1')],
          proposals: [
            {
              'id': 'r1',
              'type': 'skill_create',
              'target': '.meept/skills/x/SKILL.md',
              'justification': 'recurring',
              'status': 'pending',
              'created_at': _now.toIso8601String(),
            },
          ],
        );
        final container = ProviderContainer(
          overrides: [
            sdkClientProvider.overrideWith((_) => client),
            attentionProvider.overrideWithValue([_feed('a')]),
          ],
        );
        addTearDown(container.dispose);
        container.read(activeProjectProvider.notifier).state = const Project(
          id: 'alpha',
          name: 'alpha',
        );

        // Project scope: the side sources are withheld (B-07), so the loader
        // must not pay for `memory.reviewQueue` / reflection requests at all.
        await container.read(attentionSourcesProvider.notifier).load();
        await container
            .read(attentionSourcesProvider.notifier)
            .load(force: true);
        expect(client.queueCalls, 0);
        expect(client.proposalCalls, 0);

        // Leaving project scope (global) re-enables the fetch.
        container.read(activeProjectProvider.notifier).state = null;
        await container.read(attentionSourcesProvider.notifier).load();
        expect(client.queueCalls, 1);
        expect(client.proposalCalls, 1);
      },
    );
  });
}

/// Stub with the two side-source reads; everything else is the hermetic base.
///
/// Serves `memory.reviewQueue` the way the daemon does: `auto_claims` is ONE
/// page (limit/offset honored, clamped at 200 like the real handler) and
/// `total` is the pending count above it — so the disclosure and backlog paths
/// are exercised against the real shape, not a flattened list.
class _SourceStub extends HermeticSdkClient {
  _SourceStub({
    this.claims = const [],
    this.proposals = const [],
    this.failQueue = false,
    this.failProposals = false,
    this.total,
    this.malformedQueue = false,
  });

  final List<Map<String, dynamic>> claims;
  final List<Map<String, dynamic>> proposals;
  final bool failQueue;
  final bool failProposals;

  /// Reported pending count; null => the page length (a complete queue).
  final int? total;

  /// Answers a payload with NO `auto_claims` list (the malformed shape).
  bool malformedQueue;

  int queueCalls = 0;
  int proposalCalls = 0;

  /// Every review-queue request, in order (limit + offset as asked).
  final List<({int limit, int offset})> queueRequests = [];

  @override
  Future<Map<String, dynamic>> listMemoryReviewQueue({
    int limit = 50,
    int offset = 0,
  }) async {
    queueCalls++;
    queueRequests.add((limit: limit, offset: offset));
    if (failQueue) throw StateError('memory.reviewQueue unavailable');
    if (malformedQueue) {
      // No auto_claims key at all: the origin is unreadable, not empty.
      return const {
        'total': 7,
        'pending_decisions': <dynamic>[],
        'pending_predictions': <dynamic>[],
      };
    }
    final page = limit <= 0
        ? claims
        : claims.skip(offset).take(limit).toList(growable: false);
    return {'auto_claims': page, 'total': total ?? claims.length};
  }

  @override
  Future<List<Map<String, dynamic>>> getReflectionProposalsRaw() async {
    proposalCalls++;
    if (failProposals) throw StateError('reflection unavailable');
    return proposals;
  }
}

/// One claim JSON in the daemon's `memory.reviewQueue` shape.
Map<String, dynamic> _claimJson(String id) => {
  'id': id,
  'content': 'claim $id content',
  'category': 'testing',
  'metadata': {'status': 'auto', 'confidence': 0.8},
  'created_at': _now.toIso8601String(),
};
