import 'dart:async';
import 'dart:convert';
import 'dart:typed_data';

import 'package:amax_vms/api/alarm_pictures.dart';
import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/event_dock.dart';
import 'package:amax_vms/screens/event_replay.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/data_saver.dart';
import 'package:amax_vms/ui/event_picture.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/turned_picture.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/services.dart' show LogicalKeyboardKey;
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart';

/// A 1 by 1 pixel PNG, standing in for a server's JPEG.
final png = base64Decode(
  'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAACklEQVR4nGMAAQAABQABDQot'
  'tAAAAABJRU5ErkJggg==',
);

/// A server that keeps event pictures, noting which it was asked for.
class PictureSource extends FakeSource implements AlarmPictureSource {
  final asked = <int>[];
  final pictures = <int, Uint8List>{};

  /// Holds every answer until completed.
  Completer<void>? hold;

  /// Thrown instead of answering, while set.
  Object? error;

  @override
  Future<Uint8List> alarmPicture(int id) async {
    asked.add(id);
    await hold?.future;
    final e = error;
    if (e != null) throw e;
    final p = pictures[id];
    if (p == null) {
      throw const ApiException(404, 'this alarm has no picture');
    }
    return p;
  }
}

Alarm cameraAlarm(int id, {bool picture = true, String kind = 'person'}) =>
    Alarm(
      id: id,
      cameraId: 1,
      kind: kind,
      started: DateTime.now(),
      hasPicture: picture,
    );

Future<void> pumpPicture(WidgetTester tester, Widget picture) async {
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.light),
      home: Scaffold(
        body: Center(child: SizedBox(width: 320, child: picture)),
      ),
    ),
  );
}

Finder get kindIcon => find.byIcon(alarmKindIcon('person'));

