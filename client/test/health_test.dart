import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/health.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/health.dart';
import 'package:amax_vms/screens/integrations.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/health.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/command_palette.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'keyboard_test.dart' show paletteBox, press;
import 'settings_test.dart' show FakeAdmin;
import 'shell_test.dart' show setSize;

/// A time [d] before now, as the server sends it.
String ago(Duration d) => DateTime.now().subtract(d).toUtc().toIso8601String();

Map<String, dynamic> problem(
  String key,
  String severity,
  String area,
  String title, {
  String detail = '',
  int camera = 0,
  int integration = 0,
  int access = 0,
  Duration? since,
}) => {
  'key': key,
  'severity': severity,
  'area': area,
  'title': title,
  'detail': detail,
  'camera_id': ?(camera == 0 ? null : camera),
  'integration_id': ?(integration == 0 ? null : integration),
  'access_system_id': ?(access == 0 ? null : access),
  'since': ?(since == null ? null : ago(since)),
};

final cameraOffline = problem(
  'camera.offline:1',
  'critical',
  'cameras',
  'Front is offline',
  detail: 'Its video isn\'t arriving. Check its power and network cable.',
  camera: 1,
  since: const Duration(minutes: 5),
);
final panelSilent = problem(
  'integration.silent:1',
  'warning',
  'integrations',
  'Fire panel is silent',
  detail: 'Nothing came for over 60 minutes. Check the panel\'s printer port.',
  integration: 1,
  since: const Duration(hours: 2),
);
final gateDown = problem(
  'access.disconnected:1',
  'warning',
  'access',
  'Front gate is not connected',
  access: 1,
);
final acsSilent = problem(
  'access.silent:2',
  'warning',
  'access',
  'Main ACS has gone quiet',
  detail: 'Nothing has come from it for 2 hours.',
  access: 2,
  since: const Duration(hours: 1),
);

/// The server's clock jumped ahead: an admin can say the new time is
/// right (with [actions]).
Map<String, dynamic> clockJumped({List<String> actions = const []}) => {
  ...problem(
    'storage.clock',
    'critical',
    'storage',
    'The server\'s clock jumped ahead',
    detail:
        'It moved 2 days further than the time that passed, so recordings '
        'would look older than they are. Old recordings are not deleted for '
        'now.',
    since: const Duration(minutes: 20),
  ),
  'actions': ?(actions.isEmpty ? null : actions),
};

final noBackup = problem(
  'backup.none',
  'warning',
  'backup',
  'The settings were never backed up',
);

/// The overview in the F4 contract, with [problems] and a status worked
/// out from them.
Map<String, dynamic> overviewJson({
  List<Map<String, dynamic>> problems = const [],
}) => {
  'status': problems.any((p) => p['severity'] == 'critical')
      ? 'critical'
      : problems.isEmpty
      ? 'ok'
      : 'warning',
  'checked_at': ago(Duration.zero),
  'problems': problems,
  'cameras': {
    'total': 2,
    'online': 1,
    'offline': 1,
    'recording': 0,
    'not_recording': 2,
    'recording_off': 0,
  },
  'storage': {
    'available': true,
    'total': 1000000000000,
    'free': 400000000000,
    'min_free': 50000000000,
    'recordings_bytes': 500000000000,
    'per_day': 20000000000,
    'days_held_estimate': 42,
    'retention_target_days': 30,
    'retention_met': true,
  },
  'integrations': [
    {
      'id': 1,
      'name': 'Fire panel',
      'kind': 'serial',
      'point_kind': 'smoke',
      'state': 'silent',
      'last_message_at': ago(const Duration(hours: 2)),
      'silent_minutes': 60,
    },
    {
      'id': 2,
      'name': 'Tills',
      'kind': 'http',
      'point_kind': '',
      'state': 'connected',
      'last_message_at': null,
      'silent_minutes': 0,
    },
  ],
  'access_systems': [
    {
      'id': 1,
      'name': 'Front gate',
      'kind': '2n',
      'state': 'disconnected',
      'last_event_at': null,
      'last_contact_at': null,
      'error': 'connection refused',
    },
  ],
  'media_server': {
    'installed': true,
    'running': true,
    'checked_at': ago(Duration.zero),
    'down_since': null,
    'restarts': 0,
  },
  'certificate': {'expires_at': '2027-06-01T00:00:00Z'},
  'last_backup_at': null,
  'ai': {
    'runtime': 'onnxruntime 1.23.2',
    'device': 'cpu',
    'accelerated': false,
  },
  'server': {'version': '0.19.0', 'started_at': ago(const Duration(days: 3))},
};

