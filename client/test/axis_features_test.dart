import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/ui/action_buttons.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'rules_test.dart' show FakeRules, cams;

class FakeButtons implements ActionSource {
  final pressed = <String>[];

  @override
  Future<List<ActionButton>> buttons() async => const [
    ActionButton(id: 1, name: 'Lockdown'),
    ActionButton(id: 2, name: 'Open barrier', cameras: [1]),
    ActionButton(id: 3, name: 'Yard lights', cameras: [2]),
  ];

  @override
  Future<void> pressButton(int id, {int cameraId = 0}) async =>
      pressed.add('$id@$cameraId');

  @override
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  }) async => const [];

  @override
  Future<List<DataSource>> dataSources() async => const [];
}

Future<FakeRules> pumpRules(WidgetTester tester) async {
  tester.view.physicalSize = const Size(1000, 2400);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final f = FakeRules()
    ..integrations_ = [
      const Integration(id: 4, type: 'mqtt', name: 'BMS broker'),
      const Integration(id: 5, type: 'http', name: 'LPR'),
    ]
    ..points_ = [
      const Point(
        id: 9,
        integrationId: 5,
        key: 'lockdown',
        name: 'Lockdown',
        kind: 'other',
      ),
      const Point(
        id: 10,
        integrationId: 4,
        key: 'x',
        name: 'Panel zone',
        kind: 'smoke',
      ),
    ];
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: RulesTab(source: f, cameras: cams, ptz: f),
      ),
    ),
  );
  await tester.pumpAndSettle();
  return f;
}

Future<void> addAction(WidgetTester tester, String label) async {
  await tester.ensureVisible(find.byTooltip('Add an action'));
  await tester.tap(find.byTooltip('Add an action'));
  await tester.pumpAndSettle();
  await tester.tap(find.text(label).last);
  await tester.pumpAndSettle();
}

Future<void> pickEvent(WidgetTester tester, String label) async {
  await tester.tap(
    find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
  );
  await tester.pumpAndSettle();
  await tester.tap(find.text(label).last);
  await tester.pumpAndSettle();
}

void main() {
  testWidgets('a timed rule publishes MQTT and records a camera', (
    tester,
  ) async {
    final f = await pumpRules(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(find.widgetWithText(TextField, 'Name'), 'Evening');
    await pickEvent(tester, 'At set times of day');
    await tester.enterText(
      find.byKey(const ValueKey('rule-times')),
      '18:00, 6:30',
    );
    await tester.tap(find.text('Mon'));
    await tester.pumpAndSettle();
    await addAction(tester, 'Publish an MQTT message');
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<int>, 'Broker'),
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('BMS broker').last);
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byKey(const ValueKey('action-topic')),
      'yard/lights',
    );
    await tester.enterText(find.byKey(const ValueKey('action-message')), 'ON');
    await addAction(tester, 'Record a camera for a while');
    await addAction(tester, 'Set a virtual input on or off');
    // Only points of HTTP integrations can be set.
    await tester.tap(
      find.widgetWithText(DropdownButtonFormField<int>, 'Input'),
    );
    await tester.pumpAndSettle();
    expect(find.text('Panel zone'), findsNothing);
    await tester.tap(find.text('Lockdown').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final saved = f.saved.last;
    expect(saved['when']['event'], 'time.of_day');
    expect(saved['when']['times'], ['18:00', '06:30']);
    expect(saved['when']['schedule'], {
      'days': [1],
      'from': '00:00',
      'to': '00:00',
    });
    expect(saved['actions'], [
      {
        'type': 'mqtt',
        'integration_id': 4,
        'topic': 'yard/lights',
        'body': 'ON',
      },
      {'type': 'record', 'camera_id': 0, 'seconds': 60},
      {'type': 'set_point', 'point_id': 9, 'state': 'active'},
    ]);
    expect(find.textContaining('At 18:00, 06:30 · Mon'), findsOneWidget);
  });

  testWidgets('a data rule and an HTTP call with a body and headers', (
    tester,
  ) async {
    final f = await pumpRules(tester);
    await tester.tap(find.text('Add rule'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      'Watch plate',
    );
    await pickEvent(tester, 'Another system sends data (plates, tills…)');
    await tester.enterText(find.byKey(const ValueKey('rule-match')), 'AB12CDE');
    await tester.tap(find.widgetWithText(FilterChip, 'LPR'));
    await tester.pumpAndSettle();
    await addAction(tester, 'Call a URL');
    await tester.enterText(
      find.widgetWithText(TextField, 'URL'),
      'https://barrier.local/open',
    );
    await tester.enterText(
      find.byKey(const ValueKey('action-body')),
      '{"plate": "{text}"}',
    );
    await tester.enterText(
      find.byKey(const ValueKey('action-headers')),
      'X-Key: abc',
    );
    await tester.tap(find.text('Save rule'));
    await tester.pumpAndSettle();
    final saved = f.saved.last;
    expect(saved['when']['sources'], [5]);
    expect(saved['when']['match'], 'AB12CDE');
    expect(saved['actions'], [
      {
        'type': 'http',
        'method': 'POST',
        'url': 'https://barrier.local/open',
        'body': '{"plate": "{text}"}',
        'headers': {'X-Key': 'abc'},
      },
    ]);
  });

  testWidgets('operators press a camera’s action buttons', (tester) async {
    final b = FakeButtons();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: Builder(
            builder: (context) => TextButton(
              onPressed: () => showActionButtons(
                context,
                b,
                cameraId: 1,
                cameraName: 'Gate',
              ),
              child: const Text('open'),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Lockdown'), findsOneWidget);
    expect(find.text('Open barrier'), findsOneWidget);
    expect(find.text('Yard lights'), findsNothing);
    await tester.tap(find.text('Open barrier'));
    await tester.pumpAndSettle();
    expect(b.pressed, ['2@1']);
    expect(find.text('Done: Open barrier'), findsOneWidget);
  });
}
