import 'package:amax_vms/api/activity.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/playback.dart';
import 'package:amax_vms/state/timeline.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

// A day well in the past, so none of it is still to come.
final day = DateTime(2025, 12, 15);
DateTime at(int h, [int m = 0, int s = 0]) => DateTime(2025, 12, 15, h, m, s);
RecordingSpan rec(DateTime a, DateTime b) =>
    RecordingSpan(a.toUtc(), b.difference(a));

final recordings = [rec(at(14), at(15, 12))];

Widget app(Widget child, {double scale = 1}) => MaterialApp(
  theme: buildTheme(Brightness.light),
  home: Builder(
    builder: (context) => MediaQuery(
      data: MediaQuery.of(context)
          .copyWith(textScaler: TextScaler.linear(scale)),
      child: Scaffold(body: child),
    ),
  ),
);

/// A timeline whose view the test holds, as the playback page does.
class _Held extends StatefulWidget {
  const _Held({
    super.key,
    required this.view,
    this.selection = (null, null),
    this.onSelection = false,
    this.keptFrom,
    this.playhead,
    this.bookmarks = const [],
    this.highlight,
  });

  final TimelineView view;
  final (DateTime?, DateTime?) selection;
  final bool onSelection;
  final DateTime? keptFrom, playhead;
  final List<Bookmark> bookmarks;
  final int? highlight;

  @override
  State<_Held> createState() => _HeldState();
}

class _HeldState extends State<_Held> {
  late TimelineView view = widget.view;
  late (DateTime?, DateTime?) selection = widget.selection;
  final views = <TimelineView>[];

  @override
  Widget build(BuildContext context) => Padding(
    padding: const EdgeInsets.all(20),
    child: DayTimeline(
      day: day,
      spans: recordings,
      activity: const CameraActivity(),
      view: view,
      onView: (v) => setState(() {
        views.add(v);
        view = v;
      }),
      loaded: loadRange(view),
      keptFrom: widget.keptFrom,
      playhead: widget.playhead,
      bookmarks: widget.bookmarks,
      highlight: widget.highlight,
      selection: selection,
      onSelection: widget.onSelection
          ? (s) => setState(() => selection = s)
          : null,
      onPick: (_) {},
    ),
  );
}

_HeldState _held(WidgetTester tester) =>
    tester.state<_HeldState>(find.byType(_Held));

/// The timeline's own painting (the clip handles paint apart).
RenderObject timelinePaint(WidgetTester tester) => tester.renderObject(
  find
      .descendant(
        of: find.byType(DayTimeline),
        matching: find.byType(CustomPaint),
      )
      .first,
);

Offset across(WidgetTester tester, double f, {double y = 20}) {
  final box = tester.getRect(find.byType(DayTimeline));
  return box.topLeft + Offset(box.width * f, y);
}

