// Wire-shape pins for the changes models.
//
// The pending-changes / changes-journal surfaces moved into the drawer's
// changes tab when the duplicate `changes` tool panel retired (2026-12-30), but
// the MODELS stayed here — and they are the only place the journal's optional
// terminal markers are interpreted. `ChangeJournalEntry.terminal` decides
// whether the surface offers a revert action at all, so a wrong read of the
// wire (a `reverted` flag ignored, a `superseded` status silently treated as
// live) would put a revert button on an entry that cannot be reverted.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/features/changes/changes_models.dart';

void main() {
  group('PendingChange.fromJson', () {
    test('reads the registry shape and tolerates missing fields', () {
      final change = PendingChange.fromJson({
        'id': 'chg-1',
        'file_path': 'lib/a.dart',
        'diff': '@@ -1 +1 @@\n-a\n+b',
        'created_at': '2026-12-30T08:00:00Z',
        'expires_at': '2026-12-30T08:30:00Z',
      });
      expect(change.id, 'chg-1');
      expect(change.filePath, 'lib/a.dart');
      expect(change.diff, contains('@@'));
      expect(change.createdAt, DateTime.utc(2026, 12, 30, 8));
      expect(change.expiresAt, DateTime.utc(2026, 12, 30, 8, 30));

      final bare = PendingChange.fromJson(const {});
      expect(bare.id, '');
      expect(bare.filePath, '');
      expect(bare.diff, '');
      expect(bare.createdAt, isNull);
    });
  });

  group('ChangeJournalEntry.fromJson', () {
    Map<String, dynamic> wire({
      String id = 'j-1',
      String sessionId = 'sess-1',
      String appliedAt = '2026-12-30T15:12:00.000Z',
      List<String> changeIds = const ['chg-1'],
      int preImageSize = 512,
      Map<String, dynamic> extra = const {},
    }) => {
      'id': id,
      'session_id': sessionId,
      'file_path': 'lib/a.dart',
      'post_sha': 'abcdef1234567890',
      'applied_at': appliedAt,
      'change_ids': changeIds,
      'pre_image_size': preImageSize,
      ...extra,
    };

    test(
      'reads the journalListItem shape as an accepted, revertable entry',
      () {
        final entry = ChangeJournalEntry.fromJson(wire());
        expect(entry.id, 'j-1');
        expect(entry.sessionId, 'sess-1');
        expect(entry.filePath, 'lib/a.dart');
        expect(entry.postSha, 'abcdef1234567890');
        expect(entry.appliedAt, DateTime.utc(2026, 12, 30, 15, 12));
        expect(entry.changeIds, ['chg-1']);
        expect(entry.preImageSize, 512);
        // The list endpoint carries no status: the row reads as accepted and
        // offers its revert.
        expect(entry.statusWord, 'accepted');
        expect(entry.terminal, isFalse);
      },
    );

    test('a missing session stays empty (the surface then omits it)', () {
      final entry = ChangeJournalEntry.fromJson(wire(sessionId: ''));
      expect(entry.sessionId, '');
      expect(entry.terminal, isFalse);
    });

    test('a reverted flag or timestamp reads as terminal', () {
      final flagged = ChangeJournalEntry.fromJson(
        wire(extra: {'reverted': true}),
      );
      expect(flagged.statusWord, 'reverted');
      expect(flagged.terminal, isTrue);

      final stamped = ChangeJournalEntry.fromJson(
        wire(extra: {'reverted_at': '2026-12-30T16:00:00Z'}),
      );
      expect(stamped.statusWord, 'reverted');
      expect(stamped.revertedAt, DateTime.utc(2026, 12, 30, 16));
      expect(stamped.terminal, isTrue);
    });

    test('a closed status word reads as terminal; a live one does not', () {
      for (final closed in ['reverted', 'expired', 'superseded', 'failed']) {
        final entry = ChangeJournalEntry.fromJson(
          wire(extra: {'status': closed}),
        );
        expect(
          entry.terminal,
          isTrue,
          reason: '$closed must not be revertable',
        );
        expect(entry.statusWord, closed);
      }
      final accepted = ChangeJournalEntry.fromJson(
        wire(extra: {'status': 'accepted'}),
      );
      expect(accepted.terminal, isFalse);
      expect(accepted.statusWord, 'accepted');
    });

    test('change_ids of the wrong type degrade to an empty list', () {
      final entry = ChangeJournalEntry.fromJson(wire(changeIds: const []));
      expect(entry.changeIds, isEmpty);
      final junk = ChangeJournalEntry.fromJson({
        ...wire(),
        'change_ids': 'not-a-list',
      });
      expect(junk.changeIds, isEmpty);
    });
  });
}
