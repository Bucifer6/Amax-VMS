import 'package:flutter/gestures.dart' show kDoubleTapTimeout;
import 'package:amax_vms/state/views.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'shell_test.dart'
    show admin, app, hoverOver, setSize, setUpBoard, videoActions;

void main() {
  testWidgets('a tile tours cameras and replays the last 30 seconds', (
    tester,
  ) async {
    setSize(tester, const Size(1400, 900));
    final (board, _, _) = await setUpBoard();
    final views = Views([
      CameraView(name: 'View', columns: 1, cells: [1]),
    ]);
    String? replayed;
    await tester.pumpWidget(
      app(
        board,
        views,
        admin,
        actions: videoActions(onRecordings: (s) => replayed = s),
      ),
    );
    await tester.pumpAndSettle();

    await hoverOver(tester, find.byTooltip('Tile options for Front'));
    await tester.tap(find.byTooltip('Tile options for Front'));
    // A tile opens full size on a double tap, so a single tap waits.
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Camera tour'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Add a camera'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Yard').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Start tour'));
    await tester.pumpAndSettle();
    expect(views.current.tours[0]!.cameras, [1, 2]);
    expect(find.text('Tour 1/2'), findsOneWidget);

    await tester.pump(const Duration(seconds: 11));
    expect(find.text('Tour 2/2'), findsOneWidget);
    expect(find.byTooltip('Tile options for Yard'), findsOneWidget);

    await tester.tap(find.byTooltip('Hold this camera'));
    await tester.pump(const Duration(seconds: 30));
    expect(find.text('Tour 2/2'), findsOneWidget, reason: 'held');

    await hoverOver(tester, find.byTooltip('Tile options for Yard'));
    await tester.tap(find.byTooltip('Tile options for Yard'));
    // A tile opens full size on a double tap, so a single tap waits.
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Replay last 30 seconds'));
    await tester.pumpAndSettle();
    expect(replayed, startsWith('cam2_hi@'));

    await hoverOver(tester, find.byTooltip('Tile options for Yard'));
    await tester.tap(find.byTooltip('Tile options for Yard'));
    // A tile opens full size on a double tap, so a single tap waits.
    await tester.pump(kDoubleTapTimeout);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Change camera tour'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Stop tour'));
    await tester.pumpAndSettle();
    expect(views.current.tours, isEmpty);
    expect(find.textContaining('Tour '), findsNothing);
    board.dispose();
  });
}
