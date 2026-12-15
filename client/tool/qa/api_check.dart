// Calls the API methods the app's pages use against a running server, with
// the app's own API client, and prints what comes back. Not part of the
// test suite:
//
//   flutter test tool/qa/api_check.dart \
//     --dart-define=SERVER=127.0.0.1:7443 \
//     --dart-define=USER=admin --dart-define=PASS=...
//
// It signs in as an admin and reads: alarm settings, the waiting queue by
// priority, an alarm with its history and who it can be forwarded to,
// incidents with an incident's report, the alarm report and its CSV,
// system health, the audit log (two pages, filtered, CSV) and its
// retention, integrations, access systems, users, rules, maps and doors.
//
// With --dart-define=WRITE=true it also handles a test alarm from start to
// end on the first camera (raise, take, note, snooze, wake, forward to
// another operator or admin if there is one, acknowledge in bulk, resolve
// with the first outcome), opens a test incident from it, adds a note and
// a clip, saves its report and closes it. Use it on a test server only:
// the alarm, the incident and its bookmarks stay.
// ignore_for_file: avoid_print
import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:flutter_test/flutter_test.dart';

const _server = String.fromEnvironment(
  'SERVER',
  defaultValue: '127.0.0.1:7443',
);
const _user = String.fromEnvironment('USER', defaultValue: 'admin');
const _pass = String.fromEnvironment('PASS');
const _write = bool.fromEnvironment('WRITE');

void main() => test('api', check, timeout: const Timeout(Duration(minutes: 3)));

Future<void> check() async {
  final base = Uri.parse('https://$_server');
  var c = ApiClient(base);
  try {
    await c.login(_user, _pass);
  } on UntrustedCertificate catch (e) {
    // A test server's own certificate: trust it for this run.
    c = ApiClient(base, pinnedFingerprint: e.fingerprint);
    await c.login(_user, _pass);
  }
  final failed = <String>[];
  Future<T?> t<T>(String name, Future<T> Function() f) async {
    final sw = Stopwatch()..start();
    try {
      final r = await f();
      final s = '$r';
      print(
        'OK  $name ${sw.elapsedMilliseconds}ms '
        '${s.length > 120 ? s.substring(0, 120) : s}',
      );
      return r;
    } catch (e, s) {
      failed.add(name);
      print('ERR $name $e\n${s.toString().split('\n').take(3).join('\n')}');
      return null;
    }
  }

  final settings = await t('alarm settings', c.alarmSettings);
  final queue = await t(
    'waiting alarms by priority',
    () => c.alarms(state: 'waiting', byPriority: true, limit: 500),
  );
  await t('alarms', () => c.alarms(limit: 50));
  if (queue != null && queue.isNotEmpty) {
    await t('alarm ${queue.first.id}', () async {
      final a = await c.alarm(queue.first.id);
      return 'priority ${a.priority}, ${a.state.label}, '
          '${a.history.length} history entries';
    });
    await t('forward targets', () => c.forwardTargets(queue.first.id));
  }
  final incidents = await t('incidents', () => c.incidents());
  if (incidents != null && incidents.isNotEmpty) {
    final id = incidents.first.id;
    await t('incident $id', () async {
      final i = await c.incident(id);
      return '${i.title}: ${i.items.map((x) => x.type.wire).join(', ')}';
    });
    await t('incident $id report', () async {
      final r = await c.incidentReport(id);
      return '${r.fileName}, ${r.html.length} bytes';
    });
  }
  await t('alarm report', () async {
    final r = await c.alarmReport(const ReportQuery());
    return '${r.totals.alarms} alarms, ${r.totals.waiting} waiting, '
        'false-alarm rate ${formatShare(r.falseAlarmRate)}, '
        'median to acknowledge ${formatSeconds(r.timeToAck.all.median)}';
  });
  await t('alarm report CSV', () async {
    final f = await c.alarmReportCsv(const ReportQuery());
    return '${f.fileName}, ${f.bytes.length} bytes';
  });
  await t('health overview', () async {
    final h = await c.healthOverview();
    return '${h.serverStatus.name}: ${h.problems.map((p) => p.key).join(', ')}';
  });
  String entries(AuditPage p) =>
      '${p.entries.length} entries, next before ${p.nextBeforeId ?? 'none'}';
  final page = await t('audit', () async {
    final p = await c.auditPage(const AuditQuery(), limit: 20);
    return p;
  });
  if (page != null) print('    ${entries(page)}');
  final next = page?.nextBeforeId;
  if (next != null) {
    await t('audit next page', () async {
      final p = await c.auditPage(
        const AuditQuery(),
        beforeId: next,
        limit: 20,
      );
      return entries(p);
    });
  }
  await t('audit alarm entries', () async {
    final p = await c.auditPage(const AuditQuery(action: 'alarm.'));
    return entries(p);
  });
  await t('audit CSV', () async {
    final f = await c.auditCsv(const AuditQuery(action: 'alarm.'));
    return '${f.fileName}, ${f.bytes.length} bytes';
  });
  await t('audit settings', () async {
    final s = await c.auditSettings();
    return 'kept ${s.retentionDays} days (0: forever)';
  });
  await t('integrations', c.integrations);
  await t('access systems', c.accessSystems);
  await t('status', c.status);
  await t('users', c.users);
  await t('rules', c.rules);
  await t('webhooks', c.webhooks);
  await t('system', c.systemInfo);
  final maps = await t('maps', c.maps);
  if (maps != null && maps.isNotEmpty) {
    await t('map ${maps.first.id}', () => c.map(maps.first.id));
  }
  await t('doorEvents', () => c.doorEvents());

  if (_write) await _handle(c, settings, t);

  print(failed.isEmpty ? 'ALL OK' : 'FAILED: ${failed.join(', ')}');
  expect(failed, isEmpty);
}

