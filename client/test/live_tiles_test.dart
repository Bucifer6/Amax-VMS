import 'dart:ui' as ui;

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/live.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/tile_fit.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/live_controls.dart' show LiveCameraVideo, SoundMark;
import 'package:amax_vms/ui/privacy.dart';
import 'package:amax_vms/ui/save_picture.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/workspace.dart' show turnedLiveVideo;
import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'save_file_test.dart' show answerSaves;
import 'shell_test.dart'
    show app, setSize, admin, hoverOver, videoActions, pickLayout;

/// Front and Yard, then two empty tiles, on a 2x2 view.
CameraView fourTiles() => CameraView(name: 'View 1', cells: [1, 2, null, null]);

/// The Live page in a wide window showing [view], with [actions] made for
/// the board (the test videos by default).
Future<(Board, Views)> pumpLive(
  WidgetTester tester, {
  CameraView? view,
  FakeSource? source,
  VmsActions Function(Board board)? actions,
  Size size = const Size(1400, 900),
}) async {
  setSize(tester, size);
  final board = Board(source ?? FakeSource());
  addTearDown(board.dispose);
  await board.refresh();
  final views = Views([view ?? fourTiles()]);
  await tester.pumpWidget(
    app(board, views, admin, actions: actions?.call(board) ?? videoActions()),
  );
  await tester.pumpAndSettle();
  return (board, views);
}

/// The live tiles of camera [id], in tile order.
Finder tilesOf(int id) =>
    find.byWidgetPredicate((w) => w is VideoTile && w.tile.camera.id == id);

/// Whether the [n]th tile of camera [id] fills its place, cutting off the
/// picture's edges, rather than show the whole picture.
bool fills(WidgetTester tester, int id, [int n = 0]) => tester
    .widget<LiveCameraVideo>(
      find
          .descendant(
            of: tilesOf(id).at(n),
            matching: find.byType(LiveCameraVideo),
          )
          .first,
    )
    .cover;

/// A button with [tip] on the [n]th tile of camera [id].
Finder buttonOn(int id, String tip, [int n = 0]) =>
    find.descendant(of: tilesOf(id).at(n), matching: find.byTooltip(tip));

/// Taps [target] on a tile, which waits to see it isn't a double-click.
Future<void> tapOnTile(WidgetTester tester, Finder target) async {
  await tester.tap(target);
  await tester.pump(kDoubleTapTimeout);
  await tester.pumpAndSettle();
}

/// A plain PNG of [w] by [h], white.
Future<Uint8List> whitePng(int w, int h) async {
  final rec = ui.PictureRecorder();
  Canvas(rec).drawRect(
    Rect.fromLTWH(0, 0, w.toDouble(), h.toDouble()),
    Paint()..color = const Color(0xFFFFFFFF),
  );
  final image = await rec.endRecording().toImage(w, h);
  final data = await image.toByteData(format: ui.ImageByteFormat.png);
  return data!.buffer.asUint8List();
}

