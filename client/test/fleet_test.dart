import 'dart:async';
import 'dart:typed_data';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/fleet.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:amax_vms/state/groups.dart';
import 'package:flutter_test/flutter_test.dart';

import 'board_test.dart' show FakeSource, alarmEv, ev;

/// A server with tile actions, PTZ, action buttons and bookmarks,
/// recording which ids it was asked about.
class SiteSource extends FakeSource
    implements
        TileActionSource,
        PtzSource,
        ActionSource,
        BookmarkSource,
        ObjectSource {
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
  Future<void> deleteBookmark(
    int id, {
    String confirmPassword = '',
    String confirmCode = '',
  }) async => asked.add('unmark $id');

  /// External data kept on this server, in its own ids.
  List<DataRecord> records = const [];

  @override
  Future<List<DataRecord>> data({
    String query = '',
    int? sourceId,
    int? cameraId,
    DateTime? after,
    DateTime? before,
    int? beforeId,
    int limit = 200,
  }) async {
    asked.add('data ${sourceId ?? '-'} ${cameraId ?? '-'}');
    return [
      for (final r in records)
        if ((sourceId == null || r.sourceId == sourceId) &&
            (cameraId == null || r.cameras.contains(cameraId)))
          r,
    ];
  }

  @override
  Future<List<DataSource>> dataSources() async => const [
    DataSource(id: 1, name: 'Tills'),
  ];

  /// People and vehicles seen on this server, in its own ids.
  List<SeenObject> seen = const [];
  bool ranks = false;

  @override
  Future<ObjectResults> objects({
    String query = '',
    int? cameraId,
    DateTime? after,
    int limit = 200,
    int? like,
  }) async {
    asked.add('objects ${cameraId ?? '-'} ${like ?? '-'}');
    return ObjectResults(
      objects: [
        for (final o in seen)
          if (cameraId == null || o.cameraId == cameraId) o,
      ],
      understood: 'red cars',
      ignored: ['shiny', if (!ranks) 'hi-vis'],
      ranked: ranks,
      freeText: ranks,
    );
  }

  @override
  Future<Uint8List> objectPicture(int id) async {
    asked.add('picture $id');
    return Uint8List(0);
  }

  @override
  Future<List<TaughtClass>> classes() async => const [
    TaughtClass(id: 1, name: 'forklift', positives: [4]),
  ];

  @override
  Future<TaughtClass> teachClass({
    required String name,
    String kind = '',
    required List<int> positives,
    List<int> negatives = const [],
  }) async {
    asked.add('teach $name $positives $negatives');
    return TaughtClass(id: 2, name: name, positives: positives);
  }

  @override
  Future<void> deleteClass(int id) async => asked.add('forget $id');

  @override
  dynamic noSuchMethod(Invocation i) => super.noSuchMethod(i);
}

/// A server whose live events, like its cameras, fail while it is down,
/// as a real one's do.
class _Unreachable extends SiteSource {
  _Unreachable(super.prefix);

  /// How many times its live events were asked for, answered or not.
  int tries = 0;

  @override
  Stream<VmsEvent> events({void Function()? onOpen}) {
    tries++;
    return down
        ? Stream.error(const ApiException(0, 'Cannot reach the server.'))
        : super.events(onOpen: onOpen);
  }
}

