import 'dart:async';
import 'dart:math';

import 'package:amax_vms/api/client.dart';
import 'package:amax_vms/api/event_prefs.dart';
import 'package:amax_vms/api/models.dart';
import 'package:amax_vms/state/board.dart';
import 'package:flutter_test/flutter_test.dart';

class FakeSource implements VmsSource {
  List<Camera> cams = [
    const Camera(
      id: 1,
      name: 'Front',
      manufacturer: 'Avigilon',
      model: 'H3A',
      streams: [],
    ),
    const Camera(
      id: 2,
      name: 'Yard',
      manufacturer: 'Axis',
      model: 'P3268-LVE',
      streams: [],
    ),
  ];
  ServerStatus st = const ServerStatus(
    available: true,
    streams: [
      StreamStatus(
        cameraId: 1,
        role: 'hi',
        online: true,
        recording: true,
        viewers: 0,
      ),
      StreamStatus(
        cameraId: 2,
        role: 'hi',
        online: false,
        recording: false,
        viewers: 0,
      ),
    ],
  );
  final feed = StreamController<VmsEvent>.broadcast();
  int cameraLoads = 0;

  @override
  Future<List<Camera>> cameras() async {
    cameraLoads++;
    return cams;
  }

  @override
  Future<ServerStatus> status() async => st;

  @override
  Future<MediaInfo> mediaInfo() async => const MediaInfo(
    available: true,
    streams: [
      StreamPath(
        cameraId: 1,
        role: 'hi',
        path: 'cam1_hi',
        width: 2048,
        height: 1536,
        encoding: 'H264',
      ),
      StreamPath(
        cameraId: 1,
        role: 'lo',
        path: 'cam1_lo',
        width: 640,
        height: 480,
        encoding: 'H264',
      ),
      StreamPath(
        cameraId: 2,
        role: 'hi',
        path: 'cam2_hi',
        width: 3840,
        height: 2160,
        encoding: 'H265',
      ),
    ],
  );

  /// How many times live events were opened.
  int eventOpens = 0;

  /// Live events. As a real server does, it answers at once and is open
  /// before any event comes.
  @override
  Stream<VmsEvent> events({void Function()? onOpen}) {
    eventOpens++;
    if (onOpen != null) scheduleMicrotask(onOpen);
    return feed.stream;
  }

  List<Alarm> alarmList = [];
  final acked = <int>[];

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    final list = [
      for (final a in alarmList)
        if ((!unacked || a.acked == null) &&
            (before == null || a.started.isBefore(before)) &&
            (olderThan == null || olderThan.isOlder(a)) &&
            (cameraId == null || a.cameraId == cameraId) &&
            a.priority >= minPriority &&
            // As the server: waiting takes in alarms someone has in hand.
            (state.isEmpty ||
                a.state.wire == state ||
                state == 'waiting' && a.state == AlarmState.inHand))
          a,
    ];
    if (byPriority) {
      list.sort((a, b) {
        final p = b.priority.compareTo(a.priority);
        return p != 0 ? p : newestFirst(a, b);
      });
    }
    return list;
  }

  @override
  Future<Alarm> acknowledge(int alarmId) async {
    acked.add(alarmId);
    final a = alarmList.firstWhere((a) => a.id == alarmId);
    return a.copyWith(acked: DateTime.now(), ackedBy: 'john');
  }
}

VmsEvent alarmEv(
  String type,
  int cam,
  int id,
  String kind, {
  Map<String, dynamic> extra = const {},
}) => VmsEvent(
  id: 'a$id$type',
  type: type,
  at: DateTime.now(),
  cameraId: cam,
  data: {'alarm_id': id, 'kind': kind, ...extra},
);

/// A server that answers alarms a page at a time, newest first, as the
/// real one does, but with pages of at most [pageSize]. It notes where
/// each history page (not the waiting list) was asked to end. Like a
/// server with before_id, a page after an alarm also holds the alarms
/// that started at the same moment with lower ids.
class PagedSource extends FakeSource {
  PagedSource({this.pageSize = 1 << 30});

  final int pageSize;

  /// Where each history page was asked to end: its time.
  final asked = <DateTime?>[];

  /// And the whole of it, null for the first page.
  final askedPast = <AlarmCursor?>[];

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    if (!unacked) {
      asked.add(olderThan?.started ?? before);
      askedPast.add(olderThan);
    }
    final list = await super.alarms(
      cameraId: cameraId,
      before: before,
      olderThan: olderThan,
      unacked: unacked,
      byPriority: byPriority,
      minPriority: minPriority,
      state: state,
    );
    if (!byPriority) list.sort(newestFirst);
    return list.take(min(limit, pageSize)).toList();
  }
}

VmsEvent ev(String type, int cam, [String role = 'hi']) => VmsEvent(
  id: 'x',
  type: type,
  at: DateTime.now(),
  cameraId: cam,
  data: {'role': role},
);

