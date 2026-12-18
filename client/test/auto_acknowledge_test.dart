import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarm_settings.dart';
import 'package:amax_vms/screens/alarms.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource, standardOutcomes;
import 'alarm_settings_test.dart' show pumpTab, show;

/// A server from 0.19.2, which acknowledges the kinds picked as they
/// start, keeping what was saved as it does.
class AutoAckSource extends LifecycleSource {
  AutoAckSource({Set<String> auto = const {}}) {
    settings = AlarmSettings(
      dispositions: standardOutcomes,
      defaultPriorities: const {'motion': 1, 'tamper': 3, 'fire': 4},
      autoAcknowledge: auto,
      canAutoAcknowledge: true,
    );
  }

  /// What the app asked to save, last.
  AlarmSettings? sent;

  @override
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings s) async {
    sent = s;
    return settings = AlarmSettings(
      priorities: s.priorities,
      dispositions: s.dispositions,
      requireDisposition: s.requireDisposition,
      escalation: s.escalation,
      defaultPriorities: settings.defaultPriorities,
      fallbackPriority: settings.fallbackPriority,
      autoAcknowledge: s.autoAcknowledge,
      canAutoAcknowledge: true,
    );
  }
}

const heading = 'ACKNOWLEDGE AS SOON AS IT STARTS';
Finder chip(String kind) => find.byKey(ValueKey('auto-ack-$kind'));

void main() {
  group('the settings', () {
    test('read from the server, normalised, and sent back sorted', () {
      final s = AlarmSettings.fromJson({
        'auto_acknowledge': [' Tamper', 'input', '', 7],
      });
      expect(s.canAutoAcknowledge, isTrue);
      expect(s.autoAcknowledge, {'tamper', 'input'});
      expect(s.toJson()['auto_acknowledge'], ['input', 'tamper']);
      expect(AlarmSettings.fromJson(s.toJson()), s);
      expect(
        s == s.copyWith(autoAcknowledge: {'tamper'}),
        isFalse,
        reason: 'a change to the list is a change to save',
      );
    });

    test('older servers have none and are sent none', () {
      final s = AlarmSettings.fromJson(const {});
      expect(s.canAutoAcknowledge, isFalse);
      expect(s.autoAcknowledge, isEmpty);
      expect(s.toJson().containsKey('auto_acknowledge'), isFalse);
      // An empty list from a server that has it is still sent, so that
      // clearing it sticks.
      final now = AlarmSettings.fromJson(const {'auto_acknowledge': []});
      expect(now.canAutoAcknowledge, isTrue);
      expect(now.toJson()['auto_acknowledge'], isEmpty);
    });

    test('say what the server would refuse', () {
      const s = AlarmSettings(canAutoAcknowledge: true);
      expect(s.copyWith(autoAcknowledge: {'tamper', 'input'}).problem, isNull);
      expect(
        s.copyWith(autoAcknowledge: {'motion'}).problem,
        'Motion needs no acknowledging, so it can\'t be acknowledged '
        'automatically.',
      );
      expect(
        s.copyWith(autoAcknowledge: {'line_crossing'}).problem,
        'Line crossing needs no acknowledging, so it can\'t be acknowledged '
        'automatically.',
      );
      expect(
        s.copyWith(autoAcknowledge: {'x' * 65}).problem,
        'A kind to acknowledge automatically needs 1 to 64 characters.',
      );
      expect(
        s
            .copyWith(
              autoAcknowledge: {for (var i = 0; i <= 100; i++) 'kind$i'},
            )
            .problem,
        'Acknowledge at most 100 kinds automatically.',
      );
    });
  });

  group('Alarm handling', () {
    testWidgets('admins pick kinds to acknowledge as soon as they start', (
      tester,
    ) async {
      final src = AutoAckSource(auto: {'input'});
      await pumpTab(tester, src);
      await show(tester, find.textContaining('never wait in the queue'));
      expect(find.text(heading), findsOneWidget);
      expect(
        find.textContaining('never wait in the queue or escalate'),
        findsOneWidget,
      );
      await show(tester, chip('tamper'));
      // Motion and detections need no acknowledging, so aren't offered.
      for (final k in ['motion', 'person', 'vehicle', 'line_crossing']) {
        expect(chip(k), findsNothing);
      }
      expect(tester.widget<FilterChip>(chip('input')).selected, isTrue);
      expect(tester.widget<FilterChip>(chip('tamper')).selected, isFalse);
      expect(
        tester.widget<FilterChip>(chip('tamper')).tooltip,
        'Acknowledge Tampering as soon as it starts',
      );
      await tester.tap(chip('tamper'));
      await tester.pump();
      await tester.ensureVisible(chip('input'));
      await tester.tap(chip('input'));
      await tester.pump();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(src.sent!.autoAcknowledge, {'tamper'});
      expect(src.sent!.toJson()['auto_acknowledge'], ['tamper']);
      expect(find.text('Alarm handling saved.'), findsOneWidget);
      expect(tester.widget<FilterChip>(chip('tamper')).selected, isTrue);
    });

    testWidgets('a kind only the server knows is kept and can be cleared', (
      tester,
    ) async {
      final src = AutoAckSource(auto: {'forklift'});
      await pumpTab(tester, src);
      await show(tester, chip('forklift'));
      await tester.ensureVisible(chip('forklift'));
      await tester.pumpAndSettle();
      expect(tester.widget<FilterChip>(chip('forklift')).selected, isTrue);
      await tester.tap(chip('forklift'));
      await tester.pump();
      await tester.tap(find.text('Save'));
      await tester.pumpAndSettle();
      expect(src.sent!.autoAcknowledge, isEmpty);
    });

    testWidgets('older servers don\'t offer it', (tester) async {
      await pumpTab(tester, LifecycleSource());
      await show(tester, find.text('PRIORITY OF EACH KIND'));
      expect(find.text(heading), findsNothing);
      expect(chip('tamper'), findsNothing);
    });

    // Server settings are laid out for a desktop or tablet window.
    testWidgets('fits 200% text', (tester) async {
      tester.view.physicalSize = const Size(800, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: const TextScaler.linear(2)),
            child: child!,
          ),
          home: Scaffold(
            body: AlarmSettingsTab(source: AutoAckSource(auto: {'input'})),
          ),
        ),
      );
      await tester.pumpAndSettle();
      await show(tester, chip('tamper'));
      expect(tester.takeException(), isNull);
      expect(chip('input'), findsOneWidget);
    });
  });

  group('acknowledged automatically', () {
    testWidgets('says so rather than naming a person', (tester) async {
      final at = DateTime.now();
      final a = Alarm(
        id: 1,
        cameraId: 1,
        kind: 'tamper',
        started: at,
        acked: at,
        ackedBy: 'Automatic',
        autoAcknowledged: true,
        lifecycle: true,
        priority: 3,
      );
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: Builder(
              builder: (context) =>
                  Wrap(children: alarmStatePills(context, a, username: 'john')),
            ),
          ),
        ),
      );
      expect(find.text('Acknowledged automatically'), findsOneWidget);
      expect(find.textContaining('Acknowledged by'), findsNothing);
      // The server's history entry for it.
      final (_, _, what, _) = historyEntry(
        AlarmNote(
          id: 1,
          at: at,
          by: 'Automatic',
          text: '',
          action: 'acknowledged',
          detail: 'automatic',
        ),
      );
      expect(what, 'Acknowledged automatically');
      final (_, _, byHand, _) = historyEntry(
        AlarmNote(id: 2, at: at, by: 'jo', text: '', action: 'acknowledged'),
      );
      expect(byHand, 'Acknowledged by jo');
    });
  });
}