/// A server's health overview, counting each check.
class FakeHealth implements HealthSource {
  FakeHealth([List<Map<String, dynamic>> problems = const []])
    : answer = overviewJson(problems: problems);

  Map<String, dynamic> answer;
  Object? failWith;
  int loads = 0;

  /// Each "the new time is right" sent, as "password/code".
  final accepted = <String>[];

  /// What it answers to one: null to take it (asking for the password
  /// first, as the server does), or an error to throw.
  Object? acceptFails;

  /// The overview after the new time is taken.
  Map<String, dynamic>? afterAccept;

  @override
  Future<void> acceptClock({String password = '', String code = ''}) async {
    accepted.add('$password/$code');
    if (acceptFails case final e?) throw e;
    if (password != 'right') {
      throw PasswordRequired(
        403,
        password.isEmpty
            ? 'enter your password to say the new time is right'
            : 'wrong password',
      );
    }
    if (afterAccept case final a?) answer = a;
  }

  /// Holds each check until completed, when set.
  Completer<void>? gate;

  @override
  Future<HealthOverview> healthOverview() async {
    loads++;
    if (gate case final g?) await g.future;
    if (failWith case final e?) throw e;
    return HealthOverview.fromJson(answer);
  }
}

VmsEvent healthEvent(String type, {int camera = 0}) => VmsEvent(
  id: '$type-$camera',
  type: type,
  at: DateTime.now(),
  cameraId: camera,
  data: const {'key': 'camera.offline:1', 'area': 'cameras'},
);

Future<Board> loadedBoard() async {
  final board = Board(FakeSource());
  await board.refresh();
  return board;
}

Finder indicatorText(String text) => find.descendant(
  of: find.byKey(const ValueKey('health indicator')),
  matching: find.text(text),
);

Future<void> pumpShell(
  WidgetTester tester,
  Board board,
  HealthSource health, {
  String role = 'operator',
  Size size = const Size(1300, 900),
  AdminSource? admin,
}) async {
  setSize(tester, size);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: HomeShell(
        board: board,
        views: Views.starter([1]),
        user: User(id: 2, username: 'sam', role: role),
        onLogout: () {},
        theme: ThemeChoice(),
        health: health,
        admin: admin,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// The System health page on its own, with what each action opened.
Future<List<String>> pumpPage(
  WidgetTester tester,
  HealthWatch watch, {
  bool admin = false,
  Size size = const Size(1300, 1400),
}) async {
  setSize(tester, size);
  final opened = <String>[];
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: HealthPage(
        watch: watch,
        openCamera: (_, id) => opened.add('camera $id'),
        openIntegrations: admin ? (_) => opened.add('integrations') : null,
        openAccessSystems: admin ? (_) => opened.add('access') : null,
        openBackup: admin ? (_) => opened.add('backup') : null,
      ),
    ),
  );
  await tester.pumpAndSettle();
  return opened;
}

