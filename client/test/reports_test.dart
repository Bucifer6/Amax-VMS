import 'dart:convert';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/screens/reports.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show setSize;

/// The report in the F3 contract: three days, server time two hours
/// ahead of UTC.
Map<String, dynamic> reportJson({
  int alarms = 6,
  bool truncated = false,
  String before = '2026-12-03T22:00:00Z',
  String generated = '2026-12-03T22:00:00Z',
}) => {
  'after': '2026-11-30T22:00:00Z',
  'before': before,
  'time_zone': 'TST',
  'totals': {
    'alarms': alarms,
    'acknowledged': 4,
    'resolved': 3,
    'escalated': 1,
    'waiting': 1,
    'false_alarms': 1,
  },
  'by_priority': {'1': 2, '2': 0, '3': 3, '4': 1},
  'by_kind': [
    {'kind': 'motion', 'count': 2},
    {'kind': 'tamper', 'count': 2},
    {'kind': 'fire', 'count': 1},
    {'kind': 'rule', 'count': 1},
  ],
  'by_disposition': [
    {
      'code': 'genuine',
      'label': 'Genuine: police or keyholder called',
      'count': 1,
    },
    {
      'code': 'false_environment',
      'label': 'False alarm: weather, animals or light',
      'count': 1,
    },
    {'code': '', 'label': 'No outcome given', 'count': 1},
  ],
  'false_alarm_rate': 0.3333,
  'by_day': [
    {
      'day': '2026-12-01',
      'count': 3,
      'by_priority': {'1': 2, '2': 0, '3': 0, '4': 1},
    },
    {
      'day': '2026-12-02',
      'count': 1,
      'by_priority': {'1': 0, '2': 0, '3': 1, '4': 0},
    },
    {
      'day': '2026-12-03',
      'count': 2,
      'by_priority': {'1': 0, '2': 0, '3': 2, '4': 0},
    },
  ],
  'by_hour': [
    0,
    1,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    3,
    0,
    1,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    0,
    1,
  ],
  'top_cameras': [
    {'camera_id': 1, 'name': 'Gate', 'count': 3, 'false_alarms': 1},
    {'camera_id': 12, 'name': '', 'count': 2, 'false_alarms': 0},
  ],
  'time_to_ack': {
    'median_seconds': 45,
    'p90_seconds': 438,
    'count': 4,
    'by_priority': {
      '1': {'median_seconds': 45, 'p90_seconds': 57, 'count': 2},
      '2': {'median_seconds': null, 'p90_seconds': null, 'count': 0},
      '3': {'median_seconds': 600, 'p90_seconds': 600, 'count': 1},
      '4': {'median_seconds': 10, 'p90_seconds': 10, 'count': 1},
    },
  },
  'time_to_resolve': {
    'median_seconds': 300,
    'p90_seconds': 540,
    'count': 3,
    'by_priority': {
      '1': {'median_seconds': 210, 'p90_seconds': 282, 'count': 2},
      '2': {'median_seconds': null, 'p90_seconds': null, 'count': 0},
      '3': {'median_seconds': 600, 'p90_seconds': 600, 'count': 1},
      '4': {'median_seconds': null, 'p90_seconds': null, 'count': 0},
    },
  },
  'operators': [
    {
      'username': 'sam',
      'acknowledged': 3,
      'resolved': 2,
      'median_ack_seconds': 30,
    },
    {
      'username': 'jo',
      'acknowledged': 0,
      'resolved': 1,
      'median_ack_seconds': null,
    },
  ],
  'alarm_rate': {
    'average_per_10_minutes': 0.01,
    'peak_per_10_minutes': 3,
    'peak_at': '2026-12-01T08:00:00Z',
  },
  'truncated': truncated,
  'generated_at': generated,
};

/// A server's alarm reports, noting each query.
class FakeReports implements ReportSource {
  final queries = <Map<String, String>>[];
  final csvQueries = <Map<String, String>>[];
  Map<String, dynamic> Function(ReportQuery q) answer = (_) => reportJson();
  Object? failWith;
  bool csvTruncated = false;

  @override
  Future<AlarmReport> alarmReport(ReportQuery query) async {
    queries.add(query.toQuery());
    if (failWith case final e?) throw e;
    return AlarmReport.fromJson(answer(query));
  }

