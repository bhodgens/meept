// Session-collections models (plan 20261228-collections, master C1/C4/C5).
//
// Plain Dart (no freezed/build_runner) so the generated api_models.dart stays
// untouched. Wire keys mirror the daemon Collection JSON:
//   id, owner_id, name, description, created_at, updated_at, member_ids,
//   automation_ids
// and CollectionMember:
//   collection_id, session_id, position, note, added_at, added_by
library;

/// One session collection (master C1/C4).
class Collection {
  const Collection({
    required this.id,
    required this.name,
    this.description = '',
    this.ownerId = '',
    this.createdAt,
    this.updatedAt,
    this.memberIds = const <String>[],
    this.automationIds = const <String>[],
  });

  final String id;
  final String name;
  final String description;
  final String ownerId;
  final DateTime? createdAt;
  final DateTime? updatedAt;
  final List<String> memberIds;
  final List<String> automationIds;

  factory Collection.fromJson(Map<String, dynamic> json) {
    final rawMembers = json['member_ids'];
    final members = rawMembers is List
        ? rawMembers
              .where((e) => e != null)
              .map((e) => '$e')
              .where((e) => e.isNotEmpty)
              .toList(growable: false)
        : const <String>[];
    final rawAutomations = json['automation_ids'];
    final automations = rawAutomations is List
        ? rawAutomations
              .where((e) => e != null)
              .map((e) => '$e')
              .where((e) => e.isNotEmpty)
              .toList(growable: false)
        : const <String>[];
    return Collection(
      id: '${json['id'] ?? ''}',
      name: '${json['name'] ?? ''}',
      description: '${json['description'] ?? ''}',
      ownerId: '${json['owner_id'] ?? ''}',
      createdAt: _parseTime(json['created_at']),
      updatedAt: _parseTime(json['updated_at']),
      memberIds: members,
      automationIds: automations,
    );
  }

  Map<String, dynamic> toJson() => <String, dynamic>{
    'id': id,
    'owner_id': ownerId,
    'name': name,
    'description': description,
    'created_at': createdAt?.toUtc().toIso8601String() ?? '',
    'updated_at': updatedAt?.toUtc().toIso8601String() ?? '',
    'member_ids': List<String>.of(memberIds),
    'automation_ids': List<String>.of(automationIds),
  };

  Collection copyWith({
    String? id,
    String? name,
    String? description,
    String? ownerId,
    DateTime? createdAt,
    DateTime? updatedAt,
    List<String>? memberIds,
    List<String>? automationIds,
  }) {
    return Collection(
      id: id ?? this.id,
      name: name ?? this.name,
      description: description ?? this.description,
      ownerId: ownerId ?? this.ownerId,
      createdAt: createdAt ?? this.createdAt,
      updatedAt: updatedAt ?? this.updatedAt,
      memberIds: memberIds ?? this.memberIds,
      automationIds: automationIds ?? this.automationIds,
    );
  }

  bool containsSession(String sessionId) => memberIds.contains(sessionId);

  bool containsAutomation(String automationId) =>
      automationIds.contains(automationId);
}

/// One membership row of a collection (C1 CollectionMember).
class CollectionMember {
  const CollectionMember({
    required this.collectionId,
    required this.sessionId,
    this.position = 0,
    this.note = '',
    this.addedAt,
    this.addedBy = '',
  });

  final String collectionId;
  final String sessionId;
  final int position;
  final String note;
  final DateTime? addedAt;
  final String addedBy;

  factory CollectionMember.fromJson(Map<String, dynamic> json) {
    final rawPos = json['position'];
    final pos = rawPos is int
        ? rawPos
        : (rawPos is num ? rawPos.toInt() : int.tryParse('$rawPos') ?? 0);
    return CollectionMember(
      collectionId: '${json['collection_id'] ?? ''}',
      sessionId: '${json['session_id'] ?? ''}',
      position: pos,
      note: '${json['note'] ?? ''}',
      addedAt: _parseTime(json['added_at']),
      addedBy: '${json['added_by'] ?? ''}',
    );
  }

  Map<String, dynamic> toJson() => <String, dynamic>{
    'collection_id': collectionId,
    'session_id': sessionId,
    'position': position,
    'note': note,
    'added_at': addedAt?.toUtc().toIso8601String() ?? '',
    'added_by': addedBy,
  };
}

/// Effective session-aging policy for the read-only policy row and derived
/// state text (master C2/C5). Defaults: keep_hot_days 90, never_archive_hot
/// true, roll_together true.
class SessionAgingPolicy {
  const SessionAgingPolicy({
    this.keepHotDays = 90,
    this.neverArchiveHot = true,
    this.rollTogether = true,
  });

  final int keepHotDays;
  final bool neverArchiveHot;
  final bool rollTogether;

  /// Decode the `session.aging` block out of the decoded main config map,
  /// applying the C2 defaults for absent/typed-wrong keys.
  factory SessionAgingPolicy.fromConfig(Map<String, dynamic> config) {
    final session = config['session'];
    final aging = session is Map ? session['aging'] : null;
    if (aging is! Map) return const SessionAgingPolicy();
    final rawDays = aging['keep_hot_days'];
    final int days;
    if (rawDays is num && rawDays.toInt() > 0) {
      days = rawDays.toInt();
    } else if (rawDays is String && (int.tryParse(rawDays) ?? 0) > 0) {
      days = int.parse(rawDays);
    } else {
      days = 90;
    }
    final rawNever = aging['never_archive_hot'];
    final never = rawNever is bool ? rawNever : true;
    final rawRoll = aging['roll_together'];
    final roll = rawRoll is bool ? rawRoll : true;
    return SessionAgingPolicy(
      keepHotDays: days,
      neverArchiveHot: never,
      rollTogether: roll,
    );
  }
}

DateTime? _parseTime(Object? raw) {
  if (raw is String && raw.isNotEmpty) return DateTime.tryParse(raw);
  return null;
}

/// Derived collection state string (master C5).
///
/// When the effective `never_archive_hot` is true this is exactly
/// `hot · never archived`; otherwise `hot until <last_activity + keep_hot_days>`
/// (yyyy-mm-dd), derived from the collection's member session timestamps.
String collectionDerivedState({
  required Collection collection,
  required SessionAgingPolicy policy,
  Map<String, DateTime> memberActivity = const {},
}) {
  if (policy.neverArchiveHot) return 'hot · never archived';
  DateTime? latest;
  for (final id in collection.memberIds) {
    final at = memberActivity[id];
    if (at == null) continue;
    if (latest == null || at.isAfter(latest)) latest = at;
  }
  latest ??= collection.updatedAt ?? collection.createdAt;
  final base = latest ?? DateTime.now();
  final hotUntil = base.add(Duration(days: policy.keepHotDays));
  final y = hotUntil.year.toString().padLeft(4, '0');
  final m = hotUntil.month.toString().padLeft(2, '0');
  final d = hotUntil.day.toString().padLeft(2, '0');
  return 'hot until $y-$m-$d';
}
