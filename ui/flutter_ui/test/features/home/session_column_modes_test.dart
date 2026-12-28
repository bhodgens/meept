// Session-citizens column modes + automation join (decisions A and C1,
// 2026-12-28). Pure-logic pins: grouping modes, mode parsing/persistence
// labels, owner extraction, and the automation-to-project join.
import 'package:flutter_test/flutter_test.dart';
import 'package:meept_ui/core/session_steer.dart';
import 'package:meept_ui/features/home/widgets/session_column.dart';
import 'package:meept_ui/models/api_models.dart';

Session _s(
  String id, {
  String? title,
  String origin = '',
  String employeeId = '',
  String? projectId,
  String? projectPath,
  List<String> agents = const [],
  DateTime? at,
}) => Session(
  id: id,
  title: title ?? id,
  createdAt: at ?? DateTime(2026, 12, 28, 10),
  lastActivity: at ?? DateTime(2026, 12, 28, 10),
  origin: origin,
  employeeId: employeeId,
  projectId: projectId,
  projectPath: projectPath,
  agents: agents,
);

void main() {
  group('session column mode parsing', () {
    test('unknown or null parses to identity feed', () {
      expect(sessionColumnModeFromString(null), SessionColumnMode.identityFeed);
      expect(sessionColumnModeFromString(''), SessionColumnMode.identityFeed);
      expect(
        sessionColumnModeFromString('bogus'),
        SessionColumnMode.identityFeed,
      );
    });

    test('lanes and project values round-trip', () {
      expect(sessionColumnModeFromString('lanes'), SessionColumnMode.lanes);
      expect(sessionColumnModeToPref(SessionColumnMode.lanes), 'lanes');
      expect(
        sessionColumnModeFromString('project_only'),
        SessionColumnMode.projectOnly,
      );
      expect(
        sessionColumnModeToPref(SessionColumnMode.projectOnly),
        'project_only',
      );
      expect(
        sessionColumnModeToPref(SessionColumnMode.identityFeed),
        'identity_feed',
      );
    });

    test('labels are lowercase', () {
      expect(
        sessionColumnModeLabel(SessionColumnMode.identityFeed),
        'identity feed',
      );
      expect(sessionColumnModeLabel(SessionColumnMode.lanes), 'three lanes');
      expect(
        sessionColumnModeLabel(SessionColumnMode.projectOnly),
        'project only',
      );
    });
  });

  group('identity feed grouping', () {
    test('splits employee-origin sessions into emp:<owner> groups', () {
      final sessions = [
        _s('p1', projectId: 'proj-a', projectPath: '/repo/alpha'),
        _s(
          'a1',
          origin: 'agent',
          agents: ['scout'],
          projectId: 'proj-a',
          projectPath: '/repo/alpha',
        ),
        _s('emp-sess-eve', origin: 'employee', employeeId: 'eve'),
        _s('emp-2', origin: 'employee', employeeId: 'rex'),
      ];
      final groups = groupSessionsByIdentityFeed(
        sessions,
        agentNames: const {'eve': 'Eve', 'rex': 'Rex'},
      );
      final empGroups = groups
          .where((g) => g.kind == SessionGroupKind.employee)
          .toList();
      expect(empGroups.map((g) => g.projectKey).toSet(), {
        'emp:eve',
        'emp:rex',
      });
      expect(
        empGroups.firstWhere((g) => g.projectKey == 'emp:eve').label,
        'eve',
      );

      final projGroups = groups
          .where((g) => g.kind == SessionGroupKind.project)
          .toList();
      expect(projGroups.single.sessions.map((s) => s.id).toSet(), {'p1', 'a1'});
    });
  });

  group('projects lane grouping', () {
    test('excludes employee and agent origins', () {
      final sessions = [
        _s('p1', projectId: 'proj-a', projectPath: '/repo/alpha'),
        _s(
          'a1',
          origin: 'agent',
          agents: ['scout'],
          projectId: 'proj-a',
          projectPath: '/repo/alpha',
        ),
        _s('emp-sess-eve', origin: 'employee', employeeId: 'eve'),
      ];
      final groups = groupSessionsForProjectsLane(sessions);
      expect(groups.single.sessions.map((s) => s.id).toList(), ['p1']);
    });
  });

  group('steer model helpers', () {
    test('voice and agent origins are read-only; employee is steerable', () {
      expect(isReadOnlySession(_s('v', origin: 'voice')), isTrue);
      expect(isReadOnlySession(_s('a', origin: 'agent')), isTrue);
      expect(isReadOnlySession(_s('e', origin: 'employee')), isFalse);
      expect(isReadOnlySession(_s('g', origin: 'gui')), isFalse);
      final legacy = _s('');
      expect(isReadOnlySession(legacy), isFalse);
    });

    test('origin chip and owner id extraction', () {
      expect(sessionOriginChip(_s('x', origin: 'voice')), 'voice');
      expect(sessionOriginChip(_s('x', origin: 'employee')), 'employee');
      expect(sessionOriginChip(_s('x', origin: 'gui')), '');
      expect(sessionOwnerId(_s('emp-sess-eve', origin: 'employee')), 'eve');
      expect(
        sessionOwnerId(_s('v', origin: 'voice', employeeId: 'eve')),
        'eve',
      );
      expect(
        sessionOwnerId(_s('a', origin: 'agent', agents: ['scout'])),
        'scout',
      );
    });
  });

  group('automation-to-project join (C1)', () {
    test('matches by session_root path or target session id', () {
      final group = groupSessionsByIdentityFeed([
        _s('s1', projectId: 'proj-a', projectPath: '/repo/alpha'),
      ]).single;
      final jobs = [
        AutomationJobView(
          id: 'j1',
          name: 'nightly triage',
          schedule: 'daily',
          sessionRoot: '/repo/alpha/',
        ),
        AutomationJobView(
          id: 'j2',
          name: 'targeted',
          schedule: 'hourly',
          targetSessionId: 's1',
        ),
        AutomationJobView(
          id: 'j3',
          name: 'other project',
          schedule: 'daily',
          sessionRoot: '/repo/beta',
        ),
      ];
      final matched = automationsForProjectGroup(group, jobs);
      expect(matched.map((j) => j.id).toSet(), {'j1', 'j2'});
    });

    test('employee groups never carry automations', () {
      final group = SessionProjectGroup(
        projectKey: 'emp:eve',
        label: 'eve',
        sessions: [_s('emp-sess-eve', origin: 'employee')],
        kind: SessionGroupKind.employee,
      );
      final jobs = [
        AutomationJobView(
          id: 'j1',
          name: 'x',
          schedule: '',
          targetSessionId: 'emp-sess-eve',
        ),
      ];
      expect(automationsForProjectGroup(group, jobs), isEmpty);
    });
  });
}
