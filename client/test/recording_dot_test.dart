import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart' show StateRow;
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show app, admin, setSize, videoActions;
import 'tile_enlarge_swap_test.dart' show fourTiles, tileOf;

/// Car park, a camera that records [mode], with its tile's state.
CameraTile carPark(
  VideoState? state, {
  String mode = RecordMode.motion,
  bool motion = false,
}) => CameraTile(
  Camera(
    id: 7,
    name: 'Car park',
    manufacturer: '',
    model: '',
    streams: const [],
    recordMode: mode,
  ),
  online: true,
  recording: state != VideoState.notRecording,
  motion: motion,
  videoState: state,
);

/// [tile]'s live tile, [width] wide, over video, with a tile menu.
Future<void> pumpTile(
  WidgetTester tester,
  CameraTile tile, {
  double width = 300,
  double textScale = 1,
}) async {
  await tester.pumpWidget(
    MaterialApp(
      theme: buildTheme(Brightness.dark),
      home: MediaQuery(
        data: MediaQueryData(textScaler: TextScaler.linear(textScale)),
        child: Scaffold(
          body: Center(
            child: SizedBox(
              width: width,
              height: 180,
              child: VideoTile(
                tile: tile,
                video: const ColoredBox(color: Colors.black),
                menu: IconButton(
                  tooltip: 'Tile options',
                  icon: const Icon(Icons.more_vert),
                  onPressed: () {},
                ),
              ),
            ),
          ),
        ),
      ),
    ),
  );
}

Finder dot(VideoState s) => find.byKey(ValueKey('recording-dot-${s.name}'));

/// The tooltip with [message]; it is left out of the semantics tree, as
/// the dot says it there.
Finder tip(String message) =>
    find.byWidgetPredicate((w) => w is Tooltip && w.message == message);

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));

  group('the recording dot', () {
    testWidgets('each state has its own shape, colour and word', (
      tester,
    ) async {
      final c = StateColors.video;
      for (final (state, icon, word, colour) in [
        (
          VideoState.motion,
          Icons.radio_button_checked,
          'Motion',
          c.motionVideo,
        ),
        (
          VideoState.recording,
          Icons.fiber_manual_record,
          'Recording',
          c.recordedVideo,
        ),
        (
          VideoState.standby,
          Icons.radio_button_unchecked,
          'Standby',
          Colors.white,
        ),
        (
          VideoState.notRecording,
          Icons.stop_circle_outlined,
          'Not recording',
          Colors.white60,
        ),
      ]) {
        await pumpTile(tester, carPark(state));
        final shown = tester.widget<Icon>(
          find.descendant(of: dot(state), matching: find.byType(Icon)),
        );
        expect(shown.icon, icon, reason: word);
        expect(shown.color, colour, reason: word);
        expect(
          find.descendant(of: dot(state), matching: find.text(word)),
          findsOneWidget,
        );
        expect(find.bySemanticsLabel(RegExp('^Car park: $word')), findsOne);
      }
    });

    testWidgets('tiles 260 wide or more show the word; smaller ones the '
        'dot, with a tooltip and the same label', (tester) async {
      final semantics = tester.ensureSemantics();
      await pumpTile(tester, carPark(VideoState.motion), width: 260);
      expect(find.text('Motion'), findsOneWidget);
      expect(tip('Motion'), findsNothing);

      await pumpTile(tester, carPark(VideoState.motion), width: 259);
      expect(dot(VideoState.motion), findsOneWidget);
      expect(find.text('Motion'), findsNothing);
      expect(tip('Motion'), findsOneWidget);
      expect(find.bySemanticsLabel('Car park: Motion'), findsOneWidget);
      semantics.dispose();
    });

    testWidgets('standby says what it waits for', (tester) async {
      await pumpTile(tester, carPark(VideoState.standby));
      expect(find.text('Standby'), findsOneWidget);
      expect(tip('Records when there is motion'), findsOneWidget);
      expect(
        find.bySemanticsLabel(
          'Car park: Standby, records when there is motion',
        ),
        findsOneWidget,
      );

      await pumpTile(
        tester,
        carPark(VideoState.standby, mode: RecordMode.detections),
        width: 200,
      );
      expect(
        tip('Standby: records when something is detected'),
        findsOneWidget,
      );
    });

    testWidgets('"Motion" shows once when the tile says it too', (
      tester,
    ) async {
      final tile = carPark(VideoState.motion, motion: true);
      expect(tile.attention, Attention.motion);
      await pumpTile(tester, tile);
      expect(find.text('Motion'), findsOneWidget);
      // A small tile has no room for the dot's word: the state says it.
      await pumpTile(tester, tile, width: 200);
      expect(find.text('Motion'), findsOneWidget);
      expect(dot(VideoState.motion), findsOneWidget);
    });

    testWidgets('at 200% text the word goes to the tooltip where the bar '
        'has no room, and nothing overflows', (tester) async {
      await pumpTile(
        tester,
        carPark(VideoState.notRecording),
        width: 260,
        textScale: 2,
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Not recording'), findsNothing);
      expect(tip('Not recording'), findsOneWidget);

      await pumpTile(
        tester,
        carPark(VideoState.recording),
        width: 400,
        textScale: 2,
      );
      expect(tester.takeException(), isNull);
      expect(find.text('Recording'), findsOneWidget);
    });

    testWidgets('no dot while offline or unknown', (tester) async {
      await pumpTile(tester, carPark(null));
      for (final s in VideoState.values) {
        expect(dot(s), findsNothing);
      }
    });

    testWidgets('the camera page and cards say it in words', (tester) async {
      await tester.pumpWidget(
        MaterialApp(
          home: Scaffold(body: StateRow(carPark(VideoState.recording))),
        ),
      );
      expect(find.text('Online'), findsOneWidget);
      expect(find.text('Recording'), findsOneWidget);
      // Said by itself there: the name is beside it.
      expect(find.bySemanticsLabel('Recording'), findsOneWidget);
    });

    testWidgets('a live tile shows what the board works out', (tester) async {
      setSize(tester, const Size(1400, 900));
      final board = Board(FakeSource());
      await board.refresh();
      final views = Views([fourTiles()]);
      await tester.pumpWidget(
        app(board, views, admin, actions: videoActions()),
      );
      await tester.pumpAndSettle();
      // Front records all the time; Yard is offline.
      expect(
        find.descendant(of: tileOf(1), matching: find.text('Recording')),
        findsOneWidget,
      );
      expect(
        find.descendant(of: tileOf(2), matching: dot(VideoState.recording)),
        findsNothing,
      );
      expect(find.text('Rec'), findsNothing);
      board.dispose();
    });
  });
}
