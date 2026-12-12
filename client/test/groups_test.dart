import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/cameras.dart';
import 'package:amax_vms/screens/shell.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/groups.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';

import 'board_test.dart' show FakeSource;

Camera cam(int id, String name, String group) => Camera(
  id: id,
  name: name,
  manufacturer: 'Axis',
  model: 'M',
  streams: const [],
  group: group,
);

Future<Board> groupedBoard() async {
  final src = FakeSource()
    ..cams = [
      cam(1, 'Front', 'Head office'),
      cam(2, 'Yard', ''),
      cam(3, 'Barrier', 'Head office/Car park'),
      cam(4, 'Bay 2', 'Head office/Car park'),
    ];
  final b = Board(src);
  await b.refresh();
  return b;
}

void main() {
  test('groups sort by path with ungrouped cameras last', () async {
    final b = await groupedBoard();
    final g = groupTiles(b.tiles);
    expect(g.map((x) => x.path), ['Head office', 'Head office/Car park', '']);
    expect(g[1].label, 'Head office › Car park');
    expect(g[1].tiles.map((t) => t.name), ['Barrier', 'Bay 2']);
    expect(g[2].label, 'Other cameras');
    expect(groupPaths(b.tiles), ['Head office', 'Head office/Car park']);
    b.dispose();
  });

  test('showAll fits the cameras in the smallest grid', () {
    final v = Views.starter([1]);
    v.showAll([3, 4, 5]);
    expect(v.current.columns, 2);
    expect(v.current.cells, [3, 4, 5, null]);
    v.showAll(List.generate(20, (i) => i + 1));
    expect(v.current.columns, 4);
    expect(v.current.cells.length, 16);
  });

  testWidgets('desktop list shows groups; Show all fills the view', (
    tester,
  ) async {
    tester.view.physicalSize = const Size(1400, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    final board = await groupedBoard();
    final views = Views.starter([1]);
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.light),
        home: HomeShell(
          board: board,
          views: views,
          user: const User(id: 1, username: 'john', role: 'admin'),
          theme: ThemeChoice(),
          onLogout: () {},
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Head office › Car park (2)'), findsOneWidget);
    expect(find.text('Other cameras (1)'), findsOneWidget);

    await tester.tap(find.text('Show all').at(1));
    await tester.pumpAndSettle();
    expect(views.current.cells, [3, 4, null, null]);

    // Collapsing a group hides its cameras.
    await tester.tap(find.text('Head office › Car park (2)'));
    await tester.pumpAndSettle();
    expect(find.widgetWithText(ListTile, 'Barrier'), findsNothing);
    board.dispose();
  });

  testWidgets('edit dialog can record the main stream only', (tester) async {
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) =>
                  const EditCameraDialog(name: 'Gate', group: '', groups: []),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    final box = find.byKey(const ValueKey('main-stream-only'));
    await tester.ensureVisible(box);
    await tester.tap(box);
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('Save camera'));
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result?.mainStreamOnly, isTrue);
    expect(result?.recordingOff, isFalse);
  });

  testWidgets('edit dialog returns the cleaned name and group', (tester) async {
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) => const EditCameraDialog(
                name: 'Gate',
                group: '',
                groups: ['Head office'],
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.widgetWithText(TextField, 'Name'),
      ' North gate ',
    );
    await tester.enterText(
      find.widgetWithText(TextField, 'Group (optional)'),
      'Head office / Gate house',
    );
    // Close the suggestions, as tapping elsewhere would.
    FocusManager.instance.primaryFocus?.unfocus();
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result, (
      name: 'North gate',
      group: 'Head office/Gate house',
      location: null,
      recordingOff: false,
      mainStreamOnly: false,
      recordMode: '',
      preEventSeconds: 0,
      postEventSeconds: 0,
      retentionDays: 0,
      keepAllDays: 0,
      recordSchedule: null,
      analytics: null,
      recordTemplate: '',
      privacy: null,
      copyTo: const <int>[],
    ));
  });

  testWidgets('edit dialog turns recording off and sets retention', (
    tester,
  ) async {
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) => const EditCameraDialog(
                name: 'Gate',
                group: '',
                groups: [],
                defaultRetentionDays: 30,
              ),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Server default (30 days)'), findsOneWidget);
    await tester.tap(find.text('Record'));
    await tester.pumpAndSettle();
    expect(find.text('Not recording; live video still works'), findsOneWidget);
    await tester.tap(find.text('Server default (30 days)'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('1 week').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('For the whole time'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('For 2 days, then only events').last);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result?.recordingOff, isTrue);
    expect(result?.retentionDays, 7);
    expect(result?.keepAllDays, 2);
  });

  testWidgets('edit dialog sets a recording schedule', (tester) async {
    tester.view.physicalSize = const Size(900, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    CameraEdit? result;
    await tester.pumpWidget(
      MaterialApp(
        home: Builder(
          builder: (context) => TextButton(
            onPressed: () async => result = await showDialog<CameraEdit>(
              context: context,
              builder: (_) =>
                  const EditCameraDialog(name: 'Gate', group: '', groups: []),
            ),
            child: const Text('open'),
          ),
        ),
      ),
    );
    await tester.tap(find.text('open'));
    await tester.pumpAndSettle();
    expect(find.text('Recording all the time, all week'), findsOneWidget);
    await tester.tap(find.text('Only at set times'));
    await tester.pumpAndSettle();
    // Weeknights by default; add Saturday.
    expect(
      find.text('Recording all the time, Mon Tue Wed Thu Fri 18:00–07:00'),
      findsOneWidget,
    );
    await tester.tap(find.widgetWithText(FilterChip, 'Sat'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save camera'));
    await tester.pumpAndSettle();
    expect(result?.recordingOff, isFalse);
    expect(result?.recordSchedule?.days, [1, 2, 3, 4, 5, 6]);
    expect(result?.recordSchedule?.from, '18:00');
    expect(result?.recordSchedule?.to, '07:00');
  });
}
