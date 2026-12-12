import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'axis_features_test.dart' show FakeButtons;
import 'board_test.dart' show FakeSource;
import 'shell_test.dart' show admin, app, setSize, viewer;
import 'view_editor_test.dart' show TileFake;

Finder fieldIn(int i) => find
    .descendant(of: find.byType(AlertDialog), matching: find.byType(TextField))
    .at(i);

const web = TilePanel(
  kind: PanelKind.web,
  url: 'https://weather.example/site',
  title: 'Weather',
);

void main() {
  group('views', () {
    test('a panel takes a tile in place of a camera, and is saved', () {
      final v = Views([
        CameraView(name: 'Site', columns: 2, cells: [1, 2, null, null]),
      ]);
      v.setPanel(1, web);
      expect(v.current.cells[1], isNull);
      expect(v.current.isFree(1), isFalse);
      final back = Views.decode(v.encode())!;
      expect(back.current.panels[1], web);
      // A camera dropped on it replaces the panel.
      back.place(1, 2);
      expect(back.current.panels, isEmpty);
      back.setPanel(2, const TilePanel(kind: PanelKind.buttons));
      back.clear(2);
      expect(back.current.panels, isEmpty);
    });

    test('bad saved web addresses are dropped', () {
      expect(
        TilePanel.fromJson({'kind': 'web', 'url': 'javascript:alert(1)'}),
        isNull,
      );
      expect(TilePanel.fromJson({'kind': 'nope'}), isNull);
      expect(TilePanel.fromJson({'kind': 'map', 'map': 3})!.mapId, 3);
    });

    test('alarms skip panel tiles unless they are armed', () {
      final v = Views([
        CameraView(name: 'Site', columns: 2, cells: [1, null, null, null]),
      ]);
      v
        ..setPanel(1, web)
        ..setPanel(2, web);
      v.selectCell(0);
      expect(v.routeAlarm(alarmId: 1, cameraId: 1)!.cell, 3);
      v.arm(2, true);
      expect(v.routeAlarm(alarmId: 2, cameraId: 2)!.cell, 2);
    });
  });

  group('screen', () {
    testWidgets('an empty tile can show a web page', (tester) async {
      setSize(tester, const Size(1400, 900));
      final board = Board(FakeSource());
      await board.refresh();
      final views = Views([
        CameraView(name: 'Site', columns: 2, cells: [1, null, null, null]),
      ]);
      await tester.pumpWidget(app(board, views, admin));
      await tester.tap(
        find.byTooltip('Show a web page, map or buttons here').first,
      );
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      await tester.tap(find.text('Show a web page…'));
      await tester.pumpAndSettle();
      await tester.enterText(fieldIn(0), 'not a page');
      await tester.tap(find.text('Show'));
      await tester.pumpAndSettle();
      expect(find.textContaining('full address'), findsOneWidget);
      await tester.enterText(fieldIn(0), 'https://bms.example/plant');
      await tester.enterText(fieldIn(1), 'Plant room');
      await tester.tap(find.text('Show'));
      await tester.pumpAndSettle();
      expect(
        views.current.panels.values.single.url,
        'https://bms.example/plant',
      );
      expect(find.text('Plant room'), findsOneWidget);
      // No web view in tests: the address and an Open in browser button.
      expect(find.text('https://bms.example/plant'), findsOneWidget);
      expect(find.text('Open in browser'), findsOneWidget);
      board.dispose();
    });

    testWidgets('a button dashboard runs actions; viewers cannot', (
      tester,
    ) async {
      setSize(tester, const Size(1400, 900));
      final board = Board(FakeSource());
      await board.refresh();
      final buttons = FakeButtons();
      final views = Views([
        CameraView(
          name: 'Site',
          columns: 2,
          cells: [1, null, null, null],
          panels: {3: const TilePanel(kind: PanelKind.buttons)},
        ),
      ]);
      await tester.pumpWidget(
        app(board, views, admin, actions: VmsActions(buttons: buttons)),
      );
      await tester.pumpAndSettle();
      expect(find.text('Lockdown'), findsOneWidget);
      await tester.tap(find.text('Open barrier'));
      await tester.pumpAndSettle();
      expect(buttons.pressed, ['2@1']);

      await tester.pumpWidget(
        app(board, views, viewer, actions: VmsActions(buttons: buttons)),
      );
      await tester.pumpAndSettle();
      await tester.tap(find.text('Lockdown'), warnIfMissed: false);
      await tester.pumpAndSettle();
      expect(buttons.pressed, ['2@1']);
      board.dispose();
    });

    testWidgets('Trigger action replaces Raise an alarm on tiles', (
      tester,
    ) async {
      setSize(tester, const Size(1600, 1000));
      final src = TileFake();
      final board = Board(src);
      await board.refresh();
      final buttons = FakeButtons();
      await tester.pumpWidget(
        app(
          board,
          Views.starter([1]),
          admin,
          actions: VmsActions(
            buttons: buttons,
            video: (c, s, f) => Text('tile:${s.path}'),
          ),
        ),
      );
      await tester.pumpAndSettle();
      expect(find.byTooltip('Raise an alarm'), findsNothing);
      await tester.tap(find.byTooltip('Trigger action'));
      await tester.pump(kDoubleTapTimeout);
      await tester.pumpAndSettle();
      // Site-wide buttons and this camera's, not other cameras'.
      expect(find.text('Lockdown'), findsOneWidget);
      expect(find.text('Open barrier'), findsOneWidget);
      expect(find.text('Yard lights'), findsNothing);
      await tester.tap(find.text('Lockdown'));
      await tester.pumpAndSettle();
      expect(buttons.pressed, ['1@1']);
      board.dispose();
    });
  });
}
