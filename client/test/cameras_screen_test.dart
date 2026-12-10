import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

void main() {
  testWidgets('tiles play the small stream; opening one plays the best', (
    tester,
  ) async {
    String? opened;
    final board = Board(FakeSource());
    await board.refresh();
    await tester.pumpWidget(
      MaterialApp(
        home: CamerasScreen(
          board: board,
          user: const User(id: 1, username: 'john', role: 'admin'),
          onLogout: () {},
          onRecordings: (context, camera, stream) => opened = stream.path,
          videoBuilder: (context, stream, full) =>
              Text('${full ? 'full' : 'tile'}:${stream.path}'),
        ),
      ),
    );
    expect(find.text('tile:cam1_lo'), findsOneWidget);
    // Camera 2 is offline, so its tile shows the offline icon, not video.
    expect(find.text('tile:cam2_hi'), findsNothing);
    expect(find.byIcon(Icons.videocam_off), findsOneWidget);

    await tester.tap(find.text('Front'));
    await tester.pumpAndSettle();
    expect(find.text('full:cam1_hi'), findsOneWidget);
    expect(find.text('H264 2048x1536'), findsOneWidget);
    await tester.tap(find.text('Recordings'));
    expect(opened, 'cam1_hi');
    board.dispose();
  });
}
