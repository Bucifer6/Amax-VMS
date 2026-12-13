// Calls the API methods the settings and map pages use against a running
// server and prints what comes back. Not part of the test suite:
//   flutter test tool/qa/api_check.dart
// ignore_for_file: avoid_print
import 'package:amax_vms/api/audit.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/reports.dart';
import 'package:flutter_test/flutter_test.dart';

void main() => test('api', check, timeout: const Timeout(Duration(minutes: 2)));

Future<void> check() async {
  final c = ApiClient(Uri.parse('https://127.0.0.1:7443'));
  try {
    await c.login('qa-root', 'Passw0rd-123');
  } on UntrustedCertificate catch (e) {
    final c2 = ApiClient(
      Uri.parse('https://127.0.0.1:7443'),
      pinnedFingerprint: e.fingerprint,
    );
    await run(c2);
    return;
  }
  await run(c);
}

Future<void> run(ApiClient c) async {
  await c.login('qa-root', 'Passw0rd-123');
  Future<void> t(String n, Future<Object?> Function() f) async {
    final sw = Stopwatch()..start();
    try {
      final r = await f();
      print(
        'OK  $n ${sw.elapsedMilliseconds}ms ${r.toString().length > 120 ? r.toString().substring(0, 120) : r}',
      );
    } catch (e, s) {
      print('ERR $n $e\n${s.toString().split('\n').take(3).join('\n')}');
    }
  }

  await t('users', c.users);
  await t('rules', c.rules);
  await t('webhooks', c.webhooks);
  await t('audit', () => c.auditPage(const AuditQuery()));
  await t('audit settings', c.auditSettings);
  await t('alarm report', () => c.alarmReport(const ReportQuery()));
  await t('health overview', c.healthOverview);
  await t('integrations', c.integrations);
  await t('system', c.systemInfo);
  await t('maps', c.maps);
  await t('map 1', () => c.map(1));
  await t('doorEvents', () => c.doorEvents());
}
