import 'dart:io';

import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/screens/live.dart' show ViewGrid;
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/ui/theme.dart';
import 'package:amax_vms/ui/widgets.dart';
import 'package:amax_vms/windows/monitor_app.dart';
import 'package:amax_vms/windows/monitors.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:material_ui/material_ui.dart';
import 'package:shared_preferences/shared_preferences.dart';
import 'package:shared_preferences_platform_interface/shared_preferences_platform_interface.dart';

import 'board_test.dart' show FakeSource;
import 'maps_test.dart' show FakeMaps;
import 'shell_test.dart' show admin, setSize;

void main() {
  late Directory dir;
  setUp(() {
    dir = Directory.systemTemp.createTempSync('monitors');
    MonitorPlace.folder = () async => dir;
  });
  tearDown(() => dir.deleteSync(recursive: true));

  test('a new window is told its view and the signed-in servers', () {
    const args = MonitorArgs(
      id: 'w1',
      view: 'Car parks',
      servers: [
        MonitorTicket(
          entry: ServerEntry(
            slot: 2,
            name: 'Depot',
            address: '10.0.0.2',
            fingerprint: 'ab',
          ),
          token: 't0k',
          user: User(id: 3, username: 'john', role: 'operator'),
        ),
      ],
    );
    final back = MonitorArgs.decode(args.encode())!;
    expect(back.id, 'w1');
    expect(back.view, 'Car parks');
    final t = back.servers.single;
    expect(t.entry.slot, 2);
    expect(t.entry.label, 'Depot');
    expect(t.entry.fingerprint, 'ab');
    expect(t.token, 't0k');
    expect(t.user.role, 'operator');
  });

  test('the main window has no monitor arguments', () {
    expect(MonitorArgs.decode(''), isNull);
    expect(MonitorArgs.decode('{"kind":"other"}'), isNull);
    expect(MonitorArgs.decode('not json'), isNull);
  });

  test('a window remembers where it was and what it showed', () async {
    SharedPreferences.setMockInitialValues({});
    await const MonitorPlace(id: 'a', view: 'Lobby').save();
    await const MonitorPlace(
      id: 'b',
      view: 'Yard',
      bounds: Rect.fromLTWH(1920, 0, 1920, 1080),
      fullScreen: true,
    ).save();
    final all = await MonitorPlace.all();
    expect(all.map((p) => p.id), unorderedEquals(['a', 'b']));
    final b = all.firstWhere((p) => p.id == 'b');
    expect(b.bounds, const Rect.fromLTWH(1920, 0, 1920, 1080));
    expect(b.fullScreen, isTrue);
    await b.forget();
    expect((await MonitorPlace.all()).single.view, 'Lobby');
  });

  test(
    'each window keeps its place in its own file, not the settings',
    () async {
      SharedPreferences.setMockInitialValues({'views.10.0.0.2:7443': 'mine'});
      await const MonitorPlace(id: 'a', view: 'Lobby').save();
      await const MonitorPlace(id: 'b', view: 'Yard').save();
      final p = await SharedPreferences.getInstance();
      expect(p.getKeys(), {'views.10.0.0.2:7443'});
      expect(File('${dir.path}/a.json').existsSync(), isTrue);
      expect((await MonitorPlace.load('b'))!.view, 'Yard');
      expect(await MonitorPlace.load('../x'), isNull);
    },
  );

  test('places an older version kept in the settings move to files', () async {
    SharedPreferences.setMockInitialValues({
      'monitor.old1': '{"view":"Gate","full_screen":true}',
      'views.x': 'kept',
    });
    final all = await MonitorPlace.all();
    expect(all.single.id, 'old1');
    expect(all.single.fullScreen, isTrue);
    final p = await SharedPreferences.getInstance();
    expect(p.getKeys(), {'views.x'});
    expect((await MonitorPlace.all()).single.view, 'Gate');
  });

  test('an extra window changes settings in memory only', () async {
    SharedPreferences.setMockInitialValues({'views.x': 'from main'});
    final shared = SharedPreferencesStorePlatform.instance;
    await keepSettingsInMemory();
    final p = await SharedPreferences.getInstance();
    expect(p.getString('views.x'), 'from main');
    await p.setString('views.x', 'from a window');
    await p.setBool('live.analytics_boxes', false);
    await p.reload();
    expect(p.getString('views.x'), 'from a window');
    // What the main window wrote stays as it was.
    final kept = await shared.getAll();
    expect(kept['flutter.views.x'], 'from main');
    expect(kept.containsKey('flutter.live.analytics_boxes'), isFalse);
  });

  testWidgets('an extra window shows map panels and replays', (tester) async {
    setSize(tester, const Size(1400, 900));
    final board = Board(FakeSource());
    await board.refresh();
    final views = Views([
      CameraView(name: 'Wall', columns: 2, cells: [1, null, null, null]),
    ])..setPanel(1, const TilePanel(kind: PanelKind.map));
    String? replayed;
    await tester.pumpWidget(
      MaterialApp(
        theme: buildTheme(Brightness.dark),
        home: Scaffold(
          body: MonitorWall(
            board: board,
            views: views,
            user: admin,
            maps: FakeMaps(),
            actions: VmsActions(
              video: (c, s, f) => Text('tile:${s.path}'),
              recordings: (context, camera, stream, {at}) =>
                  replayed = '${stream.path} ${at != null}',
            ),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.text('Maps are not available'), findsNothing);
    final grid = tester.widget<ViewGrid>(find.byType(ViewGrid));
    grid.onReplay!(1);
    expect(replayed, 'cam1_hi true');
    board.dispose();
  });
}