/// Handles a test alarm and a test incident from start to end.
Future<void> _handle(
  ApiClient c,
  AlarmSettings? settings,
  Future<T?> Function<T>(String, Future<T> Function()) t,
) async {
  final cams = await t('cameras', c.cameras);
  if (cams == null || cams.isEmpty) {
    print('SKIP handling: the server has no cameras');
    return;
  }
  final cam = cams.first;
  final a = await t(
    'raise alarm',
    () => c.raiseAlarm(cam.id, note: 'API check'),
  );
  if (a == null) return;
  await t('take', () => c.claimAlarm(a.id));
  await t('note', () => c.addAlarmNote(a.id, 'Checked by the API check'));
  await t('snooze', () => c.snoozeAlarm(a.id, 5));
  await t('wake', () => c.snoozeAlarm(a.id, 0));
  final targets = await t('forward targets', () => c.forwardTargets(a.id));
  if (targets != null && targets.isNotEmpty) {
    await t('forward', () => c.forwardAlarm(a.id, targets.first.username));
  }
  await t('acknowledge in bulk', () async {
    final r = await c.acknowledgeAlarms([a.id]);
    return 'acknowledged ${r.acknowledged}, skipped ${r.skipped}';
  });
  final outcome = settings == null || settings.dispositions.isEmpty
      ? ''
      : settings.dispositions.first.code;
  await t(
    'resolve',
    () => c.resolveAlarm(a.id, disposition: outcome, note: 'API check'),
  );
  await t('history', () async {
    final got = await c.alarm(a.id);
    return got.history.map((e) => e.action).join(', ');
  });
  final i = await t(
    'new incident',
    () => c.createIncident(title: 'API check', alarmIds: [a.id]),
  );
  if (i == null) return;
  await t(
    'incident note',
    () => c.addIncidentItem(i.id, const NewIncidentItem.note('API check')),
  );
  final end = DateTime.now().subtract(const Duration(minutes: 1));
  await t(
    'incident clip',
    () => c.addIncidentItem(
      i.id,
      NewIncidentItem.clip(
        cam.id,
        end.subtract(const Duration(minutes: 1)),
        end,
      ),
    ),
  );
  await t('incident report', () async {
    final r = await c.incidentReport(i.id);
    return '${r.fileName}, ${r.html.length} bytes';
  });
  await t(
    'close incident',
    () => c.updateIncident(i.id, status: 'closed', outcome: 'API check done'),
  );
}
