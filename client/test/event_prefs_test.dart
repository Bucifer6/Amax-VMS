import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/event_dock.dart';
import 'package:amax_vms/screens/event_prefs.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart';

void main() {
  testWidgets('event monitor hides what the operator did not choose', (
    tester,
  ) async {
    final src = FakeSource()
      ..alarmList = [
        Alarm(id: 1, cameraId: 1, kind: 'motion', started: DateTime.now()),
        Alarm(id: 2, cameraId: 1, kind: 'person', started: DateTime.now()),
      ];
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: Scaffold(
          body: ListenableBuilder(
            listenable: board,
            builder: (_, _) => EventDock(
              board: board,
              actions: const VmsActions(),
              openAlarms: () {},
              close: () {},
            ),
          ),
        ),
      ),
    );
    expect(find.text('Person'), findsOneWidget);
    expect(find.text('Motion'), findsNothing);
    expect(find.text('1 hidden by your choices'), findsOneWidget);
    await tester.tap(find.text('Show'));
    await tester.pump();
    expect(find.text('Motion'), findsOneWidget);
    board.dispose();
  });

  testWidgets('operators choose and save their events', (tester) async {
    tester.view.physicalSize = const Size(1200, 2400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final src = PrefsSource();
    final board = Board(src);
    await board.refresh();
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: MyEventPrefsPage(board: board),
      ),
    );
    expect(find.textContaining('Your role'), findsOneWidget);
    // Turn person detections into pop-ups.
    final row = find.ancestor(
      of: find.text('Person'),
      matching: find.byType(Row),
    );
    await tester.tap(
      find.descendant(of: row.first, matching: find.text('Pop up')),
    );
    await tester.pump();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();
    expect(src.saved!.levelFor('person'), EventLevel.popup);
    expect(board.prefsOrigin, PrefsOrigin.mine);
    expect(find.text('Reset to default'), findsOneWidget);
    board.dispose();
  });
}
