import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/live_audio.dart';
import 'package:amax_vms/state/live_boxes.dart';
import 'package:amax_vms/state/overlays.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/live_controls.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter/gestures.dart';
import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show app, setSize, admin, hoverOver;

/// A server with analytics outlines and sound on camera 1.
class OverlayFake extends FakeSource implements LiveBoxSource {
  int asked = 0;

  @override
  Future<ServerStatus> status() async => const ServerStatus(
    available: true,
    streams: [
      StreamStatus(
        cameraId: 1,
        role: 'hi',
        online: true,
        recording: true,
        viewers: 0,
        audio: 'G711',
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

  @override
  Future<Map<int, List<LiveBox>>> liveBoxes() async {
    asked++;
    return {
      1: [
        const LiveBox(
          kind: 'person',
          score: 0.9,
          box: Rect.fromLTRB(0.1, 0.2, 0.3, 0.8),
        ),
      ],
    };
  }
}

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));
  _boxesWhileHidden();

  test('outlines follow the app setting and each camera\'s own', () async {
    final p = OverlayPrefs.instance;
    await p.load();
    expect(p.showsBoxes(1), isTrue);
    await p.toggleBoxes(1);
    expect(p.showsBoxes(1), isFalse);
    expect(p.showsBoxes(2), isTrue);
    await p.setBoxes(false);
    expect(p.showsBoxes(1), isFalse);
    await p.toggleBoxes(2);
    expect(p.showsBoxes(2), isTrue, reason: 'one camera on against the app');
    await p.load();
    expect(p.showsBoxes(2), isTrue, reason: 'kept on the device');
    await p.setBoxes(true);
  });

  test('sound plays from one camera, in its newest player only', () async {
    final a = LiveAudio.instance;
    final tile = Object(), page = Object();
    a.join(1, tile);
    a.join(1, page);
    expect(a.plays(1, tile), isFalse, reason: 'all quiet at first');
    a.toggle(1);
    expect(a.plays(1, page), isTrue);
    expect(a.plays(1, tile), isFalse, reason: 'not heard twice');
    a.leave(1, page);
    expect(a.plays(1, tile), isTrue);
    a.toggle(2);
    expect(a.listening(1), isFalse, reason: 'one camera at a time');
    a.stop();
    a.leave(1, tile);
    expect(LiveAudio.cameraOfPath('cam12_lo'), 12);
    expect(LiveAudio.cameraOfPath('other'), isNull);
  });

  test('outlines are placed on the picture as the video fits it', () {
    final p = BoxesPainter(boxes: const [], aspect: 4 / 3, cover: true);
    // A 4:3 picture covering a 16:9 space is cropped top and bottom.
    expect(
      p.picture(const Size(1600, 900)),
      const Rect.fromLTWH(0, -150, 1600, 1200),
    );
    final fit = BoxesPainter(boxes: const [], aspect: 4 / 3);
    expect(
      fit.picture(const Size(1600, 900)),
      const Rect.fromLTWH(200, 0, 1200, 900),
    );
  });

  testWidgets('tiles: right click menu, sound, outlines, duplicates', (
    tester,
  ) async {
    setSize(tester, const Size(1600, 1000));
    await OverlayPrefs.instance.load();
    final src = OverlayFake();
    final board = Board(src);
    await board.refresh();
    final views = Views.starter([1, 1]);
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: VmsActions(video: (c, s, f) => Text('tile:${s.path}')),
      ),
    );
    await tester.pump(const Duration(seconds: 1));
    // The same camera in two tiles.
    expect(views.current.cells.take(2), [1, 1]);
    expect(find.byType(LiveCameraVideo), findsNWidgets(2));
    expect(find.byType(BoxesOverlay), findsNWidgets(2));
    expect(src.asked, greaterThan(0), reason: 'outlines asked for');

    // Sound: a listen button on camera 1, which has it.
    expect(find.byTooltip('Listen to the camera'), findsNWidgets(2));
    await hoverOver(tester, find.byType(LiveCameraVideo).first);
    await tester.tap(find.byTooltip('Listen to the camera').first);
    await tester.pump(const Duration(milliseconds: 400));
    expect(LiveAudio.instance.listening(1), isTrue);
    expect(find.byType(Slider), findsNWidgets(2), reason: 'volume');
    LiveAudio.instance.stop();
    await tester.pump(const Duration(milliseconds: 400));

    // A right click opens the tile's menu where the pointer is.
    final at = tester.getCenter(find.byType(LiveCameraVideo).first);
    await tester.tapAt(at, buttons: kSecondaryMouseButton);
    await tester.pumpAndSettle();
    expect(find.text('Open camera page'), findsOneWidget);
    expect(find.text('Hide analytics outlines'), findsOneWidget);
    await tester.tap(find.text('Hide analytics outlines'));
    await tester.pumpAndSettle();
    expect(OverlayPrefs.instance.showsBoxes(1), isFalse);
    await OverlayPrefs.instance.setBoxes(true);
    await tester.pump(const Duration(seconds: 1));

