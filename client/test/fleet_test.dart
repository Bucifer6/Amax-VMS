import 'dart:async';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/groups.dart';
import 'package:flutter_test/flutter_test.dart';

import 'board_test.dart' show FakeSource, alarmEv;

/// A server with tile actions, PTZ, action buttons and bookmarks,
/// recording which ids it was asked about.
class SiteSource extends FakeSource
    implements TileActionSource, PtzSource, ActionSource, BookmarkSource {
  SiteSource(String prefix) {
    cams = [
      Camera(
        id: 1,
        name: '$prefix door',
        manufacturer: 'Axis',
        model: 'M',
        streams: const [],
        group: 'Ground',
      ),
      Camera(
        id: 2,
        name: '$prefix yard',
        manufacturer: 'Axis',
        model: 'M',
        streams: const [],
      ),
    ];
  }

  final asked = <String>[];
  bool down = false;

  @override
  Future<List<Camera>> cameras() async {
    if (down) throw const ApiException(0, 'Cannot reach the server.');
    return super.cameras();
  }

  @override
  Future<DateTime?> recordNow(int cameraId, int minutes) async {
    asked.add('record $cameraId');
    return DateTime(2030);
  }

  @override
  Future<void> stopRecordNow(int cameraId) async => asked.add('stop $cameraId');

  @override
  Future<Map<int, DateTime>> manualRecordings() async => {2: DateTime(2030)};

  @override
  Future<Alarm> raiseAlarm(int cameraId, {String note = ''}) async =>
      Alarm(id: 7, cameraId: cameraId, kind: 'manual', started: DateTime(2026));

  @override
  Future<PtzInfo> ptzInfo(int cameraId) async {
    asked.add('ptz $cameraId');
    return const PtzInfo(supported: true);
  }

  @override
  Future<List<ActionButton>> buttons() async => const [
    ActionButton(id: 4, name: 'Open gate', cameras: [2]),
    ActionButton(id: 5, name: 'Lock down'),
  ];

  @override
  Future<void> pressButton(int id, {int cameraId = 0}) async =>
      asked.add('press $id on $cameraId');

  /// Bookmarks kept on this server, in its own ids.
  List<Bookmark> marks = const [];

  @override
  Future<List<Bookmark>> bookmarks({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    String query = '',
    int limit = 200,
  }) async {
    asked.add('bookmarks ${cameraId ?? 'all'}');
    return [
      for (final m in marks)
        if (cameraId == null || m.cameraId == cameraId) m,
    ];
  }

  @override
  Future<Bookmark> addBookmark(
    int cameraId,
    DateTime start,
    String note, {
    DateTime? end,
  }) async {
    asked.add('bookmark $cameraId');
    return Bookmark(id: 9, cameraId: cameraId, start: start, note: note);
  }

  @override
  Future<void> deleteBookmark(int id) async => asked.add('unmark $id');

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

void main() {
  late SiteSource a;
  late SiteSource b;
  late FleetSource fleet;

  setUp(() {
    a = SiteSource('A');
    b = SiteSource('B');
    fleet = FleetSource(
      fleetSites([
        (slot: 3, name: 'Depot', source: b),
        (slot: 0, name: 'Head office', source: a),
      ]),
      retryAfter: const Duration(milliseconds: 50),
    );
  });

  test('the lowest slot is home and keeps its ids', () {
    expect(fleet.home.name, 'Head office');
    expect(fleet.home.offset, 0);
    expect(fleet.sites[1].offset, 3 * siteStride);
    expect(fleet.siteOf(2).name, 'Head office');
    expect(fleet.siteOf(3 * siteStride + 2).name, 'Depot');
    expect(
      () => fleet.siteOf(9 * siteStride + 1),
      throwsA(isA<ApiException>()),
    );
  });

  test(
    'cameras from both servers, under their server, with their own ids',
    () async {
      final cams = await fleet.cameras();
      expect(
        [for (final c in cams) c.id],
        [1, 2, 3 * siteStride + 1, 3 * siteStride + 2],
      );
      expect(cams.first.site, 'Head office');
      expect(cams[2].site, 'Depot');
      expect(cams[2].name, 'B door');
      expect(treePath(cams[2].site, cams[2].group), 'Depot/Ground');
      expect(treePath(cams[3].site, cams[3].group), 'Depot');
    },
  );

  test(
    'media and status keep each server\'s paths, with app-wide ids',
    () async {
      final m = await fleet.mediaInfo();
      final far = m.tileStream(3 * siteStride + 1);
      expect(far?.path, 'cam1_lo');
      expect(fleet.sites[1].localStream(far!).cameraId, 1);
      expect(fleet.sites[1].media.streams, isNotEmpty);
      final st = await fleet.status();
      expect(st.streams.where((s) => s.online).map((s) => s.cameraId), [
        1,
        3 * siteStride + 1,
      ]);
    },
  );

  test('a server that is down is left out and marked', () async {
    b.down = true;
    final cams = await fleet.cameras();
    expect(cams.length, 2);
    expect(fleet.sites[1].error, isNotNull);
    b.down = false;
    await fleet.cameras();
    expect(fleet.sites[1].error, isNull);
  });

  test('when every server is down the error comes through', () async {
    a.down = true;
    b.down = true;
    await expectLater(fleet.cameras(), throwsA(isA<ApiException>()));
  });

  test('calls about a camera go to its server with its own id', () async {
    await fleet.recordNow(3 * siteStride + 2, 5);
    await fleet.ptzInfo(1);
    expect(b.asked, ['record 2']);
    expect(a.asked, ['ptz 1']);
    final raised = await fleet.raiseAlarm(3 * siteStride + 1);
    expect(raised.cameraId, 3 * siteStride + 1);
    expect(raised.id, 3 * siteStride + 7);
    final manual = await fleet.manualRecordings();
    expect(manual.keys, unorderedEquals([2, 3 * siteStride + 2]));
  });

  test('action buttons are pressed on their own server', () async {
    final list = await fleet.buttons();
    expect(
      [for (final x in list) x.name],
      ['Open gate', 'Lock down', 'Depot: Open gate', 'Depot: Lock down'],
    );
    final gate = list[2];
    expect(gate.id, 3 * siteStride + 4);
    expect(gate.cameras, [3 * siteStride + 2]);
    // On a tile of the depot's yard camera.
    await fleet.pressButton(gate.id, cameraId: 3 * siteStride + 2);
    expect(b.asked, ['press 4 on 2']);
    expect(a.asked, isEmpty);
    // The head office's site-wide button, on that same tile, runs without
    // a camera: the head office cannot act on the depot's cameras.
    await fleet.pressButton(5, cameraId: 3 * siteStride + 2);
    await fleet.pressButton(5, cameraId: 1);
    expect(a.asked, ['press 5 on 0', 'press 5 on 1']);
  });

  test('alarms merge newest first and acknowledge on their server', () async {
    a.alarmList = [
      Alarm(id: 1, cameraId: 1, kind: 'tamper', started: DateTime(2026, 1, 1)),
    ];
    b.alarmList = [
      Alarm(id: 1, cameraId: 2, kind: 'input', started: DateTime(2026, 1, 2)),
    ];
    final all = await fleet.alarms();
    expect([for (final x in all) x.id], [3 * siteStride + 1, 1]);
    expect(all.first.cameraId, 3 * siteStride + 2);
    final one = await fleet.alarms(cameraId: 3 * siteStride + 2);
    expect(one.single.id, 3 * siteStride + 1);
    final acked = await fleet.acknowledge(3 * siteStride + 1);
    expect(b.acked, [1]);
    expect(a.acked, isEmpty);
    expect(acked.id, 3 * siteStride + 1);
  });

  test('bookmarks merge newest first and change on their server', () async {
    a.marks = [
      Bookmark(id: 1, cameraId: 1, start: DateTime(2026, 1, 1), note: 'Van'),
    ];
    b.marks = [
      Bookmark(id: 1, cameraId: 2, start: DateTime(2026, 1, 2), note: 'Gate'),
    ];
    final all = await fleet.bookmarks();
    expect([for (final x in all) x.id], [3 * siteStride + 1, 1]);
    expect(all.first.cameraId, 3 * siteStride + 2);
    expect(all.first.note, 'Gate');
    expect((await fleet.bookmarks(limit: 1)).single.note, 'Gate');
    // A camera's bookmarks come from its own server, asked in its own ids.
    a.asked.clear();
    b.asked.clear();
    final one = await fleet.bookmarks(cameraId: 3 * siteStride + 2);
    expect(one.single.id, 3 * siteStride + 1);
    expect(b.asked, ['bookmarks 2']);
    expect(a.asked, isEmpty);
    final added = await fleet.addBookmark(
      3 * siteStride + 2,
      DateTime(2026, 1, 3),
      'Parcel',
    );
    expect(b.asked.last, 'bookmark 2');
    expect(added.id, 3 * siteStride + 9);
    expect(added.cameraId, 3 * siteStride + 2);
    await fleet.deleteBookmark(3 * siteStride + 1);
    expect(b.asked.last, 'unmark 1');
    expect(a.asked, isEmpty);
  });

  test(
    'a board over the fleet shows both servers\' alarms and events',
    () async {
      final board = Board(fleet);
      await board.start();
      expect(board.tiles.length, 4);
      b.feed.add(alarmEv('alarm.started', 2, 9, 'tamper'));
      a.feed.add(alarmEv('alarm.started', 2, 9, 'tamper'));
      await Future<void>.delayed(Duration.zero);
      expect(board.alarm(3 * siteStride + 9)?.cameraId, 3 * siteStride + 2);
      expect(board.alarm(9)?.cameraId, 2);
      expect(board.tile(3 * siteStride + 2)!.alarms, 1);
      expect(board.tile(2)!.alarms, 1);
      // Map changes from other servers do not reach the home server's maps.
      final maps = board.mapsVersion;
      b.feed.add(VmsEvent(id: 'm', type: 'map.changed', at: DateTime.now()));
      await Future<void>.delayed(Duration.zero);
      expect(board.mapsVersion, maps);
      a.feed.add(VmsEvent(id: 'm', type: 'map.changed', at: DateTime.now()));
      await Future<void>.delayed(Duration.zero);
      expect(board.mapsVersion, maps + 1);
      board.dispose();
    },
  );

  test(
    'one server\'s media server stopping leaves the others\' video on',
    () async {
      Board.mediaSettle = const Duration(milliseconds: 40);
      addTearDown(() => Board.mediaSettle = const Duration(seconds: 20));
      const depot = 3 * siteStride;
      StreamStatus stream(int id, bool on) => StreamStatus(
        cameraId: id,
        role: 'hi',
        online: on,
        recording: on,
        viewers: 0,
      );
      a.st = ServerStatus(available: true, streams: [stream(1, true)]);
      b.st = ServerStatus(available: true, streams: [stream(1, true)]);
      final board = Board(fleet);
      await board.start();
      VmsEvent media(String type) =>
          VmsEvent(id: type, type: type, at: DateTime.now(), data: const {});
      expect(board.tile(1)!.online, isTrue);
      expect(board.tile(depot + 1)!.online, isTrue);

      // The depot's media server stops; as its server does, the depot then
      // reports every stream off.
      b.st = ServerStatus(available: true, streams: [stream(1, false)]);
      b.feed.add(media('media.down'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tile(depot + 1)!.online, isFalse);
      expect(board.tile(depot + 1)!.recording, isFalse);
      expect(
        board.tile(1)!.online,
        isTrue,
        reason: 'head office still streams',
      );
      expect(board.tile(1)!.recording, isTrue);

      // Head office's own stops and comes back; the depot stopping again
      // while head office's cameras reconnect doesn't lose their re-read.
      a.feed.add(media('media.down'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tile(1)!.online, isFalse);
      a.feed.add(media('media.up'));
      await Future<void>.delayed(Duration.zero);
      b.feed.add(media('media.down'));
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(board.tile(1)!.online, isTrue);
      expect(board.tile(depot + 1)!.online, isFalse);
      board.dispose();
    },
  );

  test('media events say which server sent them', () {
    final at = DateTime.now();
    final down = VmsEvent(id: 'd', type: 'media.down', at: at);
    expect(fleet.event(fleet.home, down)!.data[mediaSiteKey], 0);
    final far = fleet.event(fleet.sites[1], down)!;
    expect(far.data[mediaSiteKey], 3 * siteStride);
    expect(far.cameraId, 0);
    expect(far.id, '3:d');
    // Other events from home pass through as they are.
    final other = VmsEvent(id: 'o', type: 'camera.online', at: at);
    expect(identical(fleet.event(fleet.home, other), other), isTrue);
  });

  test(
    'live events end while a server is down, so the board retries it',
    () async {
      b.down = true;
      await fleet.cameras();
      final done = Completer<void>();
      fleet.events().listen((_) {}, onDone: done.complete);
      await done.future.timeout(const Duration(seconds: 2));
    },
  );

  test('live events fail when any server drops', () async {
    await fleet.cameras();
    final failed = Completer<Object>();
    fleet.events().listen((_) {}, onError: failed.complete);
    b.feed.addError(const ApiException(0, 'gone'));
    expect(
      await failed.future.timeout(const Duration(seconds: 2)),
      isA<ApiException>(),
    );
  });
}
