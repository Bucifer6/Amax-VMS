import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/live.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';

import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show app, admin, setSize, videoActions;

Camera _cam(int id, String name) =>
    Camera(id: id, name: name, manufacturer: '', model: '', streams: const []);

/// The Live page in a wide window with [view], over [cams] (Front, Yard
/// and Gate unless given).
Future<(Board, Views)> _pump(
  WidgetTester tester,
  CameraView view, {
  List<Camera>? cams,
}) async {
  setSize(tester, const Size(1400, 900));
  final src = FakeSource()
    ..cams = cams ?? [_cam(1, 'Front'), _cam(2, 'Yard'), _cam(3, 'Gate')];
  final board = Board(src);
  await board.refresh();
  final views = Views([view]);
  await tester.pumpWidget(app(board, views, admin, actions: videoActions()));
  await tester.pumpAndSettle();
  return (board, views);
}

/// [name]'s row in the camera list.
Finder _row(String name) => find.ancestor(
  of: find.descendant(
    of: find.byType(CameraList),
    matching: find.text(name, findRichText: true),
  ),
  matching: find.byType(ListTile),
);

bool _bold(WidgetTester tester, String name) =>
    tester
        .widget<Text>(
          find.descendant(
            of: find.byType(CameraList),
            matching: find.text(name),
          ),
        )
        .style
        ?.fontWeight ==
    FontWeight.bold;

/// The words under [name]'s row; the "On screen" icon reads as U+FFFC.
String _subtitle(WidgetTester tester, String name) => tester
    .widget<Text>(
      find.descendant(
        of: _row(name),
        matching: find.byWidgetPredicate((w) => w is Text && w.data == null),
      ),
    )
    .textSpan!
    .toPlainText();

void main() {
  setUp(() => SharedPreferences.setMockInitialValues({}));

  test('the cameras a view shows, and the selected tile\'s', () {
    final view = CameraView(
      name: 'View 1',
      columns: 3,
      cells: [1, 2, 1, null, 4, 6, null, null, null],
      alarms: {
        3: TileAlarm(alarmId: 9, cameraId: 5, at: DateTime(2026, 12, 16)),
      },
      tours: {
        4: const CameraTour(cameras: [7, 8]),
      },
      panels: {5: const TilePanel(kind: PanelKind.web, url: 'https://x')},
    );
    final shown = shownCameras(view, 3);
    // An alarm shows its camera; a tour and a web page count as none.
    expect(shown.onScreen, {
      1: [1, 3],
      2: [2],
      5: [4],
    });
    expect(shown.selected, 5);
    expect(shownCameras(view, 0).selected, 1);
    expect(shownCameras(view, 4).selected, isNull);
    expect(shownCameras(view, 6).selected, isNull);
  });

  testWidgets('cameras on screen are bold and say so; the selected '
      'tile\'s camera is marked', (tester) async {
    final (board, views) = await _pump(
      tester,
      CameraView(name: 'View 1', cells: [1, 2, 1, null]),
    );
    expect(_bold(tester, 'Gate'), isFalse);
    expect(_subtitle(tester, 'Gate'), 'Offline');
    // Front records all the time; the list says what its dot says.
    expect(_bold(tester, 'Front'), isTrue);
    expect(_subtitle(tester, 'Front'), contains('Online · Recording · '));
    expect(_subtitle(tester, 'Front'), endsWith('On screen'));
    expect(
      find.descendant(
        of: _row('Front'),
        matching: find.byIcon(Icons.visibility_outlined),
      ),
      findsOneWidget,
    );
    expect(_bold(tester, 'Yard'), isTrue);

    expect(tester.widget<ListTile>(_row('Front')).selected, isTrue);
    expect(tester.widget<ListTile>(_row('Yard')).selected, isFalse);
    expect(
      find.bySemanticsLabel(
        'Front, Online, recording, on screen in tiles 1 and 3',
      ),
      findsOneWidget,
    );
    expect(find.bySemanticsLabel('Gate, Offline'), findsOneWidget);

    views.selectCell(1);
    await tester.pumpAndSettle();
    expect(tester.widget<ListTile>(_row('Front')).selected, isFalse);
    expect(tester.widget<ListTile>(_row('Yard')).selected, isTrue);
    expect(
      find.bySemanticsLabel('Yard, Offline, on screen in tile 2'),
      findsOneWidget,
    );

    // Taken off the view, it is no longer marked.
    views.clear(1);
    await tester.pumpAndSettle();
    expect(_bold(tester, 'Yard'), isFalse);
    expect(_subtitle(tester, 'Yard'), 'Offline');
    board.dispose();
  });

  testWidgets('the list scrolls to the selected tile\'s camera, and not '
      'when it already shows', (tester) async {
    final (board, views) = await _pump(
      tester,
      // Full, so the tile picked into stays selected.
      CameraView(name: 'View 1', cells: [1, 55, 2, 3]),
      cams: [for (var i = 1; i <= 60; i++) _cam(i, 'Camera $i')],
    );
    final list = tester.getRect(find.byType(CameraList));
    bool inSight(String name) {
      final row = _row(name);
      if (row.evaluate().isEmpty) return false;
      final r = tester.getRect(row);
      return r.top >= list.top && r.bottom <= list.bottom;
    }

    expect(inSight('Camera 1'), isTrue);
    expect(inSight('Camera 55'), isFalse);
    views.selectCell(1);
    await tester.pumpAndSettle();
    expect(inSight('Camera 55'), isTrue);
    expect(tester.widget<ListTile>(_row('Camera 55')).selected, isTrue);

    // Picking a camera in sight puts it in the tile; the list stays put.
    final before = tester.getRect(_row('Camera 54'));
    await tester.tap(_row('Camera 56'));
    await tester.pumpAndSettle();
    expect(views.current.cells, [1, 56, 2, 3]);
    expect(tester.widget<ListTile>(_row('Camera 56')).selected, isTrue);
    expect(tester.getRect(_row('Camera 54')), before);
    board.dispose();
  });

  testWidgets('with reduced motion it jumps', (tester) async {
    tester.platformDispatcher.accessibilityFeaturesTestValue =
        const FakeAccessibilityFeatures(disableAnimations: true);
    addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
    final (board, views) = await _pump(
      tester,
      CameraView(name: 'View 1', cells: [1, 40, null, null]),
      cams: [for (var i = 1; i <= 60; i++) _cam(i, 'Camera $i')],
    );
    views.selectCell(1);
    // Two frames: one to reach the row, one to bring it to the middle.
    await tester.pump();
    await tester.pump();
    await tester.pump();
    expect(_row('Camera 40'), findsOneWidget);
    expect(tester.hasRunningAnimations, isFalse);
    final list = tester.getRect(find.byType(CameraList));
    final row = tester.getRect(_row('Camera 40'));
    expect(row.top >= list.top && row.bottom <= list.bottom, isTrue);
    board.dispose();
  });
}
