import 'dart:convert';

import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/audit_log.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'confirm_identity_test.dart' show FakeHistory;
import 'settings_test.dart' show FakeAdmin;
import 'shell_test.dart' show setSize;

/// [n] entries, newest first: id n at 12:00 on 13 December, each a minute
/// before the last, by sam, jo and the server in turn.
List<AuditEntry> sampleEntries(int n) => [
  for (var id = n; id >= 1; id--)
    AuditEntry(
      id: id,
      at: DateTime(2026, 12, 13, 12).subtract(Duration(minutes: n - id)),
      actor: const ['sam', 'jo', 'server'][id % 3],
      action: const [
        'video.live',
        'login.failed',
        'audit.prune',
        'user.add',
      ][id % 4],
      target: 'entry $id',
      ip: '10.0.0.${id % 7}',
    ),
];

/// An audit log kept in memory, answering as a server from 0.19 does, or
/// as an older one with [older]. Notes the query of each page.
class FakeAudit implements AuditSource {
  FakeAudit({int count = 20, this.older = false})
    : entries = sampleEntries(count);

  final List<AuditEntry> entries;
  final bool older;
  final pages = <Map<String, String>>[];
  final csv = <Map<String, String>>[];
  AuditSettings settings = const AuditSettings();
  bool twoFactor = false;

  /// The next page request fails with this.
  Object? failNext;

  @override
  Future<AuditPage> auditPage(
    AuditQuery query, {
    int? beforeId,
    int limit = 200,
  }) async {
    pages.add(query.toQuery(beforeId: beforeId, limit: limit));
    if (failNext case final e?) {
      failNext = null;
      throw e;
    }
    if (older) {
      // Older servers send their newest entries, whatever was asked.
      return AuditPage(entries: entries.take(1000).toList());
    }
    final match = [
      for (final e in entries)
        if (query.matches(e) && (beforeId == null || e.id < beforeId)) e,
    ];
    final page = match.take(limit).toList();
    return AuditPage(
      entries: page,
      nextBeforeId: match.length > limit ? page.last.id : null,
    );
  }

  @override
  Future<CsvFile> auditCsv(AuditQuery query) async {
    csv.add(query.toQuery());
    if (older) throw const NotOnServer(404, 'The server answered 404.');
    return (
      fileName: 'audit-2026-12-13.csv',
      bytes: utf8.encode('id,at,actor,action,target,ip\n'),
      truncated: true,
    );
  }

  @override
  Future<AuditSettings> auditSettings() async {
    if (older) throw const NotOnServer(404, 'The server answered 404.');
    return settings;
  }

  @override
  Future<AuditSettings> setAuditSettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async {
    final was = settings.retentionDays;
    final shorter = was == 0
        ? retentionDays != 0
        : retentionDays != 0 && retentionDays < was;
    if (shorter && (password.isEmpty || twoFactor && code.isEmpty)) {
      throw PasswordRequired(
        403,
        twoFactor
            ? 'enter your password and the code from your authenticator '
                  'app to keep the audit log for less time'
            : 'enter your password to keep the audit log for less time',
        twoFactor: twoFactor,
      );
    }
    if (shorter && password != 'right') {
      throw PasswordRequired(
        403,
        'your password or code is wrong',
        twoFactor: twoFactor,
      );
    }
    return settings = AuditSettings(retentionDays: retentionDays);
  }

  @override
  Future<List<UserAccount>> users() async => const [
    UserAccount(id: 1, username: 'ann', role: 'admin'),
    UserAccount(id: 2, username: 'sam', role: 'operator'),
  ];
}