  @override
  Future<CsvFile> alarmReportCsv(ReportQuery query) async {
    csvQueries.add(query.toQuery());
    if (failWith case final e?) throw e;
    return (
      fileName: 'alarms-2026-12-01-to-2026-12-03.csv',
      bytes: utf8.encode('id,started\n1,2026-12-01T10:00:00+02:00\n'),
      truncated: csvTruncated,
    );
  }
}

final now = DateTime(2026, 12, 13, 12);

const cams = [
  Camera(
    id: 1,
    name: 'Gate',
    manufacturer: '',
    model: '',
    streams: [],
    group: 'Head office/Car park',
  ),
  Camera(
    id: 2,
    name: 'Yard',
    manufacturer: '',
    model: '',
    streams: [],
    group: 'Depot',
  ),
];

Future<List<String>> pumpReports(
  WidgetTester tester,
  FakeReports src, {
  Board? board,
  Size size = const Size(1300, 1000),
}) async {
  setSize(tester, size);
  final saved = <String>[];
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: ReportsPage(
        source: src,
        cameras: cams,
        board: board,
        now: () => now,
        saveCsv: (f) async {
          saved.add('${f.fileName} ${utf8.decode(f.bytes).length}');
          return '/saved/${f.fileName}';
        },
      ),
    ),
  );
  await tester.pumpAndSettle();
  return saved;
}

Finder kpi(String label, String value) => find.descendant(
  of: find.byKey(ValueKey('kpi $label')),
  matching: find.text(value),
);

