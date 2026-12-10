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

  testWidgets('only admins can add and remove cameras', (tester) async {
    final board = Board(FakeSource());
    await board.refresh();
    int? removed;
    Widget screen(String role) => MaterialApp(
      home: CamerasScreen(
        board: board,
        user: User(id: 1, username: 'u', role: role),
        onLogout: () {},
        onAddCamera: (_) {},
        onRemoveCamera: (cam) async => removed = cam.id,
      ),
    );

    await tester.pumpWidget(screen('viewer'));
    expect(find.text('Add camera'), findsNothing);
    await tester.tap(find.text('Front'));
    await tester.pumpAndSettle();
    expect(find.byTooltip('More'), findsNothing);
    await tester.pageBack();
    await tester.pumpAndSettle();

    await tester.pumpWidget(screen('admin'));
    await tester.pumpAndSettle();
    expect(find.text('Add camera'), findsOneWidget);
    await tester.tap(find.text('Front'));
    await tester.pumpAndSettle();
    await tester.tap(find.byTooltip('More'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Remove camera'));
    await tester.pumpAndSettle();
    expect(find.text('Remove Front?'), findsOneWidget);
    await tester.tap(find.text('Remove'));
    await tester.pumpAndSettle();
    expect(removed, 1);
    board.dispose();
  });
}