void main() {
  group('event pictures', () {
    testWidgets('load with a spinner, then show whole and turned', (
      tester,
    ) async {
      final src = PictureSource()
        ..pictures[5] = png
        ..hold = Completer<void>();
      await pumpPicture(
        tester,
        EventPicture(
          alarm: cameraAlarm(5),
          source: src,
          turn: 90,
          label: 'Person, Front, 14:02:10',
        ),
      );
      expect(find.byType(CircularProgressIndicator), findsOneWidget);
      expect(find.byType(Image), findsNothing);
      src.hold!.complete();
      await tester.pump();
      await tester.pump();
      expect(find.byType(CircularProgressIndicator), findsNothing);
      final image = tester.widget<Image>(find.byType(Image));
      expect(image.fit, BoxFit.contain);
      expect(tester.widget<TurnedPicture>(find.byType(TurnedPicture)).turn, 90);
      // A 16:9 box, on black.
      final size = tester.getSize(find.byType(EventPicture));
      expect(size.width / size.height, closeTo(16 / 9, 0.01));
      expect(
        find.descendant(
          of: find.byType(EventPicture),
          matching: find.byWidgetPredicate(
            (w) => w is ColoredBox && w.color == Colors.black,
          ),
        ),
        findsOneWidget,
      );
      expect(
        find.bySemanticsLabel(
          'Person, Front, 14:02:10. Picture from when it started',
        ),
        findsOneWidget,
      );
      expect(src.asked, [5]);
    });

    testWidgets('show the kind icon when there is none, without asking', (
      tester,
    ) async {
      final src = PictureSource();
      await pumpPicture(
        tester,
        EventPicture(
          alarm: cameraAlarm(5, picture: false),
          source: src,
          label: 'Person, Front, 14:02:10',
        ),
      );
      expect(kindIcon, findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsNothing);
      expect(
        find.bySemanticsLabel('Person, Front, 14:02:10. No picture'),
        findsOneWidget,
      );
      expect(src.asked, isEmpty);
    });

    testWidgets('one the server hasn\'t got shows the icon, asked for once', (
      tester,
    ) async {
      final src = PictureSource();
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(7), source: src),
      );
      await tester.pump();
      expect(kindIcon, findsOneWidget);
      expect(AlarmPictureCache.of(src)!.missing(7), isTrue);
      // Shown again, as when a list builds again: not asked again.
      await pumpPicture(tester, const SizedBox());
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(7), source: src),
      );
      await tester.pump();
      expect(kindIcon, findsOneWidget);
      expect(src.asked, [7]);
    });

    testWidgets('older servers keep none: the icon shows', (tester) async {
      // A server the app can't ask for pictures at all.
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(1), source: FakeSource()),
      );
      expect(kindIcon, findsOneWidget);
      expect(find.byType(CircularProgressIndicator), findsNothing);
      expect(AlarmPictureCache.of(FakeSource()), isNull);

      // A server without the route.
      final src = PictureSource()
        ..error = const NotOnServer(404, 'The server answered 404.');
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(2), source: src),
      );
      await tester.pump();
      expect(kindIcon, findsOneWidget);
      expect(AlarmPictureCache.of(src)!.missing(2), isTrue);
    });

    testWidgets('one that can\'t be read now is asked for again later', (
      tester,
    ) async {
      final src = PictureSource()
        ..error = const ApiException(0, 'Cannot reach the server.');
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(8), source: src),
      );
      await tester.pump();
      expect(kindIcon, findsOneWidget);
      expect(AlarmPictureCache.of(src)!.missing(8), isFalse);
      src
        ..error = null
        ..pictures[8] = png;
      await pumpPicture(tester, const SizedBox());
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(8), source: src),
      );
      await tester.pump();
      expect(find.byType(Image), findsOneWidget);
      expect(src.asked, [8, 8]);
    });

    testWidgets('switched off, only the icon shows', (tester) async {
      final src = PictureSource()..pictures[3] = png;
      await pumpPicture(
        tester,
        EventPicture(alarm: cameraAlarm(3), source: src, show: false),
      );
      expect(kindIcon, findsOneWidget);
      expect(src.asked, isEmpty);
    });

    testWidgets('with a replay, selecting it or pressing Enter plays it', (
      tester,
    ) async {
      var plays = 0;
      await pumpPicture(
        tester,
        EventPicture(
          alarm: cameraAlarm(3, picture: false),
          source: PictureSource(),
          onPlay: () => plays++,
          label: 'Person, Front, 14:02:10',
        ),
      );
      expect(
        find.bySemanticsLabel('Person, Front, 14:02:10. Replay 30 seconds'),
        findsOneWidget,
      );
      expect(find.byTooltip('Replay 30 seconds'), findsOneWidget);
      expect(find.byIcon(Icons.replay_30), findsOneWidget);
      await tester.tap(find.byType(EventPicture));
      expect(plays, 1);
      Focus.of(
        tester.element(
          find.descendant(
            of: find.byType(EventPicture),
            matching: find.byType(AspectRatio),
          ),
        ),
      ).requestFocus();
      await tester.pump();
      await tester.sendKeyEvent(LogicalKeyboardKey.enter);
      await tester.pump();
      expect(plays, 2);
    });

    test('the newest pictures are kept in memory, the oldest let go', () async {
      final src = PictureSource();
      for (var id = 1; id <= AlarmPictureCache.maxPictures + 1; id++) {
        src.pictures[id] = png;
      }
      final cache = AlarmPictureCache.of(src)!;
      expect(identical(AlarmPictureCache.of(src), cache), isTrue);
      for (var id = 1; id <= AlarmPictureCache.maxPictures + 1; id++) {
        expect(await cache.load(id), isNotNull);
      }
      expect(cache.peek(1), isNull);
      expect(cache.peek(2), isNotNull);
      // Read once, however often it is asked for.
      await cache.load(2);
      expect(src.asked.where((id) => id == 2), hasLength(1));
    });

    testWidgets('a picture taken after the alarm started shows once it comes', (
      tester,
    ) async {
      final src = PictureSource()
        ..alarmList = [cameraAlarm(3, picture: false, kind: 'tamper')]
        ..pictures[3] = png;
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await tester.pumpWidget(
        MaterialApp(
          home: ListenableBuilder(
            listenable: board,
            builder: (_, _) => Center(
              child: SizedBox(
                width: 320,
                child: EventPicture(
                  alarm: board.alarms.single,
                  source: board.source,
                ),
              ),
            ),
          ),
        ),
      );
      expect(find.byIcon(alarmKindIcon('tamper')), findsOneWidget);
      expect(src.asked, isEmpty);
      board.apply(alarmEv('alarm.picture', 1, 3, 'tamper'));
      await tester.pump();
      await tester.pump();
      expect(board.alarms.single.hasPicture, isTrue);
      expect(find.byType(Image), findsOneWidget);
      expect(src.asked, [3]);
    });
  });

  group('the event monitor', () {
    setUp(() {
      SharedPreferences.setMockInitialValues({});
      eventPictures.value = true;
      dataSaver.value = false;
    });
    tearDown(() {
      eventPictures.value = true;
      dataSaver.value = false;
    });

    Future<(Board, PictureSource)> pumpDock(
      WidgetTester tester, {
      double textScale = 1,
      double width = 340,
      VmsActions actions = const VmsActions(),
    }) async {
      tester.view.physicalSize = Size(width, 900);
      tester.view.devicePixelRatio = 1;
      addTearDown(tester.view.reset);
      final src = PictureSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 1,
            kind: 'tamper',
            started: DateTime.now(),
            hasPicture: true,
          ),
          Alarm(
            id: 2,
            cameraId: 0,
            kind: 'door_forced',
            source: 'access',
            started: DateTime.now().subtract(const Duration(minutes: 1)),
          ),
        ]
        ..pictures[1] = png;
      final board = Board(src);
      addTearDown(board.dispose);
      await board.refresh();
      await tester.pumpWidget(
        MaterialApp(
          theme: buildTheme(Brightness.light),
          builder: (context, child) => MediaQuery(
            data: MediaQuery.of(context)
                .copyWith(textScaler: TextScaler.linear(textScale)),
            child: child!,
          ),
          home: Scaffold(
            body: EventDock(
              board: board,
              actions: actions,
              openAlarms: () {},
              close: () {},
            ),
          ),
        ),
      );
      await tester.pump();
      return (board, src);
    }

    Finder pictures() => find.byType(EventPicture);
    SwitchListTile pictureSwitch(WidgetTester tester) =>
        tester.widget<SwitchListTile>(find.byType(SwitchListTile));

    testWidgets('camera events show a small picture; Pictures turns them off', (
      tester,
    ) async {
      await pumpDock(tester);
      // The door has no camera, so no picture.
      expect(pictures(), findsOneWidget);
      expect(find.text('Pictures'), findsOneWidget);
      expect(pictureSwitch(tester).value, isTrue);
      await tester.tap(find.text('Pictures'));
      await tester.pump();
      expect(pictures(), findsNothing);
      expect(eventPictures.value, isFalse);
      // Kept on this device.
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool('events.pictures'), isFalse);
      await tester.tap(find.text('Pictures'));
      await tester.pump();
      expect(pictures(), findsOneWidget);
    });

    testWidgets('Save data turns pictures off', (tester) async {
      await pumpDock(tester);
      dataSaver.value = true;
      await tester.pump();
      expect(pictures(), findsNothing);
      expect(find.text('Off while Save data is on'), findsOneWidget);
      expect(pictureSwitch(tester).value, isFalse);
      expect(pictureSwitch(tester).onChanged, isNull);
      dataSaver.value = false;
      await tester.pump();
      expect(pictures(), findsOneWidget);
    });

    testWidgets('selecting a picture plays its replay', (tester) async {
      await pumpDock(tester);
      await tester.tap(pictures());
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsOneWidget);
      await tester.tap(find.text('Close'));
      await tester.pumpAndSettle();
      expect(find.byType(EventReplayDialog), findsNothing);
    });

    for (final scale in [1.0, 2.0]) {
      testWidgets('fits ${(scale * 100).toInt()}% text with pictures', (
        tester,
      ) async {
        await pumpDock(tester, textScale: scale, width: 300);
        await tester.pump();
        expect(tester.takeException(), isNull);
        expect(pictures(), findsOneWidget);
        final box = tester.getSize(pictures());
        expect(box.width, scale > 1 ? 128 : 64);
      });
    }
  });
}