void main() {
  group('speed, frames and the clock', () {
    testWidgets('the Speed menu offers a quarter to 16 times', (tester) async {
      final semantics = tester.ensureSemantics();
      final picked = <double>[];
      await tester.pumpWidget(
        app(
          PlaybackControls(
            playing: true,
            ready: true,
            speed: 1,
            onPlayPause: () {},
            onSkip: (_) {},
            onFrame: (_) {},
            onSpeed: picked.add,
          ),
        ),
      );
      expect(find.bySemanticsLabel('Speed, normal speed'), findsOneWidget);
      await tester.tap(find.byType(SpeedMenu));
      await tester.pumpAndSettle();
      for (final s in ['¼×', '½×', '2×', '4×', '8×', '16×']) {
        expect(find.text(s), findsOneWidget, reason: s);
      }
      // 1× is on the button and in the menu, ticked.
      expect(find.text('1×'), findsNWidgets(2));
      expect(
        tester
            .widget<CheckedPopupMenuItem<double>>(
              find.widgetWithText(CheckedPopupMenuItem<double>, '1×'),
            )
            .checked,
        isTrue,
      );
      await tester.tap(find.text('4×'));
      await tester.pumpAndSettle();
      expect(picked, [4.0]);
      semantics.dispose();
    });

    testWidgets('frames step only while paused', (tester) async {
      final frames = <bool>[];
      final skips = <Duration>[];
      Widget controls({required bool playing}) => app(
        PlaybackControls(
          playing: playing,
          ready: true,
          speed: 1,
          onPlayPause: () {},
          onSkip: skips.add,
          onFrame: frames.add,
          onSpeed: (_) {},
          onPreviousRecording: () {},
          onNextRecording: () {},
        ),
      );
      await tester.pumpWidget(controls(playing: true));
      final pauseFirst = find.byTooltip('Pause to step one frame at a time');
      expect(pauseFirst, findsNWidgets(2));
      for (final b in tester.widgetList<IconButton>(
        find.ancestor(of: pauseFirst, matching: find.byType(IconButton)),
      )) {
        expect(b.onPressed, isNull);
      }
      expect(find.byTooltip('Pause (Space)'), findsOneWidget);

      await tester.pumpWidget(controls(playing: false));
      expect(pauseFirst, findsNothing);
      await tester.tap(find.byTooltip('Previous frame (Shift+Left arrow)'));
      await tester.tap(find.byTooltip('Next frame (Shift+Right arrow)'));
      expect(frames, [false, true]);
      await tester.tap(find.byTooltip('Back 30 seconds'));
      await tester.tap(find.byTooltip('Forward 30 seconds'));
      expect(skips, [
        const Duration(seconds: -30),
        const Duration(seconds: 30),
      ]);
      expect(find.byTooltip('Play (Space)'), findsOneWidget);
      expect(find.byTooltip('Previous recording'), findsOneWidget);
      expect(find.byTooltip('Next recording'), findsOneWidget);
    });

    testWidgets('nothing loaded: nothing to press', (tester) async {
      await tester.pumpWidget(
        app(
          PlaybackControls(
            playing: false,
            ready: false,
            speed: 1,
            onPlayPause: () {},
            onSkip: (_) {},
            onFrame: (_) {},
            onSpeed: (_) {},
          ),
        ),
      );
      for (final b in tester.widgetList<IconButton>(find.byType(IconButton))) {
        expect(b.onPressed, isNull);
      }
    });

    testWidgets('the clock reads milliseconds over the date', (tester) async {
      final semantics = tester.ensureSemantics();
      final t = DateTime(2026, 12, 10, 15, 11, 52, 52);
      await tester.pumpWidget(app(PlaybackClock(at: t, zone: ClockZone.local)));
      expect(find.text('15:11:52.052'), findsOneWidget);
      expect(find.text('Thursday 10 December 2026'), findsOneWidget);
      expect(
        find.bySemanticsLabel(
          'Playback time 15:11:52, Thursday 10 December 2026',
        ),
        findsOneWidget,
      );
      final style = tester.widget<Text>(find.text('15:11:52.052')).style!;
      expect(style.fontFeatures, contains(const FontFeature.tabularFigures()));

      // On a server whose clock reads differently, its time, named.
      final kiribati = ClockZone.parse('<+14>-14', name: 'Pacific/Kiritimati')!;
      final there = DateTime.utc(2026, 12, 10, 1, 11, 52, 52);
      await tester.pumpWidget(app(PlaybackClock(at: there, zone: kiribati)));
      expect(find.text('15:11:52.052'), findsOneWidget);
      if (kiribati.differsHere(there)) {
        expect(find.text('Thursday 10 December 2026 · +14'), findsOneWidget);
        expect(
          find.bySemanticsLabel(
            'Playback time 15:11:52, Thursday 10 December 2026, server time',
          ),
          findsOneWidget,
        );
        expect(
          find.byTooltip('The server\'s time (Pacific/Kiritimati)'),
          findsOneWidget,
        );
      }

      await tester.pumpWidget(
        app(const PlaybackClock(at: null, zone: ClockZone.local)),
      );
      expect(find.text('--:--:--.---'), findsOneWidget);
      semantics.dispose();
    });

    testWidgets('the controls fit a narrow window at twice the text size', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(360, 700);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      await tester.pumpWidget(
        app(
          SingleChildScrollView(
            child: Column(
              children: [
                PlaybackClock(at: at(14), zone: ClockZone.local),
                PlaybackControls(
                  playing: false,
                  ready: true,
                  speed: 0.25,
                  onPlayPause: () {},
                  onSkip: (_) {},
                  onFrame: (_) {},
                  onSpeed: (_) {},
                ),
                ZoomControls(
                  view: TimelineView(at(14), at(15)),
                  onSpan: (_) {},
                  onZoom: (_) {},
                ),
              ],
            ),
          ),
          scale: 2,
        ),
      );
      expect(tester.takeException(), isNull);
    });
  });

  group('playback keys', () {
    late List<String> log;
    late FocusNode player, button;

    Future<void> pump(WidgetTester tester) async {
      log = [];
      player = FocusNode(debugLabel: 'player');
      button = FocusNode(debugLabel: 'button');
      addTearDown(player.dispose);
      addTearDown(button.dispose);
      await tester.pumpWidget(
        app(
          PlaybackKeys(
            player: player,
            onPlayPause: () => log.add('play'),
            onSkip: (d) => log.add('skip ${d.inSeconds}'),
            onFrame: (f) => log.add(f ? 'next frame' : 'previous frame'),
            onSpeed: (s) => log.add('speed $s'),
            onPage: (s) => log.add('page $s'),
            onZoom: (s) => log.add('zoom $s'),
            onClipStart: () => log.add('clip start'),
            onClipEnd: () => log.add('clip end'),
            child: Column(
              children: [
                Focus(
                  focusNode: player,
                  child: const SizedBox(width: 100, height: 100),
                ),
                TextButton(
                  focusNode: button,
                  onPressed: () => log.add('button'),
                  child: const Text('A button'),
                ),
                const TextField(),
              ],
            ),
          ),
        ),
      );
    }

    testWidgets('work on the player', (tester) async {
      await pump(tester);
      player.requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
      await tester.sendKeyDownEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.shiftLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.sendKeyEvent(LogicalKeyboardKey.pageUp);
      await tester.sendKeyEvent(LogicalKeyboardKey.pageDown);
      await tester.sendKeyEvent(LogicalKeyboardKey.equal, character: '=');
      await tester.sendKeyEvent(LogicalKeyboardKey.minus, character: '-');
      await tester.sendKeyEvent(LogicalKeyboardKey.bracketLeft, character: '[');
      await tester.sendKeyEvent(
        LogicalKeyboardKey.bracketRight,
        character: ']',
      );
      expect(log, [
        'play',
        'skip -5',
        'skip 5',
        'previous frame',
        'next frame',
        'speed 1',
        'speed -1',
        'page 1',
        'page -1',
        'zoom 1',
        'zoom -1',
        'clip start',
        'clip end',
      ]);
      // Ctrl and an arrow are Previous and Next event's, not these.
      log.clear();
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      expect(log, isEmpty);
    });

    testWidgets('leave a focused button its keys, but zoom still works', (
      tester,
    ) async {
      await pump(tester);
      button.requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.equal, character: '+');
      await tester.pump();
      expect(log, ['button', 'zoom 1']);
    });

    testWidgets('do nothing while typing', (tester) async {
      await pump(tester);
      await tester.tap(find.byType(TextField));
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.space);
      await tester.sendKeyEvent(LogicalKeyboardKey.equal, character: '=');
      await tester.sendKeyEvent(LogicalKeyboardKey.bracketLeft, character: '[');
      expect(log, isEmpty);
    });
  });

  group('zoom and pan', () {
    testWidgets('the buttons pick a span; zoom stops at 10 seconds', (
      tester,
    ) async {
      final semantics = tester.ensureSemantics();
      final spans = <Duration>[];
      final zooms = <int>[];
      await tester.pumpWidget(
        app(
          ZoomControls(
            view: TimelineView(at(14), at(15)),
            onSpan: spans.add,
            onZoom: zooms.add,
          ),
        ),
      );
      for (final label in ['24 h', '6 h', '1 h', '10 min', '1 min']) {
        expect(find.text(label), findsOneWidget, reason: label);
      }
      expect(
        tester.getSemantics(find.bySemanticsLabel('Show 1 hour')),
        matchesSemantics(
          label: 'Show 1 hour',
          isSelected: true,
          isButton: true,
          hasSelectedState: true,
        ),
      );
      await tester.tap(find.text('10 min'));
      await tester.tap(find.byTooltip('Zoom in (+)'));
      await tester.tap(find.byTooltip('Zoom out (−)'));
      expect(spans, [const Duration(minutes: 10)]);
      expect(zooms, [1, -1]);
      await tester.pumpWidget(
        app(
          ZoomControls(
            view: TimelineView(at(14), at(14, 0, 10)),
            onSpan: spans.add,
            onZoom: zooms.add,
          ),
        ),
      );
      expect(
        tester
            .widget<IconButton>(
              find.ancestor(
                of: find.byIcon(Icons.zoom_in),
                matching: find.byType(IconButton),
              ),
            )
            .onPressed,
        isNull,
      );
      semantics.dispose();
    });

    testWidgets('the wheel zooms around the time under the pointer', (
      tester,
    ) async {
      await tester.pumpWidget(app(_Held(view: TimelineView(at(14), at(15)))));
      final mouse = TestPointer(1, PointerDeviceKind.mouse);
      final where = across(tester, 0.25);
      final box = tester.getRect(find.byType(DayTimeline));
      final f = (where.dx - box.left) / box.width;
      final under = _held(tester).view.timeAt(f);
      await tester.sendEventToBinding(mouse.hover(where));
      // Away from you zooms in.
      await tester.sendEventToBinding(mouse.scroll(const Offset(0, -300)));
      await tester.pump();
      var v = _held(tester).view;
      expect(v.span, const Duration(minutes: 30));
      expect(
        v.timeAt(f).difference(under).abs(),
        lessThan(const Duration(seconds: 1)),
      );
      // Towards you zooms out again.
      await tester.sendEventToBinding(mouse.scroll(const Offset(0, 600)));
      await tester.pump();
      v = _held(tester).view;
      expect(v.span, const Duration(hours: 2));
      expect(
        v.timeAt(f).difference(under).abs(),
        lessThan(const Duration(seconds: 1)),
      );
    });

    testWidgets('Ctrl and the wheel, or a drag, pan', (tester) async {
      await tester.pumpWidget(app(_Held(view: TimelineView(at(14), at(15)))));
      final mouse = TestPointer(1, PointerDeviceKind.mouse);
      await tester.sendEventToBinding(mouse.hover(across(tester, 0.5)));
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendEventToBinding(mouse.scroll(const Offset(0, 100)));
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pump();
      var v = _held(tester).view;
      expect(v.span, const Duration(hours: 1));
      expect(v.from.isAfter(at(14)), isTrue);

      final before = v;
      // Dragging the timeline left shows later time.
      await tester.drag(find.byType(DayTimeline), const Offset(-200, 0));
      await tester.pump();
      v = _held(tester).view;
      expect(v.span, const Duration(hours: 1));
      expect(v.from.isAfter(before.from), isTrue);
    });

    testWidgets('time to come and time no longer kept are hatched', (
      tester,
    ) async {
      final now = DateTime.now();
      final kept = now.subtract(const Duration(minutes: 30));
      final hatch = buildTheme(Brightness.light).colorScheme.onSurfaceVariant
          .withValues(alpha: 0.45);
      await tester.pumpWidget(
        app(
          _Held(
            view: TimelineView.around(now, const Duration(hours: 2)),
            keptFrom: kept,
          ),
        ),
      );
      expect(timelinePaint(tester), paints..line(color: hatch));
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      await mouse.moveTo(across(tester, 0.9));
      await tester.pump();
      expect(find.text('Not recorded yet'), findsOneWidget);
      await mouse.moveTo(across(tester, 0.1));
      await tester.pump();
      expect(find.text('Before the oldest recording kept'), findsOneWidget);

      // A day in the past, all kept: nothing hatched.
      await tester.pumpWidget(
        app(
          _Held(
            key: const ValueKey('past'),
            view: TimelineView(at(14), at(15)),
          ),
        ),
      );
      expect(timelinePaint(tester), isNot(paints..line(color: hatch)));

      // The key names both.
      final (from, to) = dayBounds(day);
      await tester.pumpWidget(
        app(
          TimelineKey(
            model: TimelineModel.build(
              from: from,
              to: to,
              now: to,
              recordings: recordings,
            ),
            future: true,
            beforeKept: true,
          ),
        ),
      );
      expect(find.text('Not recorded yet'), findsOneWidget);
      expect(find.text('Before the oldest recording kept'), findsOneWidget);
    });

    testWidgets('the timeline tells Page Up and Page Down the step it drew', (
      tester,
    ) async {
      tester.view.physicalSize = const Size(1640, 400);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final semantics = tester.ensureSemantics();
      final view = TimelineView(at(14), at(15));
      final steps = <Duration>[];
      await tester.pumpWidget(
        app(
          Padding(
            padding: const EdgeInsets.all(20),
            child: DayTimeline(
              day: day,
              spans: recordings,
              activity: const CameraActivity(),
              view: view,
              loaded: loadRange(view),
              playhead: at(14, 30),
              onStep: steps.add,
              onPick: (_) {},
            ),
          ),
        ),
      );
      expect(steps, isNotEmpty);
      final step = steps.last;
      // A wide timeline marks an hour more finely than the fallback.
      expect(step, lessThan(pageStep(view)));
      // The same step as the screen reader's slider.
      final node = tester.getSemantics(
        find.bySemanticsLabel('Playback position'),
      );
      final next = at(14, 30).add(step);
      String two(int n) => n.toString().padLeft(2, '0');
      expect(
        node.increasedValue,
        startsWith('${two(next.hour)}:${two(next.minute)}:${two(next.second)}'),
      );
      semantics.dispose();
    });

    testWidgets('screen readers hear the playhead as a slider', (tester) async {
      final semantics = tester.ensureSemantics();
      await tester.pumpWidget(
        app(_Held(view: TimelineView(at(14), at(15)), playhead: at(14, 30, 5))),
      );
      final node = tester.getSemantics(
        find.bySemanticsLabel('Playback position'),
      );
      expect(node.value, '14:30:05, Monday 15 December 2025');
      expect(node.flagsCollection.isSlider, isTrue);
      semantics.dispose();
    });
  });

  group('the clip and bookmarks', () {
    testWidgets('the clip handles drag, and move a second with the arrows', (
      tester,
    ) async {
      final semantics = tester.ensureSemantics();
      await tester.pumpWidget(
        app(
          _Held(
            view: TimelineView(at(14), at(14, 10)),
            selection: (at(14, 2, 31), at(14, 6)),
            onSelection: true,
          ),
        ),
      );
      final start = tester.getSemantics(find.bySemanticsLabel('Clip start'));
      expect(start.value, '14:02:31');
      expect(start.flagsCollection.isSlider, isTrue);
      expect(
        tester.getSemantics(find.bySemanticsLabel('Clip end')).value,
        '14:06:00',
      );

      // The keyboard: Tab to the start's flag, then the arrows.
      await tester.sendKeyEvent(LogicalKeyboardKey.tab);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowRight);
      await tester.pump();
      expect(_held(tester).selection, (at(14, 2, 32), at(14, 6)));
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
      await tester.pump();
      expect(_held(tester).selection, (at(14, 2, 30), at(14, 6)));

      // Dragging the end's flag to the 8th minute.
      final end = tester.getCenter(find.bySemanticsLabel('Clip end'));
      final box = tester.getRect(find.byType(DayTimeline));
      final target = box.left + box.width * 0.8;
      await tester.dragFrom(end, Offset(target - end.dx, 0));
      await tester.pump();
      final (_, b) = _held(tester).selection;
      expect(
        b!.difference(at(14, 8)).abs(),
        lessThan(const Duration(seconds: 2)),
      );
      // The end can't go before the start.
      await tester.dragFrom(
        tester.getCenter(find.bySemanticsLabel('Clip end')),
        Offset(box.left - target, 0),
      );
      await tester.pump();
      final (a2, b2) = _held(tester).selection;
      expect(b2, a2!.add(const Duration(seconds: 1)));
      semantics.dispose();
    });

    testWidgets(
      'Ctrl and Alt arrows on a clip flag step events, not the flag',
      (tester) async {
        final jumped = <DateTime>[];
        await tester.pumpWidget(
          app(
            Column(
              children: [
                _Held(
                  view: TimelineView(at(14), at(14, 10)),
                  selection: (at(14, 2, 31), at(14, 6)),
                  onSelection: true,
                ),
                EventSteps(
                  model: () => TimelineModel.build(
                    from: at(0),
                    to: at(24),
                    now: at(24),
                    recordings: recordings,
                  ),
                  position: () => at(14, 3),
                  onJump: jumped.add,
                ),
              ],
            ),
          ),
        );
        await tester.sendKeyEvent(LogicalKeyboardKey.tab);
        await tester.pump();
        for (final modifier in [
          LogicalKeyboardKey.controlLeft,
          LogicalKeyboardKey.altLeft,
        ]) {
          await tester.sendKeyDownEvent(modifier);
          await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
          await tester.sendKeyUpEvent(modifier);
          await tester.pump();
          expect(_held(tester).selection, (at(14, 2, 31), at(14, 6)));
        }
        // Previous event ran instead: a jump, or the note that there is
        // none.
        expect(
          jumped.isNotEmpty ||
              find.textContaining('earlier').evaluate().isNotEmpty,
          isTrue,
        );
        // The plain arrow still moves the flag.
        await tester.sendKeyEvent(LogicalKeyboardKey.arrowLeft);
        await tester.pump();
        expect(_held(tester).selection, (at(14, 2, 30), at(14, 6)));
      },
    );

    testWidgets('outside the clip, the timeline dims to half', (tester) async {
      final dim = buildTheme(Brightness.light).colorScheme.surface
          .withValues(alpha: 0.5);
      await tester.pumpWidget(
        app(
          _Held(
            view: TimelineView(at(14), at(14, 10)),
            selection: (at(14, 2), at(14, 6)),
            onSelection: true,
          ),
        ),
      );
      bool dims(Symbol method, List<dynamic> args) =>
          method == #drawRect &&
          (args[1] as Paint).color.toARGB32() == dim.toARGB32();
      // Both sides of the clip.
      expect(
        timelinePaint(tester),
        paints
          ..something(dims)
          ..something(dims),
      );
      // Only a start: nothing dims yet.
      await tester.pumpWidget(
        app(
          _Held(
            key: const ValueKey('start only'),
            view: TimelineView(at(14), at(14, 10)),
            selection: (at(14, 2), null),
            onSelection: true,
          ),
        ),
      );
      expect(timelinePaint(tester), isNot(paints..something(dims)));
    });

    testWidgets('a bookmark picked from the list is drawn larger', (
      tester,
    ) async {
      final marks = [
        Bookmark(
          id: 4,
          cameraId: 1,
          start: at(14, 2, 10),
          note: 'Van at the gate',
          by: 'sam',
        ),
      ];
      await tester.pumpWidget(
        app(_Held(view: TimelineView(at(14), at(14, 10)), bookmarks: marks)),
      );
      final ring = paints..circle(radius: 8.5, style: PaintingStyle.stroke);
      expect(timelinePaint(tester), isNot(ring));
      await tester.pumpWidget(
        app(
          _Held(
            view: TimelineView(at(14), at(14, 10)),
            bookmarks: marks,
            highlight: 4,
          ),
        ),
      );
      await tester.pump();
      expect(timelinePaint(tester), ring);
      // Its note shows over it for a few seconds.
      expect(find.text('Bookmark: Van at the gate, 14:02:10'), findsOneWidget);
      await tester.pump(const Duration(seconds: 5));
      expect(find.text('Bookmark: Van at the gate, 14:02:10'), findsNothing);
    });

    testWidgets('lettered pins say what they mark', (tester) async {
      await tester.pumpWidget(
        app(
          Padding(
            padding: const EdgeInsets.all(20),
            child: DayTimeline(
              day: day,
              spans: recordings,
              view: TimelineView(at(14), at(14, 10)),
              onView: (_) {},
              pins: [TimelinePin(at(14, 5), 'A', note: 'Red car')],
              onPick: (_) {},
            ),
          ),
        ),
      );
      final mouse = await tester.createGesture(kind: PointerDeviceKind.mouse);
      await mouse.addPointer(location: Offset.zero);
      addTearDown(mouse.removePointer);
      await mouse.moveTo(across(tester, 0.5, y: 6));
      await tester.pump();
      expect(find.text('A: Red car at 14:05:00'), findsOneWidget);
    });
  });

  group('loading what the timeline shows', () {
    test('whole days around the view, up to today', () {
      // Across midnight: both days.
      final late = TimelineView(
        DateTime(2025, 12, 15, 23, 30),
        DateTime(2025, 12, 16, 0, 30),
      );
      expect(
        loadRange(late, now: DateTime(2026)),
        TimelineView(DateTime(2025, 12, 15), DateTime(2025, 12, 17)),
      );
      expect(dateHeader(late), 'Monday 15 to Tuesday 16 December 2025');
      // Within one day: that day.
      final noon = TimelineView(at(12), at(13));
      expect(
        loadRange(noon, now: DateTime(2026)),
        TimelineView(DateTime(2025, 12, 15), DateTime(2025, 12, 16)),
      );
      // Ending in time to come: up to the end of today.
      final now = DateTime(2025, 12, 15, 12);
      expect(
        loadRange(TimelineView(at(11), DateTime(2025, 12, 17)), now: now),
        TimelineView(DateTime(2025, 12, 15), DateTime(2025, 12, 16)),
      );
    });

    test('panning within the days loaded needs no load', () {
      final loaded = TimelineView(
        DateTime(2025, 12, 15),
        DateTime(2025, 12, 16),
      );
      final now = DateTime(2026);
      expect(
        rangeCovers(loaded, TimelineView(at(9), at(10)), now: now),
        isTrue,
      );
      expect(rangeCovers(null, TimelineView(at(9), at(10)), now: now), isFalse);
      // Past midnight: the next day must load.
      expect(
        rangeCovers(
          loaded,
          TimelineView(at(23, 30), DateTime(2025, 12, 16, 0, 30)),
          now: now,
        ),
        isFalse,
      );
      // Time still to come can't have been recorded: nothing to load.
      expect(
        rangeCovers(
          loaded,
          TimelineView(at(11), DateTime(2025, 12, 16, 11)),
          now: at(12),
        ),
        isTrue,
      );
    });

    test('activity is read a week at a time and joined', () async {
      final asked = <(DateTime, DateTime)>[];
      final from = DateTime(2025, 12, 1);
      final to = DateTime(2025, 12, 11);
      final got = await loadActivityInPieces(
        from,
        to,
        activity: (a, b) async {
          asked.add((a, b));
          return CameraActivity(
            recordMode: 'motion',
            activity: [
              ActivitySpan(
                kind: 'motion',
                start: a.add(const Duration(hours: 1)),
                end: a.add(const Duration(hours: 2)),
              ),
            ],
            alarms: [
              // The same alarm can come in both pieces.
              ActivityAlarm(id: 7, kind: 'tamper', start: a),
            ],
          );
        },
      );
      expect(asked, [
        (from, from.add(const Duration(days: 7))),
        (from.add(const Duration(days: 7)), to),
      ]);
      expect(got.activity, hasLength(2));
      expect(
        got.activity.first.start.isBefore(got.activity.last.start),
        isTrue,
      );
      expect(got.alarms.where((a) => a.id == 7), hasLength(1));
      expect(got.recordMode, 'motion');
    });

    test('the server says its time zone; an older one reads as here', () {
      final info = MediaInfo.fromJson({
        'available': true,
        'time_zone': 'Europe/London',
        'posix_tz': 'GMT0BST,M3.5.0/1,M10.5.0',
      });
      expect(info.timeZone, 'Europe/London');
      final zone = ClockZone.parse(info.posixTz, name: info.timeZone)!;
      // 14:00 UTC on a summer day is 15:00 in London.
      expect(clock(DateTime.utc(2026, 7, 1, 14), zone: zone), '15:00:00');
      final older = MediaInfo.fromJson({'available': true});
      expect(older.timeZone, isEmpty);
      expect(ClockZone.parse(older.posixTz), isNull);
    });

    test('while it loads, the page names the camera and the moment', () {
      expect(
        loadingText('Security Office', DateTime(2026, 12, 10, 2, 51, 56)),
        'Security Office · Loading 02:51:56…',
      );
    });

    test('a search result or Open in tile picks the first view', () {
      final t = at(14, 2);
      // Open in tile: a minute around the moment.
      expect(
        const PlaybackStart(
          span: Duration(minutes: 1),
          child: SizedBox(),
        ).viewFor(t),
        TimelineView(at(14, 1, 30), at(14, 2, 30)),
      );
      // A result's stretch, with a quarter more either side.
      expect(
        PlaybackStart(
          from: at(14),
          to: at(14, 4),
          child: const SizedBox(),
        ).viewFor(at(14)),
        TimelineView(at(13, 59), at(14, 5)),
      );
      // A moment: at least a minute.
      expect(
        PlaybackStart(from: t, to: t, child: const SizedBox()).viewFor(t),
        TimelineView(at(14, 1, 30), at(14, 2, 30)),
      );
      // Nothing asked: the whole day.
      expect(const PlaybackStart(child: SizedBox()).viewFor(t), isNull);
    });
  });
}
