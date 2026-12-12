import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/analytics_rules.dart';
import 'package:amax_vms/screens/camera_fields.dart';
import 'package:amax_vms/screens/recording_templates.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'setup_test.dart' show FakeSetup;

Camera cam(
  int id,
  String name, {
  String mode = '',
  bool mainOnly = false,
  String template = '',
}) => Camera(
  id: id,
  name: name,
  manufacturer: '',
  model: '',
  streams: const [],
  recordMode: mode,
  mainStreamOnly: mainOnly,
  recordTemplate: template,
);

Widget host(Widget child) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Scaffold(
    body: SingleChildScrollView(
      padding: const EdgeInsets.all(16),
      child: child,
    ),
  ),
);

void main() {
  setUp(() {});

  test('camera and analytics JSON carry the new settings', () {
    final c = Camera.fromJson({
      'id': 1,
      'name': 'Gate',
      'record_mode': 'motion',
      'pre_event_seconds': 5,
      'post_event_seconds': 60,
      'analytics': {
        'motion': true,
        'objects': true,
        'targets': ['person', 'car'],
        'rules': [
          {
            'type': 'line_crossing',
            'name': 'Gate line',
            'line': [
              [0.1, 0.5],
              [0.9, 0.5],
            ],
            'direction': 'forward',
          },
          {
            'type': 'loitering',
            'area': [
              [0, 0],
              [1, 0],
              [1, 1],
            ],
            'seconds': 45,
          },
        ],
      },
    });
    expect(c.recordMode, 'motion');
    expect(c.preEventSeconds, 5);
    final a = c.analytics!;
    expect(a.targets, ['person', 'car']);
    expect(a.rules.first.direction, 'forward');
    expect(a.rules.first.toJson()['line'], [
      [0.1, 0.5],
      [0.9, 0.5],
    ]);
    expect(a.rules.first.toJson().containsKey('area'), isFalse);
    expect(a.rules.last.wait, 45);
    expect(a.rules.last.describe(a.targets), contains('over 45s'));
    expect(targetsText(['person', 'car']), 'People and cars');
    expect(targetsText([]), 'People and vehicles');
  });

  testWidgets('the recording mode and buffers are saved', (tester) async {
    final d = CameraDraft.of(cam(1, 'Gate', mode: 'motion', mainOnly: true));
    await tester.pumpWidget(host(CameraRecordingFields(draft: d)));
    expect(find.text('Recording on motion, all week'), findsOneWidget);
    expect(find.text('10 seconds'), findsOneWidget);
    expect(find.text('30 seconds'), findsOneWidget);
    await tester.tap(find.text('On detections'));
    await tester.pumpAndSettle();
    expect(d.toEdit()!.recordMode, 'detections');
    await tester.tap(find.byKey(const ValueKey('post-event')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('2 minutes').last);
    await tester.pumpAndSettle();
    expect(d.toEdit()!.postEventSeconds, 120);
    await tester.tap(find.text('All the time'));
    await tester.pumpAndSettle();
    expect(find.byKey(const ValueKey('post-event')), findsNothing);
    expect(d.toEdit()!.recordMode, '');
  });

  testWidgets('targets and a crossing line are picked', (tester) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final d = CameraDraft.of(
      const Camera(
        id: 1,
        name: 'Gate',
        manufacturer: '',
        model: '',
        streams: [],
        analytics: Analytics(motion: true, objects: true),
      ),
      objectDetection: true,
    );
    await tester.pumpWidget(host(CameraAnalyticsFields(draft: d)));
    // People, any vehicle and site objects to start with; drop people,
    // then narrow vehicles to cars.
    await tester.tap(find.byKey(const ValueKey('target-person')));
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('target-car')));
    await tester.pump();
    expect(d.toEdit()!.analytics!.targets, ['site', 'car']);
    // Back to the default set is stored as none.
    await tester.tap(find.byKey(const ValueKey('target-person')));
    await tester.pump();
    await tester.tap(find.byKey(const ValueKey('target-vehicle')));
    await tester.pump();
    expect(d.toEdit()!.analytics!.targets, isEmpty);

    await tester.tap(find.byKey(const ValueKey('add-analytics-rule')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('add-rule-line_crossing')));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const ValueKey('rule-name')), 'Gate');
    await tester.tap(find.text('Way of the arrow'));
    await tester.pumpAndSettle();
    // Drag end B somewhere else.
    final box = tester.getRect(find.byKey(const ValueKey('line-editor')));
    final b = Offset(
      box.left + box.width * 0.8,
      box.top + box.height * 0.6,
    );
    await tester.dragFrom(b, const Offset(0, -100));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    final rule = d.toEdit()!.analytics!.rules.single;
    expect(rule.name, 'Gate');
    expect(rule.type, 'line_crossing');
    expect(rule.direction, 'forward');
    expect(rule.line[0], const Offset(0.2, 0.6));
    expect(rule.line[1].dy, lessThan(0.5));
    expect(find.text('Gate'), findsWidgets);
    expect(find.textContaining('the way of the arrow'), findsOneWidget);
  });

  testWidgets('a crowd rule sets its count', (tester) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    AnalyticsRule? got;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => got = await showDialog<AnalyticsRule>(
              context: context,
              builder: (_) => const AnalyticsRuleDialog(
                rule: AnalyticsRule(type: 'crowd'),
                cameraTargets: ['person'],
                isNew: true,
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('rule-count')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('10 or more').last);
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(got?.count, 10);
    expect(got?.name, 'Crowd');
  });

  testWidgets('the default schedule lists cameras and records them on motion', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final s = FakeSetup();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: RecordingTemplatesTab(
            setup: s,
            cameras: [
              cam(1, 'Gate', mode: 'motion', mainOnly: true),
              cam(2, 'Yard'),
              cam(3, 'Office', mode: 'motion', template: 'Office hours'),
            ],
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Default: record on motion, all week'), findsOneWidget);
    expect(find.text('Gate: on motion'), findsOneWidget);
    expect(find.text('Yard: all the time'), findsOneWidget);
    expect(find.textContaining('Office:'), findsNothing);
    await tester.tap(find.byKey(const ValueKey('record-all-on-motion')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('apply-recording-defaults')));
    await tester.pumpAndSettle();
    expect(s.calls, contains('defaults 2,3'));
  });
}
