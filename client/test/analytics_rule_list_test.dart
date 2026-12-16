import 'dart:convert';
import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/analytics_rules.dart';
import 'package:amax_vms/screens/camera_fields.dart';
import 'package:amax_vms/screens/rules.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'rules_test.dart' show FakeRules, cams;

/// A 1 by 1 PNG, for the camera's picture.
final _png = base64Decode(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg==',
);

const _gate = AnalyticsRule(
  type: 'intrusion',
  name: 'Gate day activity',
  targets: ['person'],
  area: [Offset(0.1, 0.1), Offset(0.9, 0.1), Offset(0.5, 0.9)],
  seconds: 2,
  timeoutSeconds: 120,
);

const _line = AnalyticsRule(type: 'line_crossing', name: 'Fence');

/// The rules page's admin source, with the alarm sources it has seen; an
/// older server when [older].
class _NamedRules extends FakeRules implements AlarmNameSource {
  _NamedRules({this.older = false});

  final bool older;

  /// How many times the names were asked for.
  var askedNames = 0;

  @override
  Future<List<AlarmName>> alarmNames({
    int? cameraId,
    DateTime? after,
    DateTime? before,
  }) async {
    askedNames++;
    if (older) throw const NotOnServer(400, 'invalid alarm id');
    return const [
      AlarmName(kind: 'person', source: 'Day activity', count: 37),
      AlarmName(kind: 'input', source: 'Gate', count: 3),
      AlarmName(kind: 'person', source: 'server', count: 90),
      AlarmName(kind: 'tamper', count: 2),
      // An operator's alarm names the operator and the note: no source a
      // rule could pick.
      AlarmName(
        kind: 'manual',
        source: 'Raised by sam: Test',
        count: 1,
        origin: 'manual',
      ),
      AlarmName(kind: 'manual', source: 'Raised by amy: Smoke', count: 1),
    ];
  }
}