Future<List<String>> pumpAudit(
  WidgetTester tester,
  FakeAudit src, {
  Board? board,
  int pageSize = 200,
}) async {
  setSize(tester, const Size(1300, 900));
  final saved = <String>[];
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: AuditLogTab(
          source: src,
          board: board,
          pageSize: pageSize,
          saveCsv: (f) async {
            saved.add(f.fileName);
            return '/saved/${f.fileName}';
          },
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return saved;
}

void main() {
  group('audit query', () {
    test('sends only the filters given, tidied', () {
      expect(const AuditQuery().toQuery(), isEmpty);
      expect(const AuditQuery().toQuery(limit: 5000), {'limit': '1000'});
      expect(
        AuditQuery(
          actor: ' Sam ',
          action: ' User. ',
          text: ' gate ',
          after: DateTime.utc(2026, 12, 1),
          before: DateTime.utc(2026, 12, 3),
        ).toQuery(beforeId: 812, limit: 200),
        {
          'actor': 'Sam',
          'action': 'user.',
          'q': 'gate',
          'after': '2026-12-01T00:00:00.000Z',
          'before': '2026-12-03T00:00:00.000Z',
          'before_id': '812',
          'limit': '200',
        },
      );
    });

    test('checks what the server would turn down', () {
      expect(const AuditQuery(action: 'video.').problem, isNull);
      expect(const AuditQuery(action: 'user add').problem, isNotNull);
      expect(AuditQuery(actor: 'a' * 201).problem, isNotNull);
      expect(AuditQuery(text: 'a' * 201).problem, isNotNull);
      expect(
        AuditQuery(
          after: DateTime(2026, 12, 2),
          before: DateTime(2026, 12, 2),
        ).problem,
        'The start of the range must be before its end.',
      );
    });

    test('matches entries as the server does, for older servers', () {
      final e = AuditEntry(
        id: 3,
        at: DateTime(2026, 12, 1, 10),
        actor: 'Sam',
        action: 'login.failed',
        target: 'wrong password',
        ip: '10.0.0.9',
      );
      expect(const AuditQuery(actor: 'sam').matches(e), isTrue);
      // The whole name: "sa" isn't "sam".
      expect(const AuditQuery(actor: 'sa').matches(e), isFalse);
      expect(const AuditQuery(action: 'login').matches(e), isTrue);
      expect(const AuditQuery(action: 'failed').matches(e), isFalse);
      expect(const AuditQuery(text: 'WRONG').matches(e), isTrue);
      expect(const AuditQuery(text: '0.0.9').matches(e), isTrue);
      expect(const AuditQuery(text: 'sam').matches(e), isFalse);
      expect(AuditQuery(after: DateTime(2026, 12, 1, 10)).matches(e), isTrue);
      expect(AuditQuery(before: DateTime(2026, 12, 1, 10)).matches(e), isFalse);
    });

    test('pages and settings read defensively', () {
      final p = AuditPage.fromJson({
        'entries': [
          {'id': 9, 'at': 'yesterday', 'actor': 7},
          'not an entry',
        ],
        'next_before_id': 0,
      });
      expect(p.entries.single.id, 9);
      expect(p.entries.single.actor, '');
      expect(p.nextBeforeId, isNull);
      expect(AuditPage.fromJson(const {}).entries, isEmpty);
      final s = AuditSettings.fromJson(const {'retention_days': 0});
      expect(s.forever, isTrue);
      expect(s.minRetentionDays, 30);
      expect(s.problem(29), 'Keep them for 30 to 3660 days.');
      expect(s.problem(0), isNull);
      expect(s.problem(90), isNull);
    });

    test('families and failures read from the action', () {
      expect(auditFamily('user.add'), 'user');
      expect(auditFamily('login'), 'login');
      expect(auditFailed('login.failed'), isTrue);
      expect(auditFailed('password.change_failed'), isTrue);
      expect(auditFailed('export.incomplete'), isTrue);
      expect(auditFailed('export.verify'), isFalse);
      expect(auditIcon('video.playback'), Icons.visibility_outlined);
      expect(auditIcon('user.delete'), Icons.person_outline);
      expect(auditIcon('something.new'), Icons.history);
    });
  });

  group('Audit log', () {
    testWidgets('the filters build the right query', (tester) async {
      final src = FakeAudit();
      await pumpAudit(tester, src);
      expect(src.pages.single, {'limit': '200'});
      expect(find.textContaining('entry 20'), findsOneWidget);

      // Enter takes the user name it matches.
      await tester.enterText(find.widgetWithText(TextField, 'Who'), 'SAM');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(src.pages.last, {'actor': 'sam', 'limit': '200'});
      expect(find.textContaining('jo:'), findsNothing);
      expect(find.textContaining('sam: '), findsWidgets);

      await tester.tap(find.text('Any action'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Live video watched').last);
      await tester.pumpAndSettle();
      expect(src.pages.last, {
        'actor': 'sam',
        'action': 'video.live',
        'limit': '200',
      });
      expect(find.text('sam: video.live, entry 12'), findsOneWidget);

      // Text waits for typing to pause.
      final before = src.pages.length;
      await tester.enterText(find.widgetWithText(TextField, 'Text'), '10.0.0');
      await tester.pump(const Duration(milliseconds: 200));
      expect(src.pages, hasLength(before));
      await tester.pump(const Duration(milliseconds: 400));
      await tester.pumpAndSettle();
      expect(src.pages.last['q'], '10.0.0');

      await tester.tap(find.text('Any day'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Show'));
      await tester.pumpAndSettle();
      final today = DateUtils.dateOnly(DateTime.now());
      expect(src.pages.last['after'], today.toUtc().toIso8601String());
      expect(
        src.pages.last['before'],
        DateTime(
          today.year,
          today.month,
          today.day + 1,
        ).toUtc().toIso8601String(),
      );

      await tester.tap(find.text('Clear filters').first);
      await tester.pumpAndSettle();
      expect(src.pages.last, {'limit': '200'});
      expect(find.text('Any action'), findsOneWidget);
      expect(find.text('Any day'), findsOneWidget);
    });

    testWidgets('who to see is picked from the users', (tester) async {
      final src = FakeAudit();
      await pumpAudit(tester, src);
      await tester.enterText(find.widgetWithText(TextField, 'Who'), 'an');
      await tester.pumpAndSettle();
      await tester.tap(find.text('ann'));
      await tester.pumpAndSettle();
      expect(src.pages.last, {'actor': 'ann', 'limit': '200'});
      expect(find.text('Nothing matches'), findsOneWidget);
    });

    testWidgets('scrolling to the end loads older pages until the last', (
      tester,
    ) async {
      final src = FakeAudit(count: 45);
      await pumpAudit(tester, src, pageSize: 20);
      expect(src.pages, [
        {'limit': '20'},
      ]);
      final list = find.byType(Scrollable).last;
      await tester.scrollUntilVisible(
        find.text('jo: login.failed, entry 1'),
        400,
        scrollable: list,
        maxScrolls: 100,
      );
      await tester.pumpAndSettle();
      expect(src.pages, [
        {'limit': '20'},
        {'before_id': '26', 'limit': '20'},
        {'before_id': '6', 'limit': '20'},
      ]);
      await tester.scrollUntilVisible(
        find.text('45 entries, the end of the list'),
        400,
        scrollable: list,
      );
      expect(src.pages, hasLength(3));
    });

    testWidgets('a page that fails can be tried again', (tester) async {
      final src = FakeAudit(count: 30);
      await pumpAudit(tester, src, pageSize: 20);
      src.failNext = const ApiException(500, 'read audit log failed');
      final list = find.byType(Scrollable).last;
      await tester.scrollUntilVisible(
        find.textContaining('Could not load older entries'),
        400,
        scrollable: list,
      );
      expect(
        find.text('Could not load older entries: read audit log failed'),
        findsOneWidget,
      );
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      await tester.scrollUntilVisible(
        find.text('30 entries, the end of the list'),
        400,
        scrollable: list,
      );
      expect(src.pages.last, {'before_id': '11', 'limit': '20'});
    });

    testWidgets('each family has its icon, and failures stand out', (
      tester,
    ) async {
      final src = FakeAudit(count: 4);
      await pumpAudit(tester, src);
      Icon iconOf(String text) => tester.widget<Icon>(
        find.descendant(
          of: find.ancestor(
            of: find.textContaining(text),
            matching: find.byType(ListTile),
          ),
          matching: find.byType(Icon),
        ),
      );
      expect(iconOf('entry 4').icon, Icons.visibility_outlined);
      expect(iconOf('entry 3').icon, Icons.person_outline);
      expect(iconOf('entry 2').icon, Icons.receipt_long_outlined);
      expect(iconOf('entry 1').icon, Icons.gpp_maybe_outlined);
      expect(find.textContaining('from 10.0.0.4'), findsOneWidget);
    });

    testWidgets('Download CSV saves what the filters match', (tester) async {
      final src = FakeAudit();
      final saved = await pumpAudit(tester, src);
      await tester.tap(find.text('Any action'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Sign-ins').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Download CSV'));
      await tester.pumpAndSettle();
      expect(src.csv.single, {'action': 'login'});
      expect(saved.single, 'audit-2026-12-13.csv');
      expect(
        find.textContaining(
          'Audit log saved to /saved/audit-2026-12-13.csv. It holds only the '
          'newest 100,000 entries',
        ),
        findsOneWidget,
      );
    });

    testWidgets('an older server is filtered here and has no CSV', (
      tester,
    ) async {
      final src = FakeAudit(older: true);
      await pumpAudit(tester, src);
      expect(find.textContaining('older than version 0.19'), findsOneWidget);
      expect(src.pages.last, {'limit': '1000'});
      await tester.enterText(find.widgetWithText(TextField, 'Who'), 'jo');
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.textContaining('sam:'), findsNothing);
      expect(find.textContaining('jo: '), findsWidgets);
      expect(find.text('7 entries, the end of the list'), findsOneWidget);
      final button = tester.widget<ButtonStyleButton>(
        find.ancestor(
          of: find.text('Download CSV'),
          matching: find.byWidgetPredicate((w) => w is ButtonStyleButton),
        ),
      );
      expect(button.onPressed, isNull);
      expect(find.textContaining('Entries are kept'), findsNothing);
    });

    testWidgets('keeping entries for less time asks for the password', (
      tester,
    ) async {
      final src = FakeAudit()..twoFactor = true;
      await pumpAudit(tester, src);
      expect(
        find.text('Entries are kept for 365 days, then deleted.'),
        findsOneWidget,
      );
      await tester.tap(find.text('Change'));
      await tester.pumpAndSettle();
      await tester.enterText(find.widgetWithText(TextField, 'Days'), '10');
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(find.text('Keep them for 30 to 3660 days.'), findsOneWidget);

      await tester.enterText(find.widgetWithText(TextField, 'Days'), '90');
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(
        find.text(
          'Enter your password and the code from your authenticator app to '
          'keep the audit log for less time.',
        ),
        findsOneWidget,
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'wrong',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Code from your authenticator app'),
        '123456',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(find.text('Your password or code is wrong.'), findsOneWidget);
      await tester.enterText(
        find.widgetWithText(TextField, 'Your password'),
        'right',
      );
      await tester.enterText(
        find.widgetWithText(TextField, 'Code from your authenticator app'),
        '123456',
      );
      await tester.tap(find.byKey(const ValueKey('identity-confirm')));
      await tester.pumpAndSettle();
      expect(src.settings.retentionDays, 90);
      expect(
        find.text('Entries are kept for 90 days, then deleted.'),
        findsOneWidget,
      );
      expect(
        find.text('The audit log is now kept for 90 days.'),
        findsOneWidget,
      );

      // Forever is longer: no password needed.
      await tester.tap(find.text('Change'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Forever'));
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(src.settings.forever, isTrue);
      expect(find.text('Entries are kept forever.'), findsOneWidget);
    });

    testWidgets('another admin\'s change to the setting shows', (tester) async {
      final src = FakeAudit();
      final board = Board(FakeSource());
      await board.refresh();
      await pumpAudit(tester, src, board: board);
      src.settings = const AuditSettings(retentionDays: 730);
      board.apply(
        VmsEvent(
          id: 's1',
          type: 'audit_settings.changed',
          at: DateTime.now(),
          data: const {'retention_days': 730},
        ),
      );
      expect(board.auditRetentionDays, 730);
      await tester.pumpAndSettle();
      expect(
        find.text('Entries are kept for 730 days, then deleted.'),
        findsOneWidget,
      );
      board.dispose();
    });

    testWidgets('fits a phone', (tester) async {
      final src = FakeAudit();
      setSize(tester, const Size(400, 800));
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(body: AuditLogTab(source: src)),
        ),
      );
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('Download CSV'), findsOneWidget);
    });

    testWidgets('a failure to load can be tried again', (tester) async {
      final src = FakeAudit()
        ..failNext = const ApiException(403, 'your role does not allow this');
      await pumpAudit(tester, src);
      expect(find.text('Cannot load the audit log'), findsOneWidget);
      expect(find.text('your role does not allow this'), findsOneWidget);
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(find.textContaining('entry 20'), findsOneWidget);
    });
  });

  group('Server settings', () {
    testWidgets('show the Audit log where the server keeps one', (
      tester,
    ) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(source: FakeAdmin(), me: me),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.widgetWithText(Tab, 'Audit log'), findsNothing);

      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(source: AuditAdmin(), me: me),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text('Who signed in, what they changed and what they watched'),
        findsOneWidget,
      );
      await tester.ensureVisible(find.widgetWithText(Tab, 'Audit log'));
      await tester.tap(find.widgetWithText(Tab, 'Audit log'));
      await tester.pumpAndSettle();
      expect(find.byType(AuditLogTab), findsOneWidget);
      expect(find.textContaining('entry 20'), findsOneWidget);
    });

    testWidgets('how long event history and the audit log are kept each '
        'point to the other', (tester) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(
            source: RetentionAdmin(),
            me: me,
            initialTab: SettingsTab.audit,
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text('Entries are kept for 365 days, then deleted.'),
        findsOneWidget,
      );
      expect(
        find.text('Event history has its own setting on the System tab.'),
        findsOneWidget,
      );
      await tester.tap(find.widgetWithText(TextButton, 'Open System'));
      await tester.pumpAndSettle();
      expect(find.byType(SystemTab), findsOneWidget);
      expect(find.byType(AuditLogTab), findsNothing);
      expect(find.byKey(const ValueKey('history-retention')), findsOneWidget);
      expect(
        find.text('The audit log has its own setting on the Audit log tab.'),
        findsOneWidget,
      );
      await tester.tap(find.widgetWithText(TextButton, 'Open Audit log'));
      await tester.pumpAndSettle();
      expect(find.byType(AuditLogTab), findsOneWidget);
      expect(find.byType(SystemTab), findsNothing);
    });

    testWidgets('a server without the other setting gets no pointer to it', (
      tester,
    ) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(
            source: AuditAdmin(),
            me: me,
            initialTab: SettingsTab.audit,
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text('Entries are kept for 365 days, then deleted.'),
        findsOneWidget,
      );
      expect(find.text('Open System'), findsNothing);
    });
  });
}

/// Server settings with an audit log and event history, each kept for
/// as long as an admin chooses.
class RetentionAdmin extends AuditAdmin implements HistorySource {
  final history = FakeHistory();

  @override
  Future<HistorySettings> historySettings() => history.historySettings();

  @override
  Future<HistorySettings> setHistorySettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) =>
      history.setHistorySettings(retentionDays, password: password, code: code);
}

/// Server settings with an audit log.
class AuditAdmin extends FakeAdmin implements AuditSource {
  final audit = FakeAudit();

  @override
  Future<AuditPage> auditPage(
    AuditQuery query, {
    int? beforeId,
    int limit = 200,
  }) => audit.auditPage(query, beforeId: beforeId, limit: limit);

  @override
  Future<CsvFile> auditCsv(AuditQuery query) => audit.auditCsv(query);

  @override
  Future<AuditSettings> auditSettings() => audit.auditSettings();

  @override
  Future<AuditSettings> setAuditSettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) => audit.setAuditSettings(retentionDays, password: password, code: code);
}
