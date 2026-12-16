import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/analytics_rules.dart';
import 'package:amax_vms/screens/camera_fields.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

const _area = [Offset(0, 0), Offset(0.5, 0), Offset(0.5, 1), Offset(0, 1)];

/// Opens the rule dialog from a button and keeps what it returns.
class _Opened {
  AnalyticsRule? got;
  bool closed = false;
}

Future<_Opened> _open(
  WidgetTester tester,
  AnalyticsRule rule, {
  List<String> cameraTargets = const ['person'],
  bool settings = true,
  List<String> names = const [],
  double text = 1,
  Size size = const Size(1200, 2400),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final o = _Opened();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery.withClampedTextScaling(
        minScaleFactor: text,
        maxScaleFactor: text,
        child: child!,
      ),
      home: Builder(
        builder: (context) => TextButton(
          onPressed: () async {
            o.got = await showDialog<AnalyticsRule>(
              context: context,
              builder: (_) => AnalyticsRuleDialog(
                rule: rule,
                cameraTargets: cameraTargets,
                settings: settings,
                nameSuggestions: names,
              ),
            );
            o.closed = true;
          },
          child: const Text('open'),
        ),
      ),
    ),
  );
  await tester.tap(find.text('open'));
  await tester.pumpAndSettle();
  return o;
}

Future<void> _pick(WidgetTester tester, String key, String item) async {
  await tester.ensureVisible(find.byKey(ValueKey(key)));
  await tester.pumpAndSettle();
  await tester.tap(find.byKey(ValueKey(key)));
  await tester.pumpAndSettle();
  await tester.tap(find.text(item).last);
  await tester.pumpAndSettle();
}

String _summary(WidgetTester tester) =>
    tester.widget<Text>(find.byKey(const ValueKey('rule-summary'))).data!;