void main() {
  group('the report', () {
    test('reads every part of the contract', () {
      final r = AlarmReport.fromJson(reportJson());
      expect(r.after, DateTime.utc(2026, 11, 30, 22).toLocal());
      expect(r.timeZone, 'TST');
      expect(r.totals.alarms, 6);
      expect(r.totals.falseAlarms, 1);
      expect(r.byPriority, {1: 2, 2: 0, 3: 3, 4: 1});
      expect(r.byKind.first.kind, 'motion');
      expect(r.byDisposition[1].isFalse, isTrue);
      expect(r.falseAlarmRate, closeTo(0.3333, 1e-9));
      expect(r.byDay.first.date, DateTime(2026, 12, 1));
      expect(r.byDay.first.byPriority[4], 1);
      expect(r.byHour, hasLength(24));
      expect(r.byHour[10], 3);
      expect(r.topCameras[1].name, '');
      expect(r.timeToAck.all.median, 45);
      expect(r.timeToAck.of(2).median, isNull);
      expect(r.timeToAck.of(2).count, 0);
      expect(r.timeToResolve.of(1).p90, 282);
      expect(r.operators[1].medianAck, isNull);
      expect(r.alarmRate.peak, 3);
      expect(r.alarmRate.peakAt, DateTime.utc(2026, 12, 1, 8).toLocal());
      expect(r.truncated, isFalse);
      expect(r.runsToNow, isTrue);
      expect(r.cameraId, isNull);
    });

    test('missing or odd fields still read', () {
      final r = AlarmReport.fromJson({
        'after': '2026-12-01T00:00:00Z',
        'before': '2026-12-02T00:00:00Z',
        'totals': {'alarms': 'six', 'resolved': 2},
        'by_priority': {'4': 1},
        'by_kind': [
          'not a kind',
          {'kind': 'motion', 'count': 2.0},
        ],
        'false_alarm_rate': 1.7,
        'by_hour': [1, 2, 3],
        'time_to_ack': {'median_seconds': 30, 'count': 0},
        'operators': null,
        'camera_id': 3,
      });
      expect(r.totals.alarms, 0);
      expect(r.totals.resolved, 2);
      expect(r.byPriority, {1: 0, 2: 0, 3: 0, 4: 1});
      expect(r.byKind.single.count, 2);
      expect(r.falseAlarmRate, 1);
      expect(r.byHour, [1, 2, 3, ...List.filled(21, 0)]);
      expect(r.byDay, isEmpty);
      expect(r.timeZone, '');
      // Nothing measured reads as nothing, not as 30 seconds.
      expect(r.timeToAck.all.median, isNull);
      expect(r.timeToAck.of(3).count, 0);
      expect(r.operators, isEmpty);
      expect(r.alarmRate.peakAt, isNull);
      expect(r.cameraId, 3);
    });

    test('times and shares read as people say them', () {
      expect(formatSeconds(null), '–');
      expect(formatSeconds(7.5), '7.5 s');
      expect(formatSeconds(45), '45 s');
      expect(formatSeconds(438), '7 min 18 s');
      expect(formatSeconds(600), '10 min');
      expect(formatSeconds(3900), '1 h 5 min');
      expect(formatSeconds(100000), '1 day 3 h');
      expect(formatShare(null), '–');
      expect(formatShare(0), '0%');
      expect(formatShare(0.3333), '33%');
      expect(formatShare(0.045), '4.5%');
      expect(formatShare(0.05), '5%');
    });

    test('ranges end now or at the end of the last day chosen', () {
      final t = DateTime(2026, 12, 13, 12);
      expect(reportRange(ReportRange.day, t).after, DateTime(2026, 12, 12, 12));
      expect(reportRange(ReportRange.week, t).after, DateTime(2026, 12, 6, 12));
      expect(
        reportRange(ReportRange.month, t).after,
        DateTime(2026, 11, 13, 12),
      );
      expect(reportRange(ReportRange.month, t).before, isNull);
      final c = reportRange(
        ReportRange.custom,
        t,
        custom: DateTimeRange(
          start: DateTime(2026, 12, 1, 15),
          end: DateTime(2026, 12, 3),
        ),
      );
      expect(c.after, DateTime(2026, 12, 1));
      expect(c.before, DateTime(2026, 12, 4));
    });

    test('the query sends only what was chosen, and checks the range', () {
      expect(const ReportQuery().toQuery(), isEmpty);
      final q = ReportQuery(
        after: DateTime.utc(2026, 12, 1),
        before: DateTime.utc(2026, 12, 4),
        cameraId: 3,
        group: ' Head office ',
      );
      expect(q.toQuery(), {
        'after': '2026-12-01T00:00:00.000Z',
        'before': '2026-12-04T00:00:00.000Z',
        'camera': '3',
        'group': 'Head office',
      });
      expect(q.problem, isNull);
      expect(
        ReportQuery(
          after: DateTime(2026, 12, 4),
          before: DateTime(2026, 12, 4),
        ).problem,
        'The start of the range must be before its end.',
      );
      expect(
        ReportQuery(
          after: DateTime(2025, 1, 1),
          before: DateTime(2026, 12, 4),
        ).problem,
        'A report covers at most 366 days.',
      );
    });
  });

  group('Reports page', () {
    testWidgets('shows the KPI tiles, charts and tables of the report', (
      tester,
    ) async {
      final src = FakeReports();
      await pumpReports(tester, src);
      expect(kpi('Alarms', '6'), findsOneWidget);
      expect(
        kpi('Alarms', '4 acknowledged, 3 resolved, 1 still waiting'),
        findsOneWidget,
      );
      expect(kpi('False-alarm rate', '33%'), findsOneWidget);
      expect(kpi('False-alarm rate', '1 of 3 resolved alarms'), findsOneWidget);
      expect(kpi('Median time to acknowledge', '45 s'), findsOneWidget);
      expect(
        kpi('Median time to acknowledge', '90% within 7 min 18 s'),
        findsOneWidget,
      );
      expect(kpi('Escalated', '1'), findsOneWidget);
      expect(kpi('Peak alarms per 10 min', '3'), findsOneWidget);
      expect(find.text('Alarms by day'), findsOneWidget);
      expect(find.textContaining('server time (TST)'), findsWidgets);
      // Bars say what they hold in a tooltip.
      expect(
        find.byTooltip(
          RegExp(r'3 alarms\. Critical 1, high 0, normal 0, low 2'),
        ),
        findsOneWidget,
      );
      expect(find.byTooltip('10:00 to 11:00: 3 alarms'), findsOneWidget);
      expect(find.text('Tampering'), findsOneWidget);
      expect(
        find.text('False alarm: weather, animals or light'),
        findsOneWidget,
      );
      await tester.scrollUntilVisible(
        find.text('Top cameras'),
        300,
        scrollable: find.byType(Scrollable).first,
      );
      expect(find.text('Gate'), findsOneWidget);
      expect(find.text('Camera 12 (removed)'), findsOneWidget);
      await tester.scrollUntilVisible(
        find.text('Operators'),
        300,
        scrollable: find.byType(Scrollable).first,
      );
      expect(find.text('sam'), findsOneWidget);
      expect(find.text('30 s'), findsOneWidget);
      // The 7 days up to now, for every camera the user sees.
      expect(src.queries.single, {'after': '2026-12-06T12:00:00.000Z'});
    }, skip: false);

    testWidgets('changing the range or cameras makes the report again', (
      tester,
    ) async {
      final src = FakeReports();
      await pumpReports(tester, src);
      await tester.tap(find.text('24 h'));
      await tester.pumpAndSettle();
      expect(src.queries.last, {
        'after': DateTime(2026, 12, 12, 12).toUtc().toIso8601String(),
      });
      await tester.tap(find.text('30 days'));
      await tester.pumpAndSettle();
      expect(src.queries.last, {
        'after': DateTime(2026, 11, 13, 12).toUtc().toIso8601String(),
      });

      await tester.tap(find.text('All my cameras'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Group: Head office').last);
      await tester.pumpAndSettle();
      expect(src.queries.last['group'], 'Head office');
      await tester.tap(find.text('Group: Head office').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Yard').last);
      await tester.pumpAndSettle();
      expect(src.queries.last['camera'], '2');
      expect(src.queries.last.containsKey('group'), isFalse);

      // A custom range runs from the start of the first day to the end
      // of the last.
      await tester.tap(find.text('Custom'));
      await tester.pumpAndSettle();
      expect(find.text('Days to report on'), findsOneWidget);
      await tester.tap(find.text('Show report'));
      await tester.pumpAndSettle();
      expect(src.queries.last, {
        'after': DateTime(2026, 12, 7).toUtc().toIso8601String(),
        'before': DateTime(2026, 12, 14).toUtc().toIso8601String(),
        'camera': '2',
      });
      expect(src.queries, hasLength(6));
    });

    testWidgets('Download CSV saves the alarms of the report shown', (
      tester,
    ) async {
      final src = FakeReports()..csvTruncated = true;
      final saved = await pumpReports(tester, src);
      await tester.tap(find.text('Download CSV'));
      await tester.pumpAndSettle();
      expect(saved.single, startsWith('alarms-2026-12-01-to-2026-12-03.csv'));
      // The same range the report covers.
      expect(src.csvQueries.single, {
        'after': '2026-11-30T22:00:00.000Z',
        'before': '2026-12-03T22:00:00.000Z',
      });
      expect(
        find.textContaining(
          'Alarm list saved to /saved/alarms-2026-12-01-to-2026-12-03.csv. '
          'It holds only the newest 200,000 alarms',
        ),
        findsOneWidget,
      );
    });

    testWidgets('an empty range, a cut-short report and a failure say so', (
      tester,
    ) async {
      final src = FakeReports()
        ..answer = (_) => {
          ...reportJson(alarms: 0),
          'false_alarm_rate': null,
          'totals': {'alarms': 0},
          'time_to_ack': {'median_seconds': null, 'count': 0},
          'by_kind': [],
          'by_disposition': [],
          'top_cameras': [],
          'operators': [],
          'alarm_rate': {'average_per_10_minutes': 0, 'peak_per_10_minutes': 0},
        };
      await pumpReports(tester, src);
      expect(find.text('No alarms in this range'), findsOneWidget);
      expect(kpi('False-alarm rate', '–'), findsOneWidget);
      expect(kpi('False-alarm rate', 'No resolved alarms'), findsOneWidget);
      expect(kpi('Median time to acknowledge', '–'), findsOneWidget);

      src.answer = (_) => reportJson(truncated: true);
      await tester.tap(find.byTooltip('Make the report again'));
      await tester.pumpAndSettle();
      expect(find.textContaining('More than 200,000 alarms'), findsOneWidget);

      src.failWith = const ApiException(500, 'alarm report failed');
      await tester.tap(find.text('24 h'));
      await tester.pumpAndSettle();
      expect(find.text('Cannot make the report'), findsOneWidget);
      expect(find.text('alarm report failed'), findsOneWidget);
      src.failWith = null;
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(kpi('Alarms', '6'), findsOneWidget);
    });

    testWidgets('a camera the user can\'t see offers all their cameras', (
      tester,
    ) async {
      final src = FakeReports();
      await pumpReports(tester, src);
      src.failWith = const ApiException(404, 'camera not found');
      await tester.tap(find.text('All my cameras'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Gate').last);
      await tester.pumpAndSettle();
      expect(find.text('camera not found'), findsOneWidget);
      src.failWith = null;
      await tester.tap(find.text('Show all my cameras'));
      await tester.pumpAndSettle();
      expect(src.queries.last.containsKey('camera'), isFalse);
      expect(kpi('Alarms', '6'), findsOneWidget);
    });

    testWidgets('fits a phone, custom days included', (tester) async {
      final src = FakeReports();
      await pumpReports(tester, src, size: const Size(400, 800));
      await tester.tap(find.text('Custom'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Show report'));
      await tester.pumpAndSettle();
      expect(find.byTooltip('Change days'), findsOneWidget);
      for (final title in ['Top cameras', 'Operators']) {
        await tester.scrollUntilVisible(
          find.text(title),
          300,
          scrollable: find.byType(Scrollable).first,
        );
      }
      expect(tester.takeException(), isNull);
    });

    testWidgets('an older server has no reports', (tester) async {
      final src = FakeReports()
        ..failWith = const NotOnServer(404, 'The server answered 404.');
      await pumpReports(tester, src);
      expect(find.text('Reports need a newer server'), findsOneWidget);
      final download = tester.widget<TextButton>(
        find.ancestor(
          of: find.text('Download CSV'),
          matching: find.byWidgetPredicate((w) => w is TextButton),
        ),
      );
      expect(download.onPressed, isNull);
    });

    testWidgets('new alarms after the report was made are pointed out', (
      tester,
    ) async {
      final made = DateTime.now().toUtc();
      final src = FakeReports()
        ..answer = (_) => reportJson(
          before: made.toIso8601String(),
          generated: made.toIso8601String(),
        );
      final board = Board(FakeSource());
      await board.refresh();
      await pumpReports(tester, src, board: board);
      expect(find.textContaining('since this report was made'), findsNothing);
      board.apply(
        VmsEvent(
          id: 'a1',
          type: 'alarm.started',
          at: made.add(const Duration(minutes: 1)),
          cameraId: 1,
          data: const {'alarm_id': 501, 'kind': 'motion', 'priority': 3},
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('1 alarm since this report was made.'), findsOneWidget);
      await tester.tap(find.text('Make it again'));
      await tester.pumpAndSettle();
      expect(src.queries, hasLength(2));
      board.dispose();
    });
  });

  group('Reports are reached', () {
    testWidgets('from the Alarms page', (tester) async {
      setSize(tester, const Size(1300, 900));
      final board = Board(FakeSource());
      await board.refresh();
      var opened = 0;
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: AlarmsPage(
              board: board,
              user: const User(id: 2, username: 'sam', role: 'operator'),
              actions: const VmsActions(),
              openReports: () => opened++,
            ),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.byTooltip('Reports'));
      expect(opened, 1);
      board.dispose();
    });

    for (final (role, shows) in [
      ('operator', true),
      ('admin', true),
      ('viewer', false),
    ]) {
      testWidgets('from the account menu, for a $role: $shows', (tester) async {
        setSize(tester, const Size(1300, 900));
        final board = Board(FakeSource());
        await board.refresh();
        final src = FakeReports();
        await tester.pumpWidget(
          MaterialApp(
            theme: buildTheme(Brightness.light),
            home: HomeShell(
              board: board,
              views: Views.starter([1]),
              user: User(id: 2, username: 'sam', role: role),
              onLogout: () {},
              theme: ThemeChoice(),
              reports: src,
            ),
          ),
        );
        await tester.pumpAndSettle();
        await tester.tap(find.byTooltip('Account and settings'));
        await tester.pumpAndSettle();
        expect(find.text('Reports'), shows ? findsOneWidget : findsNothing);
        if (shows) {
          await tester.tap(find.text('Reports'));
          await tester.pumpAndSettle();
          expect(find.byType(ReportsPage), findsOneWidget);
          expect(src.queries, hasLength(1));
        }
        board.dispose();
      });
    }
  });
}
