/// Pinned usage-rollup contract (plans/20261226-plans-projects-overview
/// leaf 01): `GET /api/v1/usage/rollup?project_id=&days=30`.
///
/// Plain parse (no freezed codegen needed — every field optional with an
/// honest zero default so a partial daemon payload can never throw):
/// a MISSING or 404 endpoint is represented by [UsageRollup.unavailable],
/// which the surface renders as visible zeros + 'usage data unavailable',
/// never as fabricated data.
library;

/// One per-plan usage bucket of the rollup. [viaSessionTokens] /
/// [viaSessionCostUsd] carry the session-fallback heuristic portion
/// (call session matched the plan's source_session, no task attribution):
/// already included in [tokens]/[costUsd], surfaced separately so the UI
/// can label it as heuristic rather than proof.
class UsagePlanBucket {
  final String planId;
  final int tokens;
  final double costUsd;
  final int viaSessionTokens;
  final double viaSessionCostUsd;
  final List<UsageDay> days;

  const UsagePlanBucket({
    required this.planId,
    this.tokens = 0,
    this.costUsd = 0,
    this.viaSessionTokens = 0,
    this.viaSessionCostUsd = 0,
    this.days = const [],
  });

  static UsagePlanBucket fromJson(Map<String, dynamic> json) {
    return UsagePlanBucket(
      planId: json['plan_id'] as String? ?? '',
      tokens: (json['tokens'] as num?)?.toInt() ?? 0,
      costUsd: (json['cost_usd'] as num?)?.toDouble() ?? 0,
      viaSessionTokens: (json['via_session_tokens'] as num?)?.toInt() ?? 0,
      viaSessionCostUsd:
          (json['via_session_cost_usd'] as num?)?.toDouble() ?? 0,
      days: UsageDay.listFromJson(json['days']),
    );
  }
}

/// One day slice: `{"date":"YYYY-MM-DD","tokens":i,"cost_usd":f}`.
class UsageDay {
  final String date;
  final int tokens;
  final double costUsd;

  const UsageDay({required this.date, this.tokens = 0, this.costUsd = 0});

  static UsageDay? tryParse(Object? raw) {
    if (raw is! Map) return null;
    final date = raw['date'];
    if (date is! String || date.isEmpty) return null;
    return UsageDay(
      date: date,
      tokens: (raw['tokens'] as num?)?.toInt() ?? 0,
      costUsd: (raw['cost_usd'] as num?)?.toDouble() ?? 0,
    );
  }

  static List<UsageDay> listFromJson(Object? raw) {
    if (raw is! List) return const [];
    return raw.map(UsageDay.tryParse).whereType<UsageDay>().toList();
  }
}

/// Parsed rollup envelope. [available] false = endpoint missing/errored
/// with no usable payload (all zeros, [UsageRollup.note] set).
class UsageRollup {
  final bool available;
  final List<UsagePlanBucket> plans;
  final int totalTokens;
  final double totalCostUsd;
  final String windowFrom;
  final String windowTo;
  final UsageBucket unattributed;
  final String note;

  const UsageRollup({
    required this.available,
    this.plans = const [],
    this.totalTokens = 0,
    this.totalCostUsd = 0,
    this.windowFrom = '',
    this.windowTo = '',
    this.unattributed = const UsageBucket(),
    this.note = '',
  });

  /// The honest empty shape for a daemon that does not serve the
  /// endpoint yet (404 / error / empty payload).
  static const unavailable = UsageRollup(
    available: false,
    note: 'usage data unavailable',
  );

  static UsageRollup fromJson(Map<String, dynamic> json) {
    final plansRaw = json['plans'];
    final buckets = <UsagePlanBucket>[];
    if (plansRaw is List) {
      for (final item in plansRaw) {
        if (item is Map) {
          buckets.add(
            UsagePlanBucket.fromJson(Map<String, dynamic>.from(item)),
          );
        }
      }
    }
    final totals = json['totals'];
    int totalTokens = 0;
    double totalCost = 0;
    if (totals is Map) {
      totalTokens = (totals['tokens'] as num?)?.toInt() ?? 0;
      totalCost = (totals['cost_usd'] as num?)?.toDouble() ?? 0;
    }
    final window = json['window'];
    String from = '';
    String to = '';
    if (window is Map) {
      from = window['from'] as String? ?? '';
      to = window['to'] as String? ?? '';
    }
    return UsageRollup(
      available: true,
      plans: buckets,
      totalTokens: totalTokens,
      totalCostUsd: totalCost,
      windowFrom: from,
      windowTo: to,
      unattributed: UsageBucket.fromJson(json['unattributed']),
    );
  }

  /// Per-plan tokens for [planId] (zero when absent).
  int tokensFor(String planId) {
    for (final b in plans) {
      if (b.planId == planId) return b.tokens;
    }
    return 0;
  }

  /// Per-plan cost for [planId] (zero when absent).
  double costFor(String planId) {
    for (final b in plans) {
      if (b.planId == planId) return b.costUsd;
    }
    return 0;
  }

  /// Per-plan session-fallback tokens for [planId] (heuristic portion,
  /// already inside [tokensFor]; zero when absent).
  int viaSessionTokensFor(String planId) {
    for (final b in plans) {
      if (b.planId == planId) return b.viaSessionTokens;
    }
    return 0;
  }

  /// Per-plan session-fallback cost for [planId] (heuristic portion,
  /// already inside [costFor]; zero when absent).
  double viaSessionCostFor(String planId) {
    for (final b in plans) {
      if (b.planId == planId) return b.viaSessionCostUsd;
    }
    return 0;
  }

  /// Per-plan daily slices for [planId] (empty when absent).
  List<UsageDay> daysFor(String planId) {
    for (final b in plans) {
      if (b.planId == planId) return b.days;
    }
    return const [];
  }
}

/// Totals-shaped bucket (also used for `unattributed`).
class UsageBucket {
  final int tokens;
  final double costUsd;
  final List<UsageDay> days;

  const UsageBucket({this.tokens = 0, this.costUsd = 0, this.days = const []});

  static UsageBucket fromJson(Object? raw) {
    if (raw is! Map) return const UsageBucket();
    return UsageBucket(
      tokens: (raw['tokens'] as num?)?.toInt() ?? 0,
      costUsd: (raw['cost_usd'] as num?)?.toDouble() ?? 0,
      days: UsageDay.listFromJson(raw['days']),
    );
  }
}
