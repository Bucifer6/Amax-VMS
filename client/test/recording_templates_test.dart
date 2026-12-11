import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/recording_templates.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'setup_test.dart' show FakeSetup;

void main() {
  test('a template turns into a week grid and back', () {
    const t = RecordingTemplate(
      name: 'Nights',
      windows: [
        RuleSchedule(days: [5], from: '22:00', to: '06:00'),
        RuleSchedule(days: [], from: '12:00', to: '13:00'),
      ],
    );
    final g = t.grid;
    expect(g[5][22], isTrue); // Friday 22:00
    expect(g[6][5], isTrue); // past midnight into Saturday
    expect(g[6][6], isFalse);
    expect(g[3][12], isTrue); // every day at noon
    expect(t.hoursAWeek, 8 + 7);

    final back = RecordingTemplate(
      name: 'x',
      windows: RecordingTemplate.windowsFor(g),
    );
    expect(back.grid, g);
    // Noon on every day is one window.
    expect(
      back.windows.where((w) => w.from == '12:00' && w.to == '13:00'),
      hasLength(1),
    );
    // A whole day runs to midnight.
    final allDay = RecordingTemplate.windowsFor([
      for (var d = 0; d < 7; d++) List.filled(24, d == 2),
    ]);
    expect(allDay.single.days, [2]);
    expect(allDay.single.from, '00:00');
    expect(allDay.single.to, '00:00');
  });

  testWidgets('admins add a schedule by painting the week', (tester) async {
    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final s = FakeSetup();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(body: RecordingTemplatesTab(setup: s)),
      ),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('add-template')));
    await tester.pumpAndSettle();
    // Office hours to start with: 50 hours.
    expect(find.text('Records 50 hours a week'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('template-day-6')));
    await tester.pumpAndSettle();
    expect(find.text('Records 74 hours a week'), findsOneWidget);
    await tester.enterText(
      find.byKey(const ValueKey('template-name')),
      'Office and Saturday',
    );
    await tester.tap(find.text('Done'));
    await tester.pumpAndSettle();
    expect(s.templates.single.name, 'Office and Saturday');
    expect(s.templates.single.hoursAWeek, 74);
    expect(find.text('74 hours a week'), findsOneWidget);
  });

  testWidgets('a camera picks a recording schedule', (tester) async {
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) => const EditCameraDialog(
                name: 'Gate',
                group: '',
                groups: [],
                templates: ['Office hours', 'Nights'],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Only at set times'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('record-template')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Nights').last);
    await tester.pumpAndSettle();
    expect(find.text('Only at set times'), findsNothing);
    expect(find.textContaining('“Nights”'), findsOneWidget);
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result?.recordTemplate, 'Nights');
    expect(result?.recordSchedule, isNull);
  });
}
