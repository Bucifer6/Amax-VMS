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

  group('a fleet server that is not signed in', () {
    // Head office (slot 0) and Depot (slot 2) signed in; Annex (slot 1)
    // was in the fleet too, and the views hold one camera of each.
    final mid = 1 * siteStride + 1, far = 2 * siteStride + 1;
    const head = ServerEntry(slot: 0, address: '10.0.0.1');
    const annex = ServerEntry(slot: 1, name: 'Annex', address: '10.0.0.2');
    const depot = ServerEntry(slot: 2, name: 'Depot', address: '10.0.0.3');

    Future<(Board, Views, FleetSource, List<String>)> open() async {
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: SiteSource('A')),
          (slot: 2, name: 'Depot', source: SiteSource('C')),
        ]),
      );
      final board = Board(fleet);
      addTearDown(board.dispose);
      await board.start();
      final saves = <String>[];
      final views = Views([
        CameraView(name: 'All sites', columns: 2, cells: [1, mid, far, null]),
      ], onSave: (v) async => saves.add(v));
      return (board, views, fleet, saves);
    }

    test('keeps its cameras in the views while it is in the list', () async {
      final (board, views, fleet, saves) = await open();
      // Its sign-in ended, or the user signed out of it: the same views
      // open with the other two.
      keepViewsInStep(board, views, fleet: fleet, savedSlots: {0, 1, 2});
      expect(views.current.cells, [1, mid, far, null]);
      expect(saves, isEmpty);
      // And at every later refresh.
      await board.refresh();
      expect(views.current.cells, [1, mid, far, null]);
      expect(saves, isEmpty);
    });

    test('loses its cameras from the views once removed', () async {
      final (board, views, fleet, saves) = await open();
      keepViewsInStep(board, views, fleet: fleet, savedSlots: {0, 2});
      expect(views.current.cells, [1, null, far, null]);
      expect(saves, hasLength(1));
    });

    test('keeps its cameras when the list is not known', () async {
      // As in an extra monitor window.
      final (board, views, fleet, saves) = await open();
      keepViewsInStep(board, views, fleet: fleet);
      expect(views.current.cells, [1, mid, far, null]);
      expect(saves, isEmpty);
    });

    test('names the server on its tiles', () async {
      final (_, _, fleet, _) = await open();
      final saved = [head, annex, depot];
      expect(missingCameraText(mid, fleet, saved), 'Not signed in to Annex');
      // Cameras of servers signed in, or removed, have no such note.
      expect(missingCameraText(far + 5, fleet, saved), isNull);
      expect(missingCameraText(7, fleet, saved), isNull);
      expect(missingCameraText(mid, fleet, [head, depot]), isNull);
      expect(missingCameraText(mid, null, saved), isNull);
    });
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