void main() {
  group('the overview', () {
    test('reads every part of the contract', () {
      final o = HealthOverview.fromJson(
        overviewJson(problems: [panelSilent, cameraOffline]),
      );
      expect(o.serverStatus, HealthLevel.critical);
      expect(o.level, HealthLevel.critical);
      expect(o.checkedAt, isNotNull);
      expect(o.problems.map((p) => p.key), [
        'camera.offline:1',
        'integration.silent:1',
      ]);
      final p = o.problems.first;
      expect(p.critical, isTrue);
      expect(p.area, 'cameras');
      expect(p.cameraId, 1);
      expect(p.integrationId, 0);
      expect(p.detail, startsWith('Its video'));
      expect(p.since, isNotNull);
      expect(o.problems.last.integrationId, 1);
      expect(o.criticalCount, 1);
      expect(o.warningCount, 1);
      expect(o.cameras!.offline, 1);
      expect(o.cameras!.notRecording, 2);
      expect(o.storage!.daysHeld, 42);
      expect(o.storage!.retentionMet, isTrue);
      expect(o.storage!.minFree, 50000000000);
      expect(o.integrations.first.state, 'silent');
      expect(o.integrations.first.silentMinutes, 60);
      expect(o.integrations.first.pointKind, 'smoke');
      expect(o.integrations.last.lastMessageAt, isNull);
      expect(o.accessSystems.single.error, 'connection refused');
      expect(o.mediaServer!.running, isTrue);
      expect(o.certificateExpiresAt, DateTime.utc(2027, 6).toLocal());
      expect(o.lastBackupAt, isNull);
      expect(o.ai!.runtime, 'onnxruntime 1.23.2');
      expect(o.version, '0.19.0');
      expect(o.startedAt, isNotNull);
    });

    test('missing or odd fields still read', () {
      final o = HealthOverview.fromJson({
        'status': 'warning',
        'problems': [
          'not a problem',
          {
            'severity': 'critical',
            'area': 'storage',
            'title': 'Disk',
            'camera_id': '3',
            'since': 'yesterday',
          },
        ],
        'cameras': 'none',
        'integrations': null,
        'access_systems': [7],
        'storage': {'available': true, 'days_held_estimate': null},
        'ai': {'device': 3},
      });
      final p = o.problems.single;
      expect(p.cameraId, 0);
      expect(p.since, isNull);
      expect(p.key, '');
      expect(o.level, HealthLevel.critical);
      expect(o.cameras, isNull);
      expect(o.storage!.daysHeld, isNull);
      // Nothing measured yet reads as met, not as a problem.
      expect(o.storage!.retentionMet, isTrue);
      expect(o.integrations, isEmpty);
      expect(o.accessSystems, isEmpty);
      expect(o.mediaServer, isNull);
      expect(o.ai!.device, 'cpu');
      expect(o.version, '');

      final empty = HealthOverview.fromJson({});
      expect(empty.level, HealthLevel.ok);
      expect(empty.problems, isEmpty);
    });

    test('problems sort critical first, then by area, title and key', () {
      final o = HealthOverview.fromJson({
        'problems': [
          problem('backup.none', 'warning', 'backup', 'No backup'),
          problem('time.camera:2', 'warning', 'time', 'Yard clock is wrong'),
          problem('camera.offline:2', 'critical', 'cameras', 'Yard is off'),
          problem('future.thing', 'warning', 'robots', 'A robot is sad'),
          problem('storage.full', 'critical', 'storage', 'Disk is full'),
          problem('camera.offline:1', 'critical', 'cameras', 'Front is off'),
          problem('media.down', 'critical', 'server', 'Media stopped'),
          problem('integration.silent:1', 'warning', 'integrations', 'Quiet'),
          problem('camera.offline:3', 'critical', 'cameras', 'Front is off'),
          problem('odd', 'unknown', 'server', 'Odd severity'),
        ],
      });
      expect(o.problems.map((p) => p.key), [
        'media.down',
        'camera.offline:1',
        'camera.offline:3',
        'camera.offline:2',
        'storage.full',
        // A severity this app doesn't know shows as a warning.
        'odd',
        'integration.silent:1',
        'time.camera:2',
        'backup.none',
        // An area this app doesn't know goes last.
        'future.thing',
      ]);
    });

    test('the top bar\'s word and the sentence', () {
      HealthOverview of(List<Map<String, dynamic>> ps, [String? status]) =>
          HealthOverview.fromJson({
            ...overviewJson(problems: ps),
            'status': ?status,
          });
      expect(healthBadgeText(of([])), 'All working');
      expect(healthSentence(of([])), 'Everything is working.');
      expect(healthBadgeText(of([noBackup])), '1 warning');
      expect(healthBadgeText(of([noBackup, gateDown])), '2 warnings');
      expect(healthSentence(of([noBackup, gateDown])), '2 warnings.');
      expect(
        healthBadgeText(of([noBackup, cameraOffline, gateDown])),
        '1 critical',
      );
      expect(
        healthSentence(of([noBackup, cameraOffline, gateDown])),
        '1 critical problem and 2 warnings.',
      );
      // The server's word counts when it lists nothing.
      expect(healthBadgeText(of([], 'warning')), 'Warning');
      expect(
        healthSentence(of([], 'critical')),
        'The server reports a problem.',
      );
    });
  });

  group('the watch', () {
    test('a burst of events costs two checks at most', () async {
      final board = await loadedBoard();
      final src = FakeHealth()..gate = Completer();
      final watch = HealthWatch(src, board);
      final first = watch.refresh();
      expect(watch.loading, isTrue);
      for (var i = 0; i < 5; i++) {
        board.apply(healthEvent('health.problem', camera: 1));
      }
      src.gate!.complete();
      await first;
      await pumpEventQueue();
      expect(src.loads, 2);
      expect(watch.loading, isFalse);
      expect(watch.overview, isNotNull);
      watch.dispose();
      board.dispose();
    });

    test('health and media events, and nothing else, check again', () async {
      final board = await loadedBoard();
      final src = FakeHealth();
      final watch = HealthWatch(src, board);
      for (final type in [
        'health.problem',
        'health.resolved',
        'media.down',
        'media.up',
        'camera.offline',
        'alarm.started',
      ]) {
        board.apply(healthEvent(type, camera: 1));
        await pumpEventQueue();
      }
      expect(board.healthVersion, 4);
      expect(src.loads, 4);
      watch.dispose();
      board.dispose();
    });

    test('live events coming back check again', () async {
      final src = FakeSource();
      final board = Board(
        src,
        retryDelay: const Duration(milliseconds: 5),
        jitter: () => 0.5,
      );
      await board.start();
      expect(board.healthVersion, 0);
      src.feed.addError('dropped');
      await Future<void>.delayed(const Duration(milliseconds: 50));
      expect(board.healthVersion, 1);
      board.dispose();
    });

    test('an older server is told apart from a failure', () async {
      final board = await loadedBoard();
      final src = FakeHealth()
        ..failWith = const NotOnServer(404, '404 page not found');
      final watch = HealthWatch(src, board);
      await watch.refresh();
      expect(watch.missing, isTrue);
      src.failWith = const ApiException(500, 'database is locked');
      await watch.refresh();
      expect(watch.missing, isFalse);
      expect(watch.error, 'database is locked');
      watch.dispose();
      board.dispose();
    });
  });

  group('the indicator', () {
    for (final (problems, text) in [
      (<Map<String, dynamic>>[], 'All working'),
      ([noBackup, gateDown], '2 warnings'),
      ([noBackup, cameraOffline], '1 critical'),
    ]) {
      testWidgets('says $text and opens System health', (tester) async {
        final board = await loadedBoard();
        await pumpShell(tester, board, FakeHealth(problems));
        expect(indicatorText(text), findsOneWidget);
        await tester.tap(find.byKey(const ValueKey('health indicator')));
        await tester.pumpAndSettle();
        expect(find.byType(HealthPage), findsOneWidget);
        // Its title, under the System health tab it opens as.
        expect(
          find.descendant(
            of: find.byType(HealthPage),
            matching: find.text('System health'),
          ),
          findsOneWidget,
        );
        expect(find.byTooltip('Close System health'), findsOneWidget);
        board.dispose();
      });
    }

    testWidgets('pairs each level with its own icon and colour', (
      tester,
    ) async {
      final board = await loadedBoard();
      final src = FakeHealth([cameraOffline]);
      await pumpShell(tester, board, src);
      final icon = tester.widget<Icon>(
        find.descendant(
          of: find.byKey(const ValueKey('health indicator')),
          matching: find.byType(Icon),
        ),
      );
      expect(icon.icon, Icons.error);
      expect(icon.color, StateColors.light.alarm);
      board.dispose();
    });

    testWidgets('follows health events live', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth();
      await pumpShell(tester, board, src);
      expect(indicatorText('All working'), findsOneWidget);
      src.answer = overviewJson(problems: [cameraOffline]);
      board.apply(healthEvent('health.problem', camera: 1));
      await tester.pumpAndSettle();
      expect(indicatorText('1 critical'), findsOneWidget);
      src.answer = overviewJson();
      board.apply(healthEvent('media.up'));
      await tester.pumpAndSettle();
      expect(indicatorText('All working'), findsOneWidget);
      board.dispose();
    });

    testWidgets('on a phone shows the icon and the count', (tester) async {
      final board = await loadedBoard();
      await pumpShell(
        tester,
        board,
        FakeHealth([noBackup, gateDown]),
        size: const Size(400, 800),
      );
      expect(indicatorText('2'), findsOneWidget);
      expect(
        find.bySemanticsLabel('System health: 2 warnings'),
        findsOneWidget,
      );
      board.dispose();
    });

    testWidgets('says when health can\'t be checked', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth()
        ..failWith = const ApiException(0, 'Cannot reach the server.');
      await pumpShell(tester, board, src);
      expect(indicatorText('Health unknown'), findsOneWidget);
      expect(
        find.byTooltip(
          'Could not check system health: Cannot reach the server.',
        ),
        findsOneWidget,
      );
      board.dispose();
    });

    testWidgets('is hidden on an older server', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth()
        ..failWith = const NotOnServer(404, '404 page not found');
      await pumpShell(tester, board, src);
      expect(find.byKey(const ValueKey('health indicator')), findsNothing);
      board.dispose();
    });

    for (final (role, shows) in [
      ('operator', true),
      ('admin', true),
      ('viewer', false),
    ]) {
      testWidgets('and the menu, for a $role: $shows', (tester) async {
        final board = await loadedBoard();
        final src = FakeHealth();
        await pumpShell(tester, board, src, role: role);
        expect(
          find.byKey(const ValueKey('health indicator')),
          shows ? findsOneWidget : findsNothing,
        );
        // Viewers' apps never ask.
        expect(src.loads, shows ? 1 : 0);
        await tester.tap(find.byTooltip('Account and settings'));
        await tester.pumpAndSettle();
        expect(
          find.text('System health'),
          shows ? findsOneWidget : findsNothing,
        );
        if (shows) {
          await tester.tap(find.text('System health'));
          await tester.pumpAndSettle();
          expect(find.byType(HealthPage), findsOneWidget);
        }
        board.dispose();
      });
    }

    testWidgets('the command palette opens it', (tester) async {
      final board = await loadedBoard();
      await pumpShell(tester, board, FakeHealth());
      await press(tester, LogicalKeyboardKey.keyK, control: true);
      expect(find.byType(CommandPalette), findsOneWidget);
      await tester.enterText(paletteBox(), 'system health');
      await tester.pumpAndSettle();
      await tester.tap(find.text('Open system health'));
      await tester.pumpAndSettle();
      expect(find.byType(HealthPage), findsOneWidget);
      board.dispose();
    });
  });

  group('the page', () {
    testWidgets(
      'lists problems most serious first, with since and what to do',
      (tester) async {
        final board = await loadedBoard();
        final watch = HealthWatch(
          FakeHealth([noBackup, panelSilent, cameraOffline, gateDown]),
          board,
        );
        await pumpPage(tester, watch);
        double top(String key) =>
            tester.getTopLeft(find.byKey(ValueKey('problem $key'))).dy;
        expect(top('camera.offline:1'), lessThan(top('integration.silent:1')));
        expect(
          top('integration.silent:1'),
          lessThan(top('access.disconnected:1')),
        );
        expect(top('access.disconnected:1'), lessThan(top('backup.none')));
        expect(find.text('1 critical problem and 3 warnings'), findsOneWidget);
        final offline = find.byKey(const ValueKey('problem camera.offline:1'));
        for (final text in [
          'Critical',
          'Cameras',
          'Front is offline',
          'Its video isn\'t arriving. Check its power and network cable.',
        ]) {
          expect(
            find.descendant(of: offline, matching: find.text(text)),
            findsOneWidget,
          );
        }
        expect(
          find.descendant(
            of: offline,
            matching: find.textContaining('(5 min ago)'),
          ),
          findsOneWidget,
        );
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('problem integration.silent:1')),
            matching: find.textContaining('(2 h ago)'),
          ),
          findsOneWidget,
        );
        // No start known, no "since".
        expect(
          find.descendant(
            of: find.byKey(const ValueKey('problem backup.none')),
            matching: find.textContaining('Since'),
          ),
          findsNothing,
        );
        watch.dispose();
        board.dispose();
      },
    );

    testWidgets('an operator opens the camera; settings are for admins', (
      tester,
    ) async {
      final board = await loadedBoard();
      final gone = problem(
        'camera.offline:99',
        'critical',
        'cameras',
        'Old camera is offline',
        camera: 99,
      );
      final watch = HealthWatch(
        FakeHealth([cameraOffline, gone, panelSilent, gateDown, noBackup]),
        board,
      );
      final opened = await pumpPage(tester, watch);
      // Only cameras this app shows can be opened.
      expect(find.text('Open camera'), findsOneWidget);
      await tester.tap(find.text('Open camera'));
      expect(opened, ['camera 1']);
      expect(find.text('Open integration settings'), findsNothing);
      expect(find.text('Open access systems'), findsNothing);
      expect(find.text('Open backup settings'), findsNothing);
      watch.dispose();
      board.dispose();
    });

    testWidgets('an admin goes to integrations, access systems and backup', (
      tester,
    ) async {
      final board = await loadedBoard();
      final watch = HealthWatch(
        FakeHealth([panelSilent, gateDown, noBackup]),
        board,
      );
      final opened = await pumpPage(tester, watch, admin: true);
      Finder inProblem(String key, String text) => find.descendant(
        of: find.byKey(ValueKey('problem $key')),
        matching: find.text(text),
      );
      await tester.tap(
        inProblem('integration.silent:1', 'Open integration settings'),
      );
      await tester.tap(
        inProblem('access.disconnected:1', 'Open access systems'),
      );
      await tester.tap(inProblem('backup.none', 'Open backup settings'));
      // The summary cards offer the same ways.
      await tester.ensureVisible(
        find.descendant(
          of: find.byKey(const ValueKey('health card Integrations')),
          matching: find.text('Open integration settings'),
        ),
      );
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('health card Integrations')),
          matching: find.text('Open integration settings'),
        ),
      );
      expect(opened, ['integrations', 'access', 'backup', 'integrations']);
      watch.dispose();
      board.dispose();
    });

    testWidgets('only a problem with the action offers "The new time is '
        'right"', (tester) async {
      final board = await loadedBoard();
      final watch = HealthWatch(
        FakeHealth([
          clockJumped(actions: ['accept_clock']),
          cameraOffline,
        ]),
        board,
      );
      await pumpPage(tester, watch, admin: true);
      List<String> actionsOf(String key) =>
          watch.overview!.problems.singleWhere((p) => p.key == key).actions;
      expect(actionsOf('storage.clock'), ['accept_clock']);
      expect(actionsOf('camera.offline:1'), isEmpty);
      final button = find.widgetWithText(
        OutlinedButton,
        'The new time is right',
      );
      expect(button, findsOneWidget);
      expect(
        find.descendant(
          of: find.byKey(const ValueKey('problem storage.clock')),
          matching: button,
        ),
        findsOneWidget,
      );
      watch.dispose();

      // An operator's overview, or an older server's, has no actions.
      final plain = HealthWatch(FakeHealth([clockJumped()]), board);
      await pumpPage(tester, plain);
      expect(find.text('The server\'s clock jumped ahead'), findsOneWidget);
      expect(find.text('The new time is right'), findsNothing);
      plain.dispose();
      board.dispose();
    });

    testWidgets('the new time is right: asks, confirms it\'s you, says so '
        'and checks again', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth([
        clockJumped(actions: ['accept_clock']),
      ])..afterAccept = overviewJson();
      final watch = HealthWatch(src, board);
      await pumpPage(tester, watch, admin: true);
      await tester.tap(find.text('The new time is right'));
      await tester.pumpAndSettle();
      // It asks first, in plain words.
      expect(find.text('Is the server\'s new time right?'), findsOneWidget);
      expect(
        find.textContaining('Deleting old recordings starts again.'),
        findsOneWidget,
      );
      expect(
        find.textContaining(
          'Recordings older than their retention period by the new time '
          'will be deleted.',
        ),
        findsOneWidget,
      );
      // Cancel sends nothing.
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(src.accepted, isEmpty);

      await tester.tap(find.text('The new time is right'));
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.widgetWithText(FilledButton, 'The new time is right'),
        ),
      );
      await tester.pumpAndSettle();
      // The server wants the password again.
      expect(find.text('Confirm it’s you'), findsOneWidget);
      expect(
        find.text('Enter your password to say the new time is right.'),
        findsOneWidget,
      );
      final loads = src.loads;
      await tester.enterText(
        find.byKey(const ValueKey('identity-password')),
        'right',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(src.accepted, ['/', 'right/']);
      expect(src.loads, greaterThan(loads), reason: 'it checks again');
      expect(find.text('The server\'s clock jumped ahead'), findsNothing);
      expect(
        find.text('Deleting old recordings starts again.'),
        findsOneWidget,
      );
      watch.dispose();
      board.dispose();
    });

    testWidgets('the new time is right shows why the server says no', (
      tester,
    ) async {
      final board = await loadedBoard();
      final src =
          FakeHealth([
              clockJumped(actions: ['accept_clock']),
            ])
            ..acceptFails = const ApiException(
              409,
              'Deleting is not paused for the clock.',
            );
      final watch = HealthWatch(src, board);
      await pumpPage(tester, watch, admin: true);
      await tester.tap(find.text('The new time is right'));
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byType(AlertDialog),
          matching: find.widgetWithText(FilledButton, 'The new time is right'),
        ),
      );
      await tester.pumpAndSettle();
      expect(src.accepted, ['/']);
      expect(
        find.text('Deleting is not paused for the clock.'),
        findsOneWidget,
      );
      watch.dispose();
      board.dispose();
    });

    testWidgets('an access system that has gone quiet shows like a quiet '
        'integration', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth([acsSilent]);
      src.answer = {
        ...src.answer,
        'access_systems': [
          {
            'id': 2,
            'name': 'Main ACS',
            'kind': 'push',
            'state': 'silent',
            'last_event_at': null,
            'last_contact_at': ago(const Duration(hours: 2)),
            'silent_minutes': 60,
          },
        ],
      };
      final watch = HealthWatch(src, board);
      final opened = await pumpPage(tester, watch, admin: true);
      final card = find.byKey(const ValueKey('problem access.silent:2'));
      expect(
        find.descendant(of: card, matching: find.text('Access control')),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: card,
          matching: find.byIcon(Icons.door_front_door_outlined),
        ),
        findsOneWidget,
      );
      await tester.tap(
        find.descendant(of: card, matching: find.text('Open access systems')),
      );
      expect(opened, ['access']);
      expect(watch.overview!.accessSystems.single.silentMinutes, 60);
      // In the summary: an icon and a word, as for integrations.
      final summary = find.byKey(const ValueKey('health card Access systems'));
      expect(
        find.descendant(of: summary, matching: find.text('Silent')),
        findsOneWidget,
      );
      expect(
        find.descendant(
          of: summary,
          matching: find.byIcon(Icons.warning_amber_rounded),
        ),
        findsNWidgets(2),
        reason: 'the card\'s level and the system\'s state',
      );
      expect(
        find.descendant(
          of: summary,
          matching: find.text(
            'Sends events to the server · no door event yet · last message '
            '2 h ago · expects a message every hour',
          ),
        ),
        findsOneWidget,
      );
      watch.dispose();
      board.dispose();
    });

    testWidgets('summary cards show each part', (tester) async {
      final board = await loadedBoard();
      final watch = HealthWatch(
        FakeHealth([cameraOffline, panelSilent]),
        board,
      );
      await pumpPage(tester, watch);
      Finder card(String title, String text) => find.descendant(
        of: find.byKey(ValueKey('health card $title')),
        matching: find.text(text),
      );
      expect(card('Cameras', '1 offline'), findsOneWidget);
      // Offline cameras are listed as offline, not as not recording; the
      // count still says it.
      expect(card('Recording', '2 not recording'), findsOneWidget);
      expect(card('Recording', 'Should record but aren\'t'), findsOneWidget);
      expect(card('Storage', '400 GB of 1.0 TB'), findsOneWidget);
      expect(card('Storage', 'About 42 days'), findsOneWidget);
      expect(card('Storage', '30 days'), findsOneWidget);
      expect(
        card(
          'Storage',
          'It holds every camera\'s recordings for as long as set.',
        ),
        findsOneWidget,
      );
      expect(card('Integrations', '1 warning'), findsOneWidget);
      expect(card('Integrations', 'Silent'), findsOneWidget);
      expect(card('Integrations', 'Connected'), findsOneWidget);
      expect(
        card(
          'Integrations',
          'Fire or intruder panel · last message 2 h ago · expects one every '
              'hour',
        ),
        findsOneWidget,
      );
      expect(card('Integrations', 'HTTP · no message yet'), findsOneWidget);
      expect(card('Access systems', 'Not connected'), findsOneWidget);
      expect(
        card('Access systems', '2N · no door event yet · connection refused'),
        findsOneWidget,
      );
      expect(card('Server', '0.19.0'), findsOneWidget);
      expect(card('Server', 'Running'), findsOneWidget);
      expect(card('Server', 'Never'), findsOneWidget);
      expect(card('Server', 'Ends Jun 1, 2027'), findsOneWidget);
      watch.dispose();
      board.dispose();
    });

    testWidgets('nothing wrong reads as all working', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth();
      src.answer = {
        ...overviewJson(),
        'integrations': <Object>[],
        'access_systems': <Object>[],
        'media_server': {'installed': false, 'running': false},
      };
      final watch = HealthWatch(src, board);
      await pumpPage(tester, watch, size: const Size(500, 2400));
      expect(find.text('All working'), findsOneWidget);
      expect(find.text('No problems found.'), findsOneWidget);
      expect(find.text('Nothing needs attention.'), findsOneWidget);
      expect(find.text('No integrations.'), findsOneWidget);
      expect(find.text('No access systems.'), findsOneWidget);
      expect(find.text('Not installed'), findsOneWidget);
      watch.dispose();
      board.dispose();
    });

    testWidgets('loads, fails with Try again, then shows the overview', (
      tester,
    ) async {
      final board = await loadedBoard();
      final src = FakeHealth([cameraOffline])..gate = Completer();
      final watch = HealthWatch(src, board);
      setSize(tester, const Size(1300, 1400));
      await tester.pumpWidget(MaterialApp(home: HealthPage(watch: watch)));
      await tester.pump();
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
      src.failWith = const ApiException(500, 'database is locked');
      src.gate!.complete();
      src.gate = null;
      await tester.pumpAndSettle();
      expect(find.text('Cannot check system health'), findsOneWidget);
      expect(find.text('database is locked'), findsOneWidget);
      src.failWith = null;
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(find.text('Front is offline'), findsOneWidget);

      // A check that fails later keeps what was last known, and says so.
      src.failWith = const ApiException(0, 'Cannot reach the server.');
      await tester.tap(find.byTooltip('Check again'));
      await tester.pumpAndSettle();
      expect(find.text('Front is offline'), findsOneWidget);
      expect(
        find.text('Could not check again: Cannot reach the server.'),
        findsOneWidget,
      );
      watch.dispose();
      board.dispose();
    });

    testWidgets('an older server says it needs updating', (tester) async {
      final board = await loadedBoard();
      final src = FakeHealth()
        ..failWith = const NotOnServer(404, '404 page not found');
      final watch = HealthWatch(src, board);
      await pumpPage(tester, watch);
      expect(find.text('System health needs a newer server'), findsOneWidget);
      watch.dispose();
      board.dispose();
    });

    testWidgets('follows health events and checks every 30 seconds', (
      tester,
    ) async {
      final board = await loadedBoard();
      final src = FakeHealth([cameraOffline]);
      final watch = HealthWatch(src, board);
      await pumpPage(tester, watch);
      expect(find.text('Front is offline'), findsOneWidget);
      src.answer = overviewJson();
      board.apply(healthEvent('health.resolved', camera: 1));
      await tester.pumpAndSettle();
      expect(find.text('Front is offline'), findsNothing);
      expect(find.text('Nothing needs attention.'), findsOneWidget);
      final before = src.loads;
      await tester.pump(const Duration(seconds: 31));
      await tester.pumpAndSettle();
      expect(src.loads, before + 1);
      // Closed, it stops checking.
      await tester.pumpWidget(const SizedBox());
      await tester.pump(const Duration(minutes: 2));
      expect(src.loads, before + 1);
      watch.dispose();
      board.dispose();
    });
  });

  group('from the shell', () {
    testWidgets('an admin opens integration settings from a problem', (
      tester,
    ) async {
      final board = await loadedBoard();
      await pumpShell(
        tester,
        board,
        FakeHealth([panelSilent]),
        role: 'admin',
        admin: FakeAdmin(),
        size: const Size(1300, 1400),
      );
      await tester.tap(find.byKey(const ValueKey('health indicator')));
      await tester.pumpAndSettle();
      await tester.tap(
        find.descendant(
          of: find.byKey(const ValueKey('problem integration.silent:1')),
          matching: find.text('Open integration settings'),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byType(SettingsPage), findsOneWidget);
      expect(find.byType(IntegrationsTab), findsOneWidget);
      // Leave before its tab checks again.
      await tester.pumpWidget(const SizedBox());
      board.dispose();
    });

    testWidgets('an operator opens the camera of a problem', (tester) async {
      final board = await loadedBoard();
      await pumpShell(tester, board, FakeHealth([cameraOffline]));
      await tester.tap(find.byKey(const ValueKey('health indicator')));
      await tester.pumpAndSettle();
      expect(find.text('Open integration settings'), findsNothing);
      await tester.tap(find.text('Open camera'));
      await tester.pumpAndSettle();
      expect(find.text('Front'), findsWidgets);
      expect(find.byType(HealthPage, skipOffstage: false), findsOneWidget);
      board.dispose();
    });
  });
}