/// Reads [png]: its size and a pixel getter giving 0xRRGGBBAA.
Future<(int, int, int Function(int x, int y))> readPng(Uint8List png) async {
  final codec = await ui.instantiateImageCodec(png);
  final image = (await codec.getNextFrame()).image;
  final data = (await image.toByteData(format: ui.ImageByteFormat.rawRgba))!;
  final w = image.width;
  return (w, image.height, (int x, int y) => data.getUint32((y * w + x) * 4));
}

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));
  tearDown(() => tileFit.value = false);

  group('layout changes', () {
    testWidgets('a camera glides to its new tile, its video playing on', (
      tester,
    ) async {
      // Wide enough that the big tile plays the best stream.
      final (_, views) = await pumpLive(
        tester,
        view: CameraView(name: 'View 1', cells: [null, 1, null, null]),
        size: const Size(2800, 1500),
      );
      final video = tester.element(find.text('full:cam1_lo'));
      final from = tester.getRect(tilesOf(1));

      // 1 + 3: the camera takes the big tile, the first that is free.
      views.setLayout(TileLayout.spotlight);
      await tester.pump();
      await tester.pump(glideDuration ~/ 2);
      final halfway = tester.getRect(tilesOf(1));
      // It keeps the small stream until it is in place.
      expect(find.text('full:cam1_lo'), findsOneWidget);
      expect(find.text('full:cam1_hi'), findsNothing);

      await tester.pumpAndSettle();
      final to = tester.getRect(tilesOf(1));
      expect(views.current.cells.first, 1);
      expect(halfway.left, lessThan(from.left));
      expect(halfway.left, greaterThan(to.left));
      expect(halfway.width, greaterThan(from.width));
      expect(halfway.width, lessThan(to.width));
      // In place, the big tile plays the best stream; the small one plays
      // on over it a moment, the same video all along.
      expect(find.text('full:cam1_hi'), findsOneWidget);
      expect(tester.element(find.text('full:cam1_lo')), same(video));
      await tester.pump(streamHandOver);
      expect(find.text('full:cam1_lo'), findsNothing);
    });

    testWidgets('with reduced motion tiles go straight to their places', (
      tester,
    ) async {
      tester.platformDispatcher.accessibilityFeaturesTestValue =
          const FakeAccessibilityFeatures(disableAnimations: true);
      addTearDown(
        tester.platformDispatcher.clearAccessibilityFeaturesTestValue,
      );
      // Wide enough that the big tile plays the best stream.
      final (_, views) = await pumpLive(
        tester,
        view: CameraView(name: 'View 1', cells: [null, 1, null, null]),
        size: const Size(2800, 1500),
      );
      final video = tester.element(find.text('full:cam1_lo'));
      views.setLayout(TileLayout.spotlight);
      await tester.pump();
      final at = tester.getRect(tilesOf(1));
      expect(find.text('full:cam1_hi'), findsOneWidget);
      await tester.pumpAndSettle();
      expect(tester.getRect(tilesOf(1)), at);
      expect(tester.element(find.text('full:cam1_lo')), same(video));
      await tester.pump(streamHandOver);
    });

    testWidgets('an alarm for a camera already on screen leaves its video '
        'where it is', (tester) async {
      final (_, views) = await pumpLive(
        tester,
        view: CameraView(name: 'View 1', cells: [null, 2, null, 1], armed: {0}),
      );
      Finder videoOn(int n) => find.descendant(
        of: tilesOf(1).at(n),
        matching: find.text('full:cam1_lo'),
      );
      final video = tester.element(videoOn(0));
      final at = tester.getRect(tilesOf(1));

      // It comes up on the armed tile, before the one showing Front.
      views.routeAlarm(alarmId: 9, cameraId: 1);
      await tester.pump();
      await tester.pump(glideDuration ~/ 2);
      expect(tilesOf(1), findsNWidgets(2));
      expect(tester.getRect(tilesOf(1).at(1)), at, reason: 'no glide');
      expect(tester.element(videoOn(1)), same(video));
      await tester.pumpAndSettle();
      expect(views.current.alarms.keys, [0]);
      expect(tester.getRect(tilesOf(1).at(1)), at);
      expect(tester.element(videoOn(1)), same(video));
      expect(tester.element(videoOn(0)), isNot(same(video)));

      // Acknowledged, it goes, and Front's tile plays on as it was.
      views.keepAlarms((_) => false);
      await tester.pump();
      await tester.pump(glideDuration ~/ 2);
      expect(tester.getRect(tilesOf(1)), at);
      await tester.pumpAndSettle();
      expect(tilesOf(1), findsOneWidget);
      expect(tester.getRect(tilesOf(1)), at);
      expect(tester.element(videoOn(0)), same(video));
    });

    testWidgets('a camera put on a second tile leaves the first in place', (
      tester,
    ) async {
      final (_, views) = await pumpLive(
        tester,
        view: CameraView(name: 'View 1', cells: [null, 2, null, 1]),
      );
      Finder videoOn(int n) => find.descendant(
        of: tilesOf(1).at(n),
        matching: find.text('full:cam1_lo'),
      );
      final video = tester.element(videoOn(0));
      final at = tester.getRect(tilesOf(1));

      views.place(0, 1);
      await tester.pump();
      await tester.pump(glideDuration ~/ 2);
      expect(tester.getRect(tilesOf(1).at(1)), at, reason: 'no glide');
      await tester.pumpAndSettle();
      expect(tester.getRect(tilesOf(1).at(1)), at);
      expect(tester.element(videoOn(1)), same(video));

      // Taking the new copy off leaves the first playing too.
      views.clear(0);
      await tester.pumpAndSettle();
      expect(tester.getRect(tilesOf(1)), at);
      expect(tester.element(videoOn(0)), same(video));

      // Swapping still carries each copy's video along.
      views.place(0, 1);
      await tester.pumpAndSettle();
      final first = tester.element(videoOn(0));
      final firstAt = tester.getRect(tilesOf(1).at(0));
      views.swap(0, 1);
      await tester.pumpAndSettle();
      expect(views.current.cells, [2, 1, null, 1]);
      expect(tester.element(videoOn(0)), same(first));
      expect(tester.getRect(tilesOf(1).at(0)), isNot(firstAt));
      expect(tester.element(videoOn(1)), same(video));
      expect(tester.getRect(tilesOf(1).at(1)), at);
    });

    testWidgets('cameras that did not fit are said, with Undo', (tester) async {
      final (_, views) = await pumpLive(tester);
      await pickLayout(tester, '1×1');
      expect(views.current.cells, [1]);
      expect(
        find.text("1 camera didn't fit and was taken off the view."),
        findsOneWidget,
      );
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);
      expect(views.current.layout, TileLayout.grid(2));

      // Ctrl+1 does the same.
      await tester.sendKeyDownEvent(LogicalKeyboardKey.controlLeft);
      await tester.sendKeyEvent(LogicalKeyboardKey.digit1);
      await tester.sendKeyUpEvent(LogicalKeyboardKey.controlLeft);
      await tester.pumpAndSettle();
      expect(views.current.cells, [1]);
      expect(
        find.text("1 camera didn't fit and was taken off the view."),
        findsOneWidget,
      );
      // A layout with room for them all says nothing.
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      await pickLayout(tester, '3×3');
      expect(views.current.cells.take(3), [1, 2, null]);
      expect(find.textContaining("didn't fit"), findsNothing);
    });
  });

  group('tile buttons', () {
    testWidgets('Save picture, Enlarge and Take off this view, in order', (
      tester,
    ) async {
      final pictures = <int>[];
      final (_, views) = await pumpLive(
        tester,
        actions: (_) => VmsActions(
          video: videoActions().video,
          savePicture: (context, camera, frame) async {
            expect(await frame(), isNull, reason: 'no player in tests');
            pictures.add(camera.id);
          },
        ),
      );
      await hoverOver(tester, tilesOf(1));
      final tips = [
        'Save picture',
        'Enlarge (Z)',
        'Take off this view (Delete)',
        'Tile options for Front',
      ];
      final xs = [for (final t in tips) tester.getCenter(buttonOn(1, t)).dx];
      for (var i = 1; i < xs.length; i++) {
        expect(xs[i], greaterThan(xs[i - 1]), reason: tips[i]);
      }

      await tapOnTile(tester, buttonOn(1, 'Save picture'));
      expect(pictures, [1]);

      await tapOnTile(tester, buttonOn(1, 'Take off this view (Delete)'));
      expect(views.current.cells, [null, 2, null, null]);
      expect(find.text('Took Front off the view.'), findsOneWidget);
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);
    });

    testWidgets('the tile menu saves a picture too; none without the action', (
      tester,
    ) async {
      final pictures = <int>[];
      await pumpLive(
        tester,
        actions: (_) => VmsActions(
          video: videoActions().video,
          savePicture: (context, camera, frame) async =>
              pictures.add(camera.id),
        ),
      );
      await hoverOver(tester, tilesOf(1));
      await tapOnTile(tester, buttonOn(1, 'Tile options for Front'));
      await tester.tap(find.text('Save picture'));
      await tester.pumpAndSettle();
      expect(pictures, [1]);
    });

    testWidgets('no Save picture where the app cannot save one', (
      tester,
    ) async {
      await pumpLive(tester);
      await hoverOver(tester, tilesOf(1));
      expect(buttonOn(1, 'Save picture'), findsNothing);
      expect(buttonOn(1, 'Take off this view (Delete)'), findsOneWidget);
    });

    testWidgets('Delete takes the selected tile off the view', (tester) async {
      final (_, views) = await pumpLive(tester);
      views.selectCell(1);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.delete);
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, null, null, null]);
      expect(find.text('Took Yard off the view.'), findsOneWidget);
      await tester.tap(find.text('Undo'));
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);
      // On an empty tile it does nothing, and says nothing.
      views.selectCell(2);
      await tester.sendKeyEvent(LogicalKeyboardKey.delete);
      await tester.pumpAndSettle();
      expect(views.current.cells, [1, 2, null, null]);
      expect(find.textContaining('off the view'), findsNothing);
    });

    testWidgets('an alarm tile is not taken off: Acknowledge clears it', (
      tester,
    ) async {
      // Yard's alarm covers the tile that shows Front.
      final (_, views) = await pumpLive(
        tester,
        view: CameraView(
          name: 'View 1',
          cells: [1, null, null, null],
          alarms: {
            0: TileAlarm(alarmId: 9, cameraId: 2, at: DateTime(2026, 12, 16)),
          },
        ),
      );
      expect(tilesOf(1), findsNothing);
      await hoverOver(tester, tilesOf(2));
      expect(buttonOn(2, 'Take off this view (Delete)'), findsNothing);
      expect(buttonOn(2, 'Enlarge (Z)'), findsOneWidget);
      await tapOnTile(tester, buttonOn(2, 'Tile options for Yard'));
      expect(find.text('Open camera page'), findsOneWidget);
      expect(find.text('Take off this view'), findsNothing);
      await tester.sendKeyEvent(LogicalKeyboardKey.escape);
      await tester.pumpAndSettle();

      // Delete says why it does nothing, and Front stays under the alarm.
      views.selectCell(0);
      await tester.pumpAndSettle();
      await tester.sendKeyEvent(LogicalKeyboardKey.delete);
      await tester.pumpAndSettle();
      expect(
        find.text('Tile 1 shows an alarm. Acknowledge it to clear the tile.'),
        findsOneWidget,
      );
      expect(find.text('Undo'), findsNothing);
      expect(views.current.cells, [1, null, null, null]);
      expect(views.current.alarms.keys, [0]);
      expect(tilesOf(2), findsOneWidget);

      // Once acknowledged, Front is back with its button.
      views.keepAlarms((_) => false);
      await tester.pumpAndSettle();
      await hoverOver(tester, tilesOf(1));
      expect(buttonOn(1, 'Take off this view (Delete)'), findsOneWidget);
    });

    testWidgets('at 200% text the bar keeps Enlarge longest', (tester) async {
      tester.platformDispatcher.textScaleFactorTestValue = 2;
      addTearDown(tester.platformDispatcher.clearTextScaleFactorTestValue);
      await pumpLive(
        tester,
        view: CameraView(name: 'View 1', columns: 3, cells: [1, 2, null]),
        actions: (_) => VmsActions(
          video: videoActions().video,
          savePicture: (context, camera, frame) async {},
        ),
      );
      await hoverOver(tester, tilesOf(1));
      expect(tester.takeException(), isNull);
      final enlarge = buttonOn(1, 'Enlarge (Z)').evaluate().isNotEmpty;
      final off = buttonOn(1, 'Take off this view (Delete)').evaluate();
      final save = buttonOn(1, 'Save picture').evaluate();
      if (off.isNotEmpty) expect(enlarge, isTrue);
      if (save.isNotEmpty) expect(off, isNotEmpty);
      expect(buttonOn(1, 'Tile options for Front'), findsOneWidget);
    });

    testWidgets('a camera with sound has a microphone, said in words', (
      tester,
    ) async {
      final src = FakeSource()
        ..st = const ServerStatus(
          available: true,
          streams: [
            StreamStatus(
              cameraId: 1,
              role: 'hi',
              online: true,
              recording: false,
              viewers: 0,
              audio: 'opus',
            ),
            StreamStatus(
              cameraId: 2,
              role: 'hi',
              online: true,
              recording: false,
              viewers: 0,
            ),
          ],
        );
      final semantics = tester.ensureSemantics();
      await pumpLive(tester, source: src);
      final mark = find.descendant(
        of: tilesOf(1),
        matching: find.byType(SoundMark),
      );
      expect(mark, findsOneWidget);
      expect(
        find.descendant(of: tilesOf(2), matching: find.byType(SoundMark)),
        findsNothing,
      );
      expect(
        find.descendant(
          of: mark,
          matching: find.byWidgetPredicate(
            (w) => w is Tooltip && w.message == SoundMark.text,
          ),
        ),
        findsOneWidget,
      );
      expect(find.bySemanticsLabel(SoundMark.text), findsOneWidget);
      semantics.dispose();
    });
  });

  group('whole picture or fill', () {
    final zones = [
      const Zone(
        name: 'Door',
        points: [Offset(0, 0), Offset(0.5, 0), Offset(0.5, 0.5)],
      ),
    ];
    FakeSource withPrivacy() => FakeSource()
      ..cams = [
        Camera(
          id: 1,
          name: 'Front',
          manufacturer: 'Avigilon',
          model: 'H3A',
          streams: const [],
          privacy: Privacy(zones: zones),
        ),
      ];
    VmsActions realVideo(Board board) => VmsActions(
      video: (context, stream, full) => turnedLiveVideo(
        board,
        stream,
        full,
        (contain) => Text('contain:$contain'),
      ),
    );

    /// Whether the privacy zones on the [n]th tile of camera 1 are drawn
    /// for a picture that fills its place.
    bool privacyFills(WidgetTester tester, [int n = 0]) => tester
        .widget<PrivacyOverlay>(
          find.descendant(
            of: tilesOf(1).at(n),
            matching: find.byType(PrivacyOverlay),
          ),
        )
        .cover;

    testWidgets('tiles show the whole picture; a tile can fill instead', (
      tester,
    ) async {
      final (_, views) = await pumpLive(
        tester,
        source: withPrivacy(),
        view: CameraView(name: 'View 1', cells: [1, 1, null, null]),
        actions: realVideo,
      );
      for (final n in [0, 1]) {
        expect(fills(tester, 1, n), isFalse);
        expect(privacyFills(tester, n), isFalse, reason: 'zones line up');
      }
      expect(find.text('contain:true'), findsNWidgets(2));

      await hoverOver(tester, tilesOf(1).first);
      await tapOnTile(tester, buttonOn(1, 'Tile options for Front'));
      await tester.tap(find.text('Fill this tile'));
      await tester.pumpAndSettle();
      expect(views.current.fills, {0: true});
      expect(fills(tester, 1, 0), isTrue);
      expect(privacyFills(tester, 0), isTrue, reason: 'zones line up');
      expect(fills(tester, 1, 1), isFalse);
      expect(find.text('contain:false'), findsOneWidget);

      // The choice is kept with the view, and the menu offers it back.
      expect(views.encode(), contains('"fills":{"0":true}'));
      await tapOnTile(tester, buttonOn(1, 'Tile options for Front'));
      expect(find.text('Show the whole picture'), findsOneWidget);
      await tester.tap(find.text('Show the whole picture'));
      await tester.pumpAndSettle();
      expect(fills(tester, 1, 0), isFalse);

      // Enlarged, a filling tile shows the whole picture.
      views.setFill(0, true);
      views.enlarge(0);
      await tester.pumpAndSettle();
      expect(fills(tester, 1, 0), isFalse);
      expect(privacyFills(tester, 0), isFalse);
    });

    testWidgets('the device setting fills every tile without a choice', (
      tester,
    ) async {
      final (_, views) = await pumpLive(
        tester,
        source: withPrivacy(),
        view: CameraView(
          name: 'View 1',
          cells: [1, 1, null, null],
          fills: {1: false},
        ),
        actions: realVideo,
      );
      // In App settings > Display.
      await tester.tap(find.byTooltip('Account and settings'));
      await tester.pumpAndSettle();
      await tester.tap(find.text('App settings (this computer)'));
      await tester.pumpAndSettle();
      await tester.tap(find.widgetWithText(Tab, 'Display'));
      await tester.pumpAndSettle();
      expect(find.text('Live tiles'), findsOneWidget);
      await tester.tap(find.text('Fill the tile (crop the edges)'));
      await tester.pumpAndSettle();
      await tester.tap(
        find
            .byElementPredicate(
              (e) =>
                  e.widget is Tooltip &&
                  (e.widget as Tooltip).message == 'Close' &&
                  e.findAncestorWidgetOfExactType<SnackBar>() == null,
            )
            .last,
      );
      await tester.pumpAndSettle();
      expect(tileFit.value, isTrue);
      final prefs = await SharedPreferences.getInstance();
      expect(prefs.getBool('live.tiles_fill'), isTrue);
      expect(fills(tester, 1, 0), isTrue);
      expect(privacyFills(tester, 0), isTrue);
      // The second tile chose the whole picture.
      expect(fills(tester, 1, 1), isFalse);
      expect(privacyFills(tester, 1), isFalse);
      expect(views.current.fills, {1: false});
    });
  });

  group('offline since', () {
    testWidgets('an offline tile says since when, until it is back', (
      tester,
    ) async {
      final (board, _) = await pumpLive(tester);
      final now = DateTime.now();
      board.apply(
        VmsEvent(
          id: 'off',
          type: 'camera.offline',
          at: DateTime(now.year, now.month, now.day, 14, 2),
          cameraId: 1,
          data: const {'role': 'hi'},
        ),
      );
      await tester.pumpAndSettle();
      expect(
        find.descendant(
          of: tilesOf(1),
          matching: find.text('Offline since 14:02'),
        ),
        findsOneWidget,
      );
      // The state still shows by its word and icon too.
      expect(
        find.descendant(of: tilesOf(1), matching: find.text('Offline')),
        findsOneWidget,
      );

      board.apply(
        VmsEvent(
          id: 'on',
          type: 'camera.online',
          at: DateTime.now(),
          cameraId: 1,
          data: const {'role': 'hi'},
        ),
      );
      await tester.pumpAndSettle();
      expect(find.textContaining('Offline since'), findsNothing);
      expect(find.text('full:cam1_lo'), findsOneWidget);
    });

    testWidgets('a camera offline before the app heard takes the problem\'s '
        'start', (tester) async {
      final (board, _) = await pumpLive(tester);
      // Yard was offline when the app started: no time yet.
      expect(find.textContaining('Offline since'), findsNothing);
      final since = DateTime(2026, 12, 14, 9, 30);
      board.apply(
        VmsEvent(
          id: 'h',
          type: 'health.problem',
          at: DateTime.now(),
          cameraId: 2,
          data: {
            'key': 'camera.offline:2',
            'since': since.toUtc().toIso8601String(),
          },
        ),
      );
      await tester.pumpAndSettle();
      final text = find.descendant(
        of: tilesOf(2),
        matching: find.textContaining('Offline since'),
      );
      expect(text, findsOneWidget);
      expect(tester.widget<Text>(text).data, contains('09:30'));
      expect(tester.widget<Text>(text).data, contains('14'));
    });
  });

  group('save picture', () {
    final at = DateTime(2026, 12, 15, 15, 11, 52);
    Camera carPark({int turn = 0}) => Camera(
      id: 3,
      name: 'Car park',
      manufacturer: 'Axis',
      model: 'P3268',
      streams: const [],
      turn: turn,
      privacy: const Privacy(
        zones: [
          Zone(
            name: 'Office',
            points: [
              Offset(0, 0),
              Offset(0.5, 0),
              Offset(0.5, 0.5),
              Offset(0, 0.5),
            ],
          ),
        ],
      ),
    );

    /// A page to show messages on, and its context.
    Future<BuildContext> page(WidgetTester tester) async {
      late BuildContext context;
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(
            body: Builder(
              builder: (c) {
                context = c;
                return const SizedBox();
              },
            ),
          ),
        ),
      );
      return context;
    }

    test('the stamp says the camera, the time and who', () {
      expect(
        pictureStamp('Car park', at, 'lee'),
        'Car park · 15/12/2026 15:11:52 · lee',
      );
      expect(
        pictureStamp('Car park', at, ''),
        'Car park · 15/12/2026 15:11:52',
      );
      expect(
        pictureFileName('Car park', at),
        'Car-park_2026-12-15_15-11-52.png',
      );
    });

    testWidgets('saves a stamped PNG with the zones covered, and tells the '
        'server', (tester) async {
      final context = await page(tester);
      final png = (await tester.runAsync(() => whitePng(160, 90)))!;
      final calls = answerSaves((call) => 'Car-park_2026-12-15_15-11-52.png');
      final audited = <DateTime>[];
      await tester.runAsync(
        () => saveTilePicture(
          context,
          camera: carPark(),
          user: 'lee',
          frame: () async => null,
          snapshot: () async => png,
          audit: (t) async => audited.add(t),
          now: () => at,
        ),
      );
      await tester.pump();
      expect(find.text('Saved a picture of Car park.'), findsOneWidget);
      expect(audited, [at]);
      final args = calls.single.arguments as Map;
      expect(args['name'], 'Car-park_2026-12-15_15-11-52.png');
      expect(args['mime'], 'image/png');
      final (w, h, pixel) = (await tester.runAsync(
        () => readPng(args['bytes'] as Uint8List),
      ))!;
      expect((w, h), (160, 90));
      expect(pixel(10, 10), 0x000000FF, reason: 'the zone is covered');
      expect(pixel(120, 10), 0xFFFFFFFF, reason: 'the rest shows');
      expect(pixel(1, h - 1), isNot(0xFFFFFFFF), reason: 'the stamp band');
    });

    testWidgets('the frame on screen comes first; the picture turns as the '
        'tile does; an older server still saves', (tester) async {
      final context = await page(tester);
      final frame = (await tester.runAsync(() => whitePng(160, 90)))!;
      var asked = false;
      Uint8List? saved;
      await tester.runAsync(
        () => saveTilePicture(
          context,
          camera: carPark(turn: 90),
          user: 'lee',
          frame: () async => frame,
          snapshot: () async {
            asked = true;
            return frame;
          },
          audit: (_) async => throw Exception('404 page not found'),
          now: () => at,
          save: (name, bytes) async {
            saved = bytes;
            return name;
          },
        ),
      );
      await tester.pump();
      expect(asked, isFalse);
      expect(find.text('Saved a picture of Car park.'), findsOneWidget);
      final (w, h, pixel) = (await tester.runAsync(() => readPng(saved!)))!;
      expect((w, h), (90, 160), reason: 'on its side');
      // The zone, top left on the camera's picture, is top right once
      // turned a quarter clockwise.
      expect(pixel(80, 10), 0x000000FF);
      expect(pixel(10, 10), 0xFFFFFFFF);
    });

    testWidgets('says so when there is no picture, and when cancelled says '
        'nothing', (tester) async {
      final context = await page(tester);
      var audits = 0;
      await tester.runAsync(
        () => saveTilePicture(
          context,
          camera: carPark(),
          user: 'lee',
          frame: () async => null,
          snapshot: () async => throw Exception('502'),
          audit: (_) async => audits++,
        ),
      );
      await tester.pump();
      expect(
        find.text(
          "Couldn't take a picture of Car park. Try again once the video "
          'shows.',
        ),
        findsOneWidget,
      );
      final png = (await tester.runAsync(() => whitePng(16, 9)))!;
      await tester.runAsync(
        () => saveTilePicture(
          context,
          camera: carPark(),
          user: 'lee',
          frame: () async => png,
          audit: (_) async => audits++,
          save: (name, bytes) async => null,
        ),
      );
      await tester.pump();
      expect(audits, 0, reason: 'nothing saved, nothing to record');
    });
  });
}