/// A server whose live events open, then fail before any event comes, as
/// one behind a proxy that keeps cutting them off.
class _OpensThenFails extends FakeSource {
  @override
  Stream<VmsEvent> events({void Function()? onOpen}) {
    eventOpens++;
    if (onOpen != null) scheduleMicrotask(onOpen);
    return Stream.fromFuture(
      Future<VmsEvent>.delayed(
        Duration.zero,
        () => throw const ApiException(0, 'The connection was cut off.'),
      ),
    );
  }
}

void main() {
  group('live events', () {
    test('are live once the stream opens, before any event', () async {
      // A quiet server sends no event for a long time; the stream is open
      // all the same, so the top bar says Live, not Reconnecting.
      final src = FakeSource();
      final board = Board(src);
      addTearDown(board.dispose);
      await board.start();
      await Future<void>.delayed(Duration.zero);
      expect(board.live, isTrue);
      expect(board.recent, isEmpty);
    });

    test('an event while the board first loads is not lost', () async {
      final src = SlowSource()..hold = Completer<void>();
      final board = Board(src);
      addTearDown(board.dispose);
      final started = board.start();
      await Future<void>.delayed(Duration.zero);
      // Camera 2 comes online while the first load still waits.
      src.feed.add(ev('camera.online', 2));
      await Future<void>.delayed(Duration.zero);
      src.hold!.complete();
      await started;
      expect(board.tiles.map((t) => t.online), [true, true]);
    });

    test(
      'a stream that opens and fails at once waits longer each time',
      () async {
        // Being open is not enough to start the waits again from the
        // shortest: an event must come through.
        final src = _OpensThenFails();
        final board = Board(
          src,
          retryDelay: const Duration(milliseconds: 20),
          maxRetryDelay: const Duration(seconds: 2),
          jitter: () => 0.5,
        );
        addTearDown(board.dispose);
        await board.start();
        await Future<void>.delayed(const Duration(milliseconds: 700));
        // After 20, 40, 80, 160 and 320 ms: about 5 more tries, not one
        // every 20 ms.
        expect(src.eventOpens, inInclusiveRange(4, 8));
      },
    );
  });

  group('where the history runs unbroken from', () {
    final now = DateTime.now();
    Alarm handled(int minutesAgo) => Alarm(
      id: minutesAgo,
      cameraId: 1,
      kind: 'tamper',
      started: now.subtract(Duration(minutes: minutesAgo)),
      ended: now,
      acked: now,
    );

    test('the oldest of the newest alarms, not the oldest waiting', () async {
      final src = PagedSource(pageSize: 200)
        ..alarmList = [
          Alarm(
            id: 9999,
            cameraId: 1,
            kind: 'tamper',
            started: now.subtract(const Duration(days: 100)),
          ),
          for (var i = 1; i <= 250; i++) handled(i),
        ];
      final board = Board(src);
      await board.refresh();
      expect(board.alarm(9999)?.waiting, isTrue);
      expect(board.alarms, hasLength(201));
      expect(
        board.historyFrom,
        AlarmCursor(now.subtract(const Duration(minutes: 200)), id: 200),
      );
      board.dispose();
    });

    test('just after the newest alarm the board let go of', () async {
      final src = PagedSource()
        ..alarmList = [for (var i = 1; i <= 200; i++) handled(i)];
      final board = Board(src);
      await board.refresh();
      final from = now.subtract(const Duration(minutes: 200));
      expect(board.historyFrom, AlarmCursor(from, id: 200));
      // 801 more motion alarms come and go: the board keeps 1000, so the
      // oldest handled one goes.
      for (var id = 1001; id <= 1801; id++) {
        board.apply(alarmEv('alarm.started', 1, id, 'motion'));
        board.apply(alarmEv('alarm.ended', 1, id, 'motion'));
      }
      expect(board.alarm(200), isNull);
      expect(board.alarm(199), isNotNull);
      expect(
        board.historyFrom,
        AlarmCursor(from.add(const Duration(milliseconds: 1))),
      );
      board.dispose();
    });

    test('nowhere when the server has no alarms', () async {
      final board = Board(PagedSource());
      await board.refresh();
      expect(board.alarmsLoaded, isTrue);
      expect(board.historyFrom, isNull);
      board.dispose();
    });
  });

  test('tiles follow status and events', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    expect(board.tiles.map((t) => t.online), [true, false]);
    expect(board.tiles.map((t) => t.recording), [true, false]);
    // Tiles use the small stream when there is one, full screen the best.
    expect(board.media.tileStream(1)?.path, 'cam1_lo');
    expect(board.media.fullStream(1)?.path, 'cam1_hi');
    expect(board.media.tileStream(2)?.path, 'cam2_hi');
    expect(board.media.tileStream(3), isNull);

    src.feed.add(ev('camera.offline', 1));
    src.feed.add(ev('camera.online', 2));
    src.feed.add(ev('recording.started', 2));
    await Future<void>.delayed(Duration.zero);
    expect(board.live, isTrue);
    expect(board.tiles.map((t) => t.online), [false, true]);
    expect(board.tiles.map((t) => t.recording), [true, true]);
    expect(board.recent.first.type, 'recording.started');

    // Adding a camera reloads the list.
    src.cams = [
      ...src.cams,
      const Camera(
        id: 3,
        name: 'Gate',
        manufacturer: '',
        model: '',
        streams: [],
      ),
    ];
    src.feed.add(ev('camera.added', 3));
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    expect(board.tiles, hasLength(3));
    board.dispose();
  });

  test('tiles go off when the media server stops and back after', () async {
    final src = FakeSource();
    Board.mediaSettle = const Duration(milliseconds: 20);
    addTearDown(() => Board.mediaSettle = const Duration(seconds: 20));
    final board = Board(src);
    await board.start();
    final health = board.healthVersion;
    expect(board.tiles.map((t) => t.online), [true, false]);
    // The server marks every stream off and sends one media.down, with no
    // camera.offline per camera.
    src.feed.add(
      VmsEvent(
        id: 'd',
        type: 'media.down',
        at: DateTime.now(),
        data: {'since': DateTime.now().toUtc().toIso8601String()},
      ),
    );
    await Future<void>.delayed(Duration.zero);
    expect(board.tiles.map((t) => t.online), [false, false]);
    expect(board.tiles.map((t) => t.recording), [false, false]);
    expect(board.tiles.map((t) => t.mediaStopped), [true, true]);
    expect(board.healthVersion, greaterThan(health));
    // Back: the cameras that reconnected are read from the status, as the
    // server announces only those still off.
    src.st = const ServerStatus(
      available: true,
      streams: [
        StreamStatus(
          cameraId: 1,
          role: 'hi',
          online: true,
          recording: true,
          viewers: 0,
        ),
        StreamStatus(
          cameraId: 2,
          role: 'hi',
          online: true,
          recording: false,
          viewers: 0,
        ),
      ],
    );
    src.feed.add(
      VmsEvent(id: 'u', type: 'media.up', at: DateTime.now(), data: const {}),
    );
    await Future<void>.delayed(Duration.zero);
    expect(board.tiles.map((t) => t.online), [false, false]);
    expect(board.tiles.map((t) => t.mediaStopped), [false, false]);
    await Future<void>.delayed(const Duration(milliseconds: 60));
    expect(board.tiles.map((t) => t.online), [true, true]);
    expect(board.tiles.map((t) => t.recording), [true, false]);
    board.dispose();
  });

  test(
    'a media server the status says has stopped is read until it runs',
    () async {
      Board.mediaRecheck = const Duration(milliseconds: 20);
      addTearDown(() => Board.mediaRecheck = const Duration(seconds: 10));
      // A server that has only just started: its media server hasn't
      // answered yet, and it sends no event when it does.
      final src = FakeSource()
        ..st = const ServerStatus(
          available: true,
          stopped: {0},
          streams: [
            StreamStatus(
              cameraId: 1,
              role: 'hi',
              online: true,
              recording: false,
              viewers: 0,
            ),
          ],
        );
      final board = Board(src);
      await board.start();
      expect(board.tiles.map((t) => t.mediaStopped), [true, true]);
      expect(board.tiles.map((t) => t.online), [false, false]);
      expect(board.mediaStopped(1), isTrue);
      src.st = const ServerStatus(
        available: true,
        streams: [
          StreamStatus(
            cameraId: 1,
            role: 'hi',
            online: true,
            recording: true,
            viewers: 0,
          ),
        ],
      );
      await Future<void>.delayed(const Duration(milliseconds: 60));
      expect(board.tiles.map((t) => t.mediaStopped), [false, false]);
      expect(board.tiles.map((t) => t.online), [true, false]);
      board.dispose();
    },
  );

  test('state is unknown without a media server', () async {
    final src = FakeSource()
      ..st = const ServerStatus(available: false, streams: []);
    final board = Board(src);
    await board.refresh();
    expect(board.tiles.map((t) => t.online), [null, null]);
    board.dispose();
  });

  test('reconnects and reloads after the event stream ends', () async {
    final src = FakeSource();
    final board = Board(src, retryDelay: const Duration(milliseconds: 10));
    await board.start();
    expect(src.cameraLoads, 1);
    await src.feed.close();
    await Future<void>.delayed(const Duration(milliseconds: 50));
    // A closed stream ends at once, so it may have retried more than once.
    expect(src.cameraLoads, greaterThanOrEqualTo(2));
    board.dispose();
  });

  test('events.resync reads everything again and tells open pages', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    expect(src.cameraLoads, 1);
    expect(board.alarms, isEmpty);
    board.pointUpdates[4] = const Point(
      id: 4,
      integrationId: 1,
      key: 'gate',
      name: 'Gate',
      kind: 'input',
      state: 'active',
    );
    final before = (
      incidents: board.incidentsVersion,
      health: board.healthVersion,
      doors: board.doorsVersion,
      maps: board.mapsVersion,
      audit: board.auditSettingsVersion,
      history: board.historySettingsVersion,
      alarm: board.historyVersion(7),
    );
    // Events the app missed: an alarm started and a camera came online.
    src.alarmList = [
      Alarm(id: 7, cameraId: 2, kind: 'input', started: DateTime.now()),
    ];
    src.st = const ServerStatus(
      available: true,
      streams: [
        StreamStatus(
          cameraId: 1,
          role: 'hi',
          online: true,
          recording: true,
          viewers: 0,
        ),
        StreamStatus(
          cameraId: 2,
          role: 'hi',
          online: true,
          recording: true,
          viewers: 0,
        ),
      ],
    );
    src.feed.add(
      VmsEvent(
        id: 'r',
        type: 'events.resync',
        at: DateTime.now(),
        data: const {'missed': 12},
      ),
    );
    await pumpEventQueue();
    expect(src.cameraLoads, 2);
    expect(board.alarms.map((a) => a.id), [7]);
    expect(board.shownWaiting.map((a) => a.id), [7]);
    expect(board.tiles.map((t) => t.online), [true, true]);
    expect(board.incidentsVersion, greaterThan(before.incidents));
    expect(board.healthVersion, greaterThan(before.health));
    expect(board.doorsVersion, greaterThan(before.doors));
    expect(board.mapsVersion, greaterThan(before.maps));
    expect(board.auditSettingsVersion, greaterThan(before.audit));
    expect(board.historySettingsVersion, greaterThan(before.history));
    expect(board.historyVersion(7), greaterThan(before.alarm));
    expect(board.pointUpdates, isEmpty);
    // Nothing is announced: the alarm is read, not new.
    expect(board.alertVersion, 0);
    expect(board.tileAlarmVersion, 0);
    board.dispose();
  });

  test('an events.resync caught up after a refresh is not acted on twice', () {
    final src = FakeSource();
    final board = Board(src);
    final load = board.refresh();
    board.apply(
      VmsEvent(
        id: 'r',
        type: 'events.resync',
        at: DateTime.now(),
        data: const {'missed': 3},
      ),
    );
    return load.then((_) async {
      await pumpEventQueue();
      // The one asked for by the event, after the one already running;
      // catching up on the event after the first adds no third.
      expect(src.cameraLoads, 2);
      expect(board.resyncVersion, 1);
      board.dispose();
    });
  });

  test(
    'alarms: motion lights a camera, tampering waits for acknowledgement',
    () async {
      final src = FakeSource()
        ..alarmList = [
          Alarm(
            id: 1,
            cameraId: 2,
            kind: 'input',
            source: 'DI_1',
            started: DateTime.now().subtract(const Duration(hours: 1)),
            ended: DateTime.now().subtract(const Duration(minutes: 59)),
          ),
        ];
      final board = Board(src);
      await board.start();
      // This operator chose to see raw motion.
      board.prefs = builtInEventPrefs.withKind('motion', EventLevel.show);
      // An ended alarm nobody acknowledged still needs attention.
      expect(board.unacknowledged.map((a) => a.id), [1]);
      expect(board.tiles[1].attention, Attention.alarm);
      expect(board.tiles[0].attention, Attention.normal);

      src.feed.add(alarmEv('alarm.started', 1, 2, 'motion'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tiles[0].attention, Attention.motion);
      expect(board.unacknowledged, hasLength(1), reason: 'motion needs no ack');

      src.feed.add(alarmEv('alarm.ended', 1, 2, 'motion'));
      src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
      await Future<void>.delayed(Duration.zero);
      expect(board.tiles[0].attention, Attention.alarm);
      expect(board.unacknowledged.map((a) => a.id), [3, 1]);

      // Someone else acknowledges 3; we acknowledge 1.
      src.feed.add(
        alarmEv('alarm.acknowledged', 1, 3, 'tamper', extra: {'by': 'op'}),
      );
      await Future<void>.delayed(Duration.zero);
      expect(board.tiles[0].attention, Attention.normal);
      await board.acknowledge(board.unacknowledged.single);
      expect(src.acked, [1]);
      expect(board.unacknowledged, isEmpty);
      expect(board.tiles[1].attention, Attention.offline);
      expect(board.alarms.map((a) => a.id), [3, 2, 1]);
      board.dispose();
    },
  );

  test('the standard choices log raw motion and sound alarms', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    expect(board.prefsOrigin, PrefsOrigin.builtIn);

    src.feed.add(alarmEv('alarm.started', 1, 2, 'motion'));
    await Future<void>.delayed(Duration.zero);
    expect(board.tiles[0].attention, Attention.normal);
    expect(board.shownAlarms, isEmpty);
    expect(board.alarms, hasLength(1), reason: 'still kept and searchable');
    expect(board.alertVersion, 0);

    src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
    await Future<void>.delayed(Duration.zero);
    expect(board.shownWaiting.map((a) => a.id), [3]);
    expect(board.alertVersion, 1);
    expect(board.alert!.level, EventLevel.sound);

    // A repeat of the same alarm does not sound again.
    src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
    await Future<void>.delayed(Duration.zero);
    expect(board.alertVersion, 1);
    board.dispose();
  });

  group('an escalated alarm', () {
    VmsEvent escalated(int cam, int id, String kind, {int priority = 3}) =>
        alarmEv(
          'alarm.escalated',
          cam,
          id,
          kind,
          extra: {
            'priority': priority,
            'escalations': 1,
            'waiting_seconds': 360,
          },
        );

    test(
      'sounds again and comes back to its tile, with how long it waited',
      () async {
        final src = FakeSource();
        final board = Board(src);
        await board.start();
        src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
        await pumpEventQueue();
        expect(board.alertVersion, 1);
        expect(board.tileAlarmVersion, 1);
        expect(board.alert!.waited, isNull);

        src.feed.add(escalated(1, 3, 'tamper'));
        await pumpEventQueue();
        expect(board.alertVersion, 2);
        expect(board.alert!.alarmId, 3);
        expect(board.alert!.level, EventLevel.sound);
        expect(board.alert!.waited, const Duration(minutes: 6));
        expect(board.tileAlarmVersion, 2);
        expect(board.tileAlarm!.id, 3);
        expect(board.alarm(3)!.escalations, 1);
        board.dispose();
      },
    );

    test('brings a rule\'s pop-up window up again', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(
        alarmEv(
          'alarm.started',
          1,
          4,
          'rule',
          extra: {'popup': true, 'message': 'Call 999', 'rule': 'Smoke'},
        ),
      );
      await pumpEventQueue();
      expect(board.alarmPopupVersion, 1);
      src.feed.add(escalated(1, 4, 'rule'));
      await pumpEventQueue();
      expect(board.alarmPopupVersion, 2);
      expect(board.alarmPopup!.alarm.id, 4);
      expect(board.alarmPopup!.message, 'Call 999');
      expect(board.alarmPopup!.rule, 'Smoke');
      board.dispose();
    });

    test('says nothing while the user has it open', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(
        alarmEv(
          'alarm.started',
          1,
          4,
          'rule',
          extra: {'popup': true, 'message': 'Call 999'},
        ),
      );
      await pumpEventQueue();
      board
        ..openedAlarm(4)
        ..openedAlarm(4);
      board.closedAlarm(4);
      expect(board.isOpen(4), isTrue);
      src.feed.add(escalated(1, 4, 'rule'));
      await pumpEventQueue();
      expect(board.alertVersion, 1);
      expect(board.tileAlarmVersion, 1);
      expect(board.alarmPopupVersion, 1);
      expect(board.alarm(4)!.escalations, 1, reason: 'still counted');

      // Closed everywhere, the next escalation sounds.
      board.closedAlarm(4);
      expect(board.isOpen(4), isFalse);
      src.feed.add(escalated(1, 4, 'rule'));
      await pumpEventQueue();
      expect(board.alertVersion, 2);
      expect(board.alarmPopupVersion, 2);
      board.dispose();
    });

    test('says nothing to users who don\'t hear alarms like it', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      // A door held open is shown, not sounded, by default.
      src.feed.add(alarmEv('alarm.started', 1, 5, 'door_held'));
      await pumpEventQueue();
      expect(board.shownWaiting.map((a) => a.id), [5]);
      final tiles = board.tileAlarmVersion;
      src.feed.add(escalated(1, 5, 'door_held', priority: 2));
      await pumpEventQueue();
      expect(board.alertVersion, 0);
      expect(board.tileAlarmVersion, tiles);
      board.dispose();
    });

    test('says nothing once acknowledged or snoozed', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(alarmEv('alarm.started', 1, 6, 'tamper'));
      src.feed.add(alarmEv('alarm.started', 2, 7, 'tamper'));
      await pumpEventQueue();
      expect(board.alertVersion, 2);
      src.feed.add(alarmEv('alarm.acknowledged', 1, 6, 'tamper'));
      src.feed.add(
        alarmEv(
          'alarm.snoozed',
          2,
          7,
          'tamper',
          extra: {
            'minutes': 15,
            'until': DateTime.now()
                .add(const Duration(minutes: 15))
                .toUtc()
                .toIso8601String(),
          },
        ),
      );
      // Escalations sent just before, that arrive after.
      src.feed.add(escalated(1, 6, 'tamper'));
      src.feed.add(escalated(2, 7, 'tamper'));
      await pumpEventQueue();
      expect(board.alertVersion, 2);
      board.dispose();
    });

    test('of an alarm the board doesn\'t hold still sounds', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(
        alarmEv(
          'alarm.escalated',
          2,
          9,
          'input',
          extra: {
            'priority': 3,
            'escalations': 4,
            'started_at': DateTime.now()
                .subtract(const Duration(hours: 2))
                .toUtc()
                .toIso8601String(),
          },
        ),
      );
      await pumpEventQueue();
      expect(board.alertVersion, 1);
      expect(board.alert!.cameraId, 2);
      expect(board.alert!.kind, 'input');
      expect(
        board.alert!.waited!.inMinutes,
        inInclusiveRange(119, 120),
        reason: 'from its start, as the event gives no wait',
      );
      board.dispose();
    });

    test('isn\'t announced again when caught up after a refresh', () async {
      final src = FakeSource();
      final board = Board(src);
      await board.start();
      src.feed.add(alarmEv('alarm.started', 1, 3, 'tamper'));
      await pumpEventQueue();
      final load = board.refresh();
      board.apply(escalated(1, 3, 'tamper'));
      expect(board.alertVersion, 2);
      await load;
      // Applied again over the reload, quietly.
      expect(board.alertVersion, 2);
      board.dispose();
    });
  });

  test('choices limit events to cameras, groups and priority', () {
    const p = EventPrefs(
      kinds: {'person': EventLevel.popup},
      cameras: {1},
      groups: {'Gate'},
      minPriority: 2,
    );
    expect(p.levelOf('person', cameraId: 1), EventLevel.popup);
    expect(p.levelOf('person', cameraId: 2), EventLevel.log);
    expect(p.levelOf('person', cameraId: 2, group: 'Gate'), EventLevel.popup);
    expect(p.levelOf('person'), EventLevel.popup, reason: 'no camera');
    expect(p.levelOf('motion', cameraId: 1), EventLevel.log);
    expect(p.levelOf('fire'), EventLevel.show, reason: 'other kinds');
    final back = EventPrefs.fromJson(p.toJson());
    expect(back, p);
  });

  test('cameras going offline are listed when chosen', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    src.feed.add(ev('camera.offline', 1));
    await Future<void>.delayed(Duration.zero);
    expect(board.health.single.online, isFalse);
    src.feed.add(ev('camera.online', 1));
    await Future<void>.delayed(Duration.zero);
    expect(board.health.first.online, isTrue);

    board.prefs = builtInEventPrefs.withKind('offline', EventLevel.log);
    src.feed.add(ev('camera.offline', 1));
    await Future<void>.delayed(Duration.zero);
    expect(board.health, hasLength(2));
    board.dispose();
  });

  test('choices load from and save to the server', () async {
    final src = PrefsSource();
    final board = Board(src);
    await board.start();
    expect(board.prefsOrigin, PrefsOrigin.role);
    expect(board.prefs.levelFor('motion'), EventLevel.show);
    await board.savePrefs(board.prefs.withKind('person', EventLevel.popup));
    expect(src.saved!.levelFor('person'), EventLevel.popup);
    expect(board.prefsOrigin, PrefsOrigin.mine);
    await board.resetPrefs();
    expect(board.prefsOrigin, PrefsOrigin.role);
    board.dispose();
  });

  test('a refresh with the same choices keeps each last event', () async {
    final src = PrefsSource()
      ..alarmList = [
        Alarm(
          id: 1,
          cameraId: 2,
          kind: 'person',
          started: DateTime.now().subtract(const Duration(hours: 2)),
        ),
      ];
    final board = Board(src);
    await board.refresh();
    expect(board.tile(2)!.last?.id, 1);
    // The alarm is no longer among those the board loads.
    src.alarmList = [];
    await board.refresh();
    expect(board.tile(2)!.last?.id, 1);
    // Changed choices start again.
    board.prefs = board.prefs.withKind('tamper', EventLevel.popup);
    expect(board.tile(2)!.last, isNull);
    board.dispose();
  });

  test('tiles are worked out once per change and found by id', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    final first = board.tiles;
    expect(identical(board.tiles, first), isTrue, reason: 'nothing changed');
    expect(board.tile(2), same(first[1]));
    expect(board.tile(9), isNull);
    expect(() => first.add(first.first), throwsUnsupportedError);

    src.feed.add(ev('camera.online', 2));
    await Future<void>.delayed(Duration.zero);
    expect(identical(board.tiles, first), isFalse);
    expect(board.tile(2)!.online, isTrue);
    board.dispose();
  });

  test('a recording on demand leaves its tile when it ends', () async {
    final src = FakeSource();
    final board = Board(src);
    await board.start();
    final until = DateTime.now().add(const Duration(milliseconds: 60));
    board.apply(
      VmsEvent(
        id: 'm',
        type: 'recording.manual',
        at: DateTime.now(),
        cameraId: 1,
        data: {'until': until.toUtc().toIso8601String()},
      ),
    );
    expect(board.tile(1)!.recordingUntil, isNotNull);
    await Future<void>.delayed(const Duration(milliseconds: 80));
    expect(board.tile(1)!.recordingUntil, isNull, reason: 'no event needed');
    board.dispose();
  });

  test('events that arrive while a refresh loads are kept', () async {
    final src = SlowSource();
    final board = Board(src);
    await board.start();
    src.hold = Completer<void>();
    final loading = board.refresh();
    // While the older lists are on their way, an alarm comes up and a
    // camera goes offline.
    src.feed.add(alarmEv('alarm.started', 1, 5, 'tamper'));
    src.feed.add(ev('camera.offline', 1));
    await Future<void>.delayed(Duration.zero);
    expect(board.tile(1)!.online, isFalse);
    src.hold!.complete();
    await loading;
    expect(board.alarmById(5), isNotNull, reason: 'not wiped by the lists');
    expect(board.unacknowledged.map((a) => a.id), [5]);
    expect(board.tile(1)!.online, isFalse);
    expect(board.tile(1)!.alarms, 1);
    // It still sounded once only.
    expect(board.alertVersion, 1);
    board.dispose();
  });

  test('refreshes run one at a time; callers share the next one', () async {
    final src = SlowSource();
    final board = Board(src);
    await board.start();
    expect(src.cameraLoads, 1);
    src.hold = Completer<void>();
    final a = board.refresh();
    final b = board.refresh();
    final c = board.refresh();
    await Future<void>.delayed(Duration.zero);
    expect(src.cameraLoads, 2, reason: 'the others wait for this one');
    src.hold!.complete();
    await Future.wait([a, b, c]);
    expect(src.cameraLoads, 3, reason: 'one more for the ones that waited');
    board.dispose();
  });

  test('live events come back sooner after one drop than after many', () {
    final board = Board(
      FakeSource(),
      retryDelay: const Duration(seconds: 1),
      maxRetryDelay: const Duration(seconds: 10),
      jitter: () => 0.5,
    );
    expect(
      [for (var i = 0; i < 6; i++) board.reconnectDelay(i).inSeconds],
      [1, 2, 4, 8, 10, 10],
    );
    final early = Board(
      FakeSource(),
      retryDelay: const Duration(seconds: 10),
      jitter: () => 0,
    );
    final late = Board(
      FakeSource(),
      retryDelay: const Duration(seconds: 10),
      jitter: () => 1,
    );
    expect(early.reconnectDelay(0), const Duration(seconds: 8));
    expect(late.reconnectDelay(0), const Duration(seconds: 12));
    board.dispose();
    early.dispose();
    late.dispose();
  });

  group('the recording dot', () {
    /// A camera that records [mode], keeping [post] seconds after each
    /// event (0 for the server's 30).
    Camera cam(int id, String mode, {int post = 0}) => Camera(
      id: id,
      name: 'Camera $id',
      manufacturer: '',
      model: '',
      streams: const [],
      recordMode: mode,
      postEventSeconds: post,
    );

    StreamStatus stream(int id, {bool online = true, bool recording = true}) =>
        StreamStatus(
          cameraId: id,
          role: 'hi',
          online: online,
          recording: recording,
          viewers: 0,
        );

    VmsEvent alarm(String type, int cam, int id, String kind, DateTime at) =>
        VmsEvent(
          id: 'a$id$type',
          type: type,
          at: at,
          cameraId: cam,
          data: {'alarm_id': id, 'kind': kind},
        );

    test(
      'motion, then recording for the post-event time, then standby',
      () async {
        var now = DateTime.now();
        final src = FakeSource()
          ..cams = [cam(1, RecordMode.motion, post: 20)]
          ..st = ServerStatus(available: true, streams: [stream(1)]);
        final board = Board(src, now: () => now);
        await board.refresh();
        expect(board.tile(1)!.videoState, VideoState.standby);

        board.apply(alarm('alarm.started', 1, 7, 'motion', now));
        expect(board.tile(1)!.videoState, VideoState.motion);
        // The user's choices log plain motion only: a state, not an alert.
        expect(board.tile(1)!.motion, isFalse);

        now = now.add(const Duration(seconds: 5));
        board.apply(alarm('alarm.ended', 1, 7, 'motion', now));
        expect(board.tile(1)!.videoState, VideoState.recording);
        now = now.add(const Duration(seconds: 19));
        expect(board.tile(1)!.videoState, VideoState.recording);
        now = now.add(const Duration(seconds: 2));
        expect(board.tile(1)!.videoState, VideoState.standby);
        board.dispose();
      },
    );

    test('pages hear when the post-event time ends', () async {
      final src = FakeSource()
        ..cams = [cam(1, RecordMode.motion, post: 1)]
        ..st = ServerStatus(available: true, streams: [stream(1)]);
      final board = Board(src);
      await board.refresh();
      final ended = DateTime.now().subtract(const Duration(milliseconds: 900));
      board.apply(alarm('alarm.started', 1, 7, 'person', ended));
      board.apply(alarm('alarm.ended', 1, 7, 'person', ended));
      expect(board.tile(1)!.videoState, VideoState.recording);
      var told = 0;
      board.addListener(() => told++);
      await Future<void>.delayed(const Duration(milliseconds: 250));
      expect(told, greaterThan(0), reason: 'the server says nothing then');
      expect(board.tile(1)!.videoState, VideoState.standby);
      board.dispose();
    });

    test('on detections only, plain motion keeps no video', () async {
      var now = DateTime.now();
      final src = FakeSource()
        ..cams = [cam(1, RecordMode.detections)]
        ..st = ServerStatus(available: true, streams: [stream(1)]);
      final board = Board(src, now: () => now);
      await board.refresh();
      board.apply(alarm('alarm.started', 1, 7, 'motion', now));
      expect(board.tile(1)!.videoState, VideoState.standby);
      now = now.add(const Duration(seconds: 1));
      board.apply(alarm('alarm.ended', 1, 7, 'motion', now));
      expect(board.tile(1)!.videoState, VideoState.standby);

      board.apply(alarm('alarm.started', 1, 8, 'vehicle', now));
      expect(board.tile(1)!.videoState, VideoState.motion);
      board.apply(alarm('alarm.ended', 1, 8, 'vehicle', now));
      // The server's 30 seconds after it.
      now = now.add(const Duration(seconds: 29));
      expect(board.tile(1)!.videoState, VideoState.recording);
      now = now.add(const Duration(seconds: 2));
      expect(board.tile(1)!.videoState, VideoState.standby);
      board.dispose();
    });

    test('all the time, by hand, during an alarm, off and offline', () async {
      final now = DateTime.now();
      final src = FakeSource()
        ..cams = [
          cam(1, RecordMode.continuous),
          cam(2, RecordMode.motion),
          cam(3, RecordMode.motion),
          cam(4, RecordMode.continuous),
          cam(5, RecordMode.motion),
        ]
        ..st = ServerStatus(
          available: true,
          streams: [
            stream(1),
            stream(2),
            stream(3),
            // Recording off, or outside its schedule.
            stream(4, recording: false),
            stream(5, online: false, recording: false),
          ],
        );
      final board = Board(src, now: () => now);
      await board.refresh();
      expect(
        [for (final t in board.tiles) t.videoState],
        [
          VideoState.recording,
          VideoState.standby,
          VideoState.standby,
          VideoState.notRecording,
          null,
        ],
      );
      // Motion on a camera that doesn't record keeps nothing.
      board.apply(alarm('alarm.started', 4, 6, 'motion', now));
      expect(board.tile(4)!.videoState, VideoState.notRecording);
      board.apply(alarm('alarm.started', 1, 7, 'motion', now));
      expect(board.tile(1)!.videoState, VideoState.motion);
      // Recording on demand.
      board.apply(
        VmsEvent(
          id: 'm',
          type: 'recording.manual',
          at: now,
          cameraId: 2,
          data: {
            'until': now
                .add(const Duration(minutes: 5))
                .toUtc()
                .toIso8601String(),
          },
        ),
      );
      expect(board.tile(2)!.videoState, VideoState.recording);
      // The server keeps the video around every alarm while it goes on.
      board.apply(alarm('alarm.started', 3, 8, 'tamper', now));
      expect(board.tile(3)!.videoState, VideoState.recording);
      board.dispose();
    });

    test('unknown without a media server', () async {
      final src = FakeSource()
        ..cams = [cam(1, RecordMode.motion)]
        ..st = const ServerStatus(available: false, streams: []);
      final board = Board(src);
      await board.refresh();
      expect(board.tile(1)!.videoState, isNull);
      board.dispose();
    });
  });
}