void main() {
  group('rule settings in the model', () {
    test('an older rule without them reads as on, at once, until clear', () {
      final r = AnalyticsRule.fromJson({
        'type': 'intrusion',
        'name': 'Yard',
        'area': [],
        'seconds': 0,
        'count': 0,
      });
      expect(r.off, isFalse);
      expect(r.timeoutSeconds, 0);
      expect(r.sensitivity, 0);
      expect(r.objects, 1);
      expect(r.describe(['person']), 'People entering view');
    });

    test('they go to the server and come back', () {
      const r = AnalyticsRule(
        type: 'intrusion',
        name: 'Gate',
        count: 2,
        seconds: 5,
        off: true,
        timeoutSeconds: 120,
        sensitivity: 7,
      );
      final j = r.toJson();
      expect(j['off'], isTrue);
      expect(j['timeout_seconds'], 120);
      expect(j['sensitivity'], 7);
      final back = AnalyticsRule.fromJson(j);
      expect(back.off, isTrue);
      expect(back.timeoutSeconds, 120);
      expect(back.sensitivity, 7);
      expect(back.count, 2);
      expect(back.describe(['person']), '2 or more people in view for 5 s');
    });

    test('the list row reads as a sentence after a number', () {
      const yard = AnalyticsRule(
        type: 'intrusion',
        name: 'Yard',
        area: _area,
        count: 2,
        seconds: 5,
      );
      expect(yard.describe(['person']), '2 or more people in the area for 5 s');
      expect(
        yard.copyWith(targets: ['vehicle']).describe(const []),
        '2 or more vehicles in the area for 5 s',
      );
      expect(
        yard.copyWith(count: 0, seconds: 0).describe(['car']),
        'Cars entering the area',
      );
      expect(
        const AnalyticsRule(type: 'crowd', name: 'Door').describe(['person']),
        '5 or more people in view at once',
      );
    });

    test('the summary says what the rule does', () {
      const gate = AnalyticsRule(
        type: 'intrusion',
        name: 'Gate day activity',
        targets: ['person'],
        area: _area,
        seconds: 2,
        timeoutSeconds: 120,
      );
      expect(
        gate.summary(const []),
        'Raises “Gate day activity” when 1 or more people are in the area '
        'for 2 s. Ends after 2 minutes.',
      );
      // It ends once fewer than the number are there, not only when the
      // area is clear, as the server ends it.
      expect(
        gate.copyWith(timeoutSeconds: 0, seconds: 0, count: 3).summary([]),
        'Raises “Gate day activity” when 3 or more people are in the area. '
        'Ends when fewer than 3 are in the area.',
      );
      expect(
        gate.copyWith(timeoutSeconds: 0, count: 2).summary([]),
        endsWith('for 2 s. Ends when fewer than 2 are in the area.'),
      );
      expect(
        gate.copyWith(timeoutSeconds: 0, count: 1).summary([]),
        endsWith('Ends when the area is clear.'),
      );
      expect(
        const AnalyticsRule(
          type: 'crowd',
          name: 'Door',
          targets: ['person'],
          area: _area,
        ).summary([]),
        'Raises “Door” when 5 or more people are in the area at once. '
        'Ends when fewer than 5 are in the area.',
      );
      expect(
        const AnalyticsRule(
          type: 'crowd',
          name: 'Door',
          count: 8,
        ).summary(['person']),
        endsWith('Ends when fewer than 8 are in view.'),
      );
      expect(
        const AnalyticsRule(type: 'loitering', name: 'Yard').summary([]),
        endsWith('Ends when the area is clear.'),
      );
      expect(
        gate.copyWith(timeoutSeconds: 3600).summary([]),
        endsWith('Ends after 1 hour.'),
      );
      expect(
        gate.copyWith(off: true).summary([]),
        'Off. “Gate day activity” raises nothing until you switch it on.',
      );
      expect(
        const AnalyticsRule(
          type: 'line_crossing',
          name: 'Gate line',
          direction: 'forward',
          timeoutSeconds: 60,
        ).summary(['vehicle']),
        'Raises “Gate line” when vehicles cross the line the way of the '
        'arrow.',
      );
      expect(
        const AnalyticsRule(type: 'left_object', name: 'Bag').summary([]),
        'Raises “Bag” when a bag or case is left alone in view for 1 min. '
        'Ends when the bag or case is gone.',
      );
      // A server too old for the settings: none of them in the sentence.
      expect(
        gate.copyWith(off: true).summary([], settings: false),
        'Raises “Gate day activity” when people enter the area.',
      );
    });

    test('times read plainly', () {
      expect(secondsText(1), '1 second');
      expect(secondsText(30), '30 seconds');
      expect(secondsText(120), '2 minutes');
      expect(secondsText(3600), '1 hour');
      expect(shortSecondsText(2), '2 s');
      expect(shortSecondsText(60), '1 min');
      expect(shortSecondsText(90), '1 min 30 s');
    });
  });

  testWidgets('objects in area: on, number, time, sensitivity and timeout', (
    tester,
  ) async {
    final o = await _open(
      tester,
      const AnalyticsRule(type: 'intrusion', name: 'Gate day activity'),
    );
    expect(find.text('Objects in area (area intrusion)'), findsOneWidget);
    expect(
      _summary(tester),
      'Raises “Gate day activity” when 1 or more people are in view. '
      'Ends when the area is clear.',
    );
    expect(
      find.text('It starts again only once the area is clear'),
      findsOneWidget,
    );
    await _pick(tester, 'rule-objects', '2 or more');
    // The timeout's help and its first choice follow the number.
    expect(
      find.text('It starts again only once fewer than 2 are in view'),
      findsOneWidget,
    );
    expect(find.text('When fewer than 2 are in view'), findsOneWidget);
    await _pick(tester, 'rule-dwell', '2 seconds');
    await _pick(tester, 'rule-timeout', '2 minutes');
    expect(
      _summary(tester),
      'Raises “Gate day activity” when 2 or more people are in view for '
      '2 s. Ends after 2 minutes.',
    );
    // Its own sensitivity, then back to the camera's and on again.
    expect(find.byKey(const ValueKey('rule-sensitivity')), findsNothing);
    await tester.ensureVisible(
      find.byKey(const ValueKey('rule-camera-sensitivity')),
    );
    await tester.tap(find.byKey(const ValueKey('rule-camera-sensitivity')));
    await tester.pumpAndSettle();
    expect(find.text('Sensitivity: 5 of 10'), findsOneWidget);
    expect(
      find.text(
        'Higher finds more people and vehicles, and more false events.',
      ),
      findsOneWidget,
    );
    final slider = find.descendant(
      of: find.byKey(const ValueKey('rule-sensitivity')),
      matching: find.byType(Slider),
    );
    await tester.ensureVisible(slider);
    await tester.pumpAndSettle();
    final box = tester.getRect(slider);
    await tester.tapAt(Offset(box.right - 26, box.center.dy));
    await tester.pumpAndSettle();
    // Off: the sentence says so.
    await tester.ensureVisible(find.byKey(const ValueKey('rule-on')));
    await tester.tap(find.byKey(const ValueKey('rule-on')));
    await tester.pumpAndSettle();
    expect(
      find.text('Off. It raises nothing until you switch it on.'),
      findsOneWidget,
    );
    expect(_summary(tester), startsWith('Off.'));
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    final r = o.got!;
    expect(r.off, isTrue);
    expect(r.count, 2);
    expect(r.seconds, 2);
    expect(r.timeoutSeconds, 120);
    expect(r.sensitivity, 10);
    expect(r.name, 'Gate day activity');
  });

  testWidgets('one object is stored as the default', (tester) async {
    final o = await _open(
      tester,
      const AnalyticsRule(type: 'intrusion', name: 'Yard', count: 3),
    );
    await _pick(tester, 'rule-objects', '1 or more');
    await _pick(tester, 'rule-dwell', 'At once');
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(o.got!.count, 0);
    expect(o.got!.seconds, 0);
  });

  testWidgets('the what chips always show, from the camera\'s', (tester) async {
    final o = await _open(
      tester,
      const AnalyticsRule(type: 'crowd', name: 'Busy'),
    );
    final person = tester.widget<FilterChip>(
      find.byKey(const ValueKey('target-person')),
    );
    final vehicle = tester.widget<FilterChip>(
      find.byKey(const ValueKey('target-vehicle')),
    );
    expect(person.selected, isTrue);
    expect(vehicle.selected, isFalse);
    expect(find.text('The same as the camera.'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('target-vehicle')));
    await tester.pumpAndSettle();
    expect(
      find.text('Only these, whatever the camera looks for.'),
      findsOneWidget,
    );
    // Back to the camera's own set is stored as none.
    await tester.tap(find.byKey(const ValueKey('target-vehicle')));
    await tester.pumpAndSettle();
    expect(find.text('The same as the camera.'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('target-vehicle')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(o.got!.targets, unorderedEquals(['person', 'vehicle']));
  });

  testWidgets('loitering offers times under 5 s', (tester) async {
    final o = await _open(
      tester,
      const AnalyticsRule(type: 'loitering', name: 'Hang'),
    );
    expect(find.byKey(const ValueKey('rule-objects')), findsNothing);
    await _pick(tester, 'rule-wait', '1 second');
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(o.got!.seconds, 1);
  });

  testWidgets('a left object starts again once the bag is gone', (
    tester,
  ) async {
    await _open(tester, const AnalyticsRule(type: 'left_object', name: 'Bag'));
    expect(
      find.text('It starts again only once the bag or case is gone'),
      findsOneWidget,
    );
    expect(find.text('When the bag or case is gone'), findsOneWidget);
  });

  testWidgets('a line crossing has no timeout', (tester) async {
    await _open(tester, const AnalyticsRule(type: 'line_crossing'));
    expect(find.byKey(const ValueKey('rule-on')), findsOneWidget);
    expect(find.byKey(const ValueKey('rule-timeout')), findsNothing);
    expect(find.byKey(const ValueKey('rule-objects')), findsNothing);
  });

  testWidgets('an older server: settings hidden and kept, with a note', (
    tester,
  ) async {
    final o = await _open(
      tester,
      const AnalyticsRule(type: 'intrusion', name: 'Yard'),
      settings: false,
    );
    for (final k in [
      'rule-on',
      'rule-objects',
      'rule-dwell',
      'rule-timeout',
      'rule-camera-sensitivity',
    ]) {
      expect(find.byKey(ValueKey(k)), findsNothing, reason: k);
    }
    expect(find.textContaining('This server is older.'), findsOneWidget);
    expect(_summary(tester), 'Raises “Yard” when people enter view.');
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(o.got!.off, isFalse);
    expect(o.got!.count, 0);
  });

  testWidgets('the name offers names from other cameras', (tester) async {
    tester.view.physicalSize = const Size(1200, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    var rules = const [AnalyticsRule(type: 'crowd', name: 'Yard')];
    await tester.pumpWidget(
      MaterialApp(
        home: Scaffold(
          body: StatefulBuilder(
            builder: (context, setState) => AnalyticsRulesList(
              rules: rules,
              cameraTargets: const ['person'],
              otherNames: const [
                'Gate day activity',
                'yard',
                'Gate night',
                'Gate day activity',
              ],
              onChanged: (r) => setState(() => rules = r),
            ),
          ),
        ),
      ),
    );
    await tester.tap(find.byKey(const ValueKey('add-analytics-rule')));
    await tester.pumpAndSettle();
    expect(find.text('Objects in area (area intrusion)'), findsOneWidget);
    await tester.tap(find.byKey(const ValueKey('add-rule-intrusion')));
    await tester.pumpAndSettle();
    await tester.enterText(find.byKey(const ValueKey('rule-name')), 'gate d');
    await tester.pumpAndSettle();
    // Once each; not the name a rule here already has.
    expect(find.text('Gate day activity'), findsOneWidget);
    expect(find.text('Gate night'), findsNothing);
    expect(find.text('yard'), findsNothing);
    await tester.tap(find.text('Gate day activity'));
    await tester.pumpAndSettle();
    expect(_summary(tester), startsWith('Raises “Gate day activity” when'));
    await _pick(tester, 'rule-timeout', '1 hour');
    await tester.tap(find.byKey(const ValueKey('rule-on')));
    await tester.pumpAndSettle();
    await tester.tap(find.byKey(const ValueKey('rule-done')));
    await tester.pumpAndSettle();
    expect(rules.last.name, 'Gate day activity');
    expect(rules.last.timeoutSeconds, 3600);
    // The list's switch says the rule is off.
    expect(find.text('Off'), findsOneWidget);
    expect(
      tester.widget<Switch>(find.byKey(const ValueKey('rule-switch-1'))).value,
      isFalse,
    );
  });

  testWidgets('fits at 200% text, with labels for a screen reader', (
    tester,
  ) async {
    final semantics = tester.ensureSemantics();
    await _open(
      tester,
      const AnalyticsRule(type: 'intrusion', name: 'Yard', sensitivity: 4),
      text: 2,
    );
    expect(tester.takeException(), isNull);
    expect(find.bySemanticsLabel(RegExp('^On')), findsWidgets);
    expect(find.bySemanticsLabel(RegExp('Sensitivity')), findsWidgets);
    expect(
      find.bySemanticsLabel(RegExp('Use the camera.s setting')),
      findsOneWidget,
    );
    final summary = tester.getSemantics(
      find.byKey(const ValueKey('rule-summary')),
    );
    expect(summary.label, startsWith('Raises “Yard”'));
    for (final k in ['rule-objects', 'rule-dwell', 'rule-timeout']) {
      await tester.ensureVisible(find.byKey(ValueKey(k)));
      await tester.pumpAndSettle();
      expect(tester.takeException(), isNull, reason: k);
    }
    semantics.dispose();
  });

  for (final width in [320.0, 360.0, 412.0]) {
    testWidgets('fits a phone $width wide at 200% text, with an area', (
      tester,
    ) async {
      for (final type in ['intrusion', 'crowd', 'loitering', 'left_object']) {
        await _open(
          tester,
          AnalyticsRule(type: type, name: 'Yard', area: _area),
          text: 2,
          size: Size(width, 900),
        );
        expect(tester.takeException(), isNull, reason: type);
        expect(find.byKey(const ValueKey('rule-area')), findsOneWidget);
        expect(find.text('Whole picture'), findsOneWidget);
      }
    });
  }

  for (final newer in [true, false]) {
    testWidgets('camera settings pass on ${newer ? 'a newer' : 'an older'} '
        'server and other cameras\' rule names', (tester) async {
      tester.view.physicalSize = const Size(1200, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      Camera cam(int id, String rule) => Camera(
        id: id,
        name: 'Camera $id',
        manufacturer: '',
        model: '',
        streams: const [],
        analytics: Analytics(
          motion: true,
          objects: true,
          rules: [AnalyticsRule(type: 'intrusion', name: rule, off: true)],
        ),
      );
      final d = CameraDraft.of(
        cam(1, 'Yard'),
        objectDetection: true,
        analyticsTuning: newer,
        others: [cam(2, 'Gate day activity')],
      );
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: SingleChildScrollView(child: CameraAnalyticsFields(draft: d)),
          ),
        ),
      );
      // Only a newer server can switch a rule off, so only it shows the
      // list's switch.
      expect(
        find.byKey(const ValueKey('rule-switch-0')),
        newer ? findsOneWidget : findsNothing,
      );
      await tester.ensureVisible(
        find.byKey(const ValueKey('analytics-rule-0')),
      );
      await tester.tap(find.byKey(const ValueKey('analytics-rule-0')));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('rule-on')),
        newer ? findsOneWidget : findsNothing,
      );
      expect(
        find.textContaining('Update it to switch rules off'),
        newer ? findsNothing : findsOneWidget,
      );
      await tester.enterText(find.byKey(const ValueKey('rule-name')), 'gate');
      await tester.pumpAndSettle();
      expect(find.text('Gate day activity'), findsOneWidget);
      await tester.tap(find.text('Gate day activity'));
      await tester.pumpAndSettle();
      await tester.tap(find.byKey(const ValueKey('rule-done')));
      await tester.pumpAndSettle();
      final saved = d.toEdit()!.analytics!.rules.single;
      expect(saved.name, 'Gate day activity');
      // Kept as it was, whether or not the server can show it.
      expect(saved.off, isTrue);
    });
  }
}
