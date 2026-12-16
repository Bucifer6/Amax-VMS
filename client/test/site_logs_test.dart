import 'dart:convert';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/logs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/audit_log.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/screens/site_logs.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'audit_log_test.dart' show AuditAdmin;
import 'shell_test.dart' show setSize;

/// Noon on 16 December 2026, as the tests' clock.
final _now = DateTime(2026, 12, 16, 12);

const _gate = Camera(
  id: 3,
  name: 'Gate',
  manufacturer: '',
  model: '',
  streams: [],
  group: 'Outside',
);
const _hall = Camera(
  id: 4,
  name: 'Hall',
  manufacturer: '',
  model: '',
  streams: [],
);

/// [n] entries, newest first, a minute apart from noon: camera, server,
/// user and access entries in turn.
List<LogEntry> sampleLogs(int n) => [
  for (var i = 0; i < n; i++)
    switch (i % 4) {
      0 => LogEntry(
        id: 's${n - i}',
        at: _now.subtract(Duration(minutes: i)),
        type: 'device',
        severity: LogSeverity.error,
        sourceKind: 'camera',
        sourceId: 3,
        sourceName: 'Gate',
        code: 'camera.offline',
        message: 'Camera offline ${n - i}.',
      ),
      1 => LogEntry(
        id: 's${n - i}',
        at: _now.subtract(Duration(minutes: i)),
        type: 'server',
        severity: LogSeverity.warning,
        sourceKind: 'disk',
        sourceId: 1,
        sourceName: 'Disk D',
        code: 'storage.pruned',
        message: 'The disk was full ${n - i}.',
      ),
      2 => LogEntry(
        id: 'a${n - i}',
        at: _now.subtract(Duration(minutes: i)),
        type: 'user',
        sourceKind: 'user',
        sourceName: 'sam',
        code: 'camera.update',
        message: 'camera 3 (Gate) ${n - i}',
      ),
      _ => LogEntry(
        id: 's${n - i}',
        at: _now.subtract(Duration(minutes: i)),
        type: 'access',
        sourceKind: 'access_system',
        sourceId: 2,
        sourceName: 'Main ACM',
        code: 'access_system.connected',
        message: 'Connected to ACM 6.0 ${n - i}.',
      ),
    },
];

/// Site logs kept in memory, paged as the server pages them. Notes the
/// query of each page and download.
class FakeSiteLogs implements SiteLogSource {
  FakeSiteLogs({int count = 6, this.older = false})
    : entries = sampleLogs(count);

  final List<LogEntry> entries;
  final bool older;
  final pages = <Map<String, String>>[];
  final csv = <Map<String, String>>[];

  @override
  Future<LogPage> logsPage(
    LogQuery query, {
    String? beforeId,
    int limit = 200,
  }) async {
    pages.add(query.toQuery(beforeId: beforeId, limit: limit));
    if (older) throw const NotOnServer(404, 'The server answered 404.');
    var start = 0;
    if (beforeId != null) {
      start = entries.indexWhere((e) => e.id == beforeId) + 1;
    }
    final page = entries.skip(start).take(limit).toList();
    final more = start + page.length < entries.length;
    return LogPage(entries: page, nextBeforeId: more ? page.last.id : null);
  }

  @override
  Future<CsvFile> logsCsv(LogQuery query) async {
    csv.add(query.toQuery());
    return (
      fileName: 'logs-2026-12-16.csv',
      bytes: utf8.encode('id,at\n'),
      truncated: false,
    );
  }
}

/// Server settings with an audit log and site logs.
class LogsAdmin extends AuditAdmin implements SiteLogSource {
  final logs = FakeSiteLogs();

  @override
  Future<LogPage> logsPage(
    LogQuery query, {
    String? beforeId,
    int limit = 200,
  }) => logs.logsPage(query, beforeId: beforeId, limit: limit);

  @override
  Future<CsvFile> logsCsv(LogQuery query) => logs.logsCsv(query);
}

/// An admin whose server has site logs and an event history setting.
class _LogsHistoryAdmin extends LogsAdmin implements HistorySource {
  @override
  Future<HistorySettings> historySettings() async =>
      const HistorySettings(keptDays: 365, siteLogs: true);

  @override
  Future<HistorySettings> setHistorySettings(
    int retentionDays, {
    String password = '',
    String code = '',
  }) async => HistorySettings(
    retentionDays: retentionDays,
    keptDays: retentionDays,
    siteLogs: true,
  );
}

typedef _Opened = ({Camera camera, DateTime at});

