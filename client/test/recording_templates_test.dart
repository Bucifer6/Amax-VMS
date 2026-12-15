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

  group('schedules cameras use', () {
    const office = RecordingTemplate(
      id: 'sch_a',
      name: 'Office hours',
      windows: [
        RuleSchedule(days: [1, 2, 3, 4, 5], from: '08:00', to: '18:00'),
      ],
    );
    const nights = RecordingTemplate(
      id: 'sch_b',
      name: 'Nights',
      windows: [RuleSchedule(from: '18:00', to: '08:00')],
    );
    Camera cam(int id, String name, String template) => Camera(
      id: id,
      name: name,
      manufacturer: '',
      model: '',
      streams: const [],
      recordTemplate: template,
    );

    late FakeSetup s;
    setUp(() {
      s = FakeSetup()
        ..templates = [nights, office]
        ..cameraTemplates = {1: 'Office hours', 2: 'Office hours', 3: ''}
        ..cameraNames = {1: 'Gate', 2: 'Yard', 3: 'Lobby'};
    });

    Future<void> pump(WidgetTester tester, List<Camera> cameras) async {
      tester.view.physicalSize = const Size(1200, 1400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: RecordingTemplatesTab(setup: s, cameras: cameras),
          ),
        ),
      );
      await tester.pumpAndSettle();
    }

    testWidgets('a renamed schedule keeps its id and its cameras', (
      tester,
    ) async {
      await pump(tester, [
        cam(1, 'Gate', 'Office hours'),
        cam(2, 'Yard', 'Office hours'),
      ]);
      expect(find.textContaining('Used by Gate'), findsOneWidget);
      await tester.tap(find.text('Office hours'));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('template-name')),
        'Working day',
      );
      await tester.tap(find.text('Done'));
      await tester.pumpAndSettle();
      expect(s.saves.single, 'sch_b=Nights sch_a=Working day');
      expect(s.cameraTemplates[1], 'Working day');
      // The cameras show under the new name.
      expect(find.text('Working day'), findsOneWidget);
      expect(find.textContaining('Used by Gate'), findsOneWidget);
    });

    testWidgets('removing one names its cameras and moves them', (
      tester,
    ) async {
      await pump(tester, [
        cam(1, 'Gate', 'Office hours'),
        cam(2, 'Yard', 'Office hours'),
      ]);
      await tester.tap(
        find.byKey(const ValueKey('remove-template-Office hours')),
      );
      await tester.pumpAndSettle();
      expect(find.text('Remove “Office hours”?'), findsOneWidget);
      expect(find.text('Used by Gate, Yard.'), findsOneWidget);
      // Cancel keeps it.
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      expect(s.saves, isEmpty);

      await tester.tap(
        find.byKey(const ValueKey('remove-template-Office hours')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(RadioListTile<String>, 'Nights'));
      await tester.tap(find.byKey(const ValueKey('move-and-remove')));
      await tester.pumpAndSettle();
      expect(s.saves.single, 'sch_b=Nights reassign {Office hours: Nights}');
      expect(s.cameraTemplates, {1: 'Nights', 2: 'Nights', 3: ''});
      expect(find.text('Office hours'), findsNothing);
      expect(
        find.text(
          'Removed “Office hours”. Its cameras now record by “Nights”.',
        ),
        findsOneWidget,
      );
      expect(find.textContaining('Used by Gate'), findsOneWidget);
    });

    testWidgets('cameras the page did not know of come from the server', (
      tester,
    ) async {
      // The page's camera list is out of date: no one uses it, it thinks.
      await pump(tester, const []);
      await tester.tap(
        find.byKey(const ValueKey('remove-template-Office hours')),
      );
      await tester.pumpAndSettle();
      expect(find.text('No camera records by it.'), findsOneWidget);
      await tester.tap(find.text('Remove schedule'));
      await tester.pumpAndSettle();
      // The server refused, naming them; the admin says where they go.
      expect(
        find.text(
          'Recording schedule in use: Gate, Yard; move them to another '
          'schedule first.',
        ),
        findsOneWidget,
      );
      await tester.tap(find.byKey(const ValueKey('move-and-remove')));
      await tester.pumpAndSettle();
      expect(s.saves, [
        'sch_b=Nights',
        'sch_b=Nights reassign {Office hours: }',
      ]);
      expect(s.cameraTemplates, {1: '', 2: '', 3: ''});
      expect(
        find.text(
          'Removed “Office hours”. Its cameras now record by their own '
          'schedule.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('one no camera uses goes after a check', (tester) async {
      s.cameraTemplates = {1: 'Nights'};
      await pump(tester, [cam(1, 'Gate', 'Nights')]);
      await tester.tap(
        find.byKey(const ValueKey('remove-template-Office hours')),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Remove schedule'));
      await tester.pumpAndSettle();
      expect(s.saves, ['sch_b=Nights']);
      expect(find.text('Removed “Office hours”.'), findsOneWidget);
    });
  });

  test('a schedule sends its id back, and a new one none', () {
    expect(
      RecordingTemplate.fromJson({
        'id': 'sch_1',
        'name': 'Nights',
        'windows': const [],
      }).toJson(),
      {'id': 'sch_1', 'name': 'Nights', 'windows': const []},
    );
    expect(
      const RecordingTemplate(name: 'New').toJson().containsKey('id'),
      isFalse,
    );
    final m = TemplateMove.fromJson({
      'camera_id': 3,
      'camera': 'Gate',
      'from': 'Office hours',
      'to': '',
    });
    expect(
      (m.cameraId, m.camera, m.from, m.to),
      (3, 'Gate', 'Office hours', ''),
    );
  });
}
