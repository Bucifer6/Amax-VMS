import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/servers.dart';
import 'package:amax_vms/state/sessions.dart';
import 'package:amax_vms/state/views.dart';
import 'package:amax_vms/workspace.dart';
import 'package:flutter_test/flutter_test.dart';

import 'board_test.dart' show FakeSource;
import 'fleet_test.dart' show SiteSource;

Session session(int slot, String address, Uri base) => Session(
  ServerEntry(slot: slot, address: address),
  ApiClient(base),
  const User(id: 1, username: 'john', role: 'operator'),
);

/// A server whose camera list can fail.
class FlakySource extends FakeSource {
  bool down = false;

  @override
  Future<List<Camera>> cameras() async {
    if (down) throw const ApiException(0, 'Cannot reach the server.');
    return super.cameras();
  }
}

void main() {
  group('views are kept', () {
    test('by server address on its own network', () {
      final s = session(0, '10.0.0.2', Uri.parse('https://10.0.0.2:7443'));
      expect(viewStoreAddress([s]), '10.0.0.2:7443');
    });

    test('by site through a relay, whatever the local port', () {
      const address = 'relay.example.com/0123456789abcdef0123';
      final a = session(0, address, Uri.parse('https://127.0.0.1:50123'));
      final b = session(0, address, Uri.parse('https://127.0.0.1:61234'));
      expect(viewStoreAddress([a]), 'relay.0123456789abcdef0123');
      expect(viewStoreAddress([b]), viewStoreAddress([a]));
    });

    test('apart from each server\'s own when servers are shown together', () {
      final a = session(1, '10.0.0.2', Uri.parse('https://10.0.0.2:7443'));
      final b = session(4, '10.0.0.3', Uri.parse('https://10.0.0.3:7443'));
      expect(viewStoreAddress([a, b]), 'fleet.1');
    });
  });

  test('a server that is down keeps its cameras in the views', () async {
    final a = SiteSource('A');
    final b = SiteSource('B');
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: a),
        (slot: 3, name: 'Depot', source: b),
      ]),
    );
    final far = 3 * siteStride + 1;
    b.down = true;
    final board = Board(fleet);
    await board.start();
    final views = Views([
      CameraView(name: 'Both', columns: 2, cells: [1, far, null, null]),
    ]);
    keepViewsInStep(board, views, fleet: fleet);
    expect(views.current.cells, [1, far, null, null]);
    // Still down at the next refresh.
    await board.refresh();
    expect(views.current.cells, [1, far, null, null]);
    // Back, without camera 1: only that one goes.
    b.down = false;
    b.cams = b.cams.where((c) => c.id != 1).toList();
    await board.refresh();
    expect(views.current.cells, [1, null, null, null]);
    board.dispose();
  });

  test('nothing is taken out when the camera list did not load', () async {
    final src = FlakySource()..down = true;
    final board = Board(src);
    await board.start();
    expect(board.error, isNotNull);
    final views = Views([
      CameraView(name: 'Site', columns: 2, cells: [1, 2, null, null]),
    ]);
    keepViewsInStep(board, views);
    expect(views.current.cells, [1, 2, null, null]);
    src
      ..down = false
      ..cams = src.cams.where((c) => c.id == 2).toList();
    await board.refresh();
    expect(views.current.cells, [null, 2, null, null]);
    board.dispose();
  });

  test('views are pruned when cameras load, not on every event', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    var saves = 0;
    final views = Views([
      CameraView(name: 'Site', columns: 2, cells: [1, 2, 9, null]),
    ], onSave: (_) => saves++);
    keepViewsInStep(board, views);
    expect(views.current.cells, [1, 2, null, null]);
    expect(saves, 1);
    views.current.cells[3] = 9; // as if placed while it was still there
    board.apply(
      VmsEvent(
        id: 'x',
        type: 'camera.offline',
        at: DateTime.now(),
        cameraId: 1,
      ),
    );
    expect(views.current.cells[3], 9, reason: 'no camera list loaded');
    await board.refresh();
    expect(views.current.cells[3], isNull);
    board.dispose();
  });
}