Future<(FakeSiteLogs, List<_Opened>, List<CsvFile>)> _pump(
  WidgetTester tester, {
  FakeSiteLogs? source,
  Size size = const Size(1300, 900),
  double textScale = 1,
  int pageSize = 200,
}) async {
  setSize(tester, size);
  final logs = source ?? FakeSiteLogs();
  final opened = <_Opened>[];
  final saved = <CsvFile>[];
  await tester.pumpWidget(
    MaterialApp(
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context)
            .copyWith(textScaler: TextScaler.linear(textScale)),
        child: child!,
      ),
      home: Scaffold(
        body: SiteLogsView(
          source: logs,
          cameras: const [_gate, _hall],
          accessSystems: () async => [(2, 'Main ACM')],
          integrations: () async => [(5, 'Fire panel')],
          users: () async => ['sam', 'jo'],
          openRecording: (_, camera, at) =>
              opened.add((camera: camera, at: at)),
          saveCsv: (file) async {
            saved.add(file);
            return '/home/ann/logs.csv';
          },
          pageSize: pageSize,
          now: () => _now,
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return (logs, opened, saved);
}

void main() {
  group('LogQuery', () {
    test('asks with sorted lists, so the same filters ask the same way', () {
      final q = LogQuery(
        types: const {'server', 'device'},
        severities: const {LogSeverity.error, LogSeverity.warning},
        sources: {
          const LogSourcePick('user', name: 'sam'),
          LogSourcePick('camera', id: 3),
          LogSourcePick('disk'),
        },
        text: '  gate ',
        from: DateTime.utc(2026, 12, 16, 11),
        to: DateTime.utc(2026, 12, 16, 12),
      );
      expect(q.toQuery(beforeId: 's42', limit: 5000), {
        'types': 'device,server',
        'severities': 'error,warning',
        'sources': 'camera:3,disk,user:sam',
        'q': 'gate',
        'from': '2026-12-16T11:00:00.000Z',
        'to': '2026-12-16T12:00:00.000Z',
        'before_id': 's42',
        'limit': '1000',
      });
      expect(const LogQuery().toQuery(), isEmpty);
      expect(const LogQuery().isEmpty, isTrue);
      expect(q.isEmpty, isFalse);
      expect(
        q,
        LogQuery(
          types: const {'device', 'server'},
          severities: const {LogSeverity.warning, LogSeverity.error},
          sources: {
            const LogSourcePick('disk'),
            LogSourcePick('camera', id: 3),
            LogSourcePick('user', name: 'SAM'),
          },
          text: '  gate ',
          from: DateTime.utc(2026, 12, 16, 11),
          to: DateTime.utc(2026, 12, 16, 12),
        ),
      );
    });

    test('says what the server would refuse', () {
      expect(const LogQuery().problem, isNull);
      expect(
        LogQuery(text: 'x' * 201).problem,
        'Search for at most 200 characters.',
      );
      expect(
        LogQuery(
          from: DateTime(2026, 12, 16, 12),
          to: DateTime(2026, 12, 16, 11),
        ).problem,
        'The start of the time must be before its end.',
      );
      expect(
        LogQuery(
          sources: {
            for (var i = 1; i <= 501; i++) LogSourcePick('camera', id: i),
          },
        ).problem,
        'Pick at most 500 sources.',
      );
    });

    test('entries and pages read what the server sends, and put up with '
        'what they do not know', () {
      final page = LogPage.fromJson({
        'entries': [
          {
            'id': 's9',
            'at': '2026-12-16T11:00:00Z',
            'type': 'device',
            'severity': 'error',
            'source_kind': 'camera',
            'source_id': 3,
            'source_name': 'Gate',
            'code': 'camera.offline',
            'message': 'Camera offline.',
            'data': {'path': 'cam3_hi'},
          },
          'not an entry',
          {'id': 'a2', 'severity': 'critical', 'source_kind': 'user'},
        ],
        'next_before_id': '1765882800-a2',
      });
      expect(page.nextBeforeId, '1765882800-a2');
      expect(page.entries, hasLength(2));
      final e = page.entries.first;
      expect(e.at, DateTime.utc(2026, 12, 16, 11).toLocal());
      expect(e.severity, LogSeverity.error);
      expect(e.cameraId, 3);
      expect(e.data, {'path': 'cam3_hi'});
      expect(page.entries.last.severity, LogSeverity.info);
      expect(page.entries.last.cameraId, isNull);
      expect(LogPage.fromJson({'entries': []}).nextBeforeId, isNull);
      expect(
        LogPage.fromJson({'entries': [], 'next_before_id': ''}).nextBeforeId,
        isNull,
      );
    });
  });

  test('event history says when site logs go with it', () {
    expect(HistorySettings.fromJson({'site_logs': true}).siteLogs, isTrue);
    // Servers before 0.22 have no site logs and leave it out.
    expect(HistorySettings.fromJson({'retention_days': 30}).siteLogs, isFalse);
  });

  group('Site logs', () {
    testWidgets('list entries with their time, severity, type, source and '
        'message', (tester) async {
      final (logs, _, _) = await _pump(tester);
      expect(logs.pages, [
        {'limit': '200'},
      ]);
      for (final h in ['Time', 'Severity', 'Type', 'Source', 'Message']) {
        expect(find.text(h), findsWidgets);
      }
      expect(find.text('Camera offline 6.'), findsOneWidget);
      expect(find.text('camera.update, camera 3 (Gate) 4'), findsOneWidget);
      expect(find.text('Main ACM'), findsWidgets);
      // A severity always shows as an icon and a word.
      expect(find.text('Error'), findsWidgets);
      expect(find.byIcon(Icons.error), findsWidgets);
      expect(find.byIcon(Icons.warning_amber_rounded), findsWidgets);
      expect(find.text('Information'), findsWidgets);
      expect(find.text('Cameras and devices'), findsWidgets);
      expect(find.text('6 entries, the end of the list'), findsOneWidget);
    });

    testWidgets('Load older pages back from where the last page ended', (
      tester,
    ) async {
      final (logs, _, _) = await _pump(
        tester,
        source: FakeSiteLogs(count: 5),
        pageSize: 2,
      );
      expect(find.text('Load older'), findsOneWidget);
      await tester.tap(find.text('Load older'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Load older'));
      await tester.pumpAndSettle();
      expect(logs.pages, [
        {'limit': '2'},
        {'before_id': 's4', 'limit': '2'},
        {'before_id': 's2', 'limit': '2'},
      ]);
      expect(find.text('Load older'), findsNothing);
      expect(find.text('5 entries, the end of the list'), findsOneWidget);
    });

    testWidgets('Show and Severity narrow what is asked for', (tester) async {
      final (logs, _, _) = await _pump(tester);
      // Users is under Show and in the Sources tree; Show comes first.
      await tester.tap(find.widgetWithText(CheckboxListTile, 'Users').first);
      await tester.pumpAndSettle();
      expect(logs.pages.last, {
        'types': 'access,device,server',
        'limit': '200',
      });
      await tester.tap(find.widgetWithText(FilterChip, 'Information'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {
        'types': 'access,device,server',
        'severities': 'error,warning',
        'limit': '200',
      });

      // Nothing picked asks for nothing and says why.
      final asked = logs.pages.length;
      for (final t in ['Server', 'Cameras and devices', 'Access control']) {
        await tester.tap(find.widgetWithText(CheckboxListTile, t).first);
        await tester.pumpAndSettle();
      }
      expect(logs.pages.length, asked + 2);
      expect(find.text('Check the filters'), findsOneWidget);
      expect(find.text('Pick at least one thing to show.'), findsOneWidget);

      await tester.tap(find.text('Clear filters').first);
      await tester.pumpAndSettle();
      expect(logs.pages.last, {'limit': '200'});
      expect(find.text('Clear filters'), findsNothing);
    });

    testWidgets('search waits for typing to stop', (tester) async {
      final (logs, _, _) = await _pump(tester);
      await tester.enterText(find.widgetWithText(TextField, 'Search'), 'gate');
      await tester.pump(const Duration(milliseconds: 100));
      expect(logs.pages, hasLength(1));
      await tester.pump(const Duration(milliseconds: 600));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {'q': 'gate', 'limit': '200'});
    });

    testWidgets('Sources pick a whole kind, a group or one source, and can '
        'be found by name', (tester) async {
      final (logs, _, _) = await _pump(tester);
      // Cameras are open at the start; groups are closed.
      expect(find.widgetWithText(CheckboxListTile, 'Hall'), findsOneWidget);
      expect(find.widgetWithText(CheckboxListTile, 'Gate'), findsNothing);
      await tester.ensureVisible(find.byTooltip('Show what is in Outside'));
      await tester.tap(find.byTooltip('Show what is in Outside'));
      await tester.pumpAndSettle();
      await tester.ensureVisible(find.widgetWithText(CheckboxListTile, 'Gate'));
      await tester.tap(find.widgetWithText(CheckboxListTile, 'Gate'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {'sources': 'camera:3', 'limit': '200'});
      expect(find.text('1 source picked'), findsOneWidget);

      // Ticking Cameras picks every camera, then unticking one keeps the
      // rest.
      await tester.tap(find.widgetWithText(CheckboxListTile, 'Cameras'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {'sources': 'camera', 'limit': '200'});
      await tester.tap(find.widgetWithText(CheckboxListTile, 'Hall'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {'sources': 'camera:3', 'limit': '200'});
      final cameras = tester.widget<CheckboxListTile>(
        find.widgetWithText(CheckboxListTile, 'Cameras'),
      );
      expect(cameras.value, isNull);

      // Find a source: the access system loaded for the tree.
      await tester.enterText(
        find.widgetWithText(TextField, 'Find a source'),
        'acm',
      );
      await tester.pumpAndSettle();
      expect(find.widgetWithText(CheckboxListTile, 'Main ACM'), findsOneWidget);
      expect(find.widgetWithText(CheckboxListTile, 'Hall'), findsNothing);
      await tester.tap(find.widgetWithText(CheckboxListTile, 'Main ACM'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {
        'sources': 'access_system:2,camera:3',
        'limit': '200',
      });
      await tester.enterText(
        find.widgetWithText(TextField, 'Find a source'),
        'nothing like it',
      );
      await tester.pumpAndSettle();
      expect(find.text('No source has that name.'), findsOneWidget);
    });

    testWidgets('When picks a time, or a custom one with a duration', (
      tester,
    ) async {
      final (logs, _, _) = await _pump(tester);
      await tester.tap(
        find.widgetWithText(RadioListTile<LogWhen>, 'Last hour'),
      );
      await tester.pumpAndSettle();
      expect(logs.pages.last, {
        'from': DateTime(2026, 12, 16, 11).toUtc().toIso8601String(),
        'limit': '200',
      });
      await tester.tap(find.widgetWithText(RadioListTile<LogWhen>, 'Today'));
      await tester.pumpAndSettle();
      expect(
        logs.pages.last['from'],
        DateTime(2026, 12, 16).toUtc().toIso8601String(),
      );

      await tester.ensureVisible(find.text('Custom…'));
      await tester.tap(find.text('Custom…'));
      await tester.pumpAndSettle();
      expect(find.text('Custom time'), findsOneWidget);
      expect(find.textContaining('From: '), findsOneWidget);
      expect(find.textContaining('To: '), findsOneWidget);
      await tester.tap(find.text('1 hour'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('6 hours').last);
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(FilledButton, 'Show'));
      await tester.pumpAndSettle();
      expect(logs.pages.last, {
        'from': DateTime(2026, 12, 16, 11).toUtc().toIso8601String(),
        'to': DateTime(2026, 12, 16, 17).toUtc().toIso8601String(),
        'limit': '200',
      });
      expect(find.text('Change the time'), findsOneWidget);

      // Cancel keeps what was picked.
      final asked = logs.pages.length;
      await tester.tap(find.text('Change the time'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(logs.pages.length, asked);
    });

    testWidgets('Download CSV saves what the filters match', (tester) async {
      final (logs, _, saved) = await _pump(tester);
      await tester.tap(find.widgetWithText(FilterChip, 'Information'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Download CSV'));
      await tester.pumpAndSettle();
      expect(logs.csv, [
        {'severities': 'error,warning'},
      ]);
      expect(saved.single.fileName, 'logs-2026-12-16.csv');
      expect(find.text('Logs saved to /home/ann/logs.csv.'), findsOneWidget);
    });

    testWidgets('a camera row opens its recording at that time', (
      tester,
    ) async {
      final (_, opened, _) = await _pump(tester);
      final buttons = find.byTooltip('Open recording at this time');
      // Only the camera entries have one.
      expect(buttons, findsNWidgets(2));
      await tester.tap(buttons.first);
      await tester.pumpAndSettle();
      expect(opened.single.camera.name, 'Gate');
      expect(opened.single.at, _now);
    });

    testWidgets('an older server says it keeps no site logs', (tester) async {
      await _pump(tester, source: FakeSiteLogs(older: true));
      expect(find.text('This server keeps no site logs'), findsOneWidget);
      expect(find.textContaining('version 0.22 or later'), findsOneWidget);
      final download = tester.widget<ButtonStyleButton>(
        find.ancestor(
          of: find.text('Download CSV'),
          matching: find.bySubtype<ButtonStyleButton>(),
        ),
      );
      expect(download.onPressed, isNull);
    });

    testWidgets('fit a phone at 200% text, with the filters folded', (
      tester,
    ) async {
      final (logs, opened, _) = await _pump(
        tester,
        size: const Size(390, 844),
        textScale: 2,
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Time'), findsNothing);
      expect(find.text('Search'), findsNothing);
      await tester.tap(find.text('Filters'));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull);
      expect(find.text('Search'), findsOneWidget);
      await tester.tap(find.text('Filters'));
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Open recording at this time').first);
      await tester.pumpAndSettle();
      expect(opened, hasLength(1));
      expect(logs.pages, hasLength(1));
    });

    testWidgets('screen readers get a label for every button', (tester) async {
      final handle = tester.ensureSemantics();
      await _pump(tester);
      await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
      handle.dispose();
    });

    testWidgets('on a phone, screen readers hear whether the filters are '
        'open', (tester) async {
      final handle = tester.ensureSemantics();
      await _pump(tester, size: const Size(390, 844));
      await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
      final filters = find.bySemanticsLabel(RegExp('^Filters'));
      expect(
        tester.getSemantics(filters),
        isSemantics(
          isButton: true,
          hasExpandedState: true,
          isExpanded: false,
          hint: 'Shows the filters',
        ),
      );
      await tester.tap(find.text('Filters'));
      await tester.pumpAndSettle();
      expect(
        tester.getSemantics(filters),
        isSemantics(
          hasExpandedState: true,
          isExpanded: true,
          hint: 'Hides the filters',
        ),
      );
      await expectLater(tester, meetsGuideline(labeledTapTargetGuideline));
      handle.dispose();
    });
  });

  group('Server settings', () {
    testWidgets('Logs hold the site logs and the audit log', (tester) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(source: LogsAdmin(), me: me),
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.text(
          'What happened to cameras, the server and doors, and who did what',
        ),
        findsOneWidget,
      );
      await tester.ensureVisible(find.widgetWithText(Tab, 'Logs'));
      await tester.tap(find.widgetWithText(Tab, 'Logs'));
      await tester.pumpAndSettle();
      expect(find.byType(SiteLogsView), findsOneWidget);
      expect(find.text('Camera offline 6.'), findsOneWidget);

      await tester.tap(find.text('Audit log'));
      await tester.pumpAndSettle();
      expect(find.textContaining('entry 20'), findsOneWidget);
      expect(find.text('Camera offline 6.'), findsNothing);
    });

    testWidgets('Event history on the System tab opens the audit log', (
      tester,
    ) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(source: _LogsHistoryAdmin(), me: me),
        ),
      );
      await tester.pumpAndSettle();
      Future<void> openSystem() async {
        await tester.tap(find.widgetWithText(Tab, 'System'));
        await tester.pumpAndSettle();
      }

      Future<void> openAuditFromSystem() async {
        await openSystem();
        final open = find.widgetWithText(TextButton, 'Open Audit log');
        await tester.ensureVisible(open);
        await tester.pumpAndSettle();
        expect(
          find.text('The audit log has its own setting, under Logs.'),
          findsOneWidget,
        );
        await tester.tap(open);
        await tester.pumpAndSettle();
      }

      // The tile says site log entries go with event history.
      await openSystem();
      expect(
        find.text(
          'Alarms, door events, external data, site log entries and the '
          'search index are kept as long as the video: 365 days now.',
        ),
        findsOneWidget,
      );

      await tester.tap(find.widgetWithText(TextButton, 'Change'));
      await tester.pumpAndSettle();
      expect(
        find.textContaining('the site logs’ camera and server entries'),
        findsOneWidget,
      );
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();

      await openAuditFromSystem();
      expect(find.byType(AuditLogTab), findsOneWidget);
      expect(find.textContaining('entry 20'), findsOneWidget);
      expect(find.text('Camera offline 6.'), findsNothing);

      // After picking the site logs, it still opens the audit log.
      await tester.tap(find.text('Site logs'));
      await tester.pumpAndSettle();
      expect(find.text('Camera offline 6.'), findsOneWidget);
      await openAuditFromSystem();
      expect(find.textContaining('entry 20'), findsOneWidget);
      expect(find.text('Camera offline 6.'), findsNothing);
    });

    testWidgets('opened on the audit log, Logs show it first', (tester) async {
      setSize(tester, const Size(1300, 900));
      const me = User(id: 1, username: 'ann', role: 'admin');
      final admin = LogsAdmin();
      await tester.pumpWidget(
        MaterialApp(
          home: SettingsPage(
            source: admin,
            me: me,
            initialTab: SettingsTab.audit,
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byType(AuditLogTab), findsOneWidget);
      expect(find.textContaining('entry 20'), findsOneWidget);
      await tester.tap(find.text('Site logs'));
      await tester.pumpAndSettle();
      expect(find.text('Camera offline 6.'), findsOneWidget);
    });
  });
}
