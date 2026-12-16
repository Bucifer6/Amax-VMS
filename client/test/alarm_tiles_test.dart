import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/alarm_tiles.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/alarm_tile.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource, alarmEv;
import 'shell_test.dart' show admin, app, setSize, videoActions, viewer;

/// A 2×2 view with cameras in tiles 0 and 3.
Views twoByTwo() => Views([
  CameraView(name: 'Site', columns: 2, cells: [1, null, null, 2]),
]);

void main() {
  group('routing', () {
    test('an armed tile takes alarms, replacing the one it shows', () {
      final v = twoByTwo()..arm(3, true);
      final first = v.routeAlarm(alarmId: 10, cameraId: 1)!;
      expect((first.cell, first.armed), (3, true));
      v.routeAlarm(alarmId: 11, cameraId: 2);
      expect(v.current.alarms.keys, [3]);
      expect(v.current.alarms[3]!.alarmId, 11);
      // The tile keeps its own camera underneath.
      expect(v.current.cells[3], 2);
    });

    test('with several armed tiles, a free one first, then the oldest', () {
      final v = twoByTwo()
        ..arm(0, true)
        ..arm(3, true);
      final t0 = DateTime(2026, 12, 12, 9);
      v.routeAlarm(alarmId: 1, cameraId: 1, at: t0);
      v.routeAlarm(alarmId: 2, cameraId: 2, at: t0.add(Duration(minutes: 1)));
      expect(v.current.alarms[0]!.alarmId, 1);
      expect(v.current.alarms[3]!.alarmId, 2);
      v.routeAlarm(alarmId: 3, cameraId: 5, at: t0.add(Duration(minutes: 2)));
      expect(v.current.alarms[0]!.alarmId, 3);
    });

    test('the same alarm comes up once; the same camera reuses its tile', () {
      final v = twoByTwo();
      expect(v.routeAlarm(alarmId: 1, cameraId: 1), isNotNull);
      expect(v.routeAlarm(alarmId: 1, cameraId: 1), isNull);
      final again = v.routeAlarm(alarmId: 2, cameraId: 1)!;
      expect(v.current.alarms.length, 1);
      expect(v.current.alarms[again.cell]!.alarmId, 2);
    });

    test('unarmed, it goes to the free tile nearest the selected one', () {
      final v = twoByTwo()..selectCell(3);
      // Tiles 1 and 2 are free; both touch tile 3, so the first wins.
      expect(v.routeAlarm(alarmId: 1, cameraId: 1)!.cell, 1);
      v.selectCell(0);
      expect(v.routeAlarm(alarmId: 2, cameraId: 2)!.cell, 2);
    });

    test('with no free tile, a new alarm view opens; acks close it', () {
      final v = Views([
        CameraView(name: 'Site', columns: 1, cells: [1]),
      ]);
      final p = v.routeAlarm(alarmId: 1, cameraId: 1)!;
      expect(v.views.length, 2);
      expect(v.current.name, alarmViewName);
      expect(v.current.forAlarms, isTrue);
      expect((p.view, p.cell), (1, 0));
      // More alarms fill the alarm view, then a second one.
      for (var id = 2; id <= 5; id++) {
        v.routeAlarm(alarmId: id, cameraId: id);
      }
      expect(v.views.map((x) => x.name), [
        'Site',
        alarmViewName,
        '$alarmViewName 2',
      ]);
      expect(v.current.name, '$alarmViewName 2');
      // Acknowledging everything closes them and returns to Site.
      v.keepAlarms((a) => a.alarmId <= 4);
      expect(v.views.length, 2);
      v.keepAlarms((_) => false);
      expect(v.views.map((x) => x.name), ['Site']);
      expect(v.current.name, 'Site');
    });

    test('no more than the maximum alarm views are made', () {
      final v = Views([
        CameraView(name: 'Site', columns: 1, cells: [1]),
      ]);
      for (var id = 1; id <= maxAlarmViews * 4 + 3; id++) {
        v.routeAlarm(alarmId: id, cameraId: id);
      }
      expect(v.views.where((x) => x.forAlarms).length, maxAlarmViews);
    });

    test('armed tiles and alarms are saved and survive a relayout', () {
      final v = twoByTwo()..arm(1, true);
      v.routeAlarm(alarmId: 7, cameraId: 2);
      final back = Views.decode(v.encode())!;
      expect(back.current.armed, {1});
      expect(back.current.alarms[1]!.alarmId, 7);
      back.setLayout(TileLayout.grid(3));
      expect(back.current.armed, {1});
      expect(back.current.alarms[1]!.cameraId, 2);
      back.setLayout(TileLayout.grid(1));
      expect(back.current.armed, isEmpty);
      expect(back.current.alarms, isEmpty);
    });
  });

  group('board', () {
    test(
      'only waiting alarms the user sees come up; acks take them off',
      () async {
        final src = FakeSource();
        final board = Board(src);
        await board.start();
        final views = twoByTwo()..arm(1, true);
        final tiles = AlarmTiles(board, views);

        // Motion needs no acknowledgement and is only logged by default.
        src.feed.add(alarmEv('alarm.started', 1, 1, 'motion'));
        await pumpEventQueue();
        expect(views.current.alarms, isEmpty);

        src.alarmList = [
          Alarm(id: 2, cameraId: 2, kind: 'rule', started: DateTime.now()),
        ];
        src.feed.add(alarmEv('alarm.started', 2, 2, 'rule'));
        await pumpEventQueue();
        expect(views.current.alarms[1]!.alarmId, 2);

        // Someone else acknowledges it.
        src.feed.add(alarmEv('alarm.acknowledged', 2, 2, 'rule'));
        await pumpEventQueue();
        expect(views.current.alarms, isEmpty);
        tiles.dispose();
        board.dispose();
      },
    );

    test('a snoozed alarm leaves its tile and comes back when it waits '
        'again', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      final views = twoByTwo()..arm(1, true);
      final tiles = AlarmTiles(board, views);
      src.alarmList = [
        Alarm(id: 5, cameraId: 2, kind: 'input', started: DateTime.now()),
      ];
      src.feed.add(alarmEv('alarm.started', 2, 5, 'input'));
      await pumpEventQueue();
      expect(views.current.alarms[1]!.alarmId, 5);

      // Snoozed: it no longer waits, so the armed tile is free again.
      final until = DateTime.now().add(const Duration(minutes: 15));
      src.feed.add(
        alarmEv(
          'alarm.snoozed',
          2,
          5,
          'input',
          extra: {
            'minutes': 15,
            'until': until.toUtc().toIso8601String(),
            'by': 'sam',
          },
        ),
      );
      await pumpEventQueue();
      expect(board.alarmById(5)!.snoozed, isTrue);
      expect(views.current.alarms, isEmpty);

      // Brought back early: it waits, and comes up again.
      src.feed.add(
        alarmEv('alarm.snoozed', 2, 5, 'input', extra: {'minutes': 0}),
      );
      await pumpEventQueue();
      expect(views.current.alarms[1]!.alarmId, 5);

      // Snoozed again, then acknowledged while snoozed: it stays off.
      src.feed.add(
        alarmEv(
          'alarm.snoozed',
          2,
          5,
          'input',
          extra: {'minutes': 15, 'until': until.toUtc().toIso8601String()},
        ),
      );
      await pumpEventQueue();
      expect(views.current.alarms, isEmpty);
      src.feed.add(alarmEv('alarm.acknowledged', 2, 5, 'input'));
      await pumpEventQueue();
      src.feed.add(
        alarmEv('alarm.snoozed', 2, 5, 'input', extra: {'minutes': 0}),
      );
      await pumpEventQueue();
      expect(views.current.alarms, isEmpty);
      tiles.dispose();
      board.dispose();
    });

    test('a snoozed alarm comes back on its own when the time is up', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      final views = twoByTwo()..arm(1, true);
      final tiles = AlarmTiles(board, views);
      src.feed.add(alarmEv('alarm.started', 2, 5, 'input'));
      await pumpEventQueue();
      expect(views.current.alarms[1]!.alarmId, 5);
      final until = DateTime.now().add(const Duration(milliseconds: 60));
      src.feed.add(
        alarmEv(
          'alarm.snoozed',
          2,
          5,
          'input',
          extra: {'minutes': 1, 'until': until.toUtc().toIso8601String()},
        ),
      );
      await pumpEventQueue();
      expect(views.current.alarms, isEmpty);
      await Future<void>.delayed(const Duration(milliseconds: 100));
      expect(views.current.alarms[1]!.alarmId, 5);
      tiles.dispose();
      board.dispose();
    });

    test('a rule alarm with a pop-up carries its message', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(
        alarmEv(
          'alarm.started',
          1,
          3,
          'rule',
          extra: {'popup': true, 'message': 'Call 999', 'rule': 'Smoke'},
        ),
      );
      await pumpEventQueue();
      expect(board.alarmPopupVersion, 1);
      expect(board.alarmPopup!.message, 'Call 999');
      expect(board.alarmPopup!.rule, 'Smoke');
      board.dispose();
    });
  });

  group('screen', () {
    testWidgets('arm an empty tile; an alarm shows with Acknowledge', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final src = FakeSource();
      final board = Board(src);
      await board.refresh();
      final views = Views([
        CameraView(name: 'Site', columns: 2, cells: [2, null, null, null]),
      ]);
      final tiles = AlarmTiles(board, views);
      await tester.pumpWidget(
        app(board, views, admin, actions: videoActions()),
      );
      await tester.tap(find.byTooltip('Arm for alarms').first);
      await tester.pumpAndSettle();
      expect(views.current.armed, {1});
      expect(find.text('Alarms come up here'), findsOneWidget);

      final a = Alarm(
        id: 4,
        cameraId: 1,
        kind: 'input',
        source: 'Gate',
        started: DateTime.now(),
      );
      src.alarmList = [a];
      board.apply(alarmEv('alarm.started', 1, 4, 'input'));
      await tester.pumpAndSettle();
      expect(views.current.alarms[1]!.alarmId, 4);
      expect(find.textContaining('full:cam1_'), findsOneWidget);
      await tester.pump(kDoubleTapTimeout);
      final overlay = find.byType(TileAlarmOverlay);
      expect(overlay, findsOneWidget);
      await tester.tap(
        find.descendant(
          of: overlay,
          matching: find.byWidgetPredicate(
            (w) => w is ButtonStyleButton || w is IconButton,
          ),
        ),
      );
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      expect(src.acked, [4]);
      expect(views.current.alarms, isEmpty);
      expect(find.text('Alarms come up here'), findsOneWidget);
      tiles.dispose();
      board.dispose();
    });

    testWidgets('a viewer sees the alarm but cannot acknowledge it', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final src = FakeSource();
      final board = Board(src);
      await board.refresh();
      final views = twoByTwo()..arm(1, true);
      views.routeAlarm(alarmId: 9, cameraId: 1);
      await tester.pumpWidget(app(board, views, viewer));
      await tester.pumpAndSettle();
      final overlay = find.byType(TileAlarmOverlay);
      expect(overlay, findsOneWidget);
      expect(
        find.descendant(
          of: overlay,
          matching: find.byWidgetPredicate(
            (w) => w is ButtonStyleButton || w is IconButton,
          ),
        ),
        findsNothing,
      );
      board.dispose();
    });

    testWidgets('a rule alarm pops up its message until acknowledged', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final src = FakeSource();
      final board = Board(src);
      await board.refresh();
      final views = twoByTwo();
      src.alarmList = [
        Alarm(id: 6, cameraId: 1, kind: 'rule', started: DateTime.now()),
      ];
      await tester.pumpWidget(
        app(board, views, admin, actions: videoActions()),
      );
      board.apply(
        alarmEv(
          'alarm.started',
          1,
          6,
          'rule',
          extra: {
            'popup': true,
            'message': 'Smoke in the kitchen: call 999',
            'rule': 'Kitchen smoke',
          },
        ),
      );
      await tester.pumpAndSettle();
      expect(find.text('Smoke in the kitchen: call 999'), findsOneWidget);
      expect(find.textContaining('Rule: Kitchen smoke'), findsOneWidget);
      // Open, so its escalations don't bring it up again.
      expect(board.isOpen(6), isTrue);
      final dialog = find.byType(AlertDialog);
      await tester.tap(
        find.descendant(of: dialog, matching: find.text('Acknowledge')),
      );
      await tester.pumpAndSettle();
      expect(src.acked, [6]);
      expect(find.text('Smoke in the kitchen: call 999'), findsNothing);
      expect(board.isOpen(6), isFalse);
      board.dispose();
    });
  });
}