    // Side panels hide together; full screen shows only the tiles.
    expect(find.text('Find a camera'), findsOneWidget);
    await tester.tap(find.byTooltip('Hide side panels'));
    await tester.pumpAndSettle();
    expect(find.text('Find a camera'), findsNothing);
    await tester.tap(find.byTooltip('Full screen (F11)'));
    await tester.pumpAndSettle();
    expect(find.text('Exit full screen (Esc)'), findsOneWidget);
    expect(find.byType(LiveCameraVideo), findsNWidgets(2));
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pumpAndSettle();
    expect(find.text('Exit full screen (Esc)'), findsNothing);
    board.dispose();
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 1));
  });
  testWidgets('tile buttons show for the keyboard and screen readers', (
    tester,
  ) async {
    setSize(tester, const Size(1600, 1000));
    await OverlayPrefs.instance.load();
    final board = Board(OverlayFake());
    await board.refresh();
    final views = Views.starter([1]);
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: VmsActions(video: (c, s, f) => Text('tile:${s.path}')),
      ),
    );
    await tester.pump(const Duration(seconds: 1));
    final listen = find.byTooltip('Listen to the camera');
    double shown() => tester
        .widget<AnimatedOpacity>(
          find.ancestor(of: listen, matching: find.byType(AnimatedOpacity)),
        )
        .opacity;
    expect(shown(), 0, reason: 'hidden until wanted');

    // Room for a finger on a phone or tablet (tests run as Android).
    final size = tester.getSize(
      find.ancestor(of: listen, matching: find.byType(IconButton)),
    );
    expect(size.shortestSide, greaterThanOrEqualTo(48));

    // Hidden, a click goes through, but a screen reader can still use it.
    await tester.tap(listen, warnIfMissed: false);
    await tester.pump(const Duration(milliseconds: 400));
    expect(LiveAudio.instance.listening(1), isFalse);
    expect(shown(), 1, reason: 'a touch shows them for a while');
    await tester.pump(const Duration(seconds: 6));
    expect(shown(), 0);
    final semantics = tester.ensureSemantics();
    await tester.pump();
    tester.semantics.tap(
      find.semantics.byPredicate(
        (n) => n.tooltip == 'Listen to the camera',
        describeMatch: (_) => 'the listen button',
      ),
    );
    await tester.pump(const Duration(milliseconds: 400));
    expect(LiveAudio.instance.listening(1), isTrue);
    LiveAudio.instance.stop();
    await tester.pump(const Duration(milliseconds: 400));

    // The keyboard on one of its buttons shows them.
    final button = Focus.of(
      tester.element(
        find.descendant(
          of: find.byTooltip('Listen to the camera'),
          matching: find.byType(Icon),
        ),
      ),
    );
    button.requestFocus();
    await tester.pump(const Duration(milliseconds: 400));
    expect(shown(), 1);
    button.unfocus();
    await tester.pump(const Duration(milliseconds: 400));
    expect(shown(), 0);

    // While a screen reader runs, they always show.
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(accessibleNavigation: true);
    await tester.pump(const Duration(milliseconds: 400));
    expect(shown(), 1);
    tester.platformDispatcher.clearAccessibilityFeaturesTestValue();
    semantics.dispose();
    board.dispose();
    await tester.pumpWidget(const SizedBox());
    await tester.pump(const Duration(seconds: 1));
  });
}

void _boxesWhileHidden() {
  testWidgets('outlines are not asked for while their page is hidden', (
    tester,
  ) async {
    await OverlayPrefs.instance.load();
    await OverlayPrefs.instance.setBoxes(true);
    final source = OverlayFake();
    final boxes = LiveBoxes(source);
    Widget host(bool shown) => MaterialApp(
      home: TickerMode(
        enabled: shown,
        child: BoxesOverlay(boxes: boxes, cameraId: 1, aspect: 16 / 9),
      ),
    );
    await tester.pumpWidget(host(true));
    await tester.pump(const Duration(seconds: 2));
    expect(source.asked, greaterThan(2));

    // A tab kept behind Live: a camera page in it stops asking.
    await tester.pumpWidget(host(false));
    final hidden = source.asked;
    await tester.pump(const Duration(seconds: 5));
    expect(source.asked, hidden);

    await tester.pumpWidget(host(true));
    await tester.pump(const Duration(seconds: 1));
    expect(source.asked, greaterThan(hidden));
    await tester.pumpWidget(const SizedBox());
    boxes.dispose();
  });

  test('motion outlines from older servers are not shown', () {
    final got = liveBoxesFromJson({
      'cameras': {
        '1': {
          'boxes': [
            {
              'kind': 'motion',
              'box': [0.1, 0.1, 0.5, 0.5],
            },
            {
              'kind': 'person',
              'score': 0.8,
              'box': [0.2, 0.2, 0.3, 0.6],
            },
            {
              'kind': 'forklift',
              'score': 0.7,
              'box': [0.5, 0.5, 0.9, 0.9],
            },
          ],
        },
        '2': {
          'boxes': [
            {
              'kind': 'motion',
              'box': [0, 0, 1, 1],
            },
          ],
        },
      },
    });
    expect(got[1]!.map((b) => b.kind), ['person', 'forklift']);
    expect(got[2], isEmpty);
  });
}
