import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/event_feed.dart';
import 'package:amax_vms/screens/event_replay.dart' show eventTime;
import 'package:amax_vms/screens/focus.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart';

const _admin = User(id: 1, username: 'john', role: 'admin');

Camera _cam(int id, String name, {String group = '', String site = ''}) =>
    Camera(
      id: id,
      name: name,
      manufacturer: 'Axis',
      model: 'P3268-LVE',
      streams: const [],
      group: group,
      site: site,
    );

/// A hundred cameras on ten floors.
List<Camera> _hundred() => [
  for (var i = 0; i < 100; i++)
    _cam(i + 1, 'Camera ${i + 1}', group: 'Athlone House/Floor ${i ~/ 10 + 1}'),
];

/// Focus as the app shows it: under the slim top bar, the events beside.
Future<Board> _pump(
  WidgetTester tester,
  FakeSource src, {
  Size size = const Size(1920, 1080),
  bool wide = true,
  double textScale = 1,
  bool reduceMotion = false,
  DateTime Function()? now,
  EventPrefs? prefs,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  final board = Board(src, now: now);
  addTearDown(board.dispose);
  if (prefs != null) board.prefs = prefs;
  await board.refresh();
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      builder: (context, child) => MediaQuery(
        data: MediaQuery.of(context).copyWith(
          textScaler: TextScaler.linear(textScale),
          disableAnimations: reduceMotion,
        ),
        child: child!,
      ),
      home: Scaffold(
        appBar: AppBar(toolbarHeight: 52, title: const Text('Focus')),
        body: FocusPage(
          board: board,
          user: _admin,
          actions: const VmsActions(),
          wide: wide,
        ),
      ),
    ),
  );
  await tester.pump();
  return board;
}

/// How far the cameras can scroll.
double _scrollRange(WidgetTester tester) {
  final list = find
      .ancestor(
        of: find.byType(StatusGrid).first,
        matching: find.byType(Scrollable),
      )
      .first;
  return tester.state<ScrollableState>(list).position.maxScrollExtent;
}

/// A tooltip by its whole message (screen readers get these words from
/// the label instead).
Finder _tip(String message) =>
    find.byWidgetPredicate((w) => w is Tooltip && w.message == message);

Finder _cardOf(String name) =>
    find.byWidgetPredicate((w) => w is StatusCard && w.tile.name == name);