Future<void> _pumpList(
  WidgetTester tester, {
  required List<AnalyticsRule> rules,
  required void Function(List<AnalyticsRule>) onChanged,
  bool settings = true,
  double text = 1,
  Size size = const Size(1000, 1200),
  Future<Uint8List> Function()? preview,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  var list = rules;
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: MediaQuery(
        data: MediaQueryData(size: size, textScaler: TextScaler.linear(text)),
        child: Scaffold(
          body: SingleChildScrollView(
            child: StatefulBuilder(
              builder: (context, setState) => AnalyticsRulesList(
                rules: list,
                cameraTargets: const ['person'],
                settings: settings,
                preview: preview,
                onChanged: (r) {
                  onChanged(r);
                  setState(() => list = r);
                },
              ),
            ),
          ),
        ),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

Future<void> _menu(WidgetTester tester, int i, String item) async {
  await tester.tap(find.byKey(ValueKey('rule-menu-$i')));
  await tester.pumpAndSettle();
  await tester.tap(find.byKey(ValueKey('rule-$item-$i')));
  await tester.pumpAndSettle();
}

void main() {
  group('the rule list', () {
    test('each row says what the rule does in a short line', () {
      expect(
        _gate.detail(const ['vehicle']),
        'People · Objects in area · 2 s · 1 or more · ends after 2 min',
      );
      expect(
        _gate.detail(const [], settings: false),
        'People · Objects in area',
      );
      expect(
        const AnalyticsRule(
          type: 'intrusion',
          count: 3,
          colour: 'red',
          sensitivity: 7,
        ).detail(const ['person', 'car']),
        'People and cars in red · Objects in area · at once · 3 or more · '
        'sensitivity 7',
      );
      expect(
        _line.copyWith(direction: 'back').detail(const ['vehicle']),
        'Any vehicle · Line crossing · against the arrow',
      );
      // A line crossing raises a moment: no timeout to show.
      expect(
        _line.copyWith(timeoutSeconds: 60).detail(const ['person']),
        'People · Line crossing · either way',
      );
      expect(
        const AnalyticsRule(type: 'loitering').detail(const ['person']),
        'People · Loitering · 30 s',
      );
      expect(
        const AnalyticsRule(type: 'crowd').detail(const ['person']),
        'People · Crowd · 5 or more',
      );
      expect(
        const AnalyticsRule(
          type: 'left_object',
          timeoutSeconds: 3600,
        ).detail(const ['person']),
        'Bag or case · Object left behind · 1 min · ends after 1 h',
      );
    });

    testWidgets('a row has the picture, the name, the detail, a switch and '
        'a menu', (tester) async {
      final semantics = tester.ensureSemantics();
      var got = <AnalyticsRule>[];
      var pictures = 0;
      await _pumpList(
        tester,
        rules: [_gate, _line],
        onChanged: (r) => got = r,
        preview: () async {
          pictures++;
          return _png;
        },
      );
      expect(find.text('Gate day activity'), findsOneWidget);
      expect(
        find.text(
          'People · Objects in area · 2 s · 1 or more · ends after 2 min',
        ),
        findsOneWidget,
      );
      expect(find.byType(RulePicture), findsNWidgets(2));
      expect(
        tester.getSize(find.byType(RulePicture).first),
        const Size(96, 54),
      );
      expect(pictures, 2, reason: 'each row asks the kept picture once');
      expect(
        find.bySemanticsLabel(RegExp('Camera picture with the area')),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp('Camera picture with the line')),
        findsOneWidget,
      );
      // On, with an icon and a word as well as the switch.
      expect(find.text('On'), findsNWidgets(2));
      expect(find.byIcon(Icons.play_circle_outline), findsNWidgets(2));

      await tester.tap(find.byKey(const ValueKey('rule-switch-0')));
      await tester.pumpAndSettle();
      expect(got.first.off, isTrue);
      expect(got.first.name, 'Gate day activity');
      expect(got.last, same(_line));
      expect(find.text('Off'), findsOneWidget);
      expect(find.byIcon(Icons.pause_circle_outline), findsOneWidget);
      final toggle = tester.getSemantics(
        find.byKey(const ValueKey('rule-switch-0')),
      );
      expect(toggle.label, contains('Gate day activity'));
      expect(toggle.label, contains('Off'));
      semantics.dispose();
    });

    testWidgets('Duplicate adds a copy after it; Remove takes it out', (
      tester,
    ) async {
      var got = <AnalyticsRule>[];
      await _pumpList(tester, rules: [_gate, _line], onChanged: (r) => got = r);
      await _menu(tester, 0, 'duplicate');
      expect(
        [for (final r in got) r.name],
        ['Gate day activity', 'Gate day activity (copy)', 'Fence'],
      );
      expect(got[1].area, _gate.area);
      expect(got[1].timeoutSeconds, 120);
      await _menu(tester, 0, 'duplicate');
      expect(got[1].name, 'Gate day activity (copy 2)');
      await _menu(tester, 3, 'remove');
      expect(
        [for (final r in got) r.name],
        [
          'Gate day activity',
          'Gate day activity (copy 2)',
          'Gate day activity (copy)',
        ],
      );
      // A long name is cut to make room.
      final list = AnalyticsRulesList(
        rules: [AnalyticsRule(type: 'crowd', name: 'x' * 50)],
        cameraTargets: const [],
        onChanged: (_) {},
      );
      expect(list.copyName('x' * 50), '${'x' * 43} (copy)');
    });

    testWidgets('Edit and a tap on the row open the rule', (tester) async {
      await _pumpList(tester, rules: [_gate], onChanged: (_) {});
      await _menu(tester, 0, 'edit');
      expect(find.byType(AnalyticsRuleDialog), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Gate day activity'));
      await tester.pumpAndSettle();
      expect(find.byType(AnalyticsRuleDialog), findsOneWidget);
    });

    testWidgets('with no rules it says what they are for', (tester) async {
      await _pumpList(tester, rules: const [], onChanged: (_) {});
      expect(
        find.text(
          'No analytics events yet. Add one to raise an event when a person '
          'or vehicle enters an area, crosses a line or stays too long.',
        ),
        findsOneWidget,
      );
    });

    testWidgets('an older server shows no switch', (tester) async {
      await _pumpList(
        tester,
        rules: [_gate.copyWith(off: true)],
        settings: false,
        onChanged: (_) {},
      );
      expect(find.byKey(const ValueKey('rule-switch-0')), findsNothing);
      expect(find.text('People · Objects in area'), findsOneWidget);
    });

    for (final (name, size) in [
      ('a small phone', Size(320, 900)),
      ('a phone', Size(390, 900)),
      ('a desktop', Size(1000, 900)),
    ]) {
      testWidgets('fits $name at 200% text', (tester) async {
        await _pumpList(
          tester,
          rules: [_gate, _line.copyWith(off: true)],
          onChanged: (_) {},
          size: size,
          text: 2,
        );
        expect(tester.takeException(), isNull);
        expect(find.byKey(const ValueKey('rule-switch-1')), findsOneWidget);
        // The switch goes under the text, so the name has room.
        final name = tester.getRect(find.text('Gate day activity'));
        final toggle = tester.getRect(
          find.byKey(const ValueKey('rule-switch-0')),
        );
        expect(toggle.top, greaterThan(name.bottom));
      });
    }
  });

  group("events from the camera itself", () {
    Future<void> pumpOwn(
      WidgetTester tester,
      Future<List<AlarmName>> Function() load,
    ) async {
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: CameraOwnEvents(key: UniqueKey(), load: load),
          ),
        ),
      );
      await tester.pumpAndSettle();
    }

    testWidgets('lists what the camera sent, with icons and counts', (
      tester,
    ) async {
      await pumpOwn(
        tester,
        () async => const [
          AlarmName(kind: 'person', source: 'Day activity', count: 37),
          AlarmName(kind: 'motion', source: 'server', count: 400),
          AlarmName(kind: 'line_crossing', source: 'Fence', count: 5),
          AlarmName(kind: 'tamper', count: 1),
          AlarmName(kind: 'door_forced', source: 'Back door', count: 2),
        ],
      );
      expect(find.text('Events from the camera itself'), findsOneWidget);
      expect(find.text('Day activity'), findsOneWidget);
      expect(find.text('Person · 37 events in 30 days'), findsOneWidget);
      expect(find.text('Tampering'), findsOneWidget);
      expect(find.text('1 event in 30 days'), findsOneWidget);
      expect(find.byIcon(alarmKindIcon('person')), findsOneWidget);
      // The server's own analytics, its rules and doors are not the camera's.
      expect(find.textContaining('400'), findsNothing);
      expect(find.text('Fence'), findsNothing);
      expect(find.text('Back door'), findsNothing);
      expect(
        find.text('Set up on the camera. Amax receives these events.'),
        findsOneWidget,
      );
    });

    testWidgets('a tamper point linked to the camera is not the camera\'s', (
      tester,
    ) async {
      await pumpOwn(
        tester,
        () async => const [
          AlarmName(
            kind: 'tamper',
            source: 'Back fence',
            count: 4,
            origin: 'point',
          ),
          AlarmName(kind: 'tamper', source: 'Lens', count: 1, origin: 'camera'),
          AlarmName(
            kind: 'person',
            source: 'Fence',
            count: 3,
            origin: 'server',
          ),
          AlarmName(kind: 'input', source: 'Gate', count: 2, origin: 'camera'),
        ],
      );
      expect(find.text('Lens'), findsOneWidget);
      expect(find.text('Gate'), findsOneWidget);
      expect(find.text('Back fence'), findsNothing);
      expect(find.text('Fence'), findsNothing);
      // Without an origin, an older build of the server: by kind.
      expect(
        const AlarmName(kind: 'tamper', source: 'Back fence').fromCamera,
        isTrue,
      );
      expect(
        const AlarmName(kind: 'motion', source: 'server').fromCamera,
        isFalse,
      );
      expect(
        const AlarmName(kind: 'door_forced', source: 'Back door').fromCamera,
        isFalse,
      );
    });

    testWidgets('none, an older server and a failure', (tester) async {
      await pumpOwn(tester, () async => const []);
      expect(find.text('None in the last 30 days.'), findsOneWidget);
      await pumpOwn(
        tester,
        () => Future.error(const NotOnServer(404, 'not found')),
      );
      expect(
        find.text(
          'This server is older. Update it to see the events this camera '
          'sends.',
        ),
        findsOneWidget,
      );
      var calls = 0;
      await tester.pumpWidget(const SizedBox());
      await pumpOwn(tester, () async {
        if (calls++ == 0) throw const ApiException(500, 'Busy.');
        return const [AlarmName(kind: 'input', source: 'Gate', count: 2)];
      });
      expect(
        find.textContaining('Can’t load the camera’s events.'),
        findsOneWidget,
      );
      await tester.tap(find.text('Try again'));
      await tester.pumpAndSettle();
      expect(find.text('Gate'), findsOneWidget);
    });

    testWidgets('camera settings show them under the rules', (tester) async {
      tester.view.physicalSize = const Size(1000, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final asked = <int>[];
      final d = CameraDraft.of(
        const Camera(
          id: 4,
          name: 'Gate',
          manufacturer: '',
          model: '',
          streams: [],
          analytics: Analytics(motion: true, objects: true),
        ),
        objectDetection: true,
        analyticsTuning: true,
        ownEvents: () async {
          asked.add(4);
          return const [
            AlarmName(kind: 'person', source: 'Day activity', count: 3),
          ];
        },
      );
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          home: Scaffold(
            body: SingleChildScrollView(child: CameraAnalyticsFields(draft: d)),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(asked, [4]);
      expect(find.text('Day activity'), findsOneWidget);
      expect(
        find.byKey(const ValueKey('analytics-rules-empty')),
        findsOneWidget,
      );
    });
  });

  group('rules: only from', () {
    Future<_NamedRules> pumpRules(
      WidgetTester tester, {
      bool older = false,
      List<Rule> rules = const [],
    }) async {
      tester.view.physicalSize = const Size(1000, 2400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final f = _NamedRules(older: older)..rules_.addAll(rules);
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

    test('source names go with alarm rules only', () {
      const r = Rule(
        name: 'Day',
        event: 'alarm.started',
        sourceNames: ['Day activity'],
      );
      expect(r.toJson()['when']['source_names'], ['Day activity']);
      final back = Rule.fromJson({...r.toJson(), 'id': 1});
      expect(back.sourceNames, ['Day activity']);
      expect(back.copyWith(enabled: false).sourceNames, ['Day activity']);
      const off = Rule(
        name: 'Off',
        event: 'camera.offline',
        sourceNames: ['Day activity'],
      );
      expect(
        (off.toJson()['when'] as Map).containsKey('source_names'),
        isFalse,
      );
      expect(Rule.fromJson({'name': 'x', 'when': {}}).sourceNames, isEmpty);
      expect(
        describeRule(r, const []).split(' · '),
        containsAllInOrder(['only from “Day activity”', 'any camera']),
      );
    });

    testWidgets('a rule picks sources seen, or types one', (tester) async {
      final f = await pumpRules(tester);
      await tester.tap(find.text('Add rule'));
      await tester.pumpAndSettle();
      expect(find.text('Only from'), findsOneWidget);
      // Sources seen, not the server's own analytics or alarms with none.
      expect(find.byKey(const ValueKey('source-Day activity')), findsOneWidget);
      expect(find.byKey(const ValueKey('source-Gate')), findsOneWidget);
      expect(find.byKey(const ValueKey('source-server')), findsNothing);
      // Nor an operator's alarm, whose source is its note.
      expect(
        find.byKey(const ValueKey('source-Raised by sam: Test')),
        findsNothing,
      );
      expect(
        find.byKey(const ValueKey('source-Raised by amy: Smoke')),
        findsNothing,
      );
      // Picking a kind narrows what is offered.
      await tester.tap(find.widgetWithText(FilterChip, 'Person'));
      await tester.pumpAndSettle();
      expect(find.byKey(const ValueKey('source-Gate')), findsNothing);
      await tester.tap(find.byKey(const ValueKey('source-Day activity')));
      await tester.pumpAndSettle();
      await tester.enterText(
        find.byKey(const ValueKey('rule-source-name')),
        '  Back   gate ',
      );
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('picked-source-Back gate')),
        findsOneWidget,
      );
      // Typed again in another case, it is not added twice.
      await tester.enterText(
        find.byKey(const ValueKey('rule-source-name')),
        'back GATE',
      );
      await tester.testTextInput.receiveAction(TextInputAction.done);
      await tester.pumpAndSettle();
      expect(find.byType(InputChip), findsOneWidget);

      await tester.enterText(
        find.widgetWithText(TextField, 'Name'),
        'Day activity by day',
      );
      await tester.ensureVisible(find.text('Add an action'));
      await tester.tap(find.text('Add an action'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Add a bookmark').last);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save rule'));
      await tester.pumpAndSettle();
      expect(f.saved.last['when']['source_names'], [
        'Back gate',
        'Day activity',
      ]);
      expect(
        find.textContaining('only from “Back gate”, “Day activity”'),
        findsOneWidget,
      );
    });

    testWidgets('names are asked for once, and only for alarm events', (
      tester,
    ) async {
      final f = await pumpRules(
        tester,
        rules: const [
          Rule(
            id: 1,
            name: 'Offline',
            event: 'camera.offline',
            actions: [RuleAction(type: 'bookmark')],
          ),
        ],
      );
      await tester.tap(find.text('Offline'));
      await tester.pumpAndSettle();
      expect(f.askedNames, 0);
      expect(find.text('Only from'), findsNothing);
      await tester.tap(
        find.widgetWithText(DropdownButtonFormField<String>, 'Event'),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('An alarm or detection starts').last);
      await tester.pumpAndSettle();
      expect(f.askedNames, 1);
      expect(find.byKey(const ValueKey('source-Day activity')), findsOneWidget);
      await tester.tap(find.text('Cancel'));
      await tester.pumpAndSettle();
      // Another rule's dialog uses what the server said.
      await tester.tap(find.text('Add rule'));
      await tester.pumpAndSettle();
      expect(f.askedNames, 1);
      expect(find.byKey(const ValueKey('source-Day activity')), findsOneWidget);
    });

    testWidgets('an older server is not offered sources', (tester) async {
      await pumpRules(tester, older: true);
      await tester.tap(find.text('Add rule'));
      await tester.pumpAndSettle();
      expect(find.text('Only from'), findsNothing);
      expect(find.byKey(const ValueKey('rule-source-name')), findsNothing);
    });

    testWidgets('a saved rule shows its sources, and they can be cleared', (
      tester,
    ) async {
      final f = await pumpRules(
        tester,
        rules: const [
          Rule(
            id: 1,
            name: 'Day',
            event: 'alarm.started',
            sourceNames: ['Somewhere else'],
            actions: [RuleAction(type: 'bookmark')],
          ),
        ],
      );
      await tester.tap(find.text('Day'));
      await tester.pumpAndSettle();
      expect(
        find.byKey(const ValueKey('picked-source-Somewhere else')),
        findsOneWidget,
      );
      await tester.tap(find.byTooltip('Remove “Somewhere else”'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('Save rule'));
      await tester.pumpAndSettle();
      expect(f.saved.last['when']['source_names'], isEmpty);
    });
  });
}