SeenObject seenAt(int id, int camera, int minute, {double match = 0}) =>
    SeenObject(
      id: id,
      cameraId: camera,
      kind: 'vehicle',
      started: DateTime(2026, 12, 1, 9, minute),
      ended: DateTime(2026, 12, 1, 9, minute + 1),
      match: match,
      labels: const [1],
    );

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

  test('older alarms go on from the same place on every server', () async {
    final at = DateTime(2026, 1, 1, 9);
    Alarm alarm(int id) =>
        Alarm(id: id, cameraId: 1, kind: 'tamper', started: at);
    a.alarmList = [alarm(5), alarm(6)];
    b.alarmList = [alarm(1), alarm(2)];
    // Alarms that start together go by id: the depot's ids are higher.
    final all = await fleet.alarms();
    expect(
      [for (final x in all) x.id],
      [3 * siteStride + 2, 3 * siteStride + 1, 6, 5],
    );
    // The page after the depot's alarm 2 holds its alarm 1 and every one
    // of the head office's that started with it.
    final next = await fleet.alarms(olderThan: AlarmCursor.after(all[0]));
    expect([for (final x in next) x.id], [3 * siteStride + 1, 6, 5]);
    // After the head office's 6, the depot has none left at that moment.
    final last = await fleet.alarms(olderThan: AlarmCursor.after(all[2]));
    expect([for (final x in last) x.id], [5]);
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

  test('external data comes from every server with its label', () async {
    a.records = [
      DataRecord(
        id: 5,
        at: DateTime(2026, 12, 1, 9),
        text: 'Till 1 opened',
        sourceId: 1,
        source: 'Tills',
        cameras: const [2],
      ),
    ];
    b.records = [
      DataRecord(
        id: 5,
        at: DateTime(2026, 12, 1, 10),
        text: 'Plate AB12 CDE',
        sourceId: 1,
        source: 'Tills',
        cameras: const [1],
      ),
    ];
    final all = await fleet.data();
    expect([for (final r in all) r.id], [3 * siteStride + 5, 5]);
    expect(all.first.source, 'Depot: Tills');
    expect(all.first.sourceId, 3 * siteStride + 1);
    expect(all.first.cameras, [3 * siteStride + 1]);
    expect(all.last.source, 'Tills');
    expect(all.last.cameras, [2]);
    expect((await fleet.data(limit: 1)).single.text, 'Plate AB12 CDE');

    // A camera's data comes from its own server, asked in its own ids.
    a.asked.clear();
    b.asked.clear();
    final one = await fleet.data(cameraId: 3 * siteStride + 1);
    expect(one.single.text, 'Plate AB12 CDE');
    expect(b.asked, ['data - 1']);
    expect(a.asked, isEmpty);
    expect(
      (await fleet.data(sourceId: 3 * siteStride + 1)).single.id,
      3 * siteStride + 5,
    );
    expect(b.asked.last, 'data 1 -');
    // A source and a camera on different servers match nothing.
    expect(await fleet.data(sourceId: 1, cameraId: 3 * siteStride + 1), []);

    final sources = await fleet.dataSources();
    expect(
      [for (final d in sources) (d.id, d.name)],
      [(1, 'Tills'), (3 * siteStride + 1, 'Depot: Tills')],
    );
  });

  test('people and vehicles come from every server', () async {
    a.seen = [seenAt(1, 1, 5), seenAt(2, 2, 20)];
    b.seen = [seenAt(1, 2, 10)];
    final r = await fleet.objects(query: 'red car');
    // Newest first, with app-wide ids for each, its camera and classes.
    expect([for (final o in r.objects) o.id], [2, 3 * siteStride + 1, 1]);
    expect(r.objects[1].cameraId, 3 * siteStride + 2);
    expect(r.objects[1].labels, [3 * siteStride + 1]);
    expect(r.understood, 'red cars');
    expect(r.ignored, ['shiny', 'hi-vis']);
    expect(r.ranked, isFalse);
    expect((await fleet.objects(limit: 2)).objects, hasLength(2));

    // With free text on one server, best matches come first.
    b
      ..ranks = true
      ..seen = [seenAt(1, 2, 0, match: 0.9)];
    a.seen = [seenAt(1, 1, 30, match: 0.2)];
    final best = await fleet.objects(query: 'hi-vis');
    expect([for (final o in best.objects) o.id], [3 * siteStride + 1, 1]);
    expect(best.ranked, isTrue);
    expect(best.freeText, isTrue);
    // A word one server understood was searched for.
    expect(best.ignored, ['shiny']);

    // A camera, or a picture's look-alikes, ask only its server.
    a.asked.clear();
    b.asked.clear();
    await fleet.objects(cameraId: 3 * siteStride + 2);
    await fleet.objects(like: 3 * siteStride + 1);
    expect(b.asked, ['objects 2 -', 'objects - 1']);
    expect(a.asked, isEmpty);
    await fleet.objectPicture(3 * siteStride + 1);
    expect(b.asked.last, 'picture 1');
    expect(a.asked, isEmpty);
  });

  test('classes are taught to and forgotten on their own server', () async {
    final classes = await fleet.classes();
    expect(
      [for (final c in classes) (c.id, c.name)],
      [(1, 'forklift'), (3 * siteStride + 1, 'Depot: forklift')],
    );
    expect(classes.last.positives, [3 * siteStride + 4]);
    final taught = await fleet.teachClass(
      name: 'cage',
      positives: [3 * siteStride + 1, 3 * siteStride + 2, 3 * siteStride + 3],
      negatives: [3 * siteStride + 4],
    );
    expect(b.asked.last, 'teach cage [1, 2, 3] [4]');
    expect(taught.id, 3 * siteStride + 2);
    expect(taught.name, 'Depot: cage');
    await expectLater(
      fleet.teachClass(name: 'mixed', positives: [1, 2, 3 * siteStride + 3]),
      throwsA(isA<ApiException>()),
    );
    expect(a.asked.where((x) => x.startsWith('teach')), isEmpty);
    await fleet.deleteClass(3 * siteStride + 1);
    expect(b.asked.last, 'forget 1');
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
      b.st = ServerStatus(
        available: true,
        streams: [stream(1, false)],
        stopped: const {0},
      );
      b.feed.add(media('media.down'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tile(depot + 1)!.online, isFalse);
      expect(board.tile(depot + 1)!.recording, isFalse);
      expect(board.tile(depot + 1)!.mediaStopped, isTrue);
      expect(
        board.tile(1)!.online,
        isTrue,
        reason: 'head office still streams',
      );
      expect(board.tile(1)!.recording, isTrue);
      expect(board.tile(1)!.mediaStopped, isFalse);

      // Head office's own stops and comes back; the depot stopping again
      // while head office's cameras reconnect doesn't lose their re-read.
      a.feed.add(media('media.down'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tile(1)!.online, isFalse);
      expect(board.tile(1)!.mediaStopped, isTrue);
      a.feed.add(media('media.up'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tile(1)!.mediaStopped, isFalse);
      b.feed.add(media('media.down'));
      await Future<void>.delayed(const Duration(milliseconds: 80));
      expect(board.tile(1)!.online, isTrue);
      expect(board.tile(depot + 1)!.online, isFalse);
      // The status says which server's media server is still stopped.
      expect(board.tile(depot + 1)!.mediaStopped, isTrue);
      expect(board.tile(1)!.mediaStopped, isFalse);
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

  test('a server that is down is tried again while the others go on', () async {
    // Up to 0.19.0 the whole stream ended to try it again, so the board
    // reconnected, and with nothing else happening waited longer each
    // time: for up to a minute nothing came from the others either.
    final depot = _Unreachable('B')..down = true;
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: a),
        (slot: 3, name: 'Depot', source: depot),
      ]),
      retryAfter: const Duration(milliseconds: 50),
    );
    await fleet.cameras();
    var ended = false;
    final got = <String>[];
    final sub = fleet.events().listen(
      (e) => got.add(e.type),
      onDone: () => ended = true,
      onError: (_) => ended = true,
    );
    addTearDown(sub.cancel);
    await Future<void>.delayed(const Duration(milliseconds: 300));
    expect(ended, isFalse);
    expect(depot.tries, greaterThanOrEqualTo(3));
    a.feed.add(ev('camera.online', 1));
    await Future<void>.delayed(Duration.zero);
    expect(got, ['camera.online']);
    // Once it answers, the board is told to read what it missed.
    depot.down = false;
    await Future<void>.delayed(const Duration(milliseconds: 150));
    expect(got, ['camera.online', 'events.resync']);
    expect(ended, isFalse);
  });

  test('a healthy server is followed live nearly all the time while another '
      'is down', () async {
    final depot = _Unreachable('B')..down = true;
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: a),
        (slot: 3, name: 'Depot', source: depot),
      ]),
      // As 30 seconds and a minute, scaled down.
      retryAfter: const Duration(milliseconds: 100),
    );
    final board = Board(
      fleet,
      retryDelay: const Duration(milliseconds: 20),
      maxRetryDelay: const Duration(milliseconds: 200),
    );
    addTearDown(board.dispose);
    await board.start();
    // Nothing happens anywhere: how much of the time is head office
    // followed, so that an alarm there would come at once, with sound?
    var looked = 0, followed = 0;
    final end = DateTime.now().add(const Duration(seconds: 2));
    while (DateTime.now().isBefore(end)) {
      looked++;
      if (a.feed.hasListener) followed++;
      await Future<void>.delayed(const Duration(milliseconds: 5));
    }
    expect(
      followed / looked,
      greaterThan(0.95),
      reason: 'followed $followed of $looked times looked',
    );
    a.feed.add(alarmEv('alarm.started', 1, 9, 'motion'));
    await Future<void>.delayed(Duration.zero);
    expect(board.alarm(9), isNotNull);
  });

  test(
    'a server that comes back is followed live as soon as it answers',
    () async {
      // The board opens live events before it catches up, so it can't
      // wait for the catch-up to learn the depot answers again: the depot
      // is tried again while head office goes on.
      final depot = _Unreachable('B')..down = true;
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: a),
          (slot: 3, name: 'Depot', source: depot),
        ]),
        retryAfter: const Duration(milliseconds: 300),
      );
      final board = Board(
        fleet,
        retryDelay: const Duration(milliseconds: 10),
        maxRetryDelay: const Duration(milliseconds: 10),
      );
      addTearDown(board.dispose);
      await board.start();
      expect(fleet.sites[1].error, isNotNull);

      // The depot comes back. Once it answers, the board reads it again...
      depot.down = false;
      final end = DateTime.now().add(const Duration(seconds: 5));
      while (depot.cameraLoads == 0 && DateTime.now().isBefore(end)) {
        await Future<void>.delayed(const Duration(milliseconds: 5));
      }
      expect(depot.cameraLoads, greaterThan(0));
      await Future<void>.delayed(const Duration(milliseconds: 50));
      // ...and an alarm there reaches the board at once, not only at the
      // next catch-up, silently.
      depot.feed.add(alarmEv('alarm.started', 2, 9, 'tamper'));
      await Future<void>.delayed(Duration.zero);
      expect(board.alarm(3 * siteStride + 9), isNotNull);
    },
  );

  test('a fleet is live once a server answers, before any event', () async {
    final depot = _Unreachable('B')..down = true;
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: a),
        (slot: 3, name: 'Depot', source: depot),
      ]),
    );
    final board = Board(fleet);
    addTearDown(board.dispose);
    await board.start();
    await Future<void>.delayed(const Duration(milliseconds: 20));
    // Head office answers; the depot being down doesn't make the whole
    // fleet say Reconnecting.
    expect(board.live, isTrue);
    expect(board.recent, isEmpty);
  });

  test(
    'a server down when the board starts is left out, not the rest',
    () async {
      // The board opens live events before its first load, so the fleet
      // doesn't know yet that the depot is down.
      final depot = _Unreachable('B')..down = true;
      final fleet = FleetSource(
        fleetSites([
          (slot: 0, name: 'Head office', source: a),
          (slot: 3, name: 'Depot', source: depot),
        ]),
      );
      final board = Board(fleet);
      addTearDown(board.dispose);
      await board.start();
      await Future<void>.delayed(const Duration(milliseconds: 20));
      expect(board.live, isTrue);
      expect(a.eventOpens, 1);
      a.feed.add(alarmEv('alarm.started', 1, 9, 'motion'));
      await Future<void>.delayed(Duration.zero);
      expect(board.alarm(9), isNotNull);
    },
  );

  test('live events end at once when no server answers them', () async {
    final head = _Unreachable('A')..down = true;
    final depot = _Unreachable('B')..down = true;
    final fleet = FleetSource(
      fleetSites([
        (slot: 0, name: 'Head office', source: head),
        (slot: 3, name: 'Depot', source: depot),
      ]),
      retryAfter: const Duration(minutes: 1),
    );
    await expectLater(fleet.cameras(), throwsA(isA<ApiException>()));
    final done = Completer<void>();
    fleet.events().listen((_) {}, onDone: done.complete);
    // Not only after a minute: the board goes on trying as it would for
    // one server.
    await done.future.timeout(const Duration(seconds: 2));
  });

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
