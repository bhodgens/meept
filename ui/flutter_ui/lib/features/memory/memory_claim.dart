/// One auto-claim offered to a human for a promote/reject verdict.
///
/// Shape comes from the `memory.reviewQueue` RPC the TUI review modal,
/// `meept memory review` and the overwatch attention queue (the review panel
/// that used to consume it retired on 2026-12-30) all call: `{id, content,
/// type, category, metadata{status, confidence}, created_at}`. Only the fields
/// the overwatch attention queue renders are parsed — the paginated reader
/// keeps the raw map.
///
/// `created_at` is OPTIONAL: older daemon payloads omit it, and the merged
/// queue sorts a timestamp-less claim last (the attention render says so)
/// rather than inventing an age.
class MemoryClaim {
  final String id;
  final String content;
  final String category;

  /// `metadata.confidence`, null when the daemon omitted it.
  final double? confidence;

  /// `metadata.status` (falling back to a top-level `status`); '' when the
  /// payload carries neither.
  final String status;

  final DateTime? createdAt;

  const MemoryClaim({
    required this.id,
    required this.content,
    this.category = '',
    this.confidence,
    this.status = '',
    this.createdAt,
  });

  factory MemoryClaim.fromJson(Map<String, dynamic> json) {
    final metadata =
        (json['metadata'] as Map?)?.cast<String, dynamic>() ??
        const <String, dynamic>{};
    final createdRaw = json['created_at'];
    return MemoryClaim(
      id: '${json['id'] ?? ''}',
      content: '${json['content'] ?? ''}',
      category: '${json['category'] ?? ''}',
      confidence: (metadata['confidence'] as num?)?.toDouble(),
      status: '${metadata['status'] ?? json['status'] ?? ''}',
      createdAt: createdRaw is String ? DateTime.tryParse(createdRaw) : null,
    );
  }

  /// The one-line context the attention card prints under the claim.
  String get detail {
    final parts = <String>[
      if (category.isNotEmpty) category.toLowerCase(),
      if (confidence != null) 'confidence ${confidence!.toStringAsFixed(2)}',
    ];
    return parts.isEmpty ? 'auto-claim' : 'auto-claim · ${parts.join(' · ')}';
  }
}