void main() {
  setUp(() {
    SharedPreferences.setMockInitialValues({});
    focusCompact.value = false;
  });
  tearDown(() => focusCompact.value = false);

  group('compact', () {
    testWidgets('a hundred cameras fit a 1920 x 1080 window, by area or '
        'not, without scrolling', (tester) async {
      focusCompact.value = true;
      await _pump(tester, FakeSource()..cams = _hundred());
      expect(tester.takeException(), isNull);
      void fits() {
        expect(_scrollRange(tester), 0);
        final cells = find.byType(StatusCard);
        expect(cells, findsNWidgets(100));
        for (final e in cells.evaluate()) {
          final r = tester.getRect(find.byWidget(e.widget));
          expect(r.width, greaterThanOrEqualTo(48));
          expect(r.height, greaterThanOrEqualTo(40));
          expect(r.bottom, lessThanOrEqualTo(1080));
        }
      }

      fits();
      // Each floor under its full path.
      expect(find.text('ATHLONE HOUSE › FLOOR 1'), findsOneWidget);
      expect(find.text('ATHLONE HOUSE › FLOOR 10'), findsOneWidget);
      await tester.tap(find.text('By area'));
      await tester.pump();
      expect(find.text('ATHLONE HOUSE › FLOOR 1'), findsNothing);
      fits();
    });

    for (final (areas, each) in const [(25, 4), (50, 2), (100, 1), (12, 9)]) {
      testWidgets('a hundred cameras in $areas areas fit 1920 x 1080 without '
          'scrolling', (tester) async {
        focusCompact.value = true;
        await _pump(
          tester,
          FakeSource()
            ..cams = [
              for (var i = 0; i < areas * each; i++)
                _cam(
                  i + 1,
                  'Camera ${i + 1}',
                  group: 'Athlone House/Area ${i ~/ each + 1}',
                ),
            ],
        );
        expect(tester.takeException(), isNull);
        expect(_scrollRange(tester), 0);
        final cells = find.byType(StatusCard);
        expect(cells, findsNWidgets(areas * each));
        for (final e in cells.evaluate()) {
          final r = tester.getRect(find.byWidget(e.widget));
          expect(r.width, greaterThanOrEqualTo(48));
          expect(r.height, greaterThanOrEqualTo(40));
          expect(r.bottom, lessThanOrEqualTo(1080));
        }
        // Each area keeps its heading; pointing at one shows it whole,
        // however narrow its block.
        expect(find.text('ATHLONE HOUSE › AREA 1'), findsOneWidget);
        expect(_tip('Athlone House › Area $areas'), findsOneWidget);
        expect(
          find.byWidgetPredicate(
            (w) =>
                w is Text && w.semanticsLabel == 'Athlone House › Area $areas',
          ),
          findsOneWidget,
        );
      });
    }

    testWidgets('cards for a hundred cameras scroll; compact cells are '
        'smaller', (tester) async {
      await _pump(tester, FakeSource()..cams = _hundred());
      expect(_scrollRange(tester), greaterThan(0));
      final card = tester.getSize(find.byType(StatusCard).first);
      await tester.tap(find.text('Compact'));
      await tester.pump();
      final cell = tester.getSize(find.byType(StatusCard).first);
      expect(cell.height, lessThan(card.height));
    });

    testWidgets('a few cameras get bigger cells, up to a largest size', (
      tester,
    ) async {
      focusCompact.value = true;
      await _pump(tester, FakeSource());
      final cell = tester.getSize(find.byType(StatusCard).first);
      // As tall as they get; as wide as fills the row.
      expect(cell.height, StatusGrid.compactMax.height);
      expect(cell.width, greaterThanOrEqualTo(StatusGrid.compactMax.width));
    });

    test('cells shrink to fit, down to the smallest size', () {
      const box = Size(1488, 860);
      final few = StatusGrid.fitCompact(box, [10], headingExtent: 30);
      final many = StatusGrid.fitCompact(
        box,
        List.filled(10, 10),
        headingExtent: 30,
      );
      expect(few, StatusGrid.compactMax);
      expect(many.width, lessThan(few.width));
      expect(many.width, greaterThanOrEqualTo(StatusGrid.compactMin.width));
      // Small areas flow side by side, so a hundred of one camera fit.
      final ones = StatusGrid.fitCompact(
        box,
        List.filled(100, 1),
        headingExtent: 30,
      );
      expect(ones.width, greaterThan(StatusGrid.compactMin.width));
      // Too many cameras to fit at all: the smallest, and the page scrolls.
      expect(
        StatusGrid.fitCompact(box, List.filled(100, 10), headingExtent: 30),
        StatusGrid.compactMin,
      );
      // Large text makes the cells larger too, up to twice.
      expect(
        StatusGrid.fitCompact(
          box,
          List.filled(100, 10),
          headingExtent: 30,
          textScale: 3,
        ),
        StatusGrid.compactMin * 2,
      );
    });

    test('areas side by side take no more room than the cells need', () {
      const usable = 1000.0;
      const cell = Size(100, 50);
      // Four cells across, or the least a heading needs.
      expect(StatusGrid.blockWidth(4, cell, usable), 4 * 100 + 3 * 4);
      expect(StatusGrid.blockWidth(1, cell, usable), 120);
      // An area wider than the row takes the row.
      expect(StatusGrid.blockWidth(40, cell, usable), lessThanOrEqualTo(1000));
      // Two blocks of four share a row: one row of blocks.
      expect(
        StatusGrid.compactHeight(usable, [4, 4], cell, headingExtent: 30),
        30 + StatusGrid.compactTop + StatusGrid.compactBottom + 50,
      );
      // Three do not: a second row of blocks.
      expect(
        StatusGrid.compactHeight(usable, [4, 4, 4], cell, headingExtent: 30),
        2 * (30 + StatusGrid.compactTop + StatusGrid.compactBottom + 50),
      );
    });

    testWidgets('the choice is kept on this device', (tester) async {
      await _pump(tester, FakeSource());
      expect(focusCompact.value, isFalse);
      // The cards say each camera's state in words.
      expect(find.text('Offline'), findsWidgets);
      await tester.tap(find.text('Compact'));
      await tester.pumpAndSettle();
      expect(focusCompact.value, isTrue);
      final stored = await SharedPreferences.getInstance();
      expect(stored.getBool('focus.compact'), isTrue);
      final again = FocusCompactChoice();
      await again.load();
      expect(again.value, isTrue);
    });

    testWidgets('fits 200% text without overflow', (tester) async {
      focusCompact.value = true;
      final src = FakeSource()..cams = _hundred();
      await _pump(tester, src, textScale: 2);
      expect(tester.takeException(), isNull);
      final cell = tester.getSize(find.byType(StatusCard).first);
      expect(cell.height, greaterThanOrEqualTo(80));
      await _pump(
        tester,
        src,
        textScale: 2,
        size: const Size(400, 900),
        wide: false,
      );
      expect(tester.takeException(), isNull);
      focusCompact.value = false;
      await tester.pump();
      expect(tester.takeException(), isNull);
    });
  });

  group('activity that just ended', () {
    testWidgets('glows for 10 s, fading, then goes', (tester) async {
      var now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'motion',
            started: now.subtract(const Duration(seconds: 5)),
            ended: now.subtract(const Duration(seconds: 2)),
          ),
        ];
      final board = await _pump(
        tester,
        src,
        now: () => now,
        prefs: const EventPrefs(),
      );
      expect(board.tile(1)!.attention, Attention.normal);
      expect(board.tile(1)!.focusAttention, Attention.motion);
      expect(find.text('Activity ended'), findsOneWidget);
      expect(
        find.bySemanticsLabel(RegExp('^Front, Activity ended')),
        findsOneWidget,
      );
      // The outline fades.
      expect(
        find.descendant(
          of: _cardOf('Front'),
          matching: find.byType(TweenAnimationBuilder<double>),
        ),
        findsOneWidget,
      );
      now = now.add(const Duration(seconds: 7));
      await tester.pump(const Duration(seconds: 7));
      expect(find.text('Activity ended'), findsOneWidget);
      // Ten seconds after it ended, with nothing from the server.
      now = now.add(const Duration(seconds: 1));
      await tester.pump(const Duration(seconds: 1));
      expect(find.text('Activity ended'), findsNothing);
      expect(board.tile(1)!.focusAttention, Attention.normal);
      expect(find.bySemanticsLabel(RegExp('^Front, Online')), findsOneWidget);
    });

    testWidgets('a single moment glows too; with reduced motion the outline '
        'stays still', (tester) async {
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 2,
            kind: 'person',
            started: now.subtract(const Duration(seconds: 1)),
            ended: now.subtract(const Duration(seconds: 1)),
          ),
        ];
      final board = await _pump(
        tester,
        src,
        now: () => now,
        prefs: const EventPrefs(),
        reduceMotion: true,
      );
      expect(board.tile(2)!.afterglow, isTrue);
      expect(find.text('Activity ended'), findsOneWidget);
      expect(
        find.descendant(
          of: _cardOf('Yard'),
          matching: find.byType(TweenAnimationBuilder<double>),
        ),
        findsNothing,
      );
    });

    testWidgets('alarms waiting still come first', (tester) async {
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(id: 1, cameraId: 1, kind: 'tamper', started: now),
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'motion',
            started: now.subtract(const Duration(seconds: 3)),
            ended: now.subtract(const Duration(seconds: 1)),
          ),
        ];
      final board = await _pump(
        tester,
        src,
        now: () => now,
        prefs: const EventPrefs(),
      );
      expect(board.tile(1)!.focusAttention, Attention.alarm);
      expect(find.text('Activity ended'), findsNothing);
    });

    test('Board keeps the last event on each camera', () async {
      final now = DateTime.now();
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'motion',
            started: now.subtract(const Duration(minutes: 5)),
            ended: now.subtract(const Duration(minutes: 4)),
          ),
          Alarm(
            id: 2,
            cameraId: 1,
            kind: 'person',
            started: now.subtract(const Duration(minutes: 2)),
            ended: now.subtract(const Duration(minutes: 2)),
          ),
        ];
      final board = Board(src, now: () => now)..prefs = const EventPrefs();
      await board.refresh();
      expect(board.tile(1)!.last!.id, 2);
      expect(board.tile(1)!.afterglow, isFalse);
      expect(board.tile(2)!.last, isNull);
      board.dispose();
    });
  });

  group('where a camera is', () {
    final now = DateTime.now();
    FakeSource placed() => FakeSource()
      ..cams = [
        _cam(1, 'Gate', group: 'Athlone House/Gatehouse'),
        _cam(2, 'Dock', group: 'Yard', site: 'North'),
      ]
      ..alarmList = [
        Alarm(
          id: 1,
          cameraId: 1,
          kind: 'motion',
          started: now.subtract(const Duration(minutes: 1)),
          ended: now.subtract(const Duration(seconds: 50)),
        ),
      ];

    testWidgets('each card and heading names the full path', (tester) async {
      final a = placed().alarmList.single;
      await _pump(tester, placed(), prefs: const EventPrefs());
      expect(find.text('ATHLONE HOUSE › GATEHOUSE'), findsOneWidget);
      expect(find.text('NORTH › YARD'), findsOneWidget);
      expect(_tip('Athlone House › Gatehouse'), findsOneWidget);
      final words = 'Motion · ${eventTime(a.started)}';
      expect(
        _tip('Athlone House › Gatehouse › Gate\nOnline\nLast event: $words'),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(
          'Gate, Online, recording, in Athlone House › Gatehouse, '
          'last event $words',
        ),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp('^Dock, .*, in North › Yard')),
        findsOneWidget,
      );
    });

    testWidgets('the preview names the last event, with its icon', (
      tester,
    ) async {
      final a = placed().alarmList.single;
      await _pump(tester, placed(), prefs: const EventPrefs());
      await tester.tap(_cardOf('Gate'));
      await tester.pump();
      expect(find.byType(EventFeed), findsNothing);
      final words = lastEventWords(a);
      expect(words, matches(RegExp(r'^Motion · \d\d:\d\d:\d\d$')));
      expect(find.text(words), findsOneWidget);
      expect(find.text('Athlone House › Gatehouse'), findsOneWidget);
      final row = find.ancestor(
        of: find.text(words),
        matching: find.byType(Row),
      );
      expect(
        find.descendant(
          of: row.first,
          matching: find.byIcon(Icons.directions_run),
        ),
        findsOneWidget,
      );
    });
  });

  group('the recording dot', () {
    FakeSource recording() => FakeSource()
      ..cams = [
        const Camera(
          id: 1,
          name: 'Front',
          manufacturer: 'Axis',
          model: 'P3268-LVE',
          streams: [],
          recordMode: RecordMode.motion,
        ),
        _cam(2, 'Yard'),
      ]
      ..st = const ServerStatus(
        available: true,
        streams: [
          StreamStatus(
            cameraId: 1,
            role: 'hi',
            online: true,
            recording: true,
            viewers: 0,
          ),
          StreamStatus(
            cameraId: 2,
            role: 'hi',
            online: true,
            recording: true,
            viewers: 0,
          ),
        ],
      );

    Finder on(String card, Finder f) =>
        find.descendant(of: _cardOf(card), matching: f);

    testWidgets('cards show the dot the live tiles show, not Rec', (
      tester,
    ) async {
      final semantics = tester.ensureSemantics();
      final board = await _pump(tester, recording(), prefs: const EventPrefs());
      // Front records on motion and nothing is going on: standby, as its
      // live tile and the camera list say, though the media server
      // records it.
      expect(board.tile(1)!.videoState, VideoState.standby);
      expect(board.tile(2)!.videoState, VideoState.recording);
      expect(find.text('Rec'), findsNothing);
      expect(on('Front', find.byIcon(Icons.radio_button_unchecked)), findsOne);
      expect(on('Yard', find.byIcon(Icons.fiber_manual_record)), findsOne);
      expect(
        find.bySemanticsLabel(RegExp(r'^Front, Online, standby')),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(RegExp(r'^Yard, Online, recording')),
        findsOneWidget,
      );
      // The test font is wide: without room for its word, the dot says it
      // when pointed at.
      final dot = tester.widget<RecordingDot>(
        on('Front', find.byType(RecordingDot)),
      );
      if (!dot.word) {
        expect(
          on(
            'Front',
            find.byWidgetPredicate(
              (w) =>
                  w is Tooltip &&
                  w.message == 'Standby: records when there is motion',
            ),
          ),
          findsOneWidget,
        );
      }
      semantics.dispose();
    });

    testWidgets('with room, the dot has its word beside it', (tester) async {
      // Smaller text leaves room in the test font.
      await _pump(
        tester,
        recording(),
        prefs: const EventPrefs(),
        textScale: 0.8,
      );
      expect(on('Front', find.text('Standby')), findsOneWidget);
      expect(on('Yard', find.text('Recording')), findsOneWidget);
    });

    testWidgets('at 200% text the dot stays, with no overflow', (tester) async {
      await _pump(
        tester,
        recording(),
        prefs: const EventPrefs(),
        size: const Size(900, 900),
        textScale: 2,
      );
      expect(tester.takeException(), isNull);
      expect(on('Front', find.byType(RecordingDot)), findsOneWidget);
      expect(on('Front', find.byIcon(Icons.radio_button_unchecked)), findsOne);
    });
  });

  group('the keyboard', () {
    testWidgets('arrow keys move, Space previews, Enter opens', (tester) async {
      await _pump(tester, FakeSource());
      final front = tester.getRect(_cardOf('Front'));
      final yard = tester.getRect(_cardOf('Yard'));
      final (left, right) = front.left < yard.left
          ? ('Front', 'Yard')
          : ('Yard', 'Front');
      FocusNode node(String name) => Focus.of(
        tester.element(
          find.descendant(of: _cardOf(name), matching: find.text(name)),
        ),
      );
      node(left).requestFocus();
      await tester.pump();
      expect(node(left).hasPrimaryFocus, isTrue);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
      await tester.pump();
      expect(node(right).hasPrimaryFocus, isTrue);
      // Space shows it beside, in place of the events.
      expect(find.byType(EventFeed), findsOneWidget);
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.pump();
      expect(find.byType(EventFeed), findsNothing);
      expect(find.widgetWithText(FilledButton, 'Open'), findsOneWidget);
      expect(find.byType(CameraPage), findsNothing);
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(find.byType(CameraPage), findsOneWidget);
    });

    testWidgets('compact cells too', (tester) async {
      focusCompact.value = true;
      await _pump(tester, FakeSource());
      Focus.of(
        tester.element(
          find.descendant(of: _cardOf('Front'), matching: find.text('Front')),
        ),
      ).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pumpAndSettle();
      expect(find.byType(CameraPage), findsOneWidget);
    });
  });

  group('only cameras I hear from', () {
    FakeSource four() => FakeSource()
      ..cams = [
        _cam(1, 'Front', group: 'Gate'),
        _cam(2, 'Yard', group: 'Gate'),
        _cam(3, 'Dock', group: 'Dock'),
        _cam(4, 'Lobby'),
      ];

    Finder card(String name) => find.bySemanticsLabel(RegExp('^$name, '));

    testWidgets('hides the rest, says how many, and Show all shows them', (
      tester,
    ) async {
      await _pump(
        tester,
        four(),
        prefs: const EventPrefs(groups: {'Gate'}, cameras: {}),
      );
      final chip = find.widgetWithText(FilterChip, 'Only cameras I hear from');
      expect(tester.widget<FilterChip>(chip).selected, isTrue);
      expect(card('Front'), findsOneWidget);
      expect(card('Yard'), findsOneWidget);
      expect(card('Dock'), findsNothing);
      expect(card('Lobby'), findsNothing);
      expect(find.text('2 cameras hidden by Events I see'), findsOneWidget);
      await tester.tap(find.text('Show all'));
      await tester.pump();
      expect(card('Dock'), findsOneWidget);
      expect(card('Lobby'), findsOneWidget);
      expect(find.textContaining('hidden by Events I see'), findsNothing);
      expect(tester.widget<FilterChip>(chip).selected, isFalse);
      await tester.tap(chip);
      await tester.pump();
      expect(card('Dock'), findsNothing);
      expect(find.text('2 cameras hidden by Events I see'), findsOneWidget);
    });

    testWidgets('one camera picked: one line, in the singular', (tester) async {
      await _pump(tester, FakeSource(), prefs: const EventPrefs(cameras: {1}));
      expect(card('Front'), findsOneWidget);
      expect(card('Yard'), findsNothing);
      expect(find.text('1 camera hidden by Events I see'), findsOneWidget);
    });

    testWidgets('the chip and the line fit 200% text', (tester) async {
      for (final (size, wide) in [
        (const Size(420, 900), false),
        (const Size(1280, 800), true),
      ]) {
        await _pump(
          tester,
          four(),
          size: size,
          wide: wide,
          textScale: 2,
          prefs: const EventPrefs(groups: {'Gate'}, cameras: {}),
        );
        expect(tester.takeException(), isNull);
        expect(find.text('Only cameras I hear from'), findsOneWidget);
        expect(find.text('2 cameras hidden by Events I see'), findsOneWidget);
      }
    });

    testWidgets('no chip when every camera is heard', (tester) async {
      await _pump(tester, four(), prefs: const EventPrefs());
      expect(find.text('Only cameras I hear from'), findsNothing);
      expect(find.textContaining('hidden by Events I see'), findsNothing);
      expect(card('Lobby'), findsOneWidget);
    });
  });
}
