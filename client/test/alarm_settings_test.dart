import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/alarm_settings.dart';
import 'package:amax_vms/screens/settings.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'alarm_lifecycle_test.dart' show LifecycleSource, standardOutcomes;
import 'settings_test.dart' show FakeAdmin, me;

/// An admin's server from 0.19, with alarm settings.
class AlarmAdmin extends FakeAdmin implements AlarmLifecycleSource {
  final alarms = LifecycleSource();

  @override
  Future<AlarmSettings> alarmSettings({int alarmId = 0}) =>
      alarms.alarmSettings(alarmId: alarmId);

  @override
  Future<AlarmSettings> saveAlarmSettings(AlarmSettings s) =>
      alarms.saveAlarmSettings(s);

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

Future<void> pumpTab(WidgetTester tester, LifecycleSource src) async {
  tester.view.physicalSize = const Size(1000, 1000);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(body: AlarmSettingsTab(source: src)),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> show(WidgetTester tester, Finder f) => tester.scrollUntilVisible(
  f,
  200,
  scrollable: find.byType(Scrollable).first,
);

void main() {
  test('new outcome codes come from their names and never repeat', () {
    expect(dispositionCodeFor('Genuine!', const []), 'genuine');
    expect(dispositionCodeFor('Genuine', const ['genuine']), 'genuine_2');
    expect(
      dispositionCodeFor('Genuine', const ['genuine', 'genuine_2']),
      'genuine_3',
    );
    expect(dispositionCodeFor('  ** ', const []), 'outcome');
    expect(
      dispositionCodeFor('False alarm: weather, animals or light', const []),
      'false_alarm_weather_animals_or_l',
    );
    final long = dispositionCodeFor('x' * 40, ['x' * 32]);
    expect(long, '${'x' * 30}_2');
    expect(AlarmSettings.dispositionCode.hasMatch(long), isTrue);
  });

  testWidgets('admins find Alarm handling in Server settings', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(source: AlarmAdmin(), me: me),
      ),
    );
    await tester.pumpAndSettle();
    expect(
      find.text('Priorities, outcomes and when unattended alarms escalate'),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(Tab, 'Alarm handling'));
    await tester.pumpAndSettle();
    expect(find.text('Genuine: police or keyholder called'), findsOneWidget);
  });

  testWidgets('older servers have no Alarm handling', (tester) async {
    tester.view.physicalSize = const Size(1200, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: SettingsPage(source: FakeAdmin(), me: me),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Alarm handling'), findsNothing);
  });

  testWidgets('the editor changes every setting and saves them together', (
    tester,
  ) async {
    final src = LifecycleSource()
      ..settingsError = const ApiException(0, 'Cannot reach the server.');
    await pumpTab(tester, src);
    expect(find.text('Cannot load alarm handling'), findsOneWidget);
    await tester.tap(find.text('Try again'));
    await tester.pumpAndSettle();
    expect(find.text('All saved.'), findsOneWidget);
    FilledButton save() =>
        tester.widget<FilledButton>(find.widgetWithText(FilledButton, 'Save'));
    expect(save().onPressed, isNull, reason: 'nothing to save');
    for (final o in standardOutcomes) {
      expect(find.text(o.label), findsOneWidget);
    }

    // Outcomes: add, rename, remove and move.
    await tester.tap(find.text('Add outcome'));
    await tester.pumpAndSettle();
    await tester.tap(find.widgetWithText(FilledButton, 'Add'));
    await tester.pumpAndSettle();
    expect(find.text('Give it a name of 1 to 100 characters.'), findsOneWidget);
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'False alarm:   wildlife',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Add'));
    await tester.pumpAndSettle();
    expect(find.text('False alarm: wildlife'), findsOneWidget);
    expect(find.text('Code: false_alarm_wildlife'), findsOneWidget);
    expect(find.text('Not saved yet.'), findsOneWidget);

    Finder row(String code, String tooltip) => find.descendant(
      of: find.byKey(ValueKey('outcome-$code')),
      matching: find.byTooltip(tooltip),
    );
    await tester.tap(row('other', 'Rename'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Other: see the note',
    );
    await tester.tap(find.widgetWithText(FilledButton, 'Rename'));
    await tester.pumpAndSettle();
    await tester.tap(row('duplicate', 'Remove'));
    await tester.pumpAndSettle();
    expect(find.text('Duplicate of another alarm'), findsNothing);
    await tester.tap(row('test', 'Move up'));
    await tester.pumpAndSettle();

    await tester.tap(find.text('Ask for an outcome when resolving'));
    await tester.pumpAndSettle();

    // Escalation: minutes the server would refuse stop the save.
    await show(tester, find.byKey(const ValueKey('escalation-3')));
    await tester.enterText(find.byKey(const ValueKey('escalation-4')), '1');
    await tester.enterText(find.byKey(const ValueKey('escalation-3')), '2000');
    await tester.pump();
    expect(
      find.text('Enter 0 to 1440 minutes (0 never escalates).'),
      findsWidgets,
    );
    expect(save().onPressed, isNull);
    await tester.enterText(find.byKey(const ValueKey('escalation-3')), '10');
    await tester.enterText(find.byKey(const ValueKey('escalation-1')), '60');
    await tester.pump();

    // Priorities: people up a step, tamper up to critical.
    await show(tester, find.byKey(const ValueKey('priority-person')));
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('priority-person')),
        matching: find.text('Normal (standard)'),
      ),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('priority-person')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('High').last);
    await tester.pumpAndSettle();
    await show(tester, find.byKey(const ValueKey('priority-tamper')));
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('priority-tamper')),
        matching: find.text('High (standard)'),
      ),
      findsOneWidget,
    );
    await tester.tap(find.byKey(const ValueKey('priority-tamper')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Critical').last);
    await tester.pumpAndSettle();

    expect(save().onPressed, isNotNull);
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(src.calls, contains('save settings'));
    expect(find.text('Alarm handling saved.'), findsOneWidget);
    expect(find.text('All saved.'), findsOneWidget);
    final s = src.settings;
    expect(s.priorities, {'tamper': 4, 'person': 3});
    expect(
      [for (final d in s.dispositions) d.code],
      [
        'genuine',
        'false_environment',
        'test',
        'false_equipment',
        'other',
        'false_alarm_wildlife',
      ],
    );
    expect(s.labelOf('other'), 'Other: see the note');
    expect(s.requireDisposition, isTrue);
    expect(s.escalation, {4: 1, 3: 10, 2: 15, 1: 60});

    // A change can be undone before saving.
    ScaffoldMessenger.of(tester.element(find.byType(AlarmSettingsTab)))
        .hideCurrentSnackBar();
    await tester.pumpAndSettle();
    await show(tester, find.byKey(const ValueKey('priority-tamper')));
    await tester.tap(find.byKey(const ValueKey('priority-tamper')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Low').last);
    await tester.pumpAndSettle();
    expect(find.text('Not saved yet.'), findsOneWidget);
    await tester.tap(find.text('Undo changes'));
    await tester.pumpAndSettle();
    expect(find.text('All saved.'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byKey(const ValueKey('priority-tamper')),
        matching: find.text('Critical'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('without outcomes, resolving cannot ask for one', (tester) async {
    final src = LifecycleSource()
      ..settings = const AlarmSettings(
        dispositions: [Disposition('genuine', 'Genuine')],
        requireDisposition: true,
      );
    await pumpTab(tester, src);
    await tester.tap(
      find.descendant(
        of: find.byKey(const ValueKey('outcome-genuine')),
        matching: find.byTooltip('Remove'),
      ),
    );
    await tester.pumpAndSettle();
    expect(
      find.text('No outcomes. Alarms are resolved without one.'),
      findsOneWidget,
    );
    expect(find.text('Add an outcome first.'), findsOneWidget);
    final sw = tester.widget<SwitchListTile>(
      find.widgetWithText(SwitchListTile, 'Ask for an outcome when resolving'),
    );
    expect(sw.value, isFalse, reason: 'removing the last one turns it off');
    expect(sw.onChanged, isNull);
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(src.settings.dispositions, isEmpty);
    expect(src.settings.requireDisposition, isFalse);
  });

  testWidgets('one switch turns reminders off for every priority, and back', (
    tester,
  ) async {
    final src = LifecycleSource();
    await pumpTab(tester, src);
    await show(tester, find.byKey(const ValueKey('escalation-3')));
    await tester.enterText(find.byKey(const ValueKey('escalation-3')), '7');
    await tester.drag(find.byType(Scrollable).first, const Offset(0, 300));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('escalation-on')));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('escalation-3')), findsNothing);
    expect(find.textContaining('Off for everyone'), findsOneWidget);
    await tester.tap(find.widgetWithText(FilledButton, 'Save'));
    await tester.pumpAndSettle();
    expect(src.settings.escalation.values.every((m) => m == 0), isTrue);

    // On again: the minutes it had come back.
    await tester.ensureVisible(find.byKey(const ValueKey('escalation-on')));
    await tester.tap(find.byKey(const ValueKey('escalation-on')));
    await tester.pumpAndSettle();
    await show(tester, find.byKey(const ValueKey('escalation-3')));
    expect(
      tester
          .widget<TextField>(find.byKey(const ValueKey('escalation-3')))
          .controller!
          .text,
      '7',
    );
  });
}