class PrefsSource extends FakeSource implements EventPrefsSource {
  EventPrefs? saved;
  final roleDefault = builtInEventPrefs.withKind('motion', EventLevel.show);

  @override
  Future<MyEventPrefs> myEventPrefs() async => MyEventPrefs(
    prefs: saved ?? roleDefault,
    origin: saved == null ? PrefsOrigin.role : PrefsOrigin.mine,
    roleDefault: roleDefault,
  );

  @override
  Future<MyEventPrefs> saveMyEventPrefs(EventPrefs prefs) async {
    saved = prefs;
    return myEventPrefs();
  }

  @override
  Future<MyEventPrefs> resetMyEventPrefs() async {
    saved = null;
    return myEventPrefs();
  }

  @override
  Future<Map<String, RoleEventDefault>> eventDefaults() async => {};

  @override
  Future<Map<String, RoleEventDefault>> saveEventDefaults(
    Map<String, EventPrefs> roles, {
    bool resetUsers = false,
  }) async => {};
}

/// A server whose alarm list can be held back, to answer late with what
/// it had when asked.
class SlowSource extends FakeSource {
  Completer<void>? hold;

  @override
  Future<List<Alarm>> alarms({
    int? cameraId,
    DateTime? after,
    DateTime? before,
    AlarmCursor? olderThan,
    bool unacked = false,
    int limit = 200,
    bool byPriority = false,
    int minPriority = 0,
    String state = '',
    String claimed = '',
  }) async {
    final then = await super.alarms(
      cameraId: cameraId,
      after: after,
      before: before,
      olderThan: olderThan,
      unacked: unacked,
      limit: limit,
    );
    await hold?.future;
    return then;
  }

  @override
  Future<List<Camera>> cameras() async {
    final then = await super.cameras();
    await hold?.future;
    return then;
  }
}
