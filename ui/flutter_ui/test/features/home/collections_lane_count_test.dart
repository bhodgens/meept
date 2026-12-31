// R1-11 (bughunt 2026-12-31 iter-2): the collections-lane count label must
// disclose a partial member count for the singular case too — a 1-member
// collection whose member is not on the fetched session page reads
// `showing 0 of 1 session`, never a bare `1 session`.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/home/widgets/collections_lane.dart';
import 'package:meept_ui/models/collection.dart';

Collection _collection(
  String id, {
  List<String> members = const [],
  List<String> automations = const [],
}) => Collection(
  id: id,
  name: id,
  memberIds: members,
  automationIds: automations,
);

void main() {
  test(
    'R1-11: singular member count discloses when its member is not shown',
    () {
      final one = _collection('one', members: const ['s1']);
      expect(
        collectionCountLabel(one, 1),
        '1 session',
        reason: 'fully shown singular stays bare',
      );
      expect(
        collectionCountLabel(one, 0),
        'showing 0 of 1 session',
        reason: 'R1-11: 1-member collection off the hot page discloses',
      );
    },
  );

  test('plural counts keep the existing label + disclosure', () {
    final many = _collection(
      'many',
      members: const ['s1', 's2', 's3'],
      automations: const ['a1'],
    );
    expect(collectionCountLabel(many, 3), '3 sessions · 1 automation');
    expect(
      collectionCountLabel(many, 1),
      'showing 1 of 3 sessions · 1 automation',
    );
  });

  test('empty collection stays plural without a disclosure', () {
    expect(collectionCountLabel(_collection('empty'), 0), '0 sessions');
  });
}
